# snry-ai-logic

Go core for the MWP workflow (Research → Design → Plan → Execute) that used to live in
four Pi extensions under `~/.pi/agent/extensions`. The orchestration, the model and
quota policy, the worker processes and the compaction policy are harness-independent
Go; Pi is one adapter, a thin TypeScript extension that talks to the core over
JSON-RPC. `reference/pi-agent/` is the read-only snapshot of the sources this was
ported from, and `docs/guardrails-mapping.md` maps every assertion of the original
`guardrails.mjs` to a Go test.

Behavior is preserved exactly: the workflow is fully autonomous, the only operator
dialog is the model replacement picker, failed model requests are never retried
automatically, timeouts are not quota failures, and all user-visible strings, model
ids, timeouts and file formats are unchanged.

## Layout

| Path | Role |
|---|---|
| `ports/` | The harness boundary. `Host` aggregates `UI`, `Session`, `Models`, `Tools` and `Env`; shared types such as `ModelRef`, `Current`, `Marker`, `Entry`, `SendSpec`, `NewSessionSpec`, `CompleteRequest` and `CompleteResponse`. |
| `ports/portstest/` | In-memory fake host for tests, with scriptable `SelectFn`, `CompleteFn`, `FindFn`, `AvailableFn`, `APIKeyFn`, `NewSessionFn`, a settable idle flag, UI flag, cwd and model, and records of every call. |
| `workflow/` | Stage machine: stage names and folders, outcomes, `PlanTransition` (advance, finish, recover, escalate with `MaxRecoveries = 2`), `HandoffProblem`, `JumpProblem`, `BindStageWorker`, `ShouldStartWorkflow`, status and nudge texts. |
| `runstore/` | Run directory `runs/run-XXXXXX/`: `state.json` (0600, atomic), `advance.lock` (`O_EXCL`), notes (`prior.md`, `overrides.md`, `recovery-<n>.md`), handoffs (16 KiB cap), `Kickoff`, `StageReadProblem`, `StageMarker`, worker receipts, `ResearchInputs`. |
| `quota/` | Quota endpoints and parsing (`QuotaHeadroom`, 5% minimum), `SelectScout` with the scout chain order, `GeminiQuota` via `agy usage --json`. HTTP goes through the `Doer` interface. |
| `routing/` | `ScoutChain`, `Implementers`, `AgyModel`, `ImplementerPrompt`, `PickImplementer` (Antigravity first when Gemini quota allows, then the fallback chain). |
| `availability/` | Replacement policy: roles `primary`, `research`, `review`, `compaction`; `mwp-<role>-replacement.json`; `ChooseReplacement`, `ResolveModel`, failure classification, 2-minute cooldown, `ModelCandidates` with at most 16 extra candidates. |
| `worker/` | `Runner` (`ExecRunner` streams lines, SIGTERM then SIGKILL, honors `maxBuffer`), activity parsing for `pi --mode json` and `agy stream-json` events, the `mwp-workers` widget and activity logs, worker artifacts, citation verification, `ReviewDiff`, scout `files`/`search`/`read`, `AgyWorker`, `ImplementWorker`. Scouts and fallback implementers run the `pi` CLI headless with `adapters/pi/scout.ts` as their only extension; Antigravity runs through `agy`. |
| `compaction/` | `BeforeCompact`: automatic compaction is cancelled inside a stage session; a manual `/compact` is summarized by `zai/glm-5.3-flash` (or `zai/glm-5.4`), never by the primary model. |
| `engine/` | Composes everything behind one `Engine`: event handlers (`OnSessionStart`, `OnInput`, `OnToolCall`, `OnAgentEnd`, `OnAgentSettled`, `OnBeforeCompact`), `Execute` for the five tools, `RunCommand` for the eight commands, and `Describe` with the JSON Schemas. |
| `rpc/` | NDJSON JSON-RPC 2.0 `Conn`, the `Server` the adapter calls, and `RemoteHost`, which implements `ports.Host` by calling back into the adapter. `rpc/rpctest` is a Go fake adapter for tests. |
| `cmd/snry-mwp/` | The binary: `serve`, `describe`, `scout files`, `scout search`, `scout read`, `version`. |
| `adapters/pi/` | The Pi adapter: `index.ts` (events, tools, commands, host callbacks), `scout.ts` (the three scout tools for spawned scout processes), `bin.ts` (binary lookup), `package.json`, tests. |
| `workflows/mwp/` | The stage contracts, byte-identical to the snapshot: `CONTEXT.md`, `stages/*/CONTEXT.md`, `workers/{discover,review}.md`. |
| `reference/pi-agent/` | Read-only snapshot of `~/.pi/agent` sources. Never edit; never executed. |
| `docs/guardrails-mapping.md` | `guardrails.mjs` line → Go test. |

