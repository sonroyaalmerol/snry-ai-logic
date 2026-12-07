import { spawn } from "node:child_process";
import { appendFile, mkdir, readdir, readFile, stat } from "node:fs/promises";
import { dirname, join } from "node:path";
import { getAgentDir, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";

type ExecOptions = { cwd: string; signal?: AbortSignal; timeout: number; maxBuffer: number };
export type ExecResult = { stdout: string; stderr: string; code: number; killed: boolean; truncated?: boolean };
type Update = (result: { content: { type: "text"; text: string }[]; details: any }) => void;

const tail = 12;
const width = 160;

export async function execStream(pi: ExtensionAPI, command: string, args: string[], options: ExecOptions, onLine: (line: string) => void): Promise<ExecResult> {
	if (process.env.MWP_TEST_EXEC === "1") {
		const result = await pi.exec(command, args, options);
		for (const line of result.stdout.split("\n")) if (line) onLine(line);
		return result;
	}
	return new Promise((resolve) => {
		const child = spawn(command, args, { cwd: options.cwd, stdio: ["ignore", "pipe", "pipe"] });
		let stdout = "";
		let stderr = "";
		let pending = "";
		let killed = false;
		let truncated = false;
		const kill = () => {
			killed = true;
			child.kill("SIGTERM");
			setTimeout(() => child.kill("SIGKILL"), 3000).unref();
		};
		const timer = setTimeout(kill, options.timeout);
		options.signal?.addEventListener("abort", kill, { once: true });
		child.stdout.setEncoding("utf8").on("data", (chunk: string) => {
			if (stdout.length + chunk.length > options.maxBuffer) truncated = true;
			else stdout += chunk;
			pending += chunk;
			const lines = pending.split("\n");
			pending = lines.pop() ?? "";
			for (const line of lines) if (line) onLine(line);
		});
		child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
			stderr = (stderr + chunk).slice(-16384);
		});
		child.on("close", (code) => {
			clearTimeout(timer);
			options.signal?.removeEventListener("abort", kill);
			if (pending) onLine(pending);
			resolve({ stdout, stderr, code: code ?? 1, killed, truncated });
		});
		child.on("error", (error) => {
			clearTimeout(timer);
			resolve({ stdout, stderr: String(error), code: 1, killed, truncated });
		});
	});
}

function clip(text: string, size = width) {
	const flat = text.replace(/\s+/g, " ").trim();
	return flat.length > size ? `${flat.slice(0, size - 1)}…` : flat;
}

function argsSummary(args: unknown) {
	if (!args || typeof args !== "object") return "";
	const value = args as Record<string, unknown>;
	const pick = value.command ?? value.CommandLine ?? value.path ?? value.Path ?? value.pattern ?? value.query ?? value.file ?? value.AbsolutePath ?? value.DirectoryPath ?? value.SearchPath;
	if (typeof pick === "string") return pick;
	return JSON.stringify(value);
}

export function piEventLines(event: any): string[] {
	if (event.type === "tool_execution_start") return [`→ ${event.toolName} ${clip(argsSummary(event.args), 120)}`];
	if (event.type === "tool_execution_end" && event.isError) {
		const text = (event.result?.content ?? []).map((block: any) => block.text ?? "").join(" ");
		return [`✗ ${event.toolName} failed: ${clip(text, 120)}`];
	}
	if (event.type === "message_end" && event.message?.role === "assistant") {
		const text = (event.message.content ?? []).filter((block: any) => block.type === "text").map((block: any) => block.text).join(" ");
		const lines = text.trim() ? [`💬 ${clip(text)}`] : [];
		if (event.message.stopReason === "error") lines.push(`✗ model error: ${clip(event.message.errorMessage ?? "unknown")}`);
		return lines;
	}
	return [];
}

export function agyEventParser() {
	let text = "";
	return (event: any): string[] => {
		const step = event.step_update;
		if (event.event === "result") return [`■ ${event.result?.status ?? "finished"}`];
		if (!step) return [];
		if (step.step_type === "tool" && step.state === "ACTIVE") return [`→ ${step.tool_name} ${clip(argsSummary(step.tool_info?.parameters), 120)}`];
		if (step.step_type === "tool" && step.state === "ERROR") return [`✗ ${step.tool_name} failed`];
		if (step.step_type === "agent_response") {
			text += step.text_delta ?? "";
			if (step.state !== "DONE") return [];
			const said = text.trim();
			text = "";
			return said ? [`💬 ${clip(said)}`] : [];
		}
		return [];
	};
}

