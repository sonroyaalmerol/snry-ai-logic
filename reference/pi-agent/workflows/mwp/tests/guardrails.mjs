import assert from "node:assert/strict";
import { cp, mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const agent = fileURLToPath(new URL("../../../", import.meta.url));
const release = (await readFile(join(agent, "install/current-version"), "utf8")).trim();
const modules = join(agent, "install/releases", release, "node_modules");
const require = createRequire(join(dirname(modules), "package.json"));
const jiti = require("jiti").createJiti(import.meta.url, { alias: {
	typebox: require.resolve("typebox"),
	"@earendil-works/pi-ai": join(modules, "@earendil-works/pi-ai/dist/index.js"),
	"@earendil-works/pi-coding-agent": join(modules, "@earendil-works/pi-coding-agent/dist/index.js"),
} });
const root = await mkdtemp(join(tmpdir(), "mwp-policy-test-"));
const originalFetch = globalThis.fetch;
process.env.PI_CODING_AGENT_DIR = root;
process.env.MWP_TEST_EXEC = "1";
const load = (path) => jiti.import(join(agent, "extensions", path));
const signal = new AbortController().signal;
try {
	const { chooseReplacement, loadReplacement, clearReplacement } = await load("model-availability/policy.ts");
	const { shouldStartWorkflow } = await load("mwp-sessions/intent.ts");
	const { bindStageWorker, hasWorkerReceipt, researchInputs, planTransition, handoffProblem, kickoff, maxRecoveries } = await load("mwp-sessions/index.ts");
	assert.equal(maxRecoveries, 2);
	const { jumpProblem, stageNames } = await load("mwp-sessions/index.ts");
	assert.deepEqual([...stageNames], ["research", "design", "plan", "execute"]);
	assert.match(jumpProblem(1, 1, "x"), /current stage/);
	assert.match(jumpProblem(0, 3, undefined), /needs a brief/);
	assert.match(jumpProblem(0, 3, "  "), /needs a brief/);
	assert.equal(jumpProblem(0, 3, "Change retry to 45"), undefined);
	assert.equal(jumpProblem(3, 1, undefined), undefined);
	assert.equal(jumpProblem(2, 0, "redo with ownership focus"), undefined);
	assert.deepEqual(planTransition(0, "advance", 0), { kind: "advance", stage: 1 });
	assert.deepEqual(planTransition(2, "advance", 0), { kind: "advance", stage: 3 });
	assert.deepEqual(planTransition(0, "done", 0), { kind: "finish" });
	assert.deepEqual(planTransition(3, "advance", 0), { kind: "finish" });
	assert.deepEqual(planTransition(3, "blocked", 0), { kind: "recover" });
	assert.deepEqual(planTransition(3, "blocked", 1), { kind: "recover" });
	assert.deepEqual(planTransition(3, "blocked", 2), { kind: "escalate" });
	assert.deepEqual(planTransition(3, "blocked", 2, true), { kind: "recover" });
	assert.match(handoffProblem(0, "advance", false), /discovery/);
	assert.equal(handoffProblem(0, "done", true), undefined);
	assert.match(handoffProblem(1, "done", true), /cannot end/);
	assert.match(handoffProblem(2, "done", true), /cannot end/);
	assert.match(handoffProblem(3, "done", true, false), /implement_worker/);
	assert.equal(handoffProblem(3, "blocked", true, false), undefined);
	assert.equal(handoffProblem(3, "done", true, true), undefined, "Execute finishes on the primary's own review; no worker review receipt is required");
	const explorationInExecute = { prompt: "Where is BindTask defined?" };
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 3 }, explorationInExecute), undefined);
	assert.equal(explorationInExecute.stage, undefined);
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 3 }, { prompt: "Review", reviewPaths: ["retry.go"] }).block, true, "Execute must not outsource review");
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 3 }, { prompt: "Audit", model: "carbon" }).block, true);
	const { implementers, pickImplementer, implementerPrompt, providerOf } = await load("agy-worker/implement.ts");
	assert.deepEqual(implementers, ["antigravity/gemini-4-carbon-medium", "zai/glm-5.4", "ollama-cloud/kimi-k2.7-code", "opencode-go/deepseek-v4.1-flash"]);
	assert.equal(providerOf("ollama-cloud/kimi-k2.7-code"), "ollama-cloud");
	const brief = implementerPrompt("Fix retry", "1. edit retry.go", "Only step 1");
	assert.match(brief, /Do not commit/);
	assert.ok(brief.indexOf("Fix retry") < brief.indexOf("1. edit retry.go") && brief.indexOf("1. edit retry.go") < brief.indexOf("Only step 1"));
	const authed = new Set(["zai/glm-5.4", "ollama-cloud/kimi-k2.7-code", "opencode-go/deepseek-v4.1-flash"]);
	const pickRegistry = { find: (provider, id) => authed.has(`${provider}/${id}`) ? { provider, id } : undefined, hasConfiguredAuth: () => true, getApiKeyForProvider: async () => "key", getApiKeyAndHeaders: async () => ({ ok: true, apiKey: "key", headers: {} }) };
	const savedFetch = globalThis.fetch;
	let zaiQuota = 0;
	globalThis.fetch = async (url) => {
		const text = String(url);
		if (text.includes("z.ai") || text.includes("bigmodel")) return new Response(JSON.stringify({ success: true, data: { limits: [{ type: "TOKENS_LIMIT", percentage: 100 - zaiQuota }] } }));
		return new Response("{}", { status: 500 });
	};
	const geminiReady = async () => ({ status: "ready", detail: "80% Gemini quota remaining" });
	const geminiOut = async () => ({ status: "depleted", detail: "0% Gemini quota remaining" });
	assert.equal((await pickImplementer({ modelRegistry: pickRegistry }, new Set(), signal, geminiReady)).model, "antigravity/gemini-4-carbon-medium");
	const depleted = await pickImplementer({ modelRegistry: pickRegistry }, new Set(), signal, geminiOut);
	assert.ok(depleted.notes[0].startsWith("antigravity/gemini-4-carbon-medium"), depleted.notes);
	assert.notEqual(depleted.model, "zai/glm-5.4", "A depleted Z.ai plan must fall through the chain");
	assert.ok(depleted.notes.some((note) => note.startsWith("zai/glm-5.4")));
	zaiQuota = 80;
	assert.equal((await pickImplementer({ modelRegistry: pickRegistry }, new Set(), signal, geminiOut)).model, "zai/glm-5.4", "Out of Gemini quota falls back to Z.ai GLM-5.4");
	assert.equal((await pickImplementer({ modelRegistry: pickRegistry }, new Set(["antigravity"]), signal, geminiReady)).model, "zai/glm-5.4", "A failed Antigravity pass skips to the fallback chain");
	const skippedPick = await pickImplementer({ modelRegistry: pickRegistry }, new Set(["antigravity", "zai", "ollama-cloud", "opencode-go"]), signal, geminiReady);
	assert.equal(skippedPick.model, undefined);
	globalThis.fetch = savedFetch;
	const kickRun = join(root, "workflows", "mwp", "runs", "run-kick01");
	await mkdir(kickRun, { recursive: true });
	const plain = await kickoff({ id: "run-kick01", stage: 2 });
	assert.match(plain, /previous handoff: .*02_design\/output\/design\.md/);
	assert.match(plain, /never wait for the operator/);
	assert.doesNotMatch(plain, /Recovery pass|overrides/);
	await writeFile(join(kickRun, "recovery-1.md"), "blocked\n");
	await writeFile(join(kickRun, "overrides.md"), "- prefer X\n");
	const recovering = await kickoff({ id: "run-kick01", stage: 0 });
	assert.match(recovering, /Recovery pass: .*recovery-1\.md/);
	assert.match(recovering, /overrides take precedence over contract defaults: read .*overrides\.md/);
	assert.doesNotMatch(recovering, /previous handoff/);
	assert.doesNotMatch(recovering, /continues an earlier run/);
	const { stageReadProblem } = await load("mwp-sessions/index.ts");
	const project = await mkdtemp(join(tmpdir(), "mwp-project-"));
	await mkdir(join(project, "internal", ".git-like"), { recursive: true });
	await mkdir(join(project, ".git"), { recursive: true });
	await writeFile(join(project, "internal", "workflow.go"), "package x\n");
	await writeFile(join(project, ".git", "config"), "secret\n");
	await writeFile(join(kickRun, "cwd.txt"), project);
	await writeFile(join(kickRun, "task.md"), "task\n");
	for (const [folder, name] of [["01_research", "research.md"], ["01_research", "scout-1.md"], ["02_design", "design.md"]]) {
		await mkdir(join(kickRun, folder, "output"), { recursive: true });
		await writeFile(join(kickRun, folder, "output", name), "x\n");
	}
	const planCtx = { cwd: project };
	const planMarker = { id: "run-kick01", stage: 2 };
	assert.equal(await stageReadProblem(planCtx, planMarker, join(kickRun, "01_research", "output", "research.md")), undefined, "Plan must read research.md");
	assert.equal(await stageReadProblem(planCtx, planMarker, join(kickRun, "01_research", "output", "scout-1.md")), undefined, "Plan must read scout results");
	assert.equal(await stageReadProblem(planCtx, planMarker, join(kickRun, "02_design", "output", "design.md")), undefined);
	assert.equal(await stageReadProblem(planCtx, planMarker, "internal/workflow.go"), undefined, "Plan must read project source");
	assert.equal(await stageReadProblem(planCtx, { id: "run-kick01", stage: 1 }, join(project, "internal", "workflow.go")), undefined, "Design must read project source");
	assert.match(await stageReadProblem(planCtx, planMarker, ".git/config"), /Readable here/);
	assert.match(await stageReadProblem(planCtx, planMarker, join(kickRun, "cwd.txt")), /Readable here/);
	assert.match(await stageReadProblem(planCtx, planMarker, join(root, "auth.json")), /does not exist/);
	assert.match(await stageReadProblem(planCtx, { id: "run-kick01", stage: 0 }, "internal/workflow.go"), /through agy_worker/);
	assert.equal(await stageReadProblem(planCtx, { id: "run-kick01", stage: 0 }, join(kickRun, "01_research", "output", "scout-1.md")), undefined);
	await rm(project, { recursive: true, force: true });
	await writeFile(join(kickRun, "prior.md"), "audit\n");
	assert.match(await kickoff({ id: "run-kick01", stage: 0 }), /continues an earlier run; its findings are in .*prior\.md/);
	const { writeWorkerArtifact } = await load("agy-worker/index.ts");
	const bound = { prompt: "Check PrepareQueue cleanup" };
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 0 }, bound), undefined);
	assert.deepEqual(bound, { prompt: "Check PrepareQueue cleanup", stage: "discover", runId: "run-abc123" });
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 0 }, { ...bound, runId: "run-def456" }).block, true);
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 0 }, { ...bound, stage: "review" }).block, true);
	assert.equal(bindStageWorker({ id: "run-abc123", stage: 1 }, { prompt: "Check source" }).block, true);
	assert.equal(shouldStartWorkflow("Refactor the scheduler to inject a clock and add deterministic tests."), true);
	assert.equal(shouldStartWorkflow("i want you to check and see if there are any obvious bugs and issues that exists in this project"), true);
	assert.equal(shouldStartWorkflow("Could you audit this codebase for regressions?"), true);
	assert.equal(shouldStartWorkflow("Can you check whether the tests passed in this project?"), false);
	assert.equal(shouldStartWorkflow("What are some obvious bugs in this project?"), false);
	assert.equal(shouldStartWorkflow("How would you refactor the backup scheduler?"), false);
	assert.equal(shouldStartWorkflow("Fix this one-line typo in scheduler.go."), false);
	assert.equal(shouldStartWorkflow("Now let's implement the chosen plan from earlier."), false);
	const entries = [];
	const stage = { sessionManager: { getEntries: () => entries } };
	assert.equal(hasWorkerReceipt(stage, "run-abc123", "discover"), false);
	entries.push({type: "custom", customType: "mwp-worker-receipt", data: {runId:"run-abc123", stage:"discover", artifact:"research.md", model:"glm"}});
	assert.equal(hasWorkerReceipt(stage, "run-abc123", "discover"), true);
	assert.equal(hasWorkerReceipt(stage, "run-abc123", "review"), false);
	assert.equal(hasWorkerReceipt(stage, "run-other1", "discover"), false);
	const researchOutput = join(root, "workflows", "mwp", "runs", "run-abc123", "01_research", "output");
	await mkdir(researchOutput, { recursive: true });
	const firstPass = await writeWorkerArtifact(researchOutput, "scout", "Initial findings\n");
	const secondPass = await writeWorkerArtifact(researchOutput, "scout", "PrepareQueue follow-up\n");
	assert.equal(firstPass, join(researchOutput, "scout.md"));
	assert.notEqual(firstPass, secondPass);
	assert.equal(await readFile(firstPass, "utf8"), "Initial findings\n");
	assert.equal(await readFile(secondPass, "utf8"), "PrepareQueue follow-up\n");
	for (const artifact of [firstPass, secondPass, join(root, "unrelated.md"), join(root, "scout.md")]) {
		entries.push({ type: "custom", customType: "mwp-worker-receipt", data: { runId: "run-abc123", stage: "discover", artifact, model: "glm" } });
	}
	assert.deepEqual(researchInputs(stage, "run-abc123"), [firstPass, secondPass]);
	const { quotaHeadroom, selectScout } = await load("agy-worker/quota.ts");
	assert.equal(quotaHeadroom("mimo", { included: { balance_usd: 0, allowance_usd: 60 }, purchased: { balance_usd: 20 } }), 0);
	assert.equal(quotaHeadroom("mimo", { included: { balance_usd: 6, allowance_usd: 60 } }), 10);
	assert.equal(quotaHeadroom("go", { usage: { rolling: { status: "rate-limited" } } }), 0);
	assert.equal(await chooseReplacement({ hasUI: false }, "research", "zai/glm", "zai/glm", [], "429", true), undefined);
	assert.equal(await loadReplacement("research"), undefined);
	const { verifyCitations, diffCitations } = await load("agy-worker/scout.ts");
	const repo = join(root, "repo");
	const calls = [];
	let zaiUsed = 95.1;
	let ollamaRemaining = 8;
	let geminiRemaining = 0;
	let failedReview = false;
	let agyFailure;
	let agyResponse = "No actionable findings.";
	globalThis.fetch = async (url) => {
		calls.push(url);
		if (url.includes("api.z.ai")) return Response.json({ success: true, data: { limits: [{ percentage: zaiUsed }] } });
		if (url.includes("ollama.com")) return Response.json({ included: { session: { remaining_percent: ollamaRemaining } }, purchased: { balance_usd: 20 } });
		return Response.json({ usage: Object.fromEntries(["rolling", "weekly", "monthly"].map((window) => [window, { status: "ok", percent: 0 }])) });
	};
	const registry = {
		getApiKeyForProvider: async () => "mock-key",
		hasConfiguredAuth: () => true,
		find: (provider, id) => ({ provider, id }),
	};
	assert.equal(await selectScout(registry), "mimo");
	ollamaRemaining = 0;
	assert.equal(await selectScout(registry), "go");
	await assert.rejects(selectScout(registry, "glm"), /verified included quota/);
	zaiUsed = 0;
	assert.equal(await selectScout(registry), "glm");
	assert.ok(calls.every((url) => new URL(url).protocol === "https:" && ["api.z.ai", "ollama.com", "opencode.ai"].includes(new URL(url).hostname)));
	const diff = "diff --git a/retry.go b/retry.go\n--- a/retry.go\n+++ b/retry.go\n@@ -4 +4 @@\n-old\n+new\n";
	assert.equal(verifyCitations("retry.go:4 and retry.go:40", diffCitations(diff)), "retry.go:4 and retry.go (line unverified)");

	await cp(join(agent, "workflows", "mwp", "stages"), join(root, "workflows", "mwp", "stages"), { recursive: true });
	await cp(join(agent, "workflows", "mwp", "workers"), join(root, "workflows", "mwp", "workers"), { recursive: true });
	const runId = "run-abc123";
	const run = join(root, "workflows", "mwp", "runs", runId);
	await mkdir(join(run, "04_execute", "output"), { recursive: true });
	await writeFile(join(run, "cwd.txt"), repo);
	await writeFile(join(run, "state.json"), "{}");
	await writeFile(join(run, "04_execute", "output", "execution.md"), "Test scope: retry.go");
	const commands = [];
	let worker;
	const workerCommands = {};
	let workerInput;
	const ok = (stdout = "") => ({ stdout, stderr: "", code: 0, killed: false, truncated: false });
	(await load("agy-worker/index.ts")).default({
		on: (_event, handler) => { workerInput = handler; },
		registerTool: (tool) => { if (tool.name === "agy_worker") worker = tool; },
		registerCommand: (name, command) => { workerCommands[name] = command; },
		appendEntry: (customType, data) => entries.push({ type: "custom", customType, data }),
		exec: async (command, args) => {
			commands.push([command, args]);
			if (command === "agy" && args[0] === "usage") return ok(JSON.stringify({ command: { data: { groups: [{ name: "Gemini Models", buckets: [{ remaining_fraction: geminiRemaining }] }] } } }));
			if (command === "agy" && agyFailure) return agyFailure;
			if (command === "agy") return failedReview ? { ...ok(), code: 3, stderr: "429 quota" } : ok(`${JSON.stringify({ event: "step_update", step_update: { step_type: "tool", state: "ACTIVE", tool_name: "view_file", tool_info: { parameters: { AbsolutePath: "retry.go" } } } })}\n${JSON.stringify({ event: "result", result: { status: "SUCCESS", response: agyResponse } })}`);
			if (command === "pi") return ok(JSON.stringify({ type: "message_end", message: { role: "assistant", stopReason: "stop", content: [{ type: "text", text: "See retry.go:4 and retry.go:40." }] } }));
			if (args[0] === "rev-parse") return ok(repo);
			return ok(args.includes("diff") ? diff : "");
		},
	});
	const prompts = [];
	const widgetLog = [];
	const updates = [];
	const workerCtx = {
		cwd: repo, modelRegistry: registry, hasUI: true,
		ui: { select: async (title, labels) => { prompts.push([title, labels]); return labels[0]; }, notify() {}, setWidget: (key, lines) => { widgetLog.push([key, lines]); } },
	};
	const review = (paths) => worker.execute("review", { prompt: "Review retry change", stage: "review", runId, reviewPaths: paths }, signal, undefined, workerCtx);
	const standalone = () => worker.execute("standalone", { prompt: "Audit the retry logic", model: "hydrogen" }, signal, undefined, workerCtx);
	const explore = () => worker.execute("explore", { prompt: "Map the architecture" }, signal, undefined, workerCtx);
	await assert.rejects(review(["../auth.json"]), /explicit repository-relative/);
	assert.ok(!commands.some(([command]) => command === "pi"));
	const fallback = await review(["retry.go"]);
	assert.equal(fallback.details.model, "zai/glm-5.4");
	assert.ok(prompts[0][1].some((label) => label.startsWith("zai/glm-5.4")));
	assert.equal((await loadReplacement("review")).selected, "zai/glm-5.4");
	assert.equal(hasWorkerReceipt(stage, runId, "review"), true);
	const reviewPath = join(run, "04_execute", "output", "review.md");
	assert.match(await readFile(reviewPath, "utf8"), /retry\.go:4 and retry\.go \(line unverified\)/);
	assert.doesNotMatch(fallback.content[0].text, /See retry/);
	await rm(reviewPath);
	commands.length = 0;
	geminiRemaining = 0.5;
	failedReview = true;
	const exhausted = await review(["retry.go"]);
	assert.equal(exhausted.isError, true);
	assert.deepEqual(commands.map(([command]) => command), ["agy", "git", "git", "git", "agy"]);
	const agyArgs = commands.at(-1)[1];
	assert.ok(agyArgs.includes("plan") && agyArgs.includes("--sandbox") && !agyArgs.includes("--disable-slash-commands"));
	assert.match(agyArgs.at(-1), /do not run Git, shell commands, tests, or other tools/);
	assert.ok(agyArgs.at(-1).includes(diff));
	assert.match(exhausted.content[0].text, /429/);
	assert.equal((await loadReplacement("review")).blocked, "antigravity/gemini-4-hydrogen-low");
	await assert.rejects(review(["retry.go"]), /Wait for the user/);
	assert.deepEqual(commands.map(([command]) => command), ["agy", "git", "git", "git", "agy"]);
	await clearReplacement("review");

	workerInput({source: "interactive"});
	commands.length = 0;
	prompts.length = 0;
	const exhaustedStandalone = await standalone();
	assert.equal(exhaustedStandalone.isError, true);
	assert.match(exhaustedStandalone.content[0].text, /Do not retry this turn/);
	assert.ok(prompts[0][1].some((label) => label.startsWith("zai/glm-5.4")));
	assert.ok(!commands.some(([command]) => command === "pi"), "No automatic resend after the standalone 429");
	await assert.rejects(standalone(), /Wait for the user/);
	workerInput({source: "interactive"});
	commands.length = 0;
	geminiRemaining = 0;
	const standaloneFallback = await standalone();
	assert.equal(standaloneFallback.details.model, "zai/glm-5.4");
	assert.match(standaloneFallback.content[0].text, /committed Git HEAD only; working-tree changes were not reviewed/);
	assert.match(commands.find(([command]) => command === "pi")[1].at(-1), /Review committed Git HEAD only/);
	assert.ok(!commands.some(([, args]) => args.includes("diff")));
	await clearReplacement("review");
	geminiRemaining = 0.5;
	failedReview = false;
	agyResponse = "";
	const empty = await standalone();
	assert.equal(empty.isError, true);
	assert.match(empty.content[0].text, /did not return a completed text result/);
	agyResponse = "No actionable findings.";
	const healthy = await standalone();
	assert.equal(healthy.isError, false);
	assert.equal(healthy.details.model, "gemini-4-hydrogen-low");
	assert.equal(healthy.content[0].text.split("\nActivity log:")[0], agyResponse);
	assert.match(commands.at(-1)[1].at(-1), /do not start subagents, background tasks, timers/);
	assert.ok(commands.at(-1)[1].includes("stream-json"));
	assert.match(healthy.content[0].text, /Activity log: .*review\.log/);
	const reviewLog = healthy.content[0].text.match(/Activity log: (.*)/)[1];
	assert.match(await readFile(reviewLog, "utf8"), /→ view_file retry\.go[\s\S]*■ SUCCESS[\s\S]*# finished/);
	assert.ok(widgetLog.some(([key, lines]) => key === "mwp-workers" && lines?.some((line) => line.includes("Reviewer gemini-4-hydrogen-low"))));
	assert.equal(widgetLog.at(-1)[1], undefined, "The worker widget clears when the worker finishes");
	const streamed = await worker.execute("watch", { prompt: "Audit", model: "hydrogen" }, signal, (update) => updates.push(update.content[0].text), workerCtx);
	assert.equal(streamed.isError, false);
	assert.ok(updates.some((text) => text.includes("→ view_file retry.go")), "Live updates show the worker's tool calls");
	let browsed;
	await workerCommands["mwp-workers"].handler("", { ...workerCtx, ui: { ...workerCtx.ui, select: async (_title, labels) => { browsed = labels; return labels[0]; }, editor: async (title, text) => { browsed.push([title, text]); } } });
	assert.match(browsed[0], /Reviewer gemini-4-hydrogen-low/);
	assert.match(browsed.at(-1)[1], /→ view_file retry\.go/);
	assert.ok(commands.at(-1)[1].includes("170s"));

	commands.length = 0;
	prompts.length = 0;
	const explored = await explore();
	assert.equal(explored.isError, false);
	assert.ok(!commands.some(([command, args]) => command === "agy" && args[0] !== "usage"), "Exploration without review intent must not go to Antigravity");
	assert.ok(commands.some(([command]) => command === "pi"), "Exploration uses the scout");
	assert.equal(prompts.length, 0);

	const { piEventLines, agyEventParser, execStream } = await load("agy-worker/activity.ts");
	assert.deepEqual(piEventLines({ type: "tool_execution_start", toolName: "bash", args: { command: "go test ./..." } }), ["→ bash go test ./..."]);
	assert.deepEqual(piEventLines({ type: "tool_execution_end", toolName: "edit", isError: true, result: { content: [{ type: "text", text: "no match" }] } }), ["✗ edit failed: no match"]);
	assert.deepEqual(piEventLines({ type: "message_end", message: { role: "assistant", stopReason: "stop", content: [{ type: "text", text: "Fixed\nthe retry" }] } }), ["💬 Fixed the retry"]);
	assert.deepEqual(piEventLines({ type: "message_update" }), []);
	const agyLines = agyEventParser();
	assert.deepEqual(agyLines({ event: "step_update", step_update: { step_type: "agent_response", state: "ACTIVE", text_delta: "No " } }), []);
	assert.deepEqual(agyLines({ event: "step_update", step_update: { step_type: "agent_response", state: "DONE", text_delta: "findings." } }), ["💬 No findings."]);
	delete process.env.MWP_TEST_EXEC;
	const seen = [];
	const live = await execStream(undefined, "sh", ["-c", "echo one; sleep 0.2; echo two"], { cwd: root, timeout: 5000, maxBuffer: 1024 }, (line) => seen.push([line, Date.now()]));
	assert.equal(live.code, 0);
	assert.deepEqual(seen.map(([line]) => line), ["one", "two"]);
	assert.ok(seen[1][1] - seen[0][1] >= 150, "Lines arrive as the worker produces them");
	const slowProc = await execStream(undefined, "sh", ["-c", "sleep 5"], { cwd: root, timeout: 200, maxBuffer: 1024 }, () => undefined);
	assert.equal(slowProc.killed, true);
	process.env.MWP_TEST_EXEC = "1";
	const { timeoutFailure } = await load("agy-worker/index.ts");
	const deadline = 'AGY_ERROR: {"short_error":"print timeout after 1m30s while the agent was waiting on 1 background task(s)","status":"DEADLINE_EXCEEDED","reason":"print_timeout"}';
	assert.equal(timeoutFailure(deadline), true);
	assert.equal(timeoutFailure("429 quota"), false);
	commands.length = 0;
	prompts.length = 0;
	failedReview = false;
	const timedOut = { ...ok(), code: 1, stderr: deadline };
	agyFailure = timedOut;
	const slow = await standalone();
	agyFailure = undefined;
	assert.equal(slow.isError, true);
	assert.equal(prompts.length, 0, "A timeout must not open the replacement picker");
	assert.doesNotMatch(slow.content[0].text, /Selected .* for the next/);
	assert.equal((await loadReplacement("review"))?.blocked, undefined);
	const after = await standalone();
	assert.equal(after.isError, false, "A timeout must not lock the worker");


	let hook;
	(await load("dedicated-compaction/index.ts")).default({ on: (_event, handler) => { hook = handler; } });
	let requests = 0;
	const compact = { reason: "manual", signal, preparation: { messagesToSummarize: [], turnPrefixMessages: [], fileOps: { written: new Set(), edited: new Set() }, firstKeptEntryId: "keep", tokensBefore: 999 } };
	const dedicated = { provider: "zai", id: "glm-5.3-flash" };
	const ctx = {
		sessionManager: { getEntries: () => [{ type: "custom", customType: "mwp-stage" }] },
		ui: { notify() {} }, model: { provider: "zai", id: "glm-5.4" },
		modelRegistry: { ...registry, find: () => dedicated, complete: async () => { requests++; throw Error("quota"); } },
	};
	assert.equal((await hook({ ...compact, reason: "overflow" }, ctx)).cancel, true);
	assert.equal((await hook({ ...compact, reason: "threshold" }, ctx)).cancel, true);
	assert.equal((await hook(compact, { ...ctx, model: dedicated })).cancel, true);
	assert.equal(requests, 0);
	assert.equal((await hook(compact, ctx)).cancel, true);
	assert.equal(requests, 1);
	assert.equal((await hook(compact, {
		...ctx, hasUI: true, model: dedicated,
		ui: { notify() {}, select: async (_title, options) => {
			assert.deepEqual(options.map((option) => option.split(" — ")[0]), ["zai/glm-5.4", "Wait"]);
			return options.at(-1);
		} },
	})).cancel, true);
	assert.equal(requests, 1);

	const hooks = {};
	const base = { provider: "zai", id: "glm-5.4" };
	const temporary = { provider: "ollama-cloud", id: "mimo-v2.6-flash" };
	const primary = {
		model: base, scopedModels: [], hasUI: true, isIdle: () => true,
		modelRegistry: { ...registry, getAvailable: () => [base, dedicated, temporary] },
		ui: { notify() {}, select: async (_title, options) => {
			assert.ok(options.every((label) => !label.startsWith("zai/")), "Do not offer the just-depleted pool in the same prompt");
			return options.find((label) => label.startsWith("ollama-cloud/"));
		} },
	};
	const switches = [];
	(await load("model-availability/index.ts")).default({
		on: (name, handler) => { hooks[name] = handler; }, registerCommand() {},
		setModel: async (model) => { switches.push(`${model.provider}/${model.id}`); primary.model = model; return true; },
	});
	ollamaRemaining = 40;
	hooks.agent_end({ messages: [{ role: "assistant", stopReason: "error", errorMessage: "429 quota reached" }] }, primary);
	await hooks.agent_settled({ aborted: false }, primary);
	assert.deepEqual(switches, ["ollama-cloud/mimo-v2.6-flash"]);
	await hooks.input({ text: "new user task" }, primary);
	assert.equal(switches.length, 1);
	const held = await loadReplacement("primary");
	await writeFile(join(root, "mwp-primary-replacement.json"), JSON.stringify({ ...held, checkAfter: 0 }));
	await hooks.input({ text: "another user task" }, primary);
	assert.deepEqual(switches, ["ollama-cloud/mimo-v2.6-flash", "zai/glm-5.4"]);
	assert.equal(await loadReplacement("primary"), undefined);
	console.log("PASS quota UI, scoped review and evidence, no post-dispatch retry, temporary primary restore, and fail-closed compaction");
} finally {
	globalThis.fetch = originalFetch;
	await rm(root, { recursive: true, force: true });
}
