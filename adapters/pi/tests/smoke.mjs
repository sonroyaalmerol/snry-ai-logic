#!/usr/bin/env node
import { spawn } from "node:child_process";
import http from "node:http";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const adapter = fileURLToPath(new URL("../index.ts", import.meta.url));
const bundled = fileURLToPath(new URL("../../../bin/snry-mwp", import.meta.url));
const binary = process.env.SNRY_MWP_BIN || (existsSync(bundled) ? bundled : "snry-mwp");
const cwd = fileURLToPath(new URL("../../../", import.meta.url));
const task = "/mwp Refactor the scheduler to inject a clock and add deterministic tests.";

const classifierProvider = [
	'\t\tclassifiers: {',
	'\t\t\t"fake-classifier": {',
	'\t\t\t\tclassify: async (model, context) => ({',
	'\t\t\t\t\tapi: "fake-classifier",',
	'\t\t\t\t\tprovider: model.provider,',
	'\t\t\t\t\tmodel: model.id,',
	'\t\t\t\t\tanswers: Object.fromEntries(Object.entries(context.questions).map(([id, question]) => [id, question.type === "choice" ? { type: "choice", choice: "coding", probabilities: { coding: 0.75, reasoning: 0.25 }, confidence: 0.5 } : { type: "bool", probability: 0.1 }])),',
	'\t\t\t\t\tstopReason: "stop",',
	'\t\t\t\t\ttimestamp: Date.now(),',
	'\t\t\t\t}),',
	'\t\t\t},',
	'\t\t},',
];
const probes = {
	info: {
		method: "models.info",
		asks: [
			{ provider: "fake", id: "echo" },
			{ provider: "fake", id: "missing" },
		],
		format: '{ const info = frame.result?.info ?? {}; return [frame.result?.ok, info.costIn, info.costOut, info.cacheRead, info.contextWindow, info.maxTokens].join(" "); }',
	},
	classify: {
		method: "models.classify",
		asks: [
			{ model: { provider: "fake", id: "clef" }, state: { prompt: "Fix the retry loop and add tests" }, questions: { category: { type: "choice", instructions: "Which label fits the task in prompt?", criteria: { coding: "write or explain code in one shot", reasoning: "design, research synthesis, math, logic" } } } },
			{ model: { provider: "fake", id: "missing" }, state: { prompt: "x" }, questions: {} },
		],
		format: '{ const answer = frame.result?.answers?.category ?? {}; return [frame.result?.stopReason, answer.choice, answer.probabilities?.coding, answer.probabilities?.reasoning, frame.result?.errorMessage].filter((v) => v !== undefined && v !== "").join(" "); }',
	},
};
const chunk = (delta, finish_reason = null) => ({ id: "x", object: "chat.completion.chunk", created: 0, model: "echo", choices: [{ index: 0, delta, finish_reason }] });
const text = (content) => chunk({ role: "assistant", content });
const tool = (id, name, args) => chunk({ role: "assistant", tool_calls: [{ index: 0, id, type: "function", function: { name, arguments: JSON.stringify(args) } }] });
const finish = (reason) => ({ ...chunk({}, reason), usage: { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15 } });
const scripts = {
	normal: [
		[tool("call_1", "read", { path: "README.md" }), finish("tool_calls")],
		[tool("call_2", "mwp_handoff", { markdown: "# Findings\nNothing yet.", outcome: "advance" }), finish("tool_calls")],
		[text("Explored."), finish("stop")],
		[text("Still exploring."), finish("stop")],
		[text("Nothing more."), finish("stop")],
	],
	crash: [
		[tool("call_1", "read", { path: "README.md" }), finish("tool_calls")],
		[text("Explored."), finish("stop")],
		[text("Hello back."), finish("stop")],
	],
};

