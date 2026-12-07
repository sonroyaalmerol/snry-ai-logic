import type { ExtensionContext } from "@earendil-works/pi-coding-agent";

const endpoints = {
	glm: { provider: "zai", url: "https://api.z.ai/api/monitor/usage/quota/limit" },
	mimo: { provider: "ollama-cloud", url: "https://ollama.com/api/balance" },
	go: { provider: "opencode-go", url: "https://opencode.ai/inference/go/v1/usage" },
} as const;

export type ScoutRoute = keyof typeof endpoints;
const minimumHeadroom = 5;

function used(value: unknown) {
	return typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 100 ? 100 - value : NaN;
}

export function quotaHeadroom(route: ScoutRoute, data: any) {
	if (route === "glm") {
		const limits = data?.data?.limits;
		if (data?.success !== true || !Array.isArray(limits) || !limits.length) return NaN;
		return Math.min(...limits.map((window) => used(window?.percentage)));
	}
	if (route === "mimo") {
		const included = data?.included;
		const windows = [included?.session, included?.weekly, included?.monthly].filter((window) => window !== undefined);
		const remaining = windows.map((window) => typeof window?.remaining_percent === "number" ? used(100 - window.remaining_percent) : NaN);
		const balance = included?.balance_usd;
		const allowance = included?.allowance_usd;
		if (typeof balance === "number" && Number.isFinite(balance) && typeof allowance === "number" && Number.isFinite(allowance) && allowance > 0) {
			remaining.push(Math.max(0, Math.min(100, 100 * balance / allowance)));
		}
		return remaining.length ? Math.min(...remaining) : NaN;
	}
	const windows = [data?.usage?.rolling, data?.usage?.weekly, data?.usage?.monthly];
	if (windows.some((window) => window?.status === "rate-limited")) return 0;
	return Math.min(...windows.map((window) => window?.status === "ok" ? used(window.percent) : NaN));
}

export type Availability = { status: "ready" | "depleted" | "unavailable" | "unknown"; detail: string };

export async function scoutAvailability(registry: ExtensionContext["modelRegistry"], route: ScoutRoute, signal?: AbortSignal): Promise<Availability> {
	signal?.throwIfAborted();
	const { url, provider } = endpoints[route];
	try {
		const key = await registry.getApiKeyForProvider(provider);
		if (!key) return { status: "unavailable", detail: "no credential" };
		const timeout = AbortSignal.timeout(4000);
		const response = await fetch(url, { headers: { Authorization: `Bearer ${key}` }, redirect: "error", signal: signal ? AbortSignal.any([signal, timeout]) : timeout });
		if (!response.ok) {
			return { status: response.status === 429 ? "depleted" : [401, 403, 404].includes(response.status) ? "unavailable" : "unknown", detail: `quota check returned HTTP ${response.status}` };
		}
		const headroom = quotaHeadroom(route, await response.json());
		if (!Number.isFinite(headroom)) return { status: "unknown", detail: "quota unknown" };
		return { status: headroom >= minimumHeadroom ? "ready" : "depleted", detail: `${Math.floor(headroom)}% included headroom` };
	} catch {
		signal?.throwIfAborted();
		return { status: "unknown", detail: `${provider} quota check unavailable` };
	}
}

export async function selectScout(registry: ExtensionContext["modelRegistry"], requested?: ScoutRoute, signal?: AbortSignal) {
	const notes: string[] = [];
	for (const route of requested ? [requested] : (["glm", "mimo", "go"] as const)) {
		const { status, detail } = await scoutAvailability(registry, route, signal);
		if (status === "ready") return route;
		notes.push(`${endpoints[route].provider}: ${detail}`);
	}
	throw new Error(`No scout provider has verified included quota. ${notes.join("; ")}.`);
}
