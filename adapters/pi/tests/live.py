import json
import os
import pathlib
import queue
import subprocess
import sys
import tempfile
import threading
import time

source = pathlib.Path(__file__).resolve().parents[3]
agent = pathlib.Path(os.environ.get("PI_CODING_AGENT_DIR") or pathlib.Path.home() / ".pi" / "agent")
stages = [
    ("01_research", "research.md"),
    ("02_design", "design.md"),
    ("03_plan", "plan.md"),
    ("04_execute", "execution.md"),
]

def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args], text=True).strip()

def parse_model_key(value):
    provider, _, ident = value.partition("/")
    if not provider or not ident:
        raise SystemExit(f"expected provider/id, got {value!r}; set MWP_LIVE_PRIMARY=provider/id")
    return provider, ident

def model_key(model):
    return f"{model['provider']}/{model['id']}"

def available_models(config, repo, root, timeout=120):
    errors = root / "probe-stderr.log"
    with errors.open("w+") as err:
        proc = subprocess.Popen(["pi", "--agent-dir", str(config), "--mode", "rpc", "--no-session", "--no-mcp", "--no-skills", "--no-context-files", "--no-approve"], cwd=repo, env={**os.environ, "SNRY_MWP_BIN": str(source / "bin" / "snry-mwp")}, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=err, text=True)
        watchdog = threading.Timer(timeout, proc.kill)
        watchdog.start()
        try:
            proc.stdin.write(json.dumps({"id": "models", "type": "get_available_models"}) + "\n")
            proc.stdin.flush()
            for line in proc.stdout:
                if not line.startswith("{"):
                    continue
                event = json.loads(line)
                if event.get("type") == "response" and event.get("id") == "models":
                    if not event.get("success"):
                        sys.exit(f"get_available_models failed: {event.get('error')}")
                    return event["data"]["models"]
            sys.exit(f"pi closed before listing models: {errors.read_text()[-2000:]}")
        finally:
            watchdog.cancel()
            proc.terminate()
            proc.wait(timeout=10)