function setup(dir, mode) {
	const agentDir = join(dir, "agent");
	mkdirSync(join(agentDir, "workflows", "mwp", "stages", "01_research"), { recursive: true });
	writeFileSync(join(agentDir, "settings.json"), JSON.stringify({ retry: { enabled: false, provider: { maxRetries: 0 } }, compaction: { enabled: false }, cacheWarming: "off" }));
	writeFileSync(join(agentDir, "workflows", "mwp", "stages", "01_research", "CONTEXT.md"), "# Contract\n");
	const provider = join(dir, "fake-provider.ts");
	writeFileSync(
		provider,
		[
			'import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";',
			"export default function (pi: ExtensionAPI) {",
			'\tpi.registerProvider("fake", {',
			'\t\tname: "Fake",',
			'\t\tbaseUrl: `http://127.0.0.1:${process.env.FAKE_PORT}/v1`,',
			'\t\tapiKey: "test",',
			'\t\tapi: "openai-completions",',
			'\t\tmodels: [',
			'\t\t\t{ id: "echo", name: "Echo", reasoning: false, input: ["text"], cost: { input: 0.11, output: 0.22, cacheRead: 0.03, cacheWrite: 0.14 }, contextWindow: 200000, maxTokens: 4096 },',
			...(mode === "classify" ? ['\t\t\t{ id: "clef", name: "Clef", type: "classifier", api: "fake-classifier", input: ["text"], cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 }, contextWindow: 8192 },'] : []),
			"\t\t],",
			...(mode === "classify" ? classifierProvider : []),
			"\t});",
			"}",
			"",
		].join("\n"),
	);
	const probe = probes[mode];
	const flaky = join(dir, probe ? "core.mjs" : "flaky.sh");
	if (probe) {
		writeFileSync(
			flaky,
			[
				"#!/usr/bin/env node",
				'import { spawnSync } from "node:child_process";',
				'import { createInterface } from "node:readline";',
				`const real = ${JSON.stringify(binary)};`,
				"const [command, ...args] = process.argv.slice(2);",
				'if (command !== "serve") process.exit(spawnSync(real, [command, ...args], { stdio: "inherit" }).status ?? 1);',
				"const lines = createInterface({ input: process.stdin });",
				"const replies = [];",
				"const send = (frame) => process.stdout.write(`${JSON.stringify(frame)}\\n`);",
				`const method = ${JSON.stringify(probe.method)};`,
				`const asks = ${JSON.stringify(probe.asks)};`,
				`const format = (frame) => ${probe.format};`,
				'const ask = (id, params) => send({ jsonrpc: "2.0", id, method, params });',
				'let ctx = "";',
				"let probed = false;",
				"let ran = false;",
				"const done = () => {",
				"\tif (!probed || !ran) return;",
				'\tprocess.stderr.write(`${method} ${replies.join(" | ")}\\n`);',
				"\tlines.close();",
				"\tprocess.stdin.destroy();",
				"\tsetImmediate(() => process.exit(0));",
				"};",
				'lines.on("line", (line) => {',
				"\tlet frame;",
				"\ttry {",
				"\t\tframe = JSON.parse(line);",
				"\t} catch {",
				"\t\treturn;",
				"\t}",
				'\tif (frame.id === 901 || frame.id === 902) {',
				"\t\treplies.push(`${frame.id} ${format(frame)}`);",
				"\t\tif (frame.id === 901) ask(902, { ctx, ...asks[1] });",
				"\t\telse {",
				"\t\t\tprobed = true;",
				"\t\t\tdone();",
				"\t\t}",
				"\t\treturn;",
				"\t}",
				'\tif (frame.method === "init") {',
				'\t\tsend({ jsonrpc: "2.0", id: frame.id, result: { protocol: 1, version: method } });',
				"\t\treturn;",
				"\t}",
				'\tif (typeof frame.method !== "string") return;',
				"\tctx = frame.params?.ctx ?? ctx;",
				'\tsend({ jsonrpc: "2.0", id: frame.id, result: null });',
				'\tif (frame.method === "event.session_start") ask(901, { ctx, ...asks[0] });',
				'\tif (frame.method === "command.run") {',
				"\t\tran = true;",
				"\t\tdone();",
				"\t}",
				"});",
				"",
			].join("\n"),
		);
		chmodSync(flaky, 0o755);
	}
	if (mode === "crash") {
		writeFileSync(flaky, `#!/bin/sh\ncase "$1" in describe) [ "$2" = --agent-dir ] && [ "$3" = "${agentDir}" ] || exit 1\nexec "${binary}" "$@" ;; esac\nread line\nprintf '%s\\n' '{"jsonrpc":"2.0","id":1,"result":{"protocol":1,"version":"crash"}}'\necho boom >&2\nexit 3\n`);
		chmodSync(flaky, 0o755);
	}
	return { agentDir, provider, flaky };
}

