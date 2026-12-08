# snry-ai-logic

Go core for the MWP workflow (Research → Design → Plan → Execute) that used to live in
four Pi extensions under `~/.pi/agent/extensions`. The orchestration, the model and
quota policy, the worker processes and the compaction policy are harness-independent
Go; Pi is one adapter, a thin TypeScript extension that talks to the core over
JSON-RPC.

Behavior is preserved exactly: the workflow is fully autonomous, the only operator
dialog is the model replacement picker, failed model requests are never retried
automatically, timeouts are not quota failures, and all user-visible strings, default
model ids, timeouts and file formats are unchanged. Model ids are no longer hardcoded:
they come from one configuration, `<agentDir>/mwp-models.json`, whose defaults are the
ids the original extensions used (see [Model configuration](#model-configuration)).

## Layout

| Path | Role |
|---|---|
| `ports/` | The harness boundary. `Host` aggregates `UI`, `Session`, `Models`, `Tools` and `Env`; shared types such as `ModelRef`, `Current`, `Marker`, `Entry`, `SendSpec`, `NewSessionSpec`, `CompleteRequest` and `CompleteResponse`. |
| `ports/portstest/` | In-memory fake host for tests, with scriptable `SelectFn`, `CompleteFn`, `FindFn`, `AvailableFn`, `APIKeyFn`, `NewSessionFn`, a settable idle flag, UI flag, cwd and model, and records of every call. |
| `workflow/` | Stage machine: stage names and folders, outcomes, `PlanTransition` (advance, finish, recover, escalate with `MaxRecoveries = 2`), `HandoffProblem`, `JumpProblem`, `BindStageWorker`, `ShouldStartWorkflow`, status and nudge texts. |
| `runstore/` | Run directory `runs/run-XXXXXX/`: `state.json` (0600, atomic), `advance.lock` (`O_EXCL`), notes (`prior.md`, `overrides.md`, `recovery-<n>.md`), handoffs (16 KiB cap), `Kickoff`, `StageReadProblem`, `StageMarker`, worker receipts, `ResearchInputs`. |
| `quota/` | Quota endpoints and parsing (`QuotaHeadroom`, 5% minimum), `SelectScout` with the quota-route order, `GeminiQuota` via `agy usage --json`, `RouteForProvider` (the three metered providers: `zai`, `ollama-cloud`, `opencode-go`). HTTP goes through the `Doer` interface. |
| `modelconfig/` | The single source of model ids: `Config` (`scouts`, `implementers`, the `antigravity` provider and tiers, `reviewer`, `compaction`, `preferences`), `Default()`, `Load(agentDir, models)`, `Validate()` and the alias and key helpers (`ScoutByAlias`, `TierByAlias`, `ModelAliases`, `ScoutKeys`, `AntigravityKey`, `IsAntigravity`). Standard library only; every other package takes the config from here. |
| `routing/` | `ImplementerPrompt`, `ProviderOf`, `PickImplementer` (the configured implementer chain in order: the Antigravity entry first when Gemini quota allows, then the rest). |
| `availability/` | Replacement policy: roles `primary`, `research`, `review`, `compaction`; `mwp-<role>-replacement.json`; `ChooseReplacement`, `ResolveModel`, failure classification, 2-minute cooldown, `ModelCandidates` with at most 16 extra candidates. |
| `worker/` | `Runner` (`ExecRunner` streams lines, SIGTERM then SIGKILL, honors `maxBuffer`), activity parsing for `pi --mode json` and `agy stream-json` events, the `mwp-workers` widget and activity logs, worker artifacts, citation verification, `ReviewDiff`, scout `files`/`search`/`read`, `AgyWorker`, `ImplementWorker`. Scouts and fallback implementers run the `pi` CLI headless with `adapters/pi/scout.ts` as their only extension; Antigravity runs through `agy`. |
| `compaction/` | `BeforeCompact`: automatic compaction is cancelled inside a stage session; a manual `/compact` is summarized by the configured dedicated compaction models (default `zai/glm-5.3-flash`, then `zai/glm-5.4`), never by the primary model. |
| `engine/` | Composes everything behind one `Engine`: event handlers (`OnSessionStart`, `OnInput`, `OnToolCall`, `OnAgentEnd`, `OnAgentSettled`, `OnBeforeCompact`), `Execute` for the five tools, `RunCommand` for the eight commands, and `Describe(models)` with the JSON Schemas and descriptions rendered from the model configuration. |
| `rpc/` | NDJSON JSON-RPC 2.0 `Conn`, the `Server` the adapter calls, and `RemoteHost`, which implements `ports.Host` by calling back into the adapter. `rpc/rpctest` is a Go fake adapter for tests. |
| `cmd/snry-mwp/` | The binary: `serve`, `describe [--agent-dir DIR]`, `scout files`, `scout search`, `scout read`, `router import`, `router refresh`, `install [target]`, `uninstall [target]`, `version`. |
| `install/` | The installer behind `install` and `uninstall`: the `Target` interface (`Name`, `Resolve`, `Plan`) and the registry in `registry.go`, the pi target in `pi.go`, the plan/apply/prune engine and the manifest in `install.go` and `manifest.go`, the default prefix in `env.go`. Harness-independent; pi is the only target. |
| `adapters/pi/` | The Pi adapter: `index.ts` (events, tools, commands, host callbacks; runs `snry-mwp describe --agent-dir <agentDir>` once at load), `scout.ts` (the three scout tools for spawned scout processes), `bin.ts` (binary lookup), `package.json`, tests. |
| `workflows/mwp/` | The stage contracts: `CONTEXT.md`, `stages/*/CONTEXT.md`, `workers/{discover,review}.md`. They name no models. |
| `assets.go` | The root package `snrymwp`: embeds `workflows/mwp/` and the four `adapters/pi/` files so `install` needs no checkout. |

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

Build once (`task build` does the same and stamps `version` with `git describe`):

```bash
go build -o bin/snry-mwp ./cmd/snry-mwp
```

`snry-mwp serve` speaks NDJSON JSON-RPC 2.0 on stdin and stdout until EOF, one
frame per line, diagnostics on stderr. `snry-mwp describe [--agent-dir DIR]` prints
the five tools and eight commands as JSON, for the models in `DIR/mwp-models.json`
or for the default models without the flag; the adapter runs it once at load time,
with Pi's agent directory, to register them. An invalid file prints the reason to
stderr and exits 1, and any other argument is a usage error. `snry-mwp
scout files|search|read '<json>'` runs one scout tool in the current directory and
prints the tool text; `adapters/pi/scout.ts` shells out to it for the scout
processes the core spawns. `snry-mwp router refresh --agent-dir DIR [--site URL |
--url URL [--categories-url URL]]` reads the leaderboard page (default
`https://livebench.ai/`), takes the newest release listed in its script, downloads
`data/<release>/table.csv` and `categories.json` (falling back to older releases
when a table is missing), averages the columns into the category scores the router
ranks on (`long_agentic`, `reasoning`, `coding`, `browser`, `data_analysis`,
`research`, `design`), and writes `DIR/mwp-livebench.json`; `--url` fetches one
explicit table instead. `router
import --agent-dir DIR --csv FILE [--categories FILE] [--release DATE]` does the
same from local files. Both keep the `prices` already in the snapshot and exit 1
without writing on bad input.

The adapter finds the binary through `SNRY_MWP_BIN`, then `../../bin/snry-mwp`
relative to the real path of `adapters/pi/bin.ts` (so the extension directory may
be a symlink, as `snry-mwp install` makes it), then relative to its imported URL,
then `snry-mwp` on `PATH`.

### Methods

Constants live in `rpc/methods.go`.

Adapter → core, requests (`Server.Dispatch`):

| Method | Params → result |
|---|---|
| `init` | `{agentDir, piBinary?, scoutExtension?, ollamaExtension?, models?}` → `{protocol: 1, version}`. Once per process; `agentDir` is required. The adapter sends `agentDir` and the path of its own `scout.ts`; `piBinary` defaults to `pi` and `ollamaExtension` to `<agentDir>/git/github.com/fgrehm/pi-ollama-cloud/index.ts`. `models` is an optional `mwp-models.json` object applied on top of the file; the adapter does not send it. An invalid `models` or `mwp-models.json` returns `-32602` and leaves the server uninitialised. |
| `describe` | → `{tools: [...], commands: [...]}` (5 tools, 8 commands) for the models `init` resolved. Requires `init`. |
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
| Models | `models.current`, `models.find {provider, id}` → `{model, ok}`, `models.setModel {model}` → `bool`, `models.setThinking {level}`, `models.available`, `models.apiKey {provider}`, `models.complete {CompleteRequest fields}` → `CompleteResponse`, `models.classify {model, state, questions}` → `{answers, stopReason, errorMessage}` |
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

If `describe` fails (for example on an invalid `mwp-models.json`; the notice carries
the reason) or the core process exits, the adapter notifies once, blocks
`tool_call` in sessions that carry an `mwp-stage` entry, passes `input` through,
cancels compaction, and never respawns the core until Pi restarts or reloads.

## Installation

`snry-mwp install` copies the running binary and the embedded Pi adapter into a
prefix, links the adapter into Pi's agent directory as the `snry-mwp-pi` extension and
copies the workflow contracts there. It records what it wrote in
`<prefix>/manifest.json`, so running it again upgrades in place and `snry-mwp
uninstall` removes exactly that, keeping `runs/` and `mwp-models.json`.

From a release archive (linux and darwin, amd64 and arm64):

```bash
tar -xzf snry-mwp_<version>_linux_amd64.tar.gz
./snry-mwp install
```

With Go installed:

```bash
go install github.com/sonroyaalmerol/snry-ai-logic/cmd/snry-mwp@latest
snry-mwp install
```

From a checkout (needs [Task](https://taskfile.dev), or build by hand):

```bash
task install
go build -o bin/snry-mwp ./cmd/snry-mwp && bin/snry-mwp install
```

The command takes at most one target, `pi` by default, and these flags. A usage error
or an unknown target exits 2; a conflict or a failed action exits 1.

| Flag | Effect |
|---|---|
| `--prefix DIR` | Where the binary and the adapter live. Default `$XDG_DATA_HOME/snry-mwp`, else `~/.local/share/snry-mwp`. |
| `--agent-dir DIR` | Pi's agent directory, which the adapter passes in `init` and to `describe --agent-dir`. Default `$PI_CODING_AGENT_DIR`, else `~/.pi/agent`. |
| `--force` | Replace an `extensions/snry-mwp-pi` link that points elsewhere, or a directory holding nothing but adapter files. A directory with other files is never touched. |
| `--dry-run` | Print the actions without writing anything or touching the manifest. |
| `--write-models` | Seed `<agentDir>/mwp-models.json` with the defaults when it is absent. An existing file is kept. |

Resulting layout:

```
<prefix>/bin/snry-mwp
<prefix>/adapters/pi/{index.ts,scout.ts,bin.ts,package.json}
<prefix>/manifest.json
<agentDir>/extensions/snry-mwp-pi -> <prefix>/adapters/pi
<agentDir>/workflows/mwp/{CONTEXT.md,stages/*/CONTEXT.md,workers/{discover,review}.md}
```

Pi discovers the extension through the link (an `extensions/*/package.json` with a
`pi.extensions` field) and the adapter finds the binary through the resolved link;
`SNRY_MWP_BIN` still overrides the lookup. Models are optional: without
`<agentDir>/mwp-models.json` the defaults apply, see
[Model configuration](#model-configuration). To run straight from a checkout instead,
see [Manual installation](#manual-installation).

### Upgrading

Run `install` again with the same prefix, then restart Pi or `/reload`. The binary,
the adapter and the contracts are overwritten, and a contract that a newer release no
longer ships is pruned; preview with `--dry-run`. An extension link made by hand to a
checkout conflicts with `install`; pass `--force` to relink it into the prefix.

### Uninstalling

`snry-mwp uninstall [target]` takes `--prefix`, `--agent-dir` and `--dry-run`. It
removes the link, the contracts, the adapter, the binary and the prefix once no other
target is recorded. It keeps `<agentDir>/workflows/mwp/runs/` and
`<agentDir>/mwp-models.json`.

### Targets

A target is a harness. It implements `install.Target` (`install/registry.go`):
`Name`; `Resolve`, which derives the harness's agent directory from `Env`; and
`Plan`, which lists the files and links to write. `Targets()` is the registry; pi
(`install/pi.go`) is its only entry. Adding a harness is a new file in `install/`
plus an entry in `Targets()`: the prefix, the manifest, the pruning and the
`install`/`uninstall` commands are shared.

## Model configuration

No model id is hardcoded outside `modelconfig.Default()`. The engine, the workers,
compaction, availability and the `describe` schemas all read one
`modelconfig.Config`, resolved in this order. Each layer replaces whole top-level
keys of the layer below it; nothing is merged inside arrays or objects.

1. The defaults (`modelconfig.Default()`), the models the original extensions
   hardcoded.
2. `<agentDir>/mwp-models.json`, when it exists. A missing file is not an error; any
   other read error is.
3. The `models` object of the `init` params, when the caller sends one. The Pi adapter
   does not.

The adapter runs `snry-mwp describe --agent-dir <agentDir>` at load time and the core
runs the same resolution in `init`, so the registered tool schema (the `agy_worker`
`model` enum and its descriptions) and the runtime follow the same file. The file is
the operator-facing source; `init.models` is for embedding and tests. If both are
used and differ, the schema `describe` printed and the runtime disagree.

The defaults, which show every key of the file (all optional):

```json
{
  "scouts": [
    {"alias": "glm", "model": "zai/glm-5.3-flash", "providerLabel": "Z.ai", "label": "GLM Flash"},
    {"alias": "mimo", "model": "ollama-cloud/mimo-v2.6-flash", "providerLabel": "Ollama"},
    {"alias": "go", "model": "opencode-go/mimo-v2.6-flash", "providerLabel": "OpenCode Go"}
  ],
  "implementers": [
    "antigravity/gemini-4-carbon-medium",
    "zai/glm-5.4",
    "ollama-cloud/kimi-k2.7-code",
    "opencode-go/deepseek-v4.1-flash"
  ],
  "antigravity": {
    "provider": "antigravity",
    "tiers": [
      {"alias": "hydrogen", "model": "gemini-4-hydrogen-low"},
      {"alias": "carbon", "model": "gemini-4-carbon-medium"}
    ]
  },
  "reviewer": {"model": "zai/glm-5.4", "providerLabel": "Z.ai", "label": "GLM-5.4"},
  "compaction": {"original": "zai/glm-5.3-flash", "alternate": "zai/glm-5.4", "providerLabel": "Z.ai", "label": "GLM-5.3-Flash"},
  "preferences": [
    "zai/glm-5.3-flash",
    "zai/glm-5.4",
    "ollama-cloud/mimo-v2.6-flash",
    "opencode-go/mimo-v2.6-flash"
  ]
}
```

| Key | Drives |
|---|---|
| `scouts` | The discovery chain of `agy_worker`, in order. `scouts[0]` is used when no `model` is requested. Each `alias` is a `model` value and each `model` the `pi --model` the scout process runs. `providerLabel` and `label` only render prose (tool description, parameter description, picker); without them the key is shown. |
| `implementers` | The chain `implement_worker` picks from by quota, in order. An entry whose provider equals `antigravity.provider` runs through `agy` after the Gemini quota check; the others run headless `pi`. |
| `antigravity` | The review tiers. `tiers[0]` is the default review tier, each `alias` is a `model` value, and the tier's `model` is passed as `agy --model`. `<provider>/<model>` is the key the replacement policy records for a tier. |
| `reviewer` | The non-Antigravity reviewer: the picker option for a scoped tracked diff and the fallback when an Antigravity review fails on quota. |
| `compaction` | The dedicated models for a manual `/compact`. `original` is preferred; when its quota is depleted or its request fails on quota, the picker offers `alternate` and `Wait`. |
| `preferences` | The order in which the primary-model picker lists preferred replacements. May be empty. |

The `agy_worker` `model` enum is the tier aliases followed by the scout aliases, by
default `hydrogen, carbon, glm, mimo, go`.

Validation runs after all layers and is fatal:

- `scouts`, `implementers` and `antigravity.tiers` must not be empty, and
  `antigravity.provider` must be set.
- Every key in `scouts[].model`, `implementers`, `reviewer.model`,
  `compaction.original`, `compaction.alternate` and `preferences` is `provider/id`
  with both parts non-empty. A tier's `model` is a bare id without `/`.
- Aliases match `^[a-z0-9][a-z0-9-]*$` and are unique across tiers and scouts.
- Unknown fields at any level, malformed JSON and trailing data are rejected.

Errors: `init` answers `-32602` with the reason (`mwp-models.json: …` for the file,
`models: …` for the override) and stays uninitialised; `describe` prints the reason
and exits 1, and the adapter then reports the core as stopped with that reason.
Nothing falls back to the defaults silently.

Quota meters belong to providers, not models: `quota.RouteForProvider` knows `zai`,
`ollama-cloud` and `opencode-go`. A model on any other provider passes validation,
and needs a credential and a Pi registry entry like any other, but its quota is
reported as unknown. Only the primary-model picker offers models with unknown quota;
discovery, implementing, reviewing and compaction dispatch only on a ready quota, so
such a model is never selected for them.

### Routing with a decision model

The optional `router` block names a `decider`: by default a chat model asked for a
one-line JSON verdict through `models.complete`. Pi's decision models do not chat, so
one of them, such as Cloudflare's Clef Flash, needs `deciderMode` `classify`; the
core then asks typed `choice` and `bool` questions through `models.classify` and
reads the probabilities:

```json
{"router": {"decider": "cloudflare-workers-ai/@cf/cloudflare/clef-flash", "deciderMode": "classify"}}
```

`enabled` and `primary.enabled` turn the worker and per-prompt routing on as with any
decider. Pi lists the model only when its provider has credentials:
`CLOUDFLARE_API_KEY` and `CLOUDFLARE_ACCOUNT_ID` in Pi's environment, or the
credential's `env` object in `~/.pi/agent/auth.json`. Without them the decider is not
ready and the router keeps the configured order and the stage priors. Never put a
token value in `mwp-models.json` or this repository. Clef Flash scores new requests
0.14–0.68 as follow-ups, so in classify mode `primary.followup` defaults to `0.85`
(an explicit value wins); one verdict takes ~0.4 s and ~270 input tokens (~$0.00001
at $0.038 per M input tokens) within the model's 24576-token context window.

## Runtime state

Everything below is relative to `<agentDir>`. Except for the new `mwp-models.json`,
it keeps the names and JSON formats of the original extensions, so existing runs
and overrides stay valid in both directions.

| Path | Content |
|---|---|
| `workflows/mwp/runs/run-XXXXXX/` | `cwd.txt`, `task.md`, `prior.md` (follow-up runs), `overrides.md`, `recovery-<n>.md`, `state.json`, the transient `advance.lock` |
| `workflows/mwp/runs/run-XXXXXX/0N_stage/output/` | `research.md`, `scout.md` then `scout-<id>.md`, `design.md`, `plan.md`, `execution.md`, `review.md`, `implement-<id>.md`, and staged worker logs `scout-<ms>.log`, `review-<ms>.log`, `implement-<ms>.log` |
| `workflows/mwp/logs/` | `<timestamp>-review.log` and `<timestamp>-scout.log` for standalone worker calls |
| `mwp-<role>-replacement.json` | `{original, selected?, blocked?, blockedPool?, checkAfter}` for `primary`, `research`, `review`, `compaction` |
| `mwp-models.json` | New and optional: the model configuration (`scouts`, `implementers`, `antigravity`, `reviewer`, `compaction`, `preferences`); see [Model configuration](#model-configuration). |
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
behavior matters. The `engine` tests copy the contracts from `workflows/mwp`. Custom model configurations are covered by the tests in `modelconfig`,
`routing`, `compaction`, `workflow`, `worker`, `engine`, `rpc`, `cmd/snry-mwp` and
`install`. They need no network, no `pi`, no `agy` and no provider credentials.

```bash
node adapters/pi/tests/smoke.mjs
```

Runs the real `pi` in RPC mode with a temporary agent directory and a fake local
provider: the normal flow (auto-start, stage gating, exactly two nudges, closed-session
warning) and the core-crash policy. Needs `pi` on `PATH` and a binary built from
this checkout: the adapter passes `--agent-dir` to `describe`, which older builds
reject.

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

## Manual installation

Without `snry-mwp install`, link the adapter from this checkout and copy the
contracts (the same files `install` embeds):

```bash
go build -o bin/snry-mwp ./cmd/snry-mwp
ln -s ~/snry-ai-logic/adapters/pi ~/.pi/agent/extensions/snry-mwp-pi
cp -r ~/snry-ai-logic/workflows/mwp/{CONTEXT.md,stages,workers} ~/.pi/agent/workflows/mwp/
```

`pi install ~/snry-ai-logic/adapters/pi` works as well and records the package in
`~/.pi/agent/settings.json`. To keep the checkout out of Pi's path, copy the pieces
into any directory instead, keeping `bin/` next to `adapters/pi/` for the default
binary lookup, and link the copy:

```bash
DEST=~/.local/share/snry-mwp
mkdir -p "$DEST/bin" "$DEST/adapters"
cp bin/snry-mwp "$DEST/bin/"
cp -r adapters/pi "$DEST/adapters/pi"
ln -s "$DEST/adapters/pi" ~/.pi/agent/extensions/snry-mwp-pi
cp -r workflows/mwp/{CONTEXT.md,stages,workers} ~/.pi/agent/workflows/mwp/
```

If the binary is not at `bin/snry-mwp` next to the adapter, export `SNRY_MWP_BIN`.
Write `~/.pi/agent/mwp-models.json` only to change the default models. After changing
the contracts here, copy them again; running Pi sessions pick up adapter changes on
restart or `/reload`. A manual link is not recorded in the manifest: `snry-mwp
install --force` replaces it with a link into the prefix, and a manual installation
is removed by hand (see [Rollback](#rollback)).

## Rollback

`snry-mwp uninstall` removes what `install` recorded: the link, the contracts, the
binary and the prefix, keeping `runs/` and `mwp-models.json`. A manual installation
is undone by hand:

```bash
rm ~/.pi/agent/extensions/snry-mwp-pi        # or: pi remove ~/snry-ai-logic/adapters/pi
for name in mwp-sessions agy-worker model-availability dedicated-compaction; do
  mv ~/.pi/agent/disabled-extensions/"$name" ~/.pi/agent/extensions/"$name"
done
```

The old extensions are kept in `~/.pi/agent/disabled-extensions`. They ignore
`mwp-models.json` and keep their hardcoded models. Runtime state is compatible in
both directions, so a run started under the adapter continues under the old
extensions after a restart, and the reverse.

## Constraints

- Never write to `~/.pi/agent` or `~/pbs-plus` from this repository.
- Go: tabs, no comments, standard library only, no `require` in `go.mod`.
- Do not change a policy, string, default model id or timeout; the tests assert them
  byte-for-byte. Model ids live in `modelconfig.Default()` only: everywhere else,
  including tool descriptions, schemas and the workflow contracts, reads the
  configuration or names no model.