def run():
    audit_only = os.environ.get("MWP_FINISH_AUDIT") == "1"
    recovery = os.environ.get("MWP_TEST_RECOVERY") == "1"
    jump = os.environ.get("MWP_TEST_JUMP") == "1"
    with tempfile.TemporaryDirectory(prefix="mwp-live-") as tmp:
        root = pathlib.Path(tmp)
        repo = root / "fixture"
        repo.mkdir()
        (repo / "retry.cjs").write_text("exports.retryDelay = () => 30;\n")
        (repo / "queue.cjs").write_text("exports.queueLimit = () => 17;\n")
        (repo / "retry.test.cjs").write_text("const test = require('node:test');\nconst assert = require('node:assert/strict');\nconst { retryDelay } = require('./retry.cjs');\ntest('retry delay', () => assert.equal(retryDelay(), 30));\n")
        git(repo, "init", "-q")
        git(repo, "add", "retry.cjs", "retry.test.cjs", "queue.cjs")
        git(repo, "-c", "user.name=Smoke Test", "-c", "user.email=smoke@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "initial fixture")
        config = root / "pi"
        config.mkdir()
        (config / "auth.json").symlink_to(agent / "auth.json")
        (config / "extensions").mkdir()
        (config / "extensions" / "snry-mwp-pi").symlink_to(source / "adapters" / "pi")
        (config / "git").symlink_to(agent / "git")
        (config / "workflows" / "mwp").mkdir(parents=True)
        (config / "workflows" / "mwp" / "stages").symlink_to(source / "workflows" / "mwp" / "stages")
        (config / "workflows" / "mwp" / "workers").symlink_to(source / "workflows" / "mwp" / "workers")
        settings = {"defaultThinkingLevel": "off", "retry": {"enabled": False}, "cacheWarming": "off", "compaction": {"keepRecentTokens": 1}}
        (config / "settings.json").write_text(json.dumps(settings))
        primary_env = os.environ.get("MWP_LIVE_PRIMARY")
        compaction_env = os.environ.get("MWP_LIVE_COMPACTION")
        models = [] if primary_env and compaction_env else available_models(config, repo, root)
        if not primary_env and not models:
            sys.exit("pi lists no available models; set MWP_LIVE_PRIMARY=provider/id")
        primary_key = primary_env or model_key(models[0])
        primary_provider, primary_id = parse_model_key(primary_key)
        compaction_key = compaction_env or next((model_key(m) for m in models if m["id"].lower() != primary_id.lower()), primary_key)
        compaction_provider, compaction_id = parse_model_key(compaction_key)
        (config / "settings.json").write_text(json.dumps({"defaultProvider": compaction_provider, "defaultModel": compaction_id, **settings}))
        print(f"primary {primary_key}; compaction {compaction_key}", flush=True)
        errors = root / "stderr.log"
        with errors.open("w+") as err:
            proc = subprocess.Popen(["pi", "--agent-dir", str(config), "--session-dir", str(root / "sessions"), "--mode", "rpc", "--no-mcp", "--no-skills", "--no-context-files", "--no-approve"], cwd=repo, env={**os.environ, "SNRY_MWP_BIN": str(source / "bin" / "snry-mwp")}, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=err, text=True)
            inbox = queue.Queue()
            serial = 0

            def stream():
                for line in proc.stdout:
                    if line.startswith("{"):
                        inbox.put(json.loads(line))
                inbox.put(None)

            threading.Thread(target=stream, daemon=True).start()

            def send(frame):
                proc.stdin.write(json.dumps(frame) + "\n")
                proc.stdin.flush()

            log = []

            def pump(done, label, timeout=420):
                until = time.monotonic() + timeout
                while not done():
                    try:
                        event = inbox.get(timeout=max(0.1, until - time.monotonic()))
                    except queue.Empty:
                        raise AssertionError(f"Timed out on {label}: {log[-20:]}")
                    assert event is not None, f"RPC closed: {errors.read_text()[-2000:]}"
                    handle(event)

            def handle(event):
                packet = event.get("type")
                if packet not in ("message_update", "tool_execution_update"):
                    log.append((packet, event.get("method") or event.get("toolName") or event.get("command"), event.get("message") if event.get("method") == "notify" else None))
                if packet == "tool_execution_start":
                    seen_tools.append(event.get("toolName"))
                if packet == "extension_ui_request":
                    method = event.get("method")
                    if method == "notify":
                        notices.append(event.get("message", ""))
                    elif method == "select" and event.get("title", "").startswith("review:"):
                        option = next((option for option in event["options"] if option.startswith(primary_key)), None) or next((option for option in event["options"] if not option.startswith("Wait")), None)
                        assert option, event
                        send({"type": "extension_ui_response", "id": event["id"], "value": option})
                    elif method in ("select", "confirm", "editor", "input"):
                        raise AssertionError(f"Autonomous workflow opened an operator dialog: {method} {event.get('title')}")
                if packet == "response":
                    responses[event.get("id")] = event
                if packet == "agent_settled":
                    settles.append(time.monotonic())

            seen_tools, notices, responses, settles = [], [], {}, []

            def command(message, *, kind="prompt", params=None, settled=False):
                nonlocal serial
                serial += 1
                request = f"test-{serial}"
                before = len(settles)
                send({"id": request, "type": kind, **({"message": message} if kind == "prompt" else params or {})})
                pump(lambda: request in responses and (not settled or len(settles) > before), message)
                assert responses[request].get("success"), responses[request]

            def run_state(workflow):
                return json.loads((workflow / "state.json").read_text())

            def find_run():
                runs = list((config / "workflows/mwp/runs").glob("run-*"))
                return runs[0] if len(runs) == 1 else None

            try:
                command("select primary", kind="set_model", params={"provider": primary_provider, "modelId": primary_id})
                command("set reasoning", kind="set_thinking_level", params={"level": "low"})
                if audit_only:
                    task = "i want you to check this project for obvious bugs and maybe feature suggestions. Audit only; make no changes. The intended retry delay in this fixture is 45."
                else:
                    task = "i want you to check and see if there are any obvious bugs and issues that exists in this project. The expected retry delay is 45, but the fixture currently returns 30. Make retry.cjs return 45; the existing assertion in retry.test.cjs must expect 45 too. Do not commit. In Research, run two separate scout passes: one about retry.cjs, and a second one asking what limit queue.cjs exports; record both facts. In Execute, have the implementation worker make the change and run node --test, then review the diff yourself. Work only on this fixture."
                command(task)
                pump(lambda: find_run() is not None and "agy_worker" in seen_tools, "Research scout start")
                workflow = find_run()
                assert (workflow / "task.md").read_text().strip() == task, "Automatic Research did not carry over the exact request"
                print("PASS normal input opens Research with the exact task; no /mwp invocation", flush=True)
                if audit_only:
                    pump(lambda: run_state(workflow).get("completed") is True, "audit completion")
                    state = run_state(workflow)
                    assert state["stage"] == 0 and state.get("outcome") == "done", state
                    assert not (workflow / "02_design").exists()
                    assert not git(repo, "status", "--porcelain")
                    print("PASS audit-only task finished autonomously in Research without Design or dialogs", flush=True)
                    before = len(notices)
                    asked = time.time()
                    command("Quick question: what number does queue.cjs export? Read the file to check.", settled=True)
                    assert not any("closed" in n.lower() for n in notices[before:]), notices[before:]
                    sessions = [json.loads(line) for path in (root / "sessions").rglob("*.jsonl") for line in path.read_text().splitlines()]
                    recent = [e for e in sessions if e.get("type") == "message" and e["message"].get("timestamp", 0) / 1000 >= asked]
                    replies = [e["message"] for e in sessions if e.get("type") == "message" and e["message"].get("role") == "assistant"]
                    last = " ".join(b.get("text", "") for b in replies[-1]["content"] if b.get("type") == "text")
                    assert "17" in last, last
                    blocked = [e for e in recent if e["message"].get("role") == "toolResult" and e["message"].get("isError")]
                    assert not blocked, blocked
                    print("PASS follow-up question answered in the finished Research session", flush=True)
                    command("Now fix the retry delay bug you found: make retry.cjs return 45 and update the test to match. Do not commit.")
                    pump(lambda: len(list((config / "workflows/mwp/runs").glob("run-*"))) == 2, "follow-up run start")
                    followup = next(r for r in (config / "workflows/mwp/runs").glob("run-*") if r != workflow)
                    assert (followup / "prior.md").read_text() == (workflow / "01_research/output/research.md").read_text()
                    assert f"Follow-up to {workflow.name}" in (followup / "task.md").read_text()
                    entry = json.loads((followup / "state.json").read_text())["stage"] if (followup / "state.json").is_file() else 0
                    print(f"PASS fix request in the finished session started a new run carrying the audit (entry stage {entry})", flush=True)
                    if os.environ.get("MWP_TEST_FULL_FOLLOWUP") != "1":
                        return
                    pump(lambda: (followup / "state.json").is_file() and (run_state(followup).get("completed") or run_state(followup).get("escalated")), "follow-up completion", timeout=1200)
                    assert run_state(followup).get("completed") is True, run_state(followup)
                    assert "45" in (repo / "retry.cjs").read_text()
                    subprocess.run(["node", "--test"], cwd=repo, check=True, capture_output=True, text=True)
                    print("PASS follow-up run fixed the bug autonomously", flush=True)
                    return
                command("/mwp-pause")
                pump(lambda: any("paused after Research" in n for n in notices), "pause after Research")
                state = run_state(workflow)
                assert state["stage"] == 0 and state.get("paused") is True and state.get("outcome") == "advance", state
                research = workflow / "01_research/output"
                followups = list(research.glob("scout-*.md"))
                assert (research / "scout.md").is_file() and len(followups) >= 1, list(research.iterdir())
                assert "17" in (research / "research.md").read_text(), "Research handoff dropped the second scout pass"
                assert not git(repo, "status", "--porcelain"), "Project changed before Execute"
                print("PASS /mwp-pause held the run after Research with both scout passes recorded", flush=True)
                if os.environ.get("MWP_TEST_COMPACTION") == "1":
                    command("/compact", kind="compact")
                    sessions = [json.loads(line) for path in (root / "sessions").rglob("*.jsonl") for line in path.read_text().splitlines()]
                    assert any(e.get("type") == "compaction" and e.get("details", {}).get("modelId") == compaction_id for e in sessions), "No dedicated compaction entry persisted"
                    print("PASS live manual compaction persisted the dedicated compaction model attribution", flush=True)
                command("/mwp-override In the final execution handoff, include the exact phrase OVERRIDE-APPLIED.")
                if recovery:
                    command("/mwp-override Test of recovery: when Execute starts and its kickoff lists no recovery note, make no edits and end Execute with outcome blocked, explaining 'simulated blocker'. When a recovery note is listed, complete the task normally.")
                assert "OVERRIDE-APPLIED" in (workflow / "overrides.md").read_text()
                if jump:
                    command("The fix is obvious, so skip design and planning and go straight to execute: change retry.cjs to return 45 and update the assertion in retry.test.cjs to 45.", settled=True)
                    pump(lambda: run_state(workflow)["stage"] == 3, "natural-language jump to Execute")
                    assert not (workflow / "02_design/output/design.md").exists() and (workflow / "03_plan/output/plan.md").is_file(), list(workflow.rglob("*.md"))
                    print("PASS natural-language request jumped from Research straight to Execute with a synthesized plan", flush=True)
                else:
                    command("/mwp-continue")
                pump(lambda: run_state(workflow).get("completed") is True or run_state(workflow).get("escalated") is True, "autonomous completion", timeout=1500 if recovery else 900)
                state = run_state(workflow)
                assert state.get("completed") is True and state["stage"] == 3 and state.get("outcome") == "done", state
                if recovery:
                    assert state.get("recoveries") == 1 and (workflow / "recovery-1.md").is_file(), state
                    assert "simulated blocker" in (workflow / "recovery-1.md").read_text().lower()
                    print("PASS blocked Execute self-healed through one recovery pass", flush=True)
                assert "45" in (repo / "retry.cjs").read_text()
                subprocess.run(["node", "--test"], cwd=repo, check=True, capture_output=True, text=True)
                assert "OVERRIDE-APPLIED" in (workflow / "04_execute/output/execution.md").read_text(), "Override did not reach Execute"
                print("PASS override reached Execute and the fixture change passes its tests", flush=True)
                sessions = [json.loads(line) for path in (root / "sessions").rglob("*.jsonl") for line in path.read_text().splitlines()]
                stage_sessions = {e["data"]["stage"] for e in sessions if e.get("type") == "custom" and e.get("customType") == "mwp-stage"}
                assert stage_sessions == ({0, 3} if jump else {0, 1, 2, 3}), stage_sessions
                assert list((workflow / "04_execute/output").glob("implement*.md")), "Execute did not persist an implementation report"
                assert "review" in (workflow / "04_execute/output/execution.md").read_text().lower(), "Execute handoff lacks the primary's review"
                worker_models = {e["message"].get("details", {}).get("model") for e in sessions if e.get("type") == "message" and e["message"].get("role") == "toolResult" and e["message"].get("toolName") == "agy_worker" and not e["message"].get("isError")}
                receipts = {e["data"]["stage"] for e in sessions if e.get("type") == "custom" and e.get("customType") == "mwp-worker-receipt"}
                assert receipts == {"discover", "implement"}, receipts
                primary_edits = [e for e in sessions if e.get("type") == "message" and e["message"].get("role") == "toolResult" and e["message"].get("toolName") in ("edit", "write") and not e["message"].get("isError") and "fixture" in json.dumps(e["message"].get("content"))]
                assert not primary_edits, "The primary edited project files in Execute"
                expected_reviewer = os.environ.get("MWP_EXPECT_IMPLEMENTER")
                if expected_reviewer:
                    assert expected_reviewer in worker_models, worker_models
                print(f"PASS worker attribution: {', '.join(sorted(m for m in worker_models if m))}", flush=True)
                for session_file in (root / "sessions").rglob("*.jsonl"):
                    records = [json.loads(line) for line in session_file.read_text().splitlines()]
                    if not any(e.get("customType") == "mwp-stage" for e in records):
                        continue
                    primary = [e["message"] for e in records if e.get("type") == "message" and e["message"].get("role") == "assistant"]
                    assert primary and all(m.get("provider") == primary_provider and m.get("model") == primary_id for m in primary), "Fresh stage used the default instead of the selected model"
                    levels = [e["thinkingLevel"] for e in records if e.get("type") == "thinking_level_change"]
                    assert levels[-1] == "low", levels
                print("PASS every fresh stage retained the selected primary and thinking level, not the defaults", flush=True)
                print("PASS whole run completed autonomously with no operator dialogs", flush=True)
            finally:
                proc.terminate()
                proc.wait(timeout=10)

if __name__ == "__main__":
    run()