## How a run goes

- A substantial coding request typed in a Git repository, in an idle session with no
  active stage, is handled by the core: once the turn settles, `/mwp` opens a fresh
  session that carries an `mwp-stage` entry and sends `/mwp-begin --inherit`, which
  restores the primary model and thinking level and sends the kickoff. `/mwp <task>`
  and the `mwp_start` tool start a run explicitly.
- Each stage session gets only `read`, the stage's worker tool (`agy_worker` in
  Research, `implement_worker` in Execute), `mwp_handoff` and `mwp_control`. Every
  other tool is blocked before Execute; in Execute the primary's own `edit` and
  `write` are blocked outside the run directory. Reads are gated by stage.
- `mwp_handoff {markdown, outcome}` saves the stage artifact. When the turn settles,
  `/mwp-next --auto` applies the outcome: `advance` opens the next stage in a fresh
  session, `done` completes the run, `blocked` copies the handoff to
  `recovery-<n>.md` and restarts Research; after two recovery passes the run
  escalates and waits for `/mwp-override` and `/mwp-continue`.
- `mwp_control {action: jump|pause|resume|stop}` and the `/mwp-pause`,
  `/mwp-continue`, `/mwp-override`, `/mwp-next` commands steer the run.
  `/model-replacement-clear <role>` drops a saved replacement and `/mwp-workers`
  browses worker activity logs.
- `input` handlers run in a fixed order: the worker wait state is cleared on
  interactive input, then the availability handler, then the sessions handler; the
  first `handled` result stops the chain. `agent_settled` runs availability first,
  then the sessions handler.

## Ports

`ports/ports.go` is the whole harness contract:

| Interface | Used for |
|---|---|
| `UI` | `Notify`, `SetStatus`, `SetWidget` (nil clears), `Select` (the replacement picker; the only dialog), `Editor` (`/mwp-workers`), `HasUI`. |
| `Session` | `SessionID`, `Cwd`, `IsIdle`, `WaitForIdle`, custom entries, the last assistant stop reason, `AppendEntry`, `SendUserMessage` (with `deliverAs` and template expansion), `NewSession` with entries, a `Setup` callback bound to the new session id and an optional first message. |
| `Models` | current model, `Find`, `SetModel`, `SetThinking`, `APIKey`, `Available`, `Complete`. |
| `Tools` | all and active tool names, `SetActive`. |
| `Env` | agent directory, clock, id generator. |

The core meets Pi in two deliberate places only: this contract, which `rpc`
implements for the adapter, and the headless `pi` processes the workers spawn.
Tests use `ports/portstest`.

## Binary and RPC

Build once:

```bash
go build -o bin/snry-mwp ./cmd/snry-mwp
```

`snry-mwp serve` speaks NDJSON JSON-RPC 2.0 on stdin and stdout until EOF, one
frame per line, diagnostics on stderr. `snry-mwp describe` prints the five tools and
eight commands as JSON without needing an agent directory; the adapter runs it once
at load time to register them. `snry-mwp scout files|search|read '<json>'` runs one
scout tool in the current directory and prints the tool text; `adapters/pi/scout.ts`
shells out to it for the scout processes the core spawns.

The adapter finds the binary through `SNRY_MWP_BIN`, then `../../bin/snry-mwp`
relative to `adapters/pi/`, then `snry-mwp` on `PATH`.

### Methods

Constants live in `rpc/methods.go`.

Adapter → core, requests (`Server.Dispatch`):

