import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { availabilityFailure, chooseReplacement, clearReplacement, failureLabel, loadReplacement, modelCandidates, providerOf, resolveModel, type Role } from "./policy.ts";

const preferences = ["zai/glm-5.3-flash", "zai/glm-5.4", "ollama-cloud/mimo-v2.6-flash", "opencode-go/mimo-v2.6-flash"];
const roles: Role[] = ["primary", "research", "review", "compaction"];

function currentKey(ctx: ExtensionContext) {
	return ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : undefined;
}

function choices(ctx: ExtensionContext, original: string, current: string) {
	const all = ctx.scopedModels.length ? ctx.scopedModels.map(({ model }) => model) : ctx.modelRegistry.getAvailable();
	const keys = new Set(all.map((model) => `${model.provider}/${model.id}`));
	return modelCandidates(ctx, [original, current, ...preferences.filter((key) => keys.has(key)), ...[...keys].filter((key) => !preferences.includes(key)).slice(0, 16)]);
}

async function useModel(pi: ExtensionAPI, ctx: ExtensionContext, key: string) {
	const provider = providerOf(key);
	const model = ctx.modelRegistry.find(provider, key.slice(provider.length + 1));
	if (!model || !await pi.setModel(model)) {
		ctx.ui.notify(`Could not activate ${key}; no request was sent.`, "warning");
		return false;
	}
	return true;
}

export default function (pi: ExtensionAPI) {
	let failure: { model: string; reason: string } | undefined;
	pi.on("agent_end", (event, ctx) => {
		const last = event.messages.findLast((message) => message.role === "assistant");
		const key = currentKey(ctx);
		if (key && last?.role === "assistant" && last.stopReason === "error" && availabilityFailure(last.errorMessage)) {
			failure = { model: key, reason: failureLabel(last.errorMessage) };
		} else failure = undefined;
	});

	pi.on("agent_settled", async (event, ctx) => {
		const ended = failure;
		failure = undefined;
		if (!ended || event.aborted || !ctx.hasUI || currentKey(ctx) !== ended.model) return;
		const saved = await loadReplacement("primary");
		const original = saved?.selected === ended.model ? saved.original : ended.model;
		const selected = await chooseReplacement(ctx, "primary", original, ended.model, choices(ctx, original, ended.model), ended.reason, true);
		if (selected && await useModel(pi, ctx, selected)) ctx.ui.notify(`Using ${selected} for future turns. The failed prompt was not resent.`, "info");
	});

	pi.on("input", async (event, ctx) => {
		if (event.text.startsWith("/") || !ctx.isIdle()) return;
		const saved = await loadReplacement("primary");
		const current = currentKey(ctx);
		if (!current) {
			const unresolved = "primary/unconfigured";
			const selected = await chooseReplacement(ctx, "primary", unresolved, unresolved, choices(ctx, unresolved, unresolved), "no active model", false);
			if (!selected || !await useModel(pi, ctx, selected)) return { action: "handled" as const };
			return;
		}
		if (!saved || (current !== saved.original && current !== saved.selected)) return;
		const next = await resolveModel(ctx, "primary", saved.original, choices(ctx, saved.original, current), true);
		if (!next || (next !== current && !await useModel(pi, ctx, next))) {
			if (ctx.hasUI) ctx.ui.notify("No primary model selected; the prompt was not sent.", "warning");
			return { action: "handled" as const };
		}
	});

	pi.registerCommand("model-replacement-clear", {
		description: "Clear a temporary model replacement (primary, research, review, or compaction)",
		async handler(args, ctx) {
			const role = roles.find((value) => value === args.trim());
			if (!role) {
				ctx.ui.notify("Usage: /model-replacement-clear primary|research|review|compaction", "warning");
				return;
			}
			await clearReplacement(role);
			ctx.ui.notify(`Cleared the ${role} override. Use /model to change an already active primary model.`, "info");
		},
	});
}
