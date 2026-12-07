import { mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { getAgentDir, truncateHead, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { modelCandidates } from "../model-availability/policy.ts";
import { writeWorkerArtifact } from "./artifact.ts";
import { agyEventParser, createFeed, execStream, jsonLines, piEventLines, type Feed } from "./activity.ts";
import type { Availability } from "./quota.ts";

export const antigravityImplementer = "antigravity/gemini-4-carbon-medium";
export const implementers = [antigravityImplementer, "zai/glm-5.4", "ollama-cloud/kimi-k2.7-code", "opencode-go/deepseek-v4.1-flash"];
const summaryLimit = 6144;

export function providerOf(key: string) {
	return key.slice(0, key.indexOf("/"));
}

export async function pickImplementer(ctx: Pick<ExtensionContext, "modelRegistry">, skipped: Set<string>, signal?: AbortSignal, gemini?: () => Promise<Availability>) {
	const notes: string[] = [];
	const keys = implementers.filter((key) => !skipped.has(providerOf(key)));
	const candidates = [
		...(keys.includes(antigravityImplementer) && gemini ? [{ key: antigravityImplementer, availability: gemini }] : keys.includes(antigravityImplementer) ? [{ key: antigravityImplementer, availability: async () => ({ status: "unavailable", detail: "Gemini quota check unavailable" }) as Availability }] : []),
		...modelCandidates(ctx as ExtensionContext, keys.filter((key) => key !== antigravityImplementer), signal),
	];
	for (const candidate of candidates) {
		const { status, detail } = await candidate.availability();
		if (status === "ready") return { model: candidate.key, notes };
		notes.push(`${candidate.key}: ${detail}`);
	}
	return { model: undefined, notes };
}

export function implementerPrompt(task: string, plan: string, instructions: string) {
	return [
		"You are the implementation worker for an autonomous coding workflow. An orchestrator reviews your result.",
		"Implement the plan in this repository: edit files, then run the plan's checks and fix failures you caused. Follow the repository's conventions. Do not commit, push, or switch branches unless the task says so. Do not touch unrelated files or revert changes you did not make.",
		`Task:\n${task.trim()}`,
		`Plan:\n${plan.trim()}`,
		`Orchestrator instructions (these take precedence for this pass):\n${instructions.trim()}`,
		"Make the changes directly: do not write a plan document, ask for approval, or start subagents, background tasks, or timers.",
		"Finish with a concise report (at most 400 words): files changed, checks run with results, deviations from the plan and why, and anything unfinished or uncertain. Do not claim checks you did not run.",
	].join("\n\n");
}

export async function runAntigravityImplementer(pi: ExtensionAPI, model: string, prompt: string, cwd: string, signal?: AbortSignal, feed?: Feed) {
	const parse = agyEventParser();
	const result = await execStream(pi, "agy", [
		"--model", model.slice(model.indexOf("/") + 1),
		"--dangerously-skip-permissions",
		"--output-format", "stream-json",
		"--print-timeout", "2400s",
		"--print", prompt,
	], { cwd, signal, timeout: 2410 * 1000, maxBuffer: 64 * 1024 * 1024 }, feed ? jsonLines(parse, feed) : () => undefined);
	let edits = 0;
	let final: { status?: string; response?: string; short_error?: string } | undefined;
	for (const line of result.stdout.split("\n")) {
		if (!line.startsWith("{")) continue;
		try {
			const event = JSON.parse(line);
			if (event.event === "result") final = event.result;
			const step = event.step_update;
			if (step?.step_type === "tool" && step.state === "DONE" && /write|edit|replace|create_file|patch/i.test(step.tool_name ?? "")) edits++;
		} catch {
			continue;
		}
	}
	const text = final?.response?.trim() ?? "";
	const ok = !result.killed && result.code === 0 && final?.status === "SUCCESS" && Boolean(text);
	return { ok, killed: result.killed, edits, text, error: ok ? "" : final?.short_error || result.stderr.trim().slice(-1500) || (result.killed ? "Implementation worker timed out." : "Implementation worker did not finish.") };
}

export async function runImplementer(pi: ExtensionAPI, model: string, prompt: string, cwd: string, signal?: AbortSignal, feed?: Feed) {
	if (model.startsWith("antigravity/")) return runAntigravityImplementer(pi, model, prompt, cwd, signal, feed);
	const agentDir = getAgentDir();
	const config = await mkdtemp(join(tmpdir(), "pi-mwp-implement-"));
	try {
		await Promise.all([
			writeFile(join(config, "settings.json"), JSON.stringify({ retry: { enabled: false, provider: { maxRetries: 0 } }, cacheWarming: "off" }), { mode: 0o600 }),
			symlink(join(agentDir, "auth.json"), join(config, "auth.json")),
		]);
		const provider = model.startsWith("ollama-cloud/") ? ["--extension", join(agentDir, "git", "github.com", "fgrehm", "pi-ollama-cloud", "index.ts")] : [];
		const result = await execStream(pi, "pi", [
			"--agent-dir", config, "--no-approve", "--no-extensions", ...provider,
			"--no-mcp", "--no-skills", "--no-prompt-templates", "--no-session",
			"--tools", "read,bash,edit,write", "--model", model, "--thinking", "medium",
			"--mode", "json", "--print", prompt,
		], { cwd, signal, timeout: 40 * 60 * 1000, maxBuffer: 64 * 1024 * 1024 }, feed ? jsonLines(piEventLines, feed) : () => undefined);
		type Message = { role?: string; stopReason?: string; errorMessage?: string; content?: { type: string; text?: string }[] };
		let message: Message | undefined;
		let edits = 0;
		for (const line of result.stdout.split("\n")) {
			if (!line.startsWith("{")) continue;
			try {
				const event = JSON.parse(line);
				if (event.type === "message_end" && event.message?.role === "assistant") message = event.message;
				if (event.type === "tool_execution_end" && !event.isError && (event.toolName === "edit" || event.toolName === "write")) edits++;
			} catch {
				continue;
			}
		}
		const text = (message?.content ?? []).filter((block) => block.type === "text").map((block) => block.text).join("\n").trim();
		const ok = !result.killed && result.code === 0 && message?.stopReason === "stop" && Boolean(text);
		return { ok, killed: result.killed, edits, text, error: ok ? "" : message?.errorMessage || result.stderr.trim().slice(-1500) || (result.killed ? "Implementation worker timed out." : "Implementation worker did not finish.") };
	} finally {
		await rm(config, { recursive: true, force: true });
	}
}

export function registerImplementer(pi: ExtensionAPI, gemini?: (signal?: AbortSignal) => Promise<Availability>) {
	const skipped = new Set<string>();
	pi.registerTool({
		name: "implement_worker",
		label: "Implementation worker",
		description: "Execute stage only. Hand the approved plan (or a follow-up fix) to a cheaper coding model that edits files and runs checks in this repository, then returns a report. You orchestrate: give focused instructions (which plan steps, review findings to fix, constraints), then verify the result yourself with read-only inspection and the plan's checks. Call again with corrective instructions if the result is incomplete or wrong.",
		promptSnippet: "Delegate Execute-stage code changes to the implementation worker.",
		defaultActive: false,
		parameters: Type.Object({
			prompt: Type.String({ minLength: 1, maxLength: 16384, description: "What to implement or fix in this pass." }),
			runId: Type.Optional(Type.String({ pattern: "^run-[A-Za-z0-9]{6}$", description: "Filled in automatically in the Execute stage." })),
		}),
		async execute(_id, { prompt, runId }, signal, onUpdate, ctx) {
			if (!runId) throw new Error("implement_worker runs only inside the Execute stage of a workflow.");
			const run = join(getAgentDir(), "workflows", "mwp", "runs", runId);
			if ((await readFile(join(run, "cwd.txt"), "utf8")).trim() !== ctx.cwd) throw new Error("This run belongs to a different working directory.");
			const [task, plan] = await Promise.all([readFile(join(run, "task.md"), "utf8"), readFile(join(run, "03_plan", "output", "plan.md"), "utf8").catch(() => "(no plan file; follow the instructions)")]);
			const { model, notes } = await pickImplementer(ctx, skipped, signal, gemini && (() => gemini(signal)));
			if (!model) {
				return { content: [{ type: "text", text: `No implementation model has quota right now (${notes.join("; ")}). End Execute with outcome blocked and record this; do not edit code yourself.` }], details: { notes }, isError: true };
			}
			const feed = createFeed(ctx, `Implementer ${model}`, join(run, "04_execute", "output", `implement-${Date.now()}.log`), onUpdate as never);
			let result: Awaited<ReturnType<typeof runImplementer>>;
			try {
				result = await runImplementer(pi, model, implementerPrompt(task, plan, prompt), ctx.cwd, signal, feed);
			} finally {
				await feed.finish("done");
			}
			const status = await pi.exec("git", ["status", "--short"], { cwd: ctx.cwd, signal, timeout: 5000, maxBuffer: 64 * 1024 });
			const changed = status.stdout.trim() || "(no working-tree changes)";
			if (!result.ok) {
				if (!signal?.aborted && !result.killed && /\b(?:402|429|quota|rate[- ]limit|insufficient balance|resource[_ -]exhausted)\b/i.test(result.error)) skipped.add(providerOf(model));
				const next = skipped.has(providerOf(model)) ? " Its provider is skipped for later passes, so calling again uses the next model in the chain." : "";
				return { content: [{ type: "text", text: `${model} did not finish: ${result.error}${next} Activity log: ${feed.path}\n\nWorking tree:\n${changed}` }], details: { model, edits: result.edits }, isError: true };
			}
			const report = truncateHead(result.text, { maxBytes: summaryLimit }).content;
			const artifact = await writeWorkerArtifact(join(run, "04_execute", "output"), "implement", `Model: ${model}\n\n${report}\n\nWorking tree:\n${changed}\n`);
			pi.appendEntry("mwp-worker-receipt", { runId, stage: "implement", artifact, model });
			return { content: [{ type: "text", text: `Implementation by ${model} (${result.edits} edits). Report: ${artifact}; activity log: ${feed.path}\n\n${report}\n\nWorking tree:\n${changed}\n\nVerify before finishing: inspect the diff and run the plan's checks.` }], details: { model, edits: result.edits } };
		},
	});
}
