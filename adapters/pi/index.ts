import { execFile, spawn } from "node:child_process";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { convertToLlm, getAgentDir, serializeConversation } from "@earendil-works/pi-coding-agent";
import type {
	AgentToolResult,
	ExtensionAPI,
	ExtensionCommandContext,
	ExtensionContext,
	InputEventResult,
	SessionBeforeCompactResult,
	ToolCallEventResult,
	ToolDefinition,
} from "@earendil-works/pi-coding-agent";
import type { Api, AssistantMessage, CacheRetention, ClassifierContext, Message, ModelsApiStreamOptions, ThinkingLevel, Usage } from "@earendil-works/pi-ai";
import { uuidv7 } from "@earendil-works/pi-ai";
import { Type } from "typebox";
import type { TSchema } from "typebox";
import { findBinary } from "./bin.ts";

const stageEntryType = "mwp-stage";
const protocol = 1;
const cancelMethod = "$/cancel";
const updateMethod = "tool.update";
const stoppedPrefix = "snry-mwp core stopped: ";
const cancelledCode = -32001;
const describeTimeoutMs = 15000;
const describeBuffer = 16 * 1024 * 1024;
const stderrTailBytes = 2048;
const stopGraceMs = 2000;
const shutdownGraceMs = 60000;
const execFileAsync = promisify(execFile);

type Params = Record<string, unknown>;
type SendOptions = { deliverAs?: "steer" | "followUp"; expandPromptTemplates?: boolean };
type ToolSpec = {
	name: string;
	label: string;
	description: string;
	promptSnippet?: string;
	promptGuidelines?: string[];
	parameters: unknown;
	executionMode?: string;
	defaultActive?: boolean;
};
type CommandSpec = { name: string; description: string };
type Description = { tools: ToolSpec[]; commands: CommandSpec[] };
type Described = { ok: true; description: Description } | { ok: false; reason: string };
type Frame = { id?: number | string | null; method?: string; params?: unknown; result?: unknown; error?: unknown };

type Pending = { resolve: (value: unknown) => void; reject: (error: unknown) => void; cleanup?: () => void };
type HostHandler = (method: string, params: Params, signal: AbortSignal) => Promise<unknown>;

class RpcError extends Error {
	constructor(
		readonly code: number,
		message: string,
		readonly data?: unknown,
	) {
		super(message);
		this.name = "RpcError";
	}
}

class Link {
	private nextId = 1;
	private readonly pending = new Map<number, Pending>();
	private readonly serving = new Map<string, AbortController>();
	peer: HostHandler | undefined;
	notify: ((method: string, params: Params) => void) | undefined;
	private readonly write: (frame: string) => boolean;
	private readonly unavailable: (() => Error) | undefined;

	constructor(write: (frame: string) => boolean, unavailable?: () => Error) {
		this.write = write;
		this.unavailable = unavailable;
	}

