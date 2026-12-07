import { appendFile, copyFile, lstat, mkdir, mkdtemp, open, readdir, readFile, realpath, rename, rm, writeFile } from "node:fs/promises";
import { StringEnum } from "@earendil-works/pi-ai";
import { basename, dirname, join, resolve } from "node:path";
import { getAgentDir, type ExtensionAPI, type ExtensionCommandContext, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { shouldStartWorkflow } from "./intent.ts";

const markerType = "mwp-stage";
const stages = [
	{ label: "Research", folder: "01_research", artifact: "research.md" },
	{ label: "Design", folder: "02_design", artifact: "design.md" },
	{ label: "Plan", folder: "03_plan", artifact: "plan.md" },
	{ label: "Execute", folder: "04_execute", artifact: "execution.md" },
] as const;
const handoffBytes = 16384;

type PrimarySelection = { provider: string; id: string; thinking?: ExtensionContext["thinkingLevel"] };
type Marker = { id: string; stage: number; primary?: PrimarySelection };
export type Outcome = "advance" | "done" | "blocked";
export const maxRecoveries = 2;
export type Transition = { kind: "advance"; stage: number } | { kind: "finish" } | { kind: "recover" } | { kind: "escalate" };

export function planTransition(stage: number, outcome: Outcome, recoveries: number, operatorApproved = false): Transition {
	if (outcome === "blocked") return recoveries < maxRecoveries || operatorApproved ? { kind: "recover" } : { kind: "escalate" };
	if (outcome === "done" || !stages[stage + 1]) return { kind: "finish" };
	return { kind: "advance", stage: stage + 1 };
}

export function handoffProblem(stage: number, outcome: Outcome, discovered: boolean, implemented = true) {
	if (stage === 3 && outcome !== "blocked" && !implemented) return "Execute changes go through implement_worker. Delegate the plan to it, then review and verify the result yourself. If no implementation model is available, use outcome blocked.";
	if (stage === 0 && !discovered) return "Run agy_worker discovery for this run before saving the Research handoff.";
	if ((stage === 1 || stage === 2) && outcome === "done") return "Design and Plan cannot end the run. Use outcome advance, or blocked with the evidence for a recovery pass.";
	return undefined;
}
type State = { sessionId: string; stage: number; completed?: boolean; paused?: boolean; recoveries?: number; escalated?: boolean; outcome?: Outcome; jump?: number; cancelled?: boolean };
export const stageNames = ["research", "design", "plan", "execute"] as const;

export function jumpProblem(current: number, target: number, brief: string | undefined) {
	if (target === current) return "That is the current stage; keep working here instead.";
	if (target > current && !brief?.trim()) return `Skipping ahead needs a brief: write what ${stages[target].label} should rely on (findings, decisions, the plan) so it replaces the skipped handoffs.`;
	return undefined;
}

function workspace() {
	return join(getAgentDir(), "workflows", "mwp");
}

function runPath(id: string) {
	return join(workspace(), "runs", id);
}

function stageMarker(ctx: ExtensionContext) {
	for (const entry of ctx.sessionManager.getEntries().toReversed()) {
		if (entry.type !== "custom" || entry.customType !== markerType) continue;
		const data = entry.data as Partial<Marker> | undefined;
		if (typeof data?.id === "string" && /^run-[A-Za-z0-9]{6}$/.test(data.id) && typeof data.stage === "number" && Number.isInteger(data.stage) && stages[data.stage]) {
			return { id: data.id, stage: data.stage, primary: data.primary };
		}
	}
	return undefined;
}

function contract(stage: number) {
	return join(workspace(), "stages", stages[stage].folder, "CONTEXT.md");
}

function artifact(id: string, stage: number) {
	const { folder, artifact: name } = stages[stage];
	return join(runPath(id), folder, "output", name);
}

function workerArtifacts(ctx: ExtensionContext, id: string, stage: "discover" | "review" | "implement") {
	return ctx.sessionManager.getEntries().flatMap((entry) => {
		if (entry.type !== "custom" || entry.customType !== "mwp-worker-receipt") return [];
		const data = entry.data as { runId?: string; stage?: string; artifact?: string; model?: string } | undefined;
		return data?.runId === id && data.stage === stage && typeof data.artifact === "string" && typeof data.model === "string" ? [data.artifact] : [];
	});
}

async function insideProject(id: string, path: string) {
	try {
		const project = await realpath((await readFile(join(runPath(id), "cwd.txt"), "utf8")).trim());
		const relative = path.startsWith(`${project}/`) ? path.slice(project.length + 1) : undefined;
		return relative !== undefined && relative !== ".git" && !relative.startsWith(".git/");
	} catch {
		return false;
	}
}

export async function stageReadProblem(ctx: Pick<ExtensionContext, "cwd">, marker: Pick<Marker, "id" | "stage">, input: string) {
	const root = runPath(marker.id);
	const runFile = (path: string) => path.startsWith(`${root}/`) && /^(?:0[1-4]_[a-z]+\/output\/[^/]+\.md|task\.md|prior\.md|overrides\.md|recovery-\d+\.md)$/.test(path.slice(root.length + 1));
	const raw = input.replace(/^@/, "");
	let path: string;
	try {
		path = await realpath(resolve(ctx.cwd, raw));
	} catch {
		return "That file does not exist. Check the path; earlier handoffs live under the run's NN_stage/output/ folders.";
	}
	if (path === contract(marker.stage) || runFile(path) || (marker.stage > 0 && await insideProject(marker.id, path))) return undefined;
	return marker.stage === 0 ? "Research reads source through agy_worker; directly readable here are the task, run notes, scout results, and research.md." : "Readable here: the task, run notes, earlier stage handoffs, and project files (read-only).";
}

export function hasWorkerReceipt(ctx: ExtensionContext, id: string, stage: "discover" | "review" | "implement") {
	return workerArtifacts(ctx, id, stage).length > 0;
}

export function researchInputs(ctx: ExtensionContext, id: string) {
	const output = join(runPath(id), "01_research", "output");
	return workerArtifacts(ctx, id, "discover").filter((path) => {
		const file = basename(path);
		return /^scout(?:-[0-9a-f-]{36})?\.md$/.test(file) && path === join(output, file);
	});
}

export function bindStageWorker(marker: Pick<Marker, "id" | "stage">, input: Record<string, unknown>) {
	if (marker.stage === 3) {
		if (input.stage !== undefined || input.reviewPaths !== undefined || input.model === "hydrogen" || input.model === "carbon") {
			return { block: true, reason: "In Execute you review the implementation yourself; agy_worker is only for quick read-only exploration of committed source here." };
		}
		delete input.runId;
		return undefined;
	}
	const stage = marker.stage === 0 ? "discover" : undefined;
	if (!stage || (input.stage !== undefined && input.stage !== stage) || (input.runId !== undefined && input.runId !== marker.id)) {
		return { block: true, reason: "Use the worker only for this run's Research discovery." };
	}
	input.stage = stage;
	input.runId = marker.id;
	return undefined;
}

async function state(marker: Marker) {
	return JSON.parse(await readFile(join(runPath(marker.id), "state.json"), "utf8")) as State;
}

async function assertActive(marker: Marker, ctx: ExtensionContext) {
	const saved = await state(marker);
	if (saved.completed || saved.stage !== marker.stage || saved.sessionId !== ctx.sessionManager.getSessionId()) {
		throw new Error("This stage session is closed. Resume the current MWP stage instead.");
	}
}

async function saveState(id: string, next: State) {
	const path = join(runPath(id), "state.json");
	const temporary = `${path}.${next.sessionId}.tmp`;
	await writeFile(temporary, JSON.stringify(next), { mode: 0o600 });
	await rename(temporary, path);
}

async function updateState(id: string, patch: Partial<State>) {
	const current = JSON.parse(await readFile(join(runPath(id), "state.json"), "utf8")) as State;
	const next = { ...current, ...patch };
	await saveState(id, next);
	return next;
}

async function stageNotes(id: string) {
	const root = runPath(id);
	const names = (await readdir(root)).filter((name) => /^recovery-\d+\.md$/.test(name) || name === "overrides.md" || name === "prior.md").sort();
	return names.map((name) => join(root, name));
}

async function startStage(ctx: ExtensionCommandContext, marker: Marker, carry: Partial<State> = {}) {
	const { id, stage } = marker;
	const primary = ctx.model && { provider: ctx.model.provider, id: ctx.model.id, thinking: ctx.thinkingLevel };
	return ctx.newSession({
		setup: async (session) => {
			session.appendCustomEntry(markerType, { id, stage, primary });
			await saveState(id, { stage, sessionId: session.getSessionId(), paused: carry.paused, recoveries: carry.recoveries });
		},
		withSession: async (next) => {
			await next.sendUserMessage("/mwp-begin --inherit", { expandPromptTemplates: true });
		},
	});
}

async function readHandoff(marker: Marker) {
	const path = artifact(marker.id, marker.stage);
	const info = await lstat(path);
	if (!info.isFile() || !info.size || info.size > handoffBytes) throw new Error("Expected a nonempty Markdown handoff of at most 16 KiB");
	const text = await readFile(path, "utf8");
	if (!text.trim() || Buffer.byteLength(text) > handoffBytes) throw new Error("Expected a nonempty Markdown handoff of at most 16 KiB");
	return { path, text };
}

async function saveHandoff(marker: Marker, ctx: ExtensionContext, markdown: string) {
	const content = `${markdown.trim()}\n`;
	if (!markdown.trim() || Buffer.byteLength(content) > handoffBytes) throw new Error("Handoff must be nonempty and at most 16 KiB.");
	const path = artifact(marker.id, marker.stage);
	await mkdir(join(runPath(marker.id), stages[marker.stage].folder, "output"), { recursive: true, mode: 0o700 });
	const temporary = `${path}.${ctx.sessionManager.getSessionId()}.tmp`;
	await writeFile(temporary, content, { mode: 0o600 });
	await rename(temporary, path);
	return path;
}

const maxNudges = 2;

export async function kickoff(marker: Pick<Marker, "id" | "stage">) {
	const prior = marker.stage ? `; previous handoff: ${artifact(marker.id, marker.stage - 1)}` : "";
	const notes = await stageNotes(marker.id);
	const recoveries = notes.filter((path) => basename(path).startsWith("recovery-"));
	const overrides = notes.filter((path) => basename(path) === "overrides.md");
	const parts = [`MWP ${stages[marker.stage].label} (${marker.id}). Read this stage contract: ${contract(marker.stage)}. Task: ${join(runPath(marker.id), "task.md")}${prior}.`];
	if (recoveries.length) parts.push(`Recovery pass: earlier attempts were blocked. Read ${recoveries.join(", ")} and find a different safe approach that resolves those blockers; do not repeat a rejected approach.`);
	const earlier = notes.find((path) => basename(path) === "prior.md");
	if (earlier) parts.push(`This continues an earlier run; its findings are in ${earlier}.`);
	if (overrides.length) parts.push(`Operator overrides take precedence over contract defaults: read ${overrides[0]}.`);
	parts.push("Work autonomously; never wait for the operator. Answer operator questions directly and keep going. If the operator asks to change course (skip ahead, go back, redo a stage, pause, resume, or stop the workflow), call mwp_control. Complete only this stage, then call mwp_handoff with its outcome and stop.");
	return parts.join(" ");
}

async function transition(ctx: ExtensionCommandContext, marker: Marker, auto: boolean) {
	await ctx.waitForIdle();
	const lock = join(runPath(marker.id), "advance.lock");
	let acquired = false;
	try {
		const file = await open(lock, "wx", 0o600);
		acquired = true;
		await file.close();
		await assertActive(marker, ctx);
		const saved = await state(marker);
		if (saved.jump !== undefined && stages[saved.jump]) {
			ctx.ui.notify(`Switching to ${stages[saved.jump].label} as requested.`, "info");
			await startStage(ctx, { id: marker.id, stage: saved.jump }, { paused: false, recoveries: saved.recoveries });
			return;
		}
		if (!saved.outcome) throw new Error("This stage has not saved a handoff yet");
		if (auto && saved.paused) {
			ctx.ui.setStatus("mwp", `MWP ${marker.id}: paused after ${stages[marker.stage].label}`);
			ctx.ui.notify(`MWP paused after ${stages[marker.stage].label}. Add guidance with /mwp-override, then /mwp-continue.`, "info");
			return;
		}
		const { path } = await readHandoff(marker);
		const recoveries = saved.recoveries ?? 0;
		const step = planTransition(marker.stage, saved.outcome, recoveries, !auto && saved.escalated === true);
		if (step.kind === "finish") {
			await updateState(marker.id, { completed: true, escalated: false });
			ctx.ui.setStatus("mwp", `MWP ${marker.id}: complete`);
			ctx.ui.notify(`MWP complete: ${path}`, "info");
			return;
		}
		if (step.kind === "escalate") {
			await updateState(marker.id, { escalated: true });
			ctx.ui.setStatus("mwp", `MWP ${marker.id}: needs operator guidance`);
			ctx.ui.notify(`MWP still blocked after ${maxRecoveries} recovery passes: ${path}. Add guidance with /mwp-override <instruction>, then /mwp-continue.`, "warning");
			return;
		}
		if (step.kind === "recover") {
			const note = join(runPath(marker.id), `recovery-${recoveries + 1}.md`);
			await copyFile(path, note);
			ctx.ui.notify(`${stages[marker.stage].label} was blocked. Starting recovery pass ${recoveries + 1} in Research.`, "info");
			await startStage(ctx, { id: marker.id, stage: 0 }, { paused: saved.paused, recoveries: recoveries + 1 });
			return;
		}
		await startStage(ctx, { id: marker.id, stage: step.stage }, { paused: saved.paused, recoveries });
	} catch (error) {
		ctx.ui.notify(`Cannot advance MWP: ${error instanceof Error ? error.message : String(error)}`, "warning");
	} finally {
		if (acquired) await rm(lock, { force: true });
	}
}

export default function (pi: ExtensionAPI) {
	let queuedTask: { task: string; sessionId: string; prior?: { id: string; path: string }; stage?: number; context?: string } | undefined;
	let handoffReady: string | undefined;
	const nudges = new Map<string, number>();
	const dispatchQueuedTask = () => {
		if (queuedTask) pi.sendUserMessage("/mwp", { expandPromptTemplates: true });
	};
	const inGit = async (cwd: string, signal?: AbortSignal) => {
		const result = await pi.exec("git", ["rev-parse", "--verify", "HEAD"], { cwd, signal, timeout: 2500, maxBuffer: 4096 });
		return result.code === 0;
	};
	let baseTools: string[] | undefined;
	const liveMarker = async (ctx: ExtensionContext) => {
		const marker = stageMarker(ctx);
		if (!marker) return undefined;
		try {
			await assertActive(marker, ctx);
			return marker;
		} catch {
			return undefined;
		}
	};
	const releaseStage = (marker: Marker, ctx: ExtensionContext) => {
		ctx.ui.setStatus("mwp", `MWP ${marker.id}: closed; chat freely`);
		const available = pi.getAllTools().map(({ name }) => name);
		const next = [...new Set([...(baseTools ?? available), "mwp_start"])].filter((name) => name !== "mwp_handoff" && name !== "mwp_control" && available.includes(name));
		const active = pi.getActiveTools();
		if (next.length !== active.length || next.some((name) => !active.includes(name))) pi.setActiveTools(next);
	};
	const syncSession = async (ctx: ExtensionContext) => {
		const marker = stageMarker(ctx);
		if (!marker) {
			baseTools ??= pi.getActiveTools();
			return undefined;
		}
		const live = await liveMarker(ctx);
		if (live) activateStage(live, ctx);
		else releaseStage(marker, ctx);
		return live;
	};
	const priorContext = async (ctx: ExtensionContext) => {
		const marker = stageMarker(ctx);
		if (!marker) return undefined;
		try {
			const saved = await state(marker);
			for (let stage = saved.stage; stage >= 0; stage--) {
				const path = artifact(marker.id, stage);
				if ((await lstat(path)).isFile()) return { id: marker.id, path };
			}
		} catch {
			return undefined;
		}
		return undefined;
	};
	const activateStage = (marker: Marker, ctx: ExtensionContext) => {
		ctx.ui.setStatus("mwp", `MWP ${marker.id}: ${stages[marker.stage].label}`);
		const active = pi.getActiveTools();
		const wanted = marker.stage === 3 ? [...active.filter((name) => name !== "mwp_start"), "implement_worker"] : marker.stage === 0 ? ["read", "agy_worker"] : ["read"];
		const available = new Set(pi.getAllTools().map(({ name }) => name));
		const next = [...new Set([...wanted, "mwp_handoff", "mwp_control"])].filter((name) => available.has(name));
		if (next.length !== active.length || next.some((name) => !active.includes(name))) pi.setActiveTools(next);
	};

	pi.registerCommand("mwp", {
		description: "Start a durable workflow in a fresh Research session",
		async handler(args, ctx) {
			const mine = queuedTask?.sessionId === ctx.sessionManager.getSessionId() ? queuedTask : undefined;
			const deferred = mine?.task;
			const prior = mine ? mine.prior : await priorContext(ctx);
			const entry = mine?.stage ?? 0;
			queuedTask = undefined;
			const task = args.trim() || deferred;
			if (!task || Buffer.byteLength(task) > handoffBytes) {
				ctx.ui.notify("Usage: /mwp <task> (up to 16 KiB)", "warning");
				return;
			}
			if (await liveMarker(ctx)) {
				ctx.ui.notify("This stage is still running. Use /mwp-override to steer it, or start the new task after it finishes.", "warning");
				return;
			}
			await ctx.waitForIdle();
			const runs = join(workspace(), "runs");
			await mkdir(runs, { recursive: true, mode: 0o700 });
			const root = await mkdtemp(join(runs, "run-"));
			await Promise.all([
				writeFile(join(root, "task.md"), `${task}\n${prior ? `\nFollow-up to ${prior.id}. Its final handoff is in prior.md; resolve references such as "it" or "those" against it.\n` : ""}`, { mode: 0o600 }),
				writeFile(join(root, "cwd.txt"), ctx.cwd, { mode: 0o600 }),
				...(prior ? [copyFile(prior.path, join(root, "prior.md"))] : []),
			]);
			if (entry > 0) {
				const input = artifact(basename(root), entry - 1);
				await mkdir(dirname(input), { recursive: true, mode: 0o700 });
				await writeFile(input, `${(mine?.context ?? task).trim()}\n`, { mode: 0o600 });
			}
			const result = await startStage(ctx, { id: basename(root), stage: entry });
			if (result.cancelled) ctx.ui.notify(`${stages[entry].label} session was not started. Task saved in ${root}.`, "warning");
		},
	});

	pi.registerCommand("mwp-begin", {
		description: "Start a pending stage with the inherited primary model",
		async handler(args, ctx) {
			const marker = stageMarker(ctx);
			if (!marker) return;
			try {
				await assertActive(marker, ctx);
				if (ctx.sessionManager.getEntries().some((entry) => entry.type === "custom" && entry.customType === "mwp-stage-started")) return;
				if (args.trim() === "--inherit" && marker.primary) {
					const { provider, id, thinking } = marker.primary;
					if (ctx.model?.provider !== provider || ctx.model?.id !== id) {
						const model = ctx.modelRegistry.find(provider, id);
						if (!model || !await pi.setModel(model)) {
							ctx.ui.notify(`Could not inherit ${provider}/${id}. No prompt was sent. Choose a model with /model, then run /mwp-begin.`, "warning");
							return;
						}
					}
					if (thinking !== undefined) pi.setThinkingLevel(thinking);
				}
				if (!ctx.model) {
					ctx.ui.notify("No primary model is selected. Choose a model with /model, then run /mwp-begin.", "warning");
					return;
				}
				pi.appendEntry("mwp-stage-started", { id: marker.id, stage: marker.stage });
				pi.sendUserMessage(await kickoff(marker));
			} catch (error) {
				ctx.ui.notify(`Could not start stage: ${error instanceof Error ? error.message : String(error)}`, "warning");
			}
		},
	});

	pi.registerCommand("mwp-next", {
		description: "Apply the saved stage outcome now (used automatically between stages)",
		async handler(args, ctx) {
			const marker = stageMarker(ctx);
			if (!marker) {
				ctx.ui.notify("No MWP stage in this session.", "warning");
				return;
			}
			await transition(ctx, marker, args.trim() === "--auto");
		},
	});

	pi.registerCommand("mwp-pause", {
		description: "Stop the autonomous workflow after the current stage",
		async handler(_args, ctx) {
			const marker = stageMarker(ctx);
			if (!marker) {
				ctx.ui.notify("No MWP stage in this session.", "warning");
				return;
			}
			try {
				await assertActive(marker, ctx);
				await updateState(marker.id, { paused: true });
				ctx.ui.setStatus("mwp", `MWP ${marker.id}: ${stages[marker.stage].label} (pausing)`);
				ctx.ui.notify(`MWP will pause after ${stages[marker.stage].label}. Use /mwp-continue to resume.`, "info");
			} catch (error) {
				ctx.ui.notify(`Cannot pause: ${error instanceof Error ? error.message : String(error)}`, "warning");
			}
		},
	});

	pi.registerCommand("mwp-continue", {
		description: "Resume the autonomous workflow after a pause or escalation",
		async handler(_args, ctx) {
			const marker = stageMarker(ctx);
			if (!marker) {
				ctx.ui.notify("No MWP stage in this session.", "warning");
				return;
			}
			try {
				await assertActive(marker, ctx);
				const saved = await updateState(marker.id, { paused: false });
				activateStage(marker, ctx);
				if (saved.outcome) await transition(ctx, marker, false);
				else ctx.ui.notify(`MWP resumed; ${stages[marker.stage].label} will advance automatically.`, "info");
			} catch (error) {
				ctx.ui.notify(`Cannot continue: ${error instanceof Error ? error.message : String(error)}`, "warning");
			}
		},
	});

	pi.registerCommand("mwp-override", {
		description: "Give the autonomous workflow an instruction that applies now and to every later stage",
		async handler(args, ctx) {
			const marker = stageMarker(ctx);
			const text = args.trim();
			if (!marker || !text || Buffer.byteLength(text) > handoffBytes) {
				ctx.ui.notify("Usage (inside an MWP stage): /mwp-override <instruction>", "warning");
				return;
			}
			try {
				await assertActive(marker, ctx);
				await appendFile(join(runPath(marker.id), "overrides.md"), `- (${stages[marker.stage].label}) ${text}\n`, { mode: 0o600 });
				if (!ctx.isIdle()) pi.sendUserMessage(`Operator override: ${text}`, { deliverAs: "steer" });
				ctx.ui.notify("Override recorded; it applies to this and every later stage.", "info");
			} catch (error) {
				ctx.ui.notify(`Cannot record override: ${error instanceof Error ? error.message : String(error)}`, "warning");
			}
		},
	});

	pi.registerTool({
		name: "mwp_start",
		label: "Start MWP workflow",
		description: "Start the autonomous workflow for a substantial coding request (including follow-ups like 'fix it' after an audit) once this turn settles. Choose the entry stage from what the user asked and what is already known: research when facts are missing (default), design when findings exist and the user wants a fix or approach chosen, plan when the approach is decided, execute when the change is concrete enough to implement now. Pass a self-contained task, never secrets or the transcript. For stages after research, pass context with the findings/decisions that stage relies on. Do not use for questions or small fixes.",
		parameters: Type.Object({
			task: Type.String({ minLength: 1, maxLength: handoffBytes }),
			stage: Type.Optional(StringEnum(stageNames, { description: "Entry stage; defaults to research." })),
			context: Type.Optional(Type.String({ maxLength: handoffBytes, description: "Required after research: findings, decisions, or plan the entry stage builds on." })),
		}),
		async execute(_id, { task, stage, context }, signal, _update, ctx) {
			if (await liveMarker(ctx)) throw new Error("An MWP stage is already active here; use mwp_control to change course.");
			if (queuedTask) throw new Error("A workflow is already queued.");
			const brief = task.trim();
			if (!brief || Buffer.byteLength(brief) > handoffBytes) throw new Error("The workflow requires a nonempty task of at most 16 KiB.");
			const entry = stage ? stageNames.indexOf(stage) : 0;
			if (entry > 0 && !context?.trim()) throw new Error(`Starting at ${stages[entry].label} needs context: the findings and decisions it relies on.`);
			if (!await inGit(ctx.cwd, signal)) throw new Error("This workspace has no Git HEAD for the workflow; handle the request directly instead.");
			queuedTask = { task: brief, sessionId: ctx.sessionManager.getSessionId(), prior: await priorContext(ctx), stage: entry, context: context?.trim() };
			return { content: [{ type: "text", text: `Opening a fresh ${stages[entry].label} session when this turn settles.` }], details: undefined, terminate: true };
		},
	});

	pi.on("agent_settled", async ({ aborted }, ctx) => {
		if (queuedTask) {
			dispatchQueuedTask();
			return;
		}
		const marker = stageMarker(ctx);
		if (!marker) return;
		const session = ctx.sessionManager.getSessionId();
		if (handoffReady === session) {
			handoffReady = undefined;
			if (aborted) {
				ctx.ui.notify("Autonomous MWP stopped because the turn was interrupted. Use /mwp-continue to proceed.", "warning");
				return;
			}
			pi.sendUserMessage("/mwp-next --auto", { expandPromptTemplates: true });
			return;
		}
		if (aborted) return;
		try {
			await assertActive(marker, ctx);
			if ((await state(marker)).outcome) return;
		} catch {
			return;
		}
		const last = ctx.sessionManager.getEntries().toReversed().find((entry) => entry.type === "message" && entry.message.role === "assistant");
		const stop = last?.type === "message" && last.message.role === "assistant" ? last.message.stopReason : undefined;
		if (stop === "error" || stop === "aborted") return;
		const count = (nudges.get(session) ?? 0) + 1;
		nudges.set(session, count);
		if (count > maxNudges) {
			ctx.ui.notify(`MWP ${stages[marker.stage].label} ended without a handoff. Add guidance with /mwp-override, then ask it to continue.`, "warning");
			return;
		}
		pi.sendUserMessage(`The ${stages[marker.stage].label} stage is not finished. Continue autonomously; do not wait for the operator. When done, call mwp_handoff with outcome advance, done, or blocked as the stage contract defines.`);
	});

	pi.registerTool({
		name: "mwp_control",
		label: "Change MWP course",
		description: "Act on the operator's natural-language request to change the workflow: jump to a stage (skip ahead or go back/redo), pause after this stage, resume, or stop the workflow entirely. Only call this when the operator asked for it.",
		defaultActive: false,
		parameters: Type.Object({
			action: StringEnum(["jump", "pause", "resume", "stop"] as const),
			stage: Type.Optional(StringEnum(stageNames, { description: "Target stage for jump." })),
			brief: Type.Optional(Type.String({ maxLength: handoffBytes, description: "For jump: when skipping ahead, everything the target stage relies on; when going back, what to change or redo." })),
		}),
		async execute(_id, { action, stage, brief }, _signal, _update, ctx) {
			const marker = await liveMarker(ctx);
			if (!marker) throw new Error("No active workflow stage here. For new work use mwp_start.");
			const session = ctx.sessionManager.getSessionId();
			const reply = (text: string, terminate = false) => ({ content: [{ type: "text" as const, text }], details: undefined, terminate });
			if (action === "pause") {
				await updateState(marker.id, { paused: true });
				return reply(`The workflow will pause after ${stages[marker.stage].label}.`);
			}
			if (action === "resume") {
				const saved = await updateState(marker.id, { paused: false });
				if (saved.outcome) {
					handoffReady = session;
					return reply("Resuming; Pi continues when this turn settles. Stop now.", true);
				}
				return reply("Resumed; finish this stage normally.");
			}
			if (action === "stop") {
				await updateState(marker.id, { completed: true, cancelled: true });
				releaseStage(marker, ctx);
				return reply("Workflow stopped. All tools are available again; continue the conversation normally.");
			}
			if (!stage) throw new Error("Jump needs a target stage.");
			const target = stageNames.indexOf(stage);
			const problem = jumpProblem(marker.stage, target, brief);
			if (problem) throw new Error(problem);
			if (target > marker.stage) {
				const input = artifact(marker.id, target - 1);
				await mkdir(dirname(input), { recursive: true, mode: 0o700 });
				await writeFile(input, `${brief!.trim()}\n`, { mode: 0o600 });
			} else if (brief?.trim()) {
				await appendFile(join(runPath(marker.id), "overrides.md"), `- (redo ${stages[target].label}) ${brief.trim()}\n`, { mode: 0o600 });
			}
			await updateState(marker.id, { jump: target });
			handoffReady = session;
			return reply(`Switching to ${stages[target].label} when this turn settles. Stop now.`, true);
		},
	});

	pi.registerTool({
		name: "mwp_handoff",
		label: "Save MWP handoff",
		description: "Save the Markdown handoff for the active MWP stage and choose its outcome. Pi continues automatically: advance opens the next stage, done ends the run (Research audit-only or finished Execute), blocked sends the evidence back to a recovery Research pass.",
		defaultActive: false,
		parameters: Type.Object({
			markdown: Type.String({ minLength: 1, maxLength: handoffBytes }),
			outcome: StringEnum(["advance", "done", "blocked"] as const, { description: "advance: continue to the next stage. done: the run is complete (Research for audit-only tasks, or Execute after review). blocked: the approach cannot work; record the evidence so a recovery pass can find another safe approach." }),
		}),
		async execute(_id, { markdown, outcome }, _signal, _update, ctx) {
			const marker = stageMarker(ctx);
			if (!marker) throw new Error("No MWP stage is active.");
			await assertActive(marker, ctx);
			const session = ctx.sessionManager.getSessionId();
			const problem = handoffProblem(marker.stage, outcome, hasWorkerReceipt(ctx, marker.id, "discover"), hasWorkerReceipt(ctx, marker.id, "implement"));
			if (problem) throw new Error(problem);
			const path = await saveHandoff(marker, ctx, markdown);
			await updateState(marker.id, { outcome });
			handoffReady = session;
			return { content: [{ type: "text", text: `Handoff saved: ${path}. Stop now; Pi applies outcome "${outcome}" automatically when this turn settles.` }], details: undefined, terminate: true };
		},
	});

	pi.on("session_start", async (_event, ctx) => {
		await syncSession(ctx);
	});

	pi.on("input", async (event, ctx) => {
		if (await syncSession(ctx)) return;
		if (stageMarker(ctx)) return;
		if (event.source === "extension" || event.images?.length || queuedTask || !ctx.isIdle() || Buffer.byteLength(event.text) > handoffBytes || !shouldStartWorkflow(event.text)) return;
		if (!await inGit(ctx.cwd)) return;
		queuedTask = { task: event.text, sessionId: ctx.sessionManager.getSessionId(), prior: await priorContext(ctx) };
		ctx.ui.notify("Opening a fresh MWP Research session.", "info");
		setImmediate(dispatchQueuedTask);
		return { action: "handled" as const };
	});

	pi.on("tool_call", async (event, ctx) => {
		const marker = await liveMarker(ctx);
		if (!marker) return;
		if (event.toolName === "agy_worker") return bindStageWorker(marker, event.input);
		if (event.toolName === "implement_worker") {
			if (marker.stage !== 3) return { block: true, reason: "The implementation worker runs only in Execute." };
			event.input.runId = marker.id;
			return;
		}
		if (marker.stage === 3 && (event.toolName === "edit" || event.toolName === "write")) {
			const target = typeof event.input.path === "string" ? resolve(ctx.cwd, event.input.path.replace(/^@/, "")) : "";
			if (target.startsWith(`${runPath(marker.id)}/`)) return;
			return { block: true, reason: "In Execute you orchestrate: send code changes to implement_worker with precise instructions, then verify. You may write only the run's notes such as execution.md." };
		}
		if (marker.stage === 3 || event.toolName === "mwp_handoff" || event.toolName === "mwp_control") return;
		if (event.toolName === "read" && typeof event.input.path === "string") {
			const reason = await stageReadProblem(ctx, marker, event.input.path);
			return reason ? { block: true, reason } : undefined;
		}
		return { block: true, reason: "Before Execute only read, the stage tools, and mwp_handoff are available." };
	});
}