| Method | Params → result |
|---|---|
| `init` | `{agentDir, piBinary?, scoutExtension?, ollamaExtension?}` → `{protocol: 1, version}`. Once per process; `agentDir` is required. The adapter sends `agentDir` and the path of its own `scout.ts`; `piBinary` defaults to `pi` and `ollamaExtension` to `<agentDir>/git/github.com/fgrehm/pi-ollama-cloud/index.ts`. |
| `describe` | → `{tools: [...], commands: [...]}` (5 tools, 8 commands). Requires `init`. |
| `event.session_start` | `{ctx}` → `null`. |
| `event.input` | `{ctx, text, source, hasImages}` → `{}`, `{action: "handled"}`, `{action: "transform", text}` or `{action: "handled", sendAfter: {text, opts}}`. The adapter sends `sendAfter` after the handler returns. |
| `event.tool_call` | `{ctx, toolName, input}` → `{}`, `{block: true, reason}` or `{input}`, which the adapter writes onto `event.input` in place. |
| `event.agent_end` | `{ctx, lastAssistant: {StopReason, ErrorMessage}}` → `null`. Only records a possible availability failure. |
| `event.agent_settled` | `{ctx, aborted}` → `null`. |
| `event.before_compact` | `{ctx, reason, customInstructions, previousSummary, transcript, modifiedPaths}` → `{cancel: true}` or `{cancel: false, summary, modelId, provider, usage}`. |
| `tool.execute` | `{ctx, tool, callId, params}` → `{text, details?, isError?, terminate?}`. |
| `command.run` | `{ctx, name, args}` → `null`. |
| `setup.run` | `{ctx, setupId, sessionId}` → `null`. Called by the adapter from inside Pi's `newSession` setup. |

Core → adapter, requests (`RemoteHost`):

| Group | Methods |
|---|---|
| UI | `ui.notify {level, message}`, `ui.setStatus {key, text}`, `ui.setWidget {key, lines}`, `ui.select {title, options}` → `{selected, ok}`, `ui.editor {title, content}`, `ui.hasUI` → `bool` |
| Session | `session.sessionId`, `session.cwd`, `session.isIdle`, `session.waitForIdle`, `session.customEntries {type}`, `session.lastAssistantStop`, `session.appendEntry {type, data}`, `session.sendUserMessage {text, opts}`, `session.newSession {entries, setupId?, send?}` → `{cancelled}` |
| Models | `models.current`, `models.find {provider, id}` → `{model, ok}`, `models.setModel {model}` → `bool`, `models.setThinking {level}`, `models.available`, `models.apiKey {provider}`, `models.complete {CompleteRequest fields}` → `CompleteResponse` |
| Tools | `tools.all`, `tools.active`, `tools.setActive {names}` |
| Env | `env.agentDir` → string, `env.now` → Unix milliseconds, `env.newId` → string |

Notifications and cancellation:

- Core → adapter `tool.update {ctx, callId, text}`: worker activity lines streamed
  during `tool.execute`; the adapter forwards them to the tool's `onUpdate`.
- Either side `$/cancel {id}`: cancels the pending inbound request with that id; the
  cancelled side answers `-32001` `"request cancelled"`, and a cancelled inbound
  request also cancels the host calls it is waiting on.

Error codes: `-32700` parse, `-32600` invalid request, `-32601` method not found,
`-32602` invalid params, `-32603` internal, `-32001` cancelled, `-32000` server error.

### Context tokens

The adapter mints a string token per in-flight Pi event, command or tool call and
sends it as `ctx` on every request to the core. The core keeps the token for the
whole request and copies it onto every host call it makes meanwhile, so the adapter
always resolves the right Pi `ExtensionContext` (`contextFor(params.ctx)`, falling
back to the latest context for an unknown token). Host calls made outside any
request carry the most recent in-flight token. `tool.update` carries the token of the
`tool.execute` it belongs to.

### `session.newSession` and `setup.run`

The core never opens a Pi session by itself. `startStage` calls
`Session.NewSession` with the `mwp-stage` entry, a `Setup` closure and the first
message `/mwp-begin --inherit`. Over RPC that becomes
`session.newSession {ctx, entries, setupId, send}`; the adapter calls Pi's
`newSession({setup, withSession})`, and inside `setup(session)`, after appending the
entries, it requests `setup.run {ctx, setupId, sessionId}`. The core then runs the
registered closure with the new session id, which writes `state.json` for that
session; an error propagates back to Pi. Each `setupId` is single-use.