	call(method: string, params: Params, signal?: AbortSignal): Promise<unknown> {
		return new Promise((resolve, reject) => {
			const id = this.nextId++;
			const entry: Pending = { resolve, reject };
			const onAbort = () => {
				this.pending.delete(id);
				this.write(JSON.stringify({ jsonrpc: "2.0", method: cancelMethod, params: { id } }));
				reject(signal?.reason ?? new Error("aborted"));
			};
			if (signal) {
				if (signal.aborted) {
					reject(signal.reason ?? new Error("aborted"));
					return;
				}
				signal.addEventListener("abort", onAbort, { once: true });
				entry.cleanup = () => signal.removeEventListener("abort", onAbort);
			}
			this.pending.set(id, entry);
			if (!this.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }))) {
				this.pending.delete(id);
				entry.cleanup?.();
				reject(this.unavailable?.() ?? new Error("not running"));
			}
		});
	}

	receive(line: string): void {
		let parsed: unknown;
		try {
			parsed = JSON.parse(line);
		} catch {
			return;
		}
		if (!isRecord(parsed)) return;
		const frame = parsed as Frame;
		if (typeof frame.method === "string") {
			const params = isRecord(frame.params) ? frame.params : {};
			if (frame.id === undefined || frame.id === null) this.notification(frame.method, params);
			else this.request(frame.id, frame.method, params);
			return;
		}
		if (typeof frame.id !== "number") return;
		const entry = this.pending.get(frame.id);
		if (!entry) return;
		this.pending.delete(frame.id);
		entry.cleanup?.();
		if (isRecord(frame.error)) entry.reject(new RpcError(number(frame.error.code, -32000), text(frame.error.message), frame.error.data));
		else entry.resolve(frame.result);
	}

	fail(error: Error): void {
		const entries = [...this.pending.values()];
		this.pending.clear();
		for (const controller of this.serving.values()) controller.abort();
		this.serving.clear();
		for (const entry of entries) {
			entry.cleanup?.();
			entry.reject(error);
		}
	}

	private request(id: number | string, method: string, params: Params): void {
		const key = String(id);
		const controller = new AbortController();
		this.serving.set(key, controller);
		const handler = this.peer;
		const run = handler ? handler(method, params, controller.signal) : Promise.reject(new RpcError(-32601, `unknown method ${method}`));
		const settle = (reply: () => void) => {
			this.serving.delete(key);
			if (controller.signal.aborted) this.replyError(id, cancelledCode, "request cancelled");
			else reply();
		};
		run.then(
			(value) => settle(() => this.write(JSON.stringify({ jsonrpc: "2.0", id, result: value ?? null }))),
			(error: unknown) =>
				settle(() => {
					if (error instanceof RpcError) this.replyError(id, error.code, error.message, error.data);
					else this.replyError(id, -32000, describe(error));
				}),
		);
	}

	private replyError(id: number | string, code: number, message: string, data?: unknown): void {
		const error = data === undefined ? { code, message } : { code, message, data };
		this.write(JSON.stringify({ jsonrpc: "2.0", id, error }));
	}

	private notification(method: string, params: Params): void {
		if (method === cancelMethod) {
			const id = params.id;
			if (id !== undefined && id !== null) this.serving.get(String(id))?.abort();
			return;
		}
		this.notify?.(method, params);
	}
}

class Core {
	readonly link: Link;
	readonly binary: string;
	private readonly onFail: () => void;
	private child: ChildProcessWithoutNullStreams | undefined;
	private starting: Promise<void> | undefined;
	private stderrTail = "";
	private intentional = false;
	private failure: string | undefined;
	private noticePending: boolean;

	constructor(binary: string, events: { onFail: () => void; onUpdate: (callId: string, text: string) => void }, failure?: string) {
		this.binary = binary;
		this.onFail = events.onFail;
		this.failure = failure;
		this.noticePending = failure !== undefined;
		this.link = new Link(
			(frame) => this.write(frame),
			() => new Error(this.down ? this.stoppedMessage : stoppedPrefix + "not running"),
		);
		this.link.notify = (method, params) => {
			if (method === updateMethod && typeof params.callId === "string" && typeof params.text === "string") events.onUpdate(params.callId, params.text);
		};
	}

	get down(): boolean {
		return this.failure !== undefined;
	}

	get stoppedMessage(): string {
		return stoppedPrefix + (this.failure ?? "");
	}

	get takeNotice(): boolean {
		const pending = this.noticePending;
		this.noticePending = false;
		return pending;
	}

	restoreNotice(): void {
		this.noticePending = true;
	}

	start(params: Params): Promise<void> {
		if (this.starting) return this.starting;
		if (this.down) return Promise.resolve();
		this.starting = this.spawn(params);
		return this.starting;
	}

	stop(): void {
		this.intentional = true;
		const child = this.child;
		if (!child) return;
		child.stdin.end();
		const timer = setTimeout(() => child.kill("SIGTERM"), stopGraceMs);
		timer.unref();
		child.once("close", () => clearTimeout(timer));
	}

	killNow(): void {
		this.child?.kill("SIGTERM");
	}

