import { randomUUID } from "node:crypto";
import { readFile, rename, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { getAgentDir, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { scoutAvailability, type Availability } from "../agy-worker/quota.ts";

export type Role = "primary" | "research" | "review" | "compaction";
export type Candidate = { key: string; availability: () => Promise<Availability> };
type Replacement = { original: string; selected?: string; blocked?: string; blockedPool?: string; checkAfter: number };
const wait = "Wait — do not send a request";
const cooldown = 120_000;

function path(role: Role) {
	return join(getAgentDir(), `mwp-${role}-replacement.json`);
}

export async function loadReplacement(role: Role): Promise<Replacement | undefined> {
	try {
		const value = JSON.parse(await readFile(path(role), "utf8"));
		return typeof value?.original === "string" && typeof value?.checkAfter === "number" ? value : undefined;
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
		throw error;
	}
}

export async function clearReplacement(role: Role) {
	await rm(path(role), { force: true });
}

async function save(role: Role, value: Replacement) {
	const temporary = `${path(role)}.${randomUUID()}.tmp`;
	try {
		await writeFile(temporary, JSON.stringify(value), { mode: 0o600 });
		await rename(temporary, path(role));
	} finally {
		await rm(temporary, { force: true });
	}
}

export function availabilityFailure(error: unknown) {
	return /\b(?:401|402|403|404|408|429|50[0234]|quota|rate[- ]limit(?:ed)?|resource[_ -]exhausted|insufficient balance|no resource package|model (?:not found|unavailable)|authentication|unauthori[sz]ed|service unavailable|timed? ?out|connection (?:closed|refused|reset))\b/i.test(String(error ?? ""));
}

export function quotaFailure(error: unknown) {
	return /\b(?:402|429|quota|rate[- ]limit(?:ed)?|resource[_ -]exhausted|insufficient balance|no resource package)\b/i.test(String(error ?? ""));
}

export function failureLabel(error: unknown) {
	return String(error ?? "").match(/\b(?:401|402|403|404|408|429|50[0234])\b/)?.[0] ?? (quotaFailure(error) ? "quota exhausted" : "provider unavailable");
}

export function providerOf(key: string) {
	return key.split("/", 1)[0];
}

export function modelCandidates(ctx: ExtensionContext, keys: string[], signal?: AbortSignal): Candidate[] {
	const checks = new Map<string, Promise<Availability>>();
	return [...new Set(keys)].map((key) => ({ key, availability: async () => {
		const provider = providerOf(key);
		const model = ctx.modelRegistry.find(provider, key.slice(provider.length + 1));
		if (!model || !ctx.modelRegistry.hasConfiguredAuth(model)) return { status: "unavailable", detail: "model or credential unavailable" };
		const route = provider === "zai" ? "glm" : provider === "ollama-cloud" ? "mimo" : provider === "opencode-go" ? "go" : undefined;
		if (!route) return { status: "unknown", detail: "quota meter unavailable" };
		const check = checks.get(provider) ?? scoutAvailability(ctx.modelRegistry, route, signal);
		checks.set(provider, check);
		return check;
	} }));
}

export async function chooseReplacement(ctx: ExtensionContext, role: Role, original: string, failed: string, candidates: Candidate[], failure: string, sent: boolean) {
	if (!ctx.hasUI) return undefined;
	const saved = await loadReplacement(role);
	const prior = saved?.original === original ? saved : undefined;
	const blockedPool = sent && quotaFailure(failure) ? providerOf(failed) : prior?.checkAfter && Date.now() < prior.checkAfter ? prior.blockedPool : undefined;
	const offered = candidates.filter((candidate) => candidate.key !== failed && providerOf(candidate.key) !== blockedPool);
	const available = (await Promise.all(offered.map(async (candidate) => ({ key: candidate.key, ...await candidate.availability() })))).filter((candidate) => candidate.status === "ready" || (role === "primary" && candidate.status === "unknown"));
	const labels = new Map(available.map(({ key, detail }) => [`${key} — ${detail}`, key]));
	const label = await ctx.ui.select(`${role}: ${failed} unavailable (${failure}). Choose a temporary replacement.`, [...labels.keys(), wait]);
	const selected = label ? labels.get(label) : undefined;
	await save(role, { original, selected, blocked: sent ? failed : prior?.blocked, blockedPool, checkAfter: sent ? Date.now() + cooldown : prior?.checkAfter ?? Date.now() });
	return selected;
}

export async function resolveModel(ctx: ExtensionContext, role: Role, original: string, candidates: Candidate[], allowUnknownOriginal = false) {
	const preferred = candidates.find(({ key }) => key === original);
	if (!preferred) return undefined;
	const saved = await loadReplacement(role);
	const override = saved?.original === original ? saved : undefined;
	const canRestore = !override?.blocked || Date.now() >= override.checkAfter;
	const primary = canRestore ? await preferred.availability() : { status: "depleted", detail: "waiting for quota recheck" } as const;
	if (primary.status === "ready" || (allowUnknownOriginal && !override && primary.status === "unknown")) {
		if (override) {
			await clearReplacement(role);
			if (ctx.hasUI && override.selected) ctx.ui.notify(`${role}: restored ${original}`, "info");
		}
		return original;
	}
	if (override?.selected) {
		const current = candidates.find(({ key }) => key === override.selected && key !== override.blocked);
		if (current) {
			const availability = await current.availability();
			if (availability.status === "ready" || (role === "primary" && availability.status === "unknown")) return current.key;
			return chooseReplacement(ctx, role, original, current.key, candidates.filter(({ key }) => key !== original), availability.detail, false);
		}
	}
	return chooseReplacement(ctx, role, original, original, candidates, primary.detail, false);
}