### When the core is down

If `describe` fails or the core process exits, the adapter notifies once, blocks
`tool_call` in sessions that carry an `mwp-stage` entry, passes `input` through,
cancels compaction, and never respawns the core until Pi restarts or reloads.

## Install into a chosen directory

The three pieces can live anywhere; `bin/` and `adapters/pi/` only need to keep
their relative layout for the default binary lookup.

```bash
DEST=~/.local/share/snry-mwp
cd ~/snry-ai-logic
mkdir -p "$DEST/bin" "$DEST/adapters"
go build -o "$DEST/bin/snry-mwp" ./cmd/snry-mwp
cp -r adapters/pi "$DEST/adapters/pi"
```

- Binary: `$DEST/bin/snry-mwp`, found by the adapter as described above, or set
  `SNRY_MWP_BIN`.
- Adapter: `$DEST/adapters/pi` is a Pi package (`package.json` with a
  `pi.extensions` manifest). Pi loads it from a `packages` entry (`pi install
  "$DEST/adapters/pi"`) or from a directory `<agentDir>/extensions/snry-mwp-pi`
  that links to it.
- Contracts: the core reads `<agentDir>/workflows/mwp/stages/*/CONTEXT.md` (named in
  every kickoff) and `<agentDir>/workflows/mwp/workers/{discover,review}.md`
  (embedded in staged worker prompts). Copy this repo's `workflows/mwp/` there:
  `cp -r workflows/mwp/{CONTEXT.md,stages,workers} <agentDir>/workflows/mwp/`.

`<agentDir>` is Pi's agent directory (`PI_CODING_AGENT_DIR`, default `~/.pi/agent`),
passed by the adapter in `init`.

## Runtime state

Everything below is relative to `<agentDir>` and keeps the names and JSON formats of
the original extensions, so existing runs and overrides stay valid in both
directions.

| Path | Content |
|---|---|
| `workflows/mwp/runs/run-XXXXXX/` | `cwd.txt`, `task.md`, `prior.md` (follow-up runs), `overrides.md`, `recovery-<n>.md`, `state.json`, the transient `advance.lock` |
| `workflows/mwp/runs/run-XXXXXX/0N_stage/output/` | `research.md`, `scout.md` then `scout-<id>.md`, `design.md`, `plan.md`, `execution.md`, `review.md`, `implement-<id>.md`, and staged worker logs `scout-<ms>.log`, `review-<ms>.log`, `implement-<ms>.log` |
| `workflows/mwp/logs/` | `<timestamp>-review.log` and `<timestamp>-scout.log` for standalone worker calls |
| `mwp-<role>-replacement.json` | `{original, selected?, blocked?, blockedPool?, checkAfter}` for `primary`, `research`, `review`, `compaction` |
| `auth.json` | Read-only: symlinked into the temporary `pi-mwp-scout-*` and `pi-mwp-implement-*` agent directories the core creates for worker processes and removes afterwards |

`state.json` is `{sessionId, stage, completed?, paused?, recoveries?, escalated?,
outcome?, jump?, cancelled?}`, written compact with mode 0600 through a temporary
file and rename. Session entries `mwp-stage`, `mwp-stage-started` and
`mwp-worker-receipt` keep their shapes.

## Tests

```bash
go test ./...
```

The Go tests use temporary agent and project directories, the fake host, an
`httptest` quota server and a scripted runner, plus real `git` and `sh` where process
behavior matters. The `engine` tests copy the contracts from
`reference/pi-agent/workflows/mwp`, so `reference/` must be present. They need no
network, no `pi`, no `agy` and no provider credentials.

```bash
node adapters/pi/tests/smoke.mjs
```

Runs the real `pi` in RPC mode with a temporary agent directory and a fake local
provider: the normal flow (auto-start, stage gating, exactly two nudges, closed-session
warning) and the core-crash policy. Needs `pi` on `PATH` and a built binary.

```bash
python3 adapters/pi/tests/live.py
```