	fail(reason: string): void {
		if (this.down) return;
		this.failure = reason;
		this.link.fail(new Error(this.stoppedMessage));
		this.stop();
		this.onFail();
	}

	private spawn(params: Params): Promise<void> {
		this.intentional = false;
		const child = spawn(this.binary, ["serve"], { stdio: ["pipe", "pipe", "pipe"] });
		this.child = child;
		child.stdout.setEncoding("utf8");
		let buffer = "";
		child.stdout.on("data", (chunk: string) => {
			buffer += chunk;
			for (let index = buffer.indexOf("\n"); index >= 0; index = buffer.indexOf("\n")) {
				const line = buffer.slice(0, index);
				buffer = buffer.slice(index + 1);
				if (line.trim()) this.link.receive(line);
			}
		});
		child.stderr.setEncoding("utf8");
		child.stderr.on("data", (chunk: string) => {
			this.stderrTail = (this.stderrTail + chunk).slice(-stderrTailBytes);
		});
		child.stdin.on("error", () => undefined);
		child.on("error", (error) => this.fail(`could not start "${this.binary} serve": ${error.message}`));
		child.on("close", (code, signal) => {
			this.child = undefined;
			if (this.intentional) {
				this.link.fail(new Error(stoppedPrefix + "stopped"));
				return;
			}
			const status = code === null ? `was killed by ${signal ?? "a signal"}` : `exited with code ${code}`;
			this.fail(`${status}${this.stderrTailSuffix()}`);
		});
		return this.link.call("init", params).then(
			(result) => {
				if (number(isRecord(result) ? result.protocol : undefined, 0) !== protocol) {
					this.fail(`init reported protocol ${text(isRecord(result) ? String(result.protocol) : "none")}, expected ${protocol}`);
				}
			},
			(error: unknown) => this.fail(`init failed: ${describe(error)}`),
		);
	}

	private write(frame: string): boolean {
		const child = this.child;
		if (!child || !child.stdin.writable) return false;
		child.stdin.write(frame + "\n");
		return true;
	}