async function listen(script) {
	const { createServer } = http;
	let requests = 0;
	const server = createServer((request, response) => {
		request.on("data", () => undefined);
		request.on("end", () => {
			const step = script[Math.min(requests, script.length - 1)];
			requests++;
			response.writeHead(200, { "Content-Type": "text/event-stream" });
			for (const part of step) response.write(`data: ${JSON.stringify(part)}\n\n`);
			response.end("data: [DONE]\n\n");
		});
	});
	await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
	return { port: server.address().port, requests: () => requests, close: () => server.close() };
}

function drive(mode, agentDir, provider, flaky, port) {
	const env = { PATH: process.env.PATH, HOME: process.env.HOME, FAKE_PORT: String(port) };
	if (mode !== "normal") env.SNRY_MWP_BIN = flaky;
	const child = spawn("pi", ["--mode", "rpc", "--no-session", "--agent-dir", agentDir, "-e", provider, "-e", adapter, "--model", "fake/echo"], { cwd, stdio: ["pipe", "pipe", "pipe"], env });
	const send = (record) => child.stdin.write(`${JSON.stringify(record)}\n`);
	return new Promise((resolve, reject) => {
		const seen = [];
		let settled = 0;
		let buffer = "";
		let finished = false;
		const timer = setTimeout(() => finish(new Error(`${mode}: timed out`)), 120000);
		const finish = (error) => {
			if (finished) return;
			finished = true;
			clearTimeout(timer);
			child.stdin.end();
			const kill = setTimeout(() => child.kill("SIGKILL"), 5000);
			kill.unref();
			child.once("close", () => {
				clearTimeout(kill);
				if (error) reject(error);
				else resolve(seen);
			});
		};
		child.on("error", finish);
		child.stderr.on("data", (data) => seen.push(`stderr ${String(data).trim()}`));
		child.stdout.on("data", (data) => {
			buffer += data.toString("utf8");
			for (let index = buffer.indexOf("\n"); index >= 0; index = buffer.indexOf("\n")) {
				const line = buffer.slice(0, index);
				buffer = buffer.slice(index + 1);
				if (line.trim()) record(line);
			}
		});
		function record(line) {
			let event;
			try {
				event = JSON.parse(line);
			} catch {
				return;
			}
			if (event.type === "extension_ui_request") {
				seen.push(`ui ${event.method} ${event.notifyType ?? ""} ${event.message ?? event.text ?? event.title ?? ""}`.trim());
				if (event.method === "select") send({ type: "extension_ui_response", id: event.id, cancelled: true });
			} else if (event.type === "message_end") {
				const message = event.message;
				if (message.role === "toolResult") seen.push(`tool ${message.toolName} error=${message.isError} ${message.content?.[0]?.text ?? ""}`);
				else if (message.role === "user") seen.push(`user ${JSON.stringify(message.content?.[0]?.text ?? "")}`);
				else if (message.role === "assistant") seen.push(`assistant ${message.stopReason}`);
			} else if (event.type === "entry_appended" && event.entry.type === "custom") {
				seen.push(`entry ${event.entry.customType} ${JSON.stringify(event.entry.data)}`);
			} else if (event.type === "extension_error") {
				seen.push(`extension_error ${event.event} ${event.error}`);
			} else if (event.type === "agent_settled") {
				settled++;
				seen.push(`settled ${settled}`);
				if (mode === "normal" && settled === 3) send({ id: "commands", type: "get_commands" });
				if (mode === "crash" && settled === 1) setTimeout(() => send({ id: "p3", type: "prompt", message: "/mwp-next" }), 300);
			} else if (event.type === "response") {
				seen.push(`response ${event.id} ${event.success} ${event.data?.disposition ?? ""}`);
				if (event.id === "p1" && mode === "crash") setTimeout(() => send({ id: "p2", type: "prompt", message: "hello there" }), 300);
				if (event.id === "p1" && probes[mode]) setTimeout(() => send({ id: "p2", type: "prompt", message: "/mwp-next" }), 300);
				if (event.id === "commands" || event.id === "p3" || (probes[mode] && event.id === "p2")) finish();
			}
		}
		send({ id: "p1", type: "prompt", message: task });
	});
}