The live end-to-end test against real providers (`pi`, `agy`, Z.ai, Ollama Cloud,
OpenCode Go, Antigravity). It builds a temporary agent directory around this repo's
adapter, binary and contracts, and takes `<agentDir>/auth.json` and
`<agentDir>/git` (the `pi-ollama-cloud` extension) from `PI_CODING_AGENT_DIR` or
`~/.pi/agent`. `MWP_FINISH_AUDIT=1`, `MWP_TEST_RECOVERY=1`, `MWP_TEST_JUMP=1`,
`MWP_TEST_COMPACTION=1`, `MWP_TEST_FULL_FOLLOWUP=1` and `MWP_EXPECT_IMPLEMENTER`
select the scenarios. It was not run as part of the port.

## Cutover

Documented only. Nothing below has been performed; `~/.pi/agent` is untouched until
these steps are run by hand, with no MWP stage session open in any running Pi
(`grep -L '"completed"' ~/.pi/agent/workflows/mwp/runs/*/state.json` lists runs that
never completed; check that none of them is still active). Running Pi sessions keep
the old extensions loaded until they restart or `/reload`.

1. Re-diff the live sources against the snapshot. Each command must print nothing;
   if one does, port the change first and refresh `reference/` in its own commit.

   ```bash
   cd ~/snry-ai-logic
   diff -u reference/pi-agent/AGENTS.md ~/.pi/agent/AGENTS.md
   EX="--exclude=node_modules --exclude=dist --exclude=*.log --exclude=package-lock.json --exclude=pnpm-lock.yaml --exclude=bun.lockb --exclude=__pycache__"
   for name in mwp-sessions agy-worker model-availability dedicated-compaction; do
     diff -r $EX "reference/pi-agent/extensions/$name" ~/.pi/agent/extensions/"$name"
   done
   diff -r $EX --exclude=runs reference/pi-agent/workflows/mwp ~/.pi/agent/workflows/mwp
   ```

   All five diffs were empty when this document was written.

2. Disable the four extensions. They are auto-discovered directories; move them out
   of `~/.pi/agent/extensions/`:

   ```bash
   mkdir -p ~/.pi/agent/disabled-extensions
   for name in mwp-sessions agy-worker model-availability dedicated-compaction; do
     mv ~/.pi/agent/extensions/"$name" ~/.pi/agent/disabled-extensions/"$name"
   done
   ```

3. Install the adapter. Either link it as an extension directory, which is what
   `live.py` does:

   ```bash
   go build -o bin/snry-mwp ./cmd/snry-mwp
   ln -s ~/snry-ai-logic/adapters/pi ~/.pi/agent/extensions/snry-mwp-pi
   ```

   or declare it as a local package, which records it in `~/.pi/agent/settings.json`:

   ```bash
   pi install ~/snry-ai-logic/adapters/pi
   ```

   If the binary is not at `bin/snry-mwp` next to the adapter, export `SNRY_MWP_BIN`.

4. Copy the contracts. They are byte-identical to the snapshot, so this only makes
   the checkout the source; `runs/` stays in place, and `state.json`,
   `mwp-<role>-replacement.json` and the log locations are unchanged:

   ```bash
   cp -r ~/snry-ai-logic/workflows/mwp/{CONTEXT.md,stages,workers} ~/.pi/agent/workflows/mwp/
   ```

5. Verify. `go test ./...` and `node adapters/pi/tests/smoke.mjs` must pass; then
   start `pi`, confirm `/mwp-workers`, `/model-replacement-clear` and the other
   commands are listed, and run `python3 adapters/pi/tests/live.py` from this repo
   against real providers. `~/.pi/agent/workflows/mwp/tests/guardrails.mjs` no
   longer applies once the old extensions are gone.

## Rollback

```bash
rm ~/.pi/agent/extensions/snry-mwp-pi        # or: pi remove ~/snry-ai-logic/adapters/pi
for name in mwp-sessions agy-worker model-availability dedicated-compaction; do
  mv ~/.pi/agent/disabled-extensions/"$name" ~/.pi/agent/extensions/"$name"
done
```

The contracts need no restore when step 1 was clean. Runtime state is compatible in
both directions, so a run started under the adapter continues under the old
extensions after a restart, and the reverse.

## Constraints

- Never write to `~/.pi/agent`, `~/pbs-plus` or `reference/` from this repository.
- Go: tabs, no comments, standard library only, no `require` in `go.mod`.
- Do not change a policy, string, model id or timeout; the tests assert them
  byte-for-byte.