const widgets = new Map<string, string[]>();

function renderWidgets(ctx: ExtensionContext) {
	if (!ctx.hasUI) return;
	const lines = [...widgets.values()].flat();
	ctx.ui.setWidget("mwp-workers", lines.length ? lines : undefined);
}

export function logDirectory() {
	return join(getAgentDir(), "workflows", "mwp", "logs");
}

export function createFeed(ctx: ExtensionContext, label: string, logPath: string, onUpdate?: Update) {
	const id = `${label}-${Date.now()}-${Math.random()}`;
	const started = Date.now();
	const recent: string[] = [];
	let count = 0;
	let flushed = 0;
	let trailing: NodeJS.Timeout | undefined;
	let writes = mkdir(dirname(logPath), { recursive: true, mode: 0o700 }).then(() => appendFile(logPath, `# ${label}\n# started ${new Date(started).toISOString()}\n`, { mode: 0o600 }));
	const header = () => `${label} · ${Math.round((Date.now() - started) / 1000)}s · ${count} steps`;
	const publish = () => {
		flushed = Date.now();
		widgets.set(id, [`⚙ ${header()}`, ...recent.slice(-3).map((line) => `   ${line}`)]);
		renderWidgets(ctx);
		onUpdate?.({ content: [{ type: "text", text: [header(), ...recent.slice(-tail), `log: ${logPath}`].join("\n") }], details: undefined });
	};
	publish();
	const ticker = setInterval(publish, 5000);
	ticker.unref();
	return {
		path: logPath,
		add(line: string) {
			count++;
			recent.push(line);
			if (recent.length > tail * 4) recent.splice(0, recent.length - tail * 4);
			const stamp = new Date().toISOString().slice(11, 19);
			writes = writes.then(() => appendFile(logPath, `${stamp} ${line}\n`)).catch(() => undefined);
			if (Date.now() - flushed > 400) publish();
			else if (!trailing) trailing = setTimeout(() => {
				trailing = undefined;
				publish();
			}, 400);
		},
		async finish(summary: string) {
			clearInterval(ticker);
			if (trailing) clearTimeout(trailing);
			trailing = undefined;
			publish();
			widgets.delete(id);
			renderWidgets(ctx);
			writes = writes.then(() => appendFile(logPath, `# finished ${new Date().toISOString()} (${Math.round((Date.now() - started) / 1000)}s): ${summary}\n`)).catch(() => undefined);
			await writes;
		},
	};
}

export type Feed = ReturnType<typeof createFeed>;

export function jsonLines(parse: (event: any) => string[], feed: Feed) {
	return (line: string) => {
		if (!line.startsWith("{")) return;
		try {
			for (const text of parse(JSON.parse(line))) feed.add(text);
		} catch {
			return;
		}
	};
}

export async function recentLogs(limit = 15) {
	const root = join(getAgentDir(), "workflows", "mwp");
	const found: { path: string; mtime: number }[] = [];
	const collect = async (dir: string) => {
		for (const name of await readdir(dir).catch(() => [] as string[])) {
			if (!name.endsWith(".log")) continue;
			const path = join(dir, name);
			found.push({ path, mtime: (await stat(path)).mtimeMs });
		}
	};
	await collect(logDirectory());
	for (const run of await readdir(join(root, "runs")).catch(() => [] as string[])) {
		for (const folder of ["01_research", "04_execute"]) await collect(join(root, "runs", run, folder, "output"));
	}
	return found.sort((a, b) => b.mtime - a.mtime).slice(0, limit);
}

export function registerWorkerLogs(pi: ExtensionAPI) {
	pi.registerCommand("mwp-workers", {
		description: "Browse subagent activity logs (scout, implementer, reviewer)",
		async handler(_args, ctx) {
			const logs = await recentLogs();
			if (!logs.length) {
				ctx.ui.notify("No worker activity logs yet.", "info");
				return;
			}
			const labels = new Map<string, string>();
			for (const { path, mtime } of logs) {
				const head = (await readFile(path, "utf8")).split("\n")[0].replace(/^# /, "");
				const running = !(await readFile(path, "utf8")).includes("# finished");
				labels.set(`${new Date(mtime).toLocaleTimeString()} ${running ? "● running " : ""}${head} — ${path.split("/runs/")[1] ?? path.split("/").at(-1)}`, path);
			}
			const choice = await ctx.ui.select("Worker activity", [...labels.keys()]);
			const path = choice ? labels.get(choice) : undefined;
			if (path) await ctx.ui.editor(path, await readFile(path, "utf8"));
		},
	});
}