function expect(mode, seen, facts) {
	const problems = [];
	const has = (prefix) => seen.some((line) => line.startsWith(prefix));
	if (mode === "normal") {
		if (!has("response p1 true handled")) problems.push("/mwp was not handled");
		if (!seen.some((line) => /^entry mwp-stage-started .*"stage":0/.test(line))) problems.push("the stage never started");
		if (!seen.some((line) => line.startsWith("user ") && /\(run-[A-Za-z0-9]{6}\)/.test(line))) problems.push("no kickoff message");
		if (!has("tool read error=true") || !has("tool mwp_handoff error=true")) problems.push("stage gating did not reach tool calls");
		if (seen.filter((line) => /^user .*stage is not finished/.test(line)).length !== 2) problems.push("expected exactly two nudges");
		if (!has("ui notify warning ") || !seen.some((line) => line.includes("ended without a handoff"))) problems.push("no closed-session warning");
		if (!has("response commands true")) problems.push("get_commands failed");
		if (facts.requests() !== 5) problems.push(`model requests = ${facts.requests()}, want 5`);
	}
	if (mode === "crash") {
		if (seen.filter((line) => line.startsWith("ui notify warning snry-mwp core stopped: ")).length !== 2) problems.push("expected the crash notice and one stopped command notice");
		if (seen.some((line) => line.startsWith("extension_error"))) problems.push("crash mode must not surface extension errors");
		if (!has("response p1 true handled") || !has("response p2 true started") || !has("response p3 true handled")) problems.push("commands and input were not answered");
		if (!has("tool read error=false")) problems.push("a session without a stage entry must keep its tools");
	}
	const expected = {
		info: "models.info 901 true 0.11 0.22 0.03 200000 4096 | 902 false 0 0 0 0 0",
		classify: "models.classify 901 stop coding 0.75 0.25 | 902 error classifier model not found",
	};
	if (expected[mode]) {
		const want = `ui notify warning snry-mwp core stopped: exited with code 0: ${expected[mode]}`;
		if (!seen.includes(want)) problems.push(`${probes[mode].method} was not answered from the registry: want ${want}`);
		if (seen.some((line) => line.startsWith("extension_error"))) problems.push(`${mode} mode must not surface extension errors`);
	}
	if (problems.length) throw new Error(`${mode}: ${problems.join("; ")}\n${seen.join("\n")}`);
}

for (const mode of ["normal", "crash", "info", "classify"]) {
	const dir = mkdtempSync(join(tmpdir(), `snry-mwp-smoke-${mode}-`));
	const { agentDir, provider, flaky } = setup(dir, mode);
	const server = await listen(scripts[mode] ?? scripts.normal);
	try {
		const seen = await drive(mode, agentDir, provider, flaky, server.port);
		expect(mode, seen, server);
		console.log(`${mode}: ok`);
	} finally {
		server.close();
		rmSync(dir, { recursive: true, force: true });
	}
}