	private stderrTailSuffix(): string {
		const last = this.stderrTail
			.split("\n")
			.map((line) => line.trim())
			.filter(Boolean)
			.at(-1);
		return last ? `: ${last.slice(0, 200)}` : "";
	}
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function text(value: unknown): string {
	return typeof value === "string" ? value : "";
}

function number(value: unknown, fallback: number): number {
	return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}

function field(value: unknown, name: string): unknown {
	return isRecord(value) ? value[name] : undefined;
}

function strings(value: unknown): string[] {
	return Array.isArray(value) ? value.map((item) => String(item)) : [];
}

function describe(error: unknown): string {
	return error instanceof Error ? error.message : String(error);
}

function sendOptions(value: unknown): SendOptions {
	const options: SendOptions = {};
	const deliverAs = field(value, "deliverAs");
	if (deliverAs === "steer" || deliverAs === "followUp") options.deliverAs = deliverAs;
	if (field(value, "expandPromptTemplates") === true) options.expandPromptTemplates = true;
	return options;
}

function commandContext(ctx: ExtensionContext): ExtensionCommandContext {
	if (!("newSession" in ctx)) throw new Error("session control is only available inside a command");
	return ctx as ExtensionCommandContext;
}

async function describeBinary(binary: string, agentDir: string): Promise<Described> {
	const command = `"${binary} describe --agent-dir ${agentDir}"`;
	let stdout: string;
	try {
		({ stdout } = await execFileAsync(binary, ["describe", "--agent-dir", agentDir], { encoding: "utf8", timeout: describeTimeoutMs, maxBuffer: describeBuffer }));
	} catch (error) {
		return { ok: false, reason: execFailure(command, error) };
	}
	try {
		const description = JSON.parse(stdout) as Description;
		if (!Array.isArray(description.tools) || !Array.isArray(description.commands)) throw new Error("not a tool and command description");
		return { ok: true, description };
	} catch (error) {
		return { ok: false, reason: `${command} printed invalid output: ${describe(error)}` };
	}
}

function execFailure(command: string, error: unknown): string {
	const code = field(error, "code");
	const signal = field(error, "signal");
	const killed = field(error, "killed") === true;
	const exited = typeof code === "number" || (typeof signal === "string" && !killed);
	const spawnFailure = typeof code === "string";
	if (!exited || spawnFailure) {
		const reason = killed && !spawnFailure ? `timed out after ${describeTimeoutMs} ms` : describe(error);
		return `could not run ${command}: ${reason}`;
	}
	const status = typeof code === "number" ? `exited with code ${code}` : `was killed by ${signal}`;
	const detail = String(field(error, "stderr") ?? "")
		.split("\n")
		.map((line) => line.trim())
		.filter(Boolean)
		.at(-1);
	return `${command} ${status}${detail ? `: ${detail.slice(0, 200)}` : ""}`;
}

function toolResult(result: Record<string, unknown>): AgentToolResult<unknown> {
	const out: AgentToolResult<unknown> = { content: [{ type: "text", text: text(result.text) }], details: result.details };
	if (result.isError === true) out.isError = true;
	if (result.terminate === true) out.terminate = true;
	return out;
}

export default async function (pi: ExtensionAPI) {
	const binary = findBinary();
	const scoutExtension = fileURLToPath(new URL("./scout.ts", import.meta.url));
	const described = await describeBinary(binary, getAgentDir());
	let latest: ExtensionContext | undefined;
	const live = new Map<string, ExtensionContext>();
	const updates = new Map<string, (text: string) => void>();
	let inFlight = 0;
	let shuttingDown = false;
	let sequence = 0;
	const core = new Core(
		binary,
		{
			onFail: () => notifyStopped(),
			onUpdate: (callId, text) => updates.get(callId)?.(text),
		},
		described.ok ? undefined : described.reason,
	);
	const onExit = () => core.killNow();
	process.once("exit", onExit);
	const link = core.link;

	function contextFor(token: unknown): ExtensionContext {
		const ctx = (typeof token === "string" && live.get(token)) || latest;
		if (!ctx) throw new Error("no session context for the core request");
		return ctx;
	}

	function notifyStopped(ctx?: ExtensionContext): void {
		if (!core.takeNotice) return;
		const target = ctx ?? [...live.values()].at(-1) ?? latest;
		if (!target) {
			core.restoreNotice();
			return;
		}
		try {
			target.ui.notify(core.stoppedMessage, "warning");
		} catch {
			core.restoreNotice();
		}
	}

	async function scoped<T>(ctx: ExtensionContext, run: (token: string) => Promise<T>): Promise<T> {
		const token = `${++sequence}`;
		live.set(token, ctx);
		latest = ctx;
		inFlight++;
		try {
			return await run(token);
		} finally {
			inFlight--;
			live.delete(token);
			if (shuttingDown && inFlight === 0) core.stop();
		}
	}

	function stageGate(ctx: ExtensionContext): ToolCallEventResult | undefined {
		const staged = ctx.sessionManager.getEntries().some((entry) => entry.type === "custom" && entry.customType === stageEntryType);
		if (!staged) return undefined;
		return { block: true, reason: `${core.stoppedMessage} Stage gating is unavailable, so tool calls stay blocked until Pi is restarted or reloaded.` };
	}

	link.peer = async (method, params, signal): Promise<unknown> => {
		const ctx = contextFor(params.ctx);
		switch (method) {
			case "ui.notify":
				ctx.ui.notify(text(params.message), text(params.level) as "info" | "warning" | "error");
				return null;
			case "ui.setStatus":
				ctx.ui.setStatus(text(params.key), text(params.text) || undefined);
				return null;
			case "ui.setWidget":
				ctx.ui.setWidget(text(params.key), Array.isArray(params.lines) ? strings(params.lines) : undefined);
				return null;
			case "ui.select": {
				const choice = await ctx.ui.select(text(params.title), strings(params.options), { signal });
				return { selected: choice ?? "", ok: choice !== undefined };
			}
			case "ui.editor":
				await ctx.ui.editor(text(params.title), text(params.content));
				return null;
			case "ui.hasUI":
				return ctx.hasUI;
			case "session.sessionId":
				return ctx.sessionManager.getSessionId();
			case "session.cwd":
				return ctx.cwd;
			case "session.isIdle":
				return ctx.isIdle();
			case "session.waitForIdle":
				await commandContext(ctx).waitForIdle();
				return null;
			case "session.customEntries":
				return ctx.sessionManager
					.getEntries()
					.filter((entry) => entry.type === "custom" && entry.customType === params.type)
					.map((entry) => (entry.type === "custom" ? entry.data : undefined));
			case "session.lastAssistantStop": {
				const last = ctx.sessionManager.getEntries().findLast((entry) => entry.type === "message" && entry.message.role === "assistant");
				return last?.type === "message" && last.message.role === "assistant" ? last.message.stopReason : "";
			}
			case "session.appendEntry":
				pi.appendEntry(text(params.type), params.data);
				return null;
			case "session.sendUserMessage":
				pi.sendUserMessage(text(params.text), sendOptions(params.opts));
				return null;
			case "session.newSession": {
				const entries = Array.isArray(params.entries) ? params.entries.filter(isRecord) : [];
				const send = isRecord(params.send) ? params.send : undefined;
				const setupId = text(params.setupId);
				const token = params.ctx;
				const options: NonNullable<Parameters<ExtensionCommandContext["newSession"]>[0]> = {
					setup: async (session) => {
						for (const entry of entries) session.appendCustomEntry(text(entry.type), entry.data);
						if (setupId) await link.call("setup.run", { ctx: token, setupId, sessionId: session.getSessionId() });
					},
				};
				if (send) {
					const textToSend = text(send.text);
					const deliver = sendOptions(send.opts);
					options.withSession = async (next) => {
						await next.sendUserMessage(textToSend, deliver);
					};
				}
				const { cancelled } = await commandContext(ctx).newSession(options);
				return { cancelled };
			}
			case "models.current":
				return ctx.model ? { provider: ctx.model.provider, id: ctx.model.id, thinking: ctx.thinkingLevel } : null;
			case "models.find": {
				const provider = text(params.provider);
				const id = text(params.id);
				const model = ctx.modelRegistry.find(provider, id);
				return { model: model ? { provider: model.provider, id: model.id } : { provider, id }, ok: model !== undefined };
			}
			case "models.info": {
				const model = ctx.modelRegistry.find(text(params.provider), text(params.id));
				return {
					info: {
						costIn: number(model?.cost?.input, 0),
						costOut: number(model?.cost?.output, 0),
						cacheRead: number(model?.cost?.cacheRead, 0),
						contextWindow: number(model?.contextWindow, 0),
						maxTokens: number(model?.maxTokens, 0),
					},
					ok: model !== undefined,
				};
			}
			case "models.setModel": {
				const model = ctx.modelRegistry.find(text(field(params.model, "provider")), text(field(params.model, "id")));
				return model ? await pi.setModel(model) : false;
			}
			case "models.setThinking":
				pi.setThinkingLevel(text(params.level) as ThinkingLevel);
				return null;
			case "models.available": {
				const models = ctx.scopedModels.length ? ctx.scopedModels.map(({ model }) => model) : ctx.modelRegistry.getAvailable();
				return models.map(({ provider, id }) => ({ provider, id }));
			}
			case "models.apiKey": {
				const provider = text(params.provider);
				const key = await ctx.modelRegistry.getApiKeyForProvider(provider);
				if (!key) throw new Error(`no credential for ${provider}`);
				return key;
			}
			case "models.complete": {
				const provider = text(field(params.model, "provider"));
				const id = text(field(params.model, "id"));
				const model = ctx.modelRegistry.find(provider, id);
				if (!model) throw new Error(`model not found: ${provider}/${id}`);
				const options: ModelsApiStreamOptions<Api> & { reasoning?: ThinkingLevel } = { signal };
				const maxTokens = number(params.maxTokens, 0);
				if (maxTokens > 0) options.maxTokens = maxTokens;
				const reasoning = text(params.reasoning);
				if (reasoning) options.reasoning = reasoning as ThinkingLevel;
				const cacheRetention = text(params.cacheRetention);
				if (cacheRetention) options.cacheRetention = cacheRetention as CacheRetention;
				const sessionId = text(params.sessionId);
				if (sessionId) options.sessionId = sessionId;
				const messages = Array.isArray(params.messages) ? (params.messages as Message[]) : [];
				const response = await ctx.modelRegistry.complete(model, { systemPrompt: text(params.systemPrompt), messages }, options);
				return {
					stopReason: response.stopReason,
					errorMessage: response.errorMessage,
					content: response.content.map((block) => (block.type === "text" ? { type: "text", text: block.text } : { type: block.type })),
					usage: response.usage,
				};
			}
			case "models.classify": {
				const provider = text(field(params.model, "provider"));
				const id = text(field(params.model, "id"));
				const model = ctx.modelRegistry.findOfType("classifier", provider, id);
				if (!model) return { stopReason: "error", errorMessage: "classifier model not found" };
				const state = isRecord(params.state) ? params.state : {};
				const questions = isRecord(params.questions) ? params.questions : {};
				const response = await ctx.modelRegistry.classify(model, { state, questions } as ClassifierContext, { signal });
				return { answers: response.answers, stopReason: response.stopReason, errorMessage: response.errorMessage };
			}
			case "tools.all":
				return pi.getAllTools().map((tool) => tool.name);
			case "tools.active":
				return pi.getActiveTools();
			case "tools.setActive":
				pi.setActiveTools(strings(params.names));
				return null;
			case "env.agentDir":
				return getAgentDir();
			case "env.now":
				return Date.now();
			case "env.newId":
				return uuidv7();
			default:
				throw new RpcError(-32601, `unknown method ${method}`);
		}
	};

	pi.on("session_start", async (_event, ctx) => {
		if (core.down) {
			notifyStopped(ctx);
			return;
		}
		await scoped(ctx, async (token) => {
			await core.start({ agentDir: getAgentDir(), scoutExtension });
			if (!core.down) {
				try {
					await link.call("event.session_start", { ctx: token });
				} catch (error) {
					if (!core.down) throw error;
				}
			}
			if (core.down) notifyStopped(ctx);
		});
	});

	pi.on("session_shutdown", async () => {
		process.off("exit", onExit);
		shuttingDown = true;
		if (inFlight === 0) {
			core.stop();
			return;
		}
		const timer = setTimeout(() => core.stop(), shutdownGraceMs);
		timer.unref();
	});

	pi.on("input", async (event, ctx): Promise<InputEventResult | undefined> => {
		if (core.down) {
			notifyStopped(ctx);
			return undefined;
		}
		try {
			const result = await scoped(ctx, (token) =>
				link.call("event.input", { ctx: token, text: event.text, source: event.source, hasImages: Boolean(event.images?.length) }),
			);
			if (!isRecord(result)) return undefined;
			const after = field(result, "sendAfter");
			if (isRecord(after)) {
				const textToSend = text(after.text);
				const options = sendOptions(after.opts);
				setImmediate(() => {
					try {
						pi.sendUserMessage(textToSend, options);
					} catch {
						return;
					}
				});
			}
			if (result.action === "handled") return { action: "handled" };
			if (result.action === "transform") return { action: "transform", text: text(result.text) };
			return undefined;
		} catch (error) {
			if (core.down) return undefined;
			throw error;
		}
	});

	pi.on("tool_call", async (event, ctx): Promise<ToolCallEventResult | undefined> => {
		if (core.down) return stageGate(ctx);
		let result: unknown;
		try {
			result = await scoped(ctx, (token) => link.call("event.tool_call", { ctx: token, toolName: event.toolName, input: event.input }));
		} catch (error) {
			if (core.down) return stageGate(ctx);
			throw error;
		}
		if (!isRecord(result)) return undefined;
		if (result.block === true) return { block: true, reason: text(result.reason) };
		const input = result.input;
		if (isRecord(input)) {
			const target = event.input as Record<string, unknown>;
			for (const key of Object.keys(target)) if (!(key in input)) delete target[key];
			Object.assign(target, input);
		}
		return undefined;
	});

	pi.on("agent_end", async (event, ctx) => {
		if (core.down) return;
		const last = event.messages.findLast((message): message is AssistantMessage => message.role === "assistant");
		await scoped(ctx, (token) =>
			link.call("event.agent_end", { ctx: token, lastAssistant: { StopReason: last?.stopReason ?? "", ErrorMessage: last?.errorMessage ?? "" } }),
		);
	});

	pi.on("agent_settled", async (event, ctx) => {
		if (core.down) return;
		await scoped(ctx, (token) => link.call("event.agent_settled", { ctx: token, aborted: event.aborted }));
	});

	pi.on("session_before_compact", async (event, ctx): Promise<SessionBeforeCompactResult> => {
		if (core.down || event.signal.aborted) return { cancel: true };
		const { preparation, customInstructions, reason, signal } = event;
		try {
			const transcript = serializeConversation(convertToLlm([...preparation.messagesToSummarize, ...preparation.turnPrefixMessages]));
			const modifiedPaths = [...preparation.fileOps.written, ...preparation.fileOps.edited];
			const result = await scoped(ctx, (token) =>
				link.call("event.before_compact", {
					ctx: token,
					reason,
					customInstructions,
					previousSummary: preparation.previousSummary ?? "",
					transcript,
					modifiedPaths,
				}, signal),
			);
			if (signal.aborted || !isRecord(result) || result.cancel === true) return { cancel: true };
			const compaction: NonNullable<SessionBeforeCompactResult["compaction"]> = {
				summary: text(result.summary),
				firstKeptEntryId: preparation.firstKeptEntryId,
				tokensBefore: preparation.tokensBefore,
				details: { provider: text(result.provider), modelId: text(result.modelId) },
			};
			if (isRecord(result.usage)) compaction.usage = result.usage as unknown as Usage;
			return { compaction };
		} catch {
			return { cancel: true };
		}
	});

	if (!described.ok) return;

	for (const spec of described.description.tools) {
		const definition: ToolDefinition = {
			name: spec.name,
			label: spec.label,
			description: spec.description,
			parameters: Type.Unsafe(spec.parameters as TSchema),
			async execute(toolCallId, params, signal, onUpdate, ctx) {
				if (core.down) throw new Error(core.stoppedMessage);
				updates.set(
					toolCallId,
					(text) => onUpdate?.({ content: [{ type: "text", text }], details: undefined }),
				);
				try {
					const result = await scoped(ctx, (token) => link.call("tool.execute", { ctx: token, tool: spec.name, callId: toolCallId, params }, signal));
					return toolResult(isRecord(result) ? result : {});
				} catch (error) {
					throw error instanceof RpcError ? new Error(error.message) : error;
				} finally {
					updates.delete(toolCallId);
				}
			},
		};
		if (spec.promptSnippet) definition.promptSnippet = spec.promptSnippet;
		if (spec.promptGuidelines) definition.promptGuidelines = spec.promptGuidelines;
		if (spec.executionMode === "sequential" || spec.executionMode === "parallel") definition.executionMode = spec.executionMode;
		if (spec.defaultActive !== undefined) definition.defaultActive = spec.defaultActive;
		pi.registerTool(definition);
	}

	for (const spec of described.description.commands) {
		pi.registerCommand(spec.name, {
			description: spec.description,
			async handler(args, ctx) {
				if (core.down) {
					ctx.ui.notify(core.stoppedMessage, "warning");
					return;
				}
				await scoped(ctx, (token) => link.call("command.run", { ctx: token, name: spec.name, args }));
			},
		});
	}
}
