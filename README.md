# snry-mwp

The Go core of the MWP workflow (Research → Design → Plan → Execute) for Pi.
Pi loads it through a small TypeScript adapter, the `snry-mwp-pi` extension.

## Install

From a release archive (linux and darwin, amd64 and arm64):

```bash
tar -xzf snry-mwp_<version>_<os>_<arch>.tar.gz
./snry-mwp install
```

With Go:

```bash
go install github.com/sonroyaalmerol/snry-ai-logic/cmd/snry-mwp@latest
snry-mwp install
```

From a checkout, with [Task](https://taskfile.dev):

```bash
task install
```

`install` copies the binary and the adapter into a prefix, links the adapter into
Pi's agent directory as `extensions/snry-mwp-pi` and copies the workflow contracts to
`<agentDir>/workflows/mwp/`. Then restart Pi or run `/reload`.

| Flag | Effect |
|---|---|
| `--prefix DIR` | Install location. Default `$XDG_DATA_HOME/snry-mwp`, else `~/.local/share/snry-mwp`. |
| `--agent-dir DIR` | Pi's agent directory. Default `$PI_CODING_AGENT_DIR`, else `~/.pi/agent`. |
| `--force` | Replace an existing `snry-mwp-pi` link that points elsewhere. |
| `--dry-run` | Print the actions without writing. |

Set `SNRY_MWP_BIN` to make the adapter use a different binary.

## Upgrade

Run `install` again with the same flags, then `/reload`. Use `--force` if the
extension link was made by hand.

## Uninstall

```bash
snry-mwp uninstall [--prefix DIR] [--agent-dir DIR] [--dry-run]
```

This removes the link, the contracts, the binary and the prefix. It keeps
`<agentDir>/workflows/mwp/runs/` and `<agentDir>/mwp-models.json`.

## Usage

In Pi:

- `/mwp <task>` starts a workflow in a fresh Research session.
- `/mwp-pause` and `/mwp-continue` stop and resume the autonomous workflow.
- `/mwp-override <instruction>` adds an instruction for the current and later stages.
- `/mwp-workers` browses worker activity logs. `/model-replacement-clear` clears a model replacement.

Runs are stored in `<agentDir>/workflows/mwp/runs/`.

## Configuration

The models come from what the harnesses list: Pi's available models and the models
the agy CLI runs (`agy models`). There is no separate model list. The optional
`<agentDir>/mwp-models.json` configures role preferences, routing and primary model
presets. Without role preferences, a role uses every listed model in the harness's order.

| Key | Purpose |
|---|---|
| `scouts` | Discovery models for `agy_worker`, in order. |
| `implementers` | Models `implement_worker` picks from, in order. |
| `antigravity` | Antigravity model ids (bare, as `agy models` prints them) preferred for review. |
| `reviewer` | Non-Antigravity reviewer and quota fallback, as `provider/id`. |
| `compaction` | Models for a manual `/compact`. |
| `preferences` | Order of suggested replacements for the primary model. |
| `router` | Optional model routing with a decision model. |
| `presets` | Ordered overrides for primary model behavior (below). |

Model ids are `provider/id`, except `antigravity` entries, which are bare agy model
ids. A preference no harness lists is reported as stale, never substituted.
Unknown fields and invalid values are rejected; check a
file with `snry-mwp describe --agent-dir DIR`, which exits 1 on errors.

Routing example:

```json
{"router": {"enabled": true, "decider": "cloudflare-workers-ai/@cf/cloudflare/clef-flash", "deciderMode": "classify"}}
```

`deciderMode` is `complete` (default, a chat model) or `classify` (a decision model).
Whenever a decider is configured, it also chooses the best-value reviewer among the listed review
models (Antigravity and Pi), by LiveBench quality against cost, whether or not `enabled` is true.
When `router.primary.enabled` is true, the decider checks every interactive prompt. It
skips only slash commands, extension messages, prompts with images, prompts over 16 KiB,
prompts sent while the agent is busy or a workflow start is queued, and prompts in a
stopped workflow session. A repeated prompt reuses its cached verdict.
Update the router's LiveBench data with:

```bash
snry-mwp router refresh --agent-dir ~/.pi/agent
```

Provider credentials stay in Pi's environment or `auth.json`. Never put them in
`mwp-models.json`.

### Primary model presets

Presets tune the workflow for the primary model without changing the model or tool schemas.
Claude and unknown models keep the original kickoff, strict enum parsing and two Pi
reminders for a stage turn that ends without a handoff. Other builtin families add
kickoff instructions, use a tool-call reminder up to three times and accept enum variations.

| Name | Match patterns |
|---|---|
| `claude` | `anthropic/*`, `*claude*` |
| `deepseek` | `deepseek/*`, `*deepseek*` |
| `openai` | `openai/*`, `*/gpt-*`, `*/o1*`, `*/o3*`, `*/o4*` |
| `google` | `google/*`, `*gemini*` |
| `openweights` | `*qwen*`, `*kimi*`, `*moonshot*`, `*glm*`, `*zhipu*` |

Matching uses the entire `provider/id`, case-insensitively; `*` can span `/`.
The first matching user preset wins, followed by unshadowed builtins in table order.
If there is no match or no model, the fallback is `claude`. A unique, non-empty
`name` shadows a builtin of the same name everywhere, including the fallback. Only
its match patterns are inherited if `match` is omitted or empty; other fields are
replaced, not merged. New names require at least one non-empty match pattern. A
configuration override replaces the whole user preset list.

For example, to use the same instructions for every model and recognize requests
such as “harden the auth middleware against replay”:

```json
{
  "presets": [{
    "name": "local",
    "match": ["*"],
    "kickoffExtra": ["Call mwp_handoff to finish this stage."],
    "nudge": "Continue {stage} with a tool call.",
    "maxNudges": 3,
    "lenientArgs": true,
    "intentVerbs": ["harden"]
  }]
}
```

`kickoffExtra` appends nonblank lines (≤1000 bytes each, ≤4096 bytes total).
`nudge` (≤1000 bytes) substitutes the stage label for `{stage}`. `maxNudges` is
0–5 (default 2); zero warns immediately. `lenientArgs` ignores case, outer whitespace
and one matching pair of quotes or backticks on stage, action and outcome values
that reach the engine. Outcomes must still be `advance`, `done` or `blocked`.
`intentVerbs` adds leading action verbs to the workflow-start heuristic; each must
match `^[a-z][a-z-]{1,30}$`. Builtins add none.

In Pi, separating reasoning (`reasoning_content` or `<think>`) from visible text
and interpreting native tool calls are provider responsibilities. snry-mwp does
not strip reasoning or execute tool calls written as text.

## Development

```bash
go vet ./...
go test -race ./...
task build                          # bin/snry-mwp
node adapters/pi/tests/smoke.mjs    # needs pi on PATH
```

## Release

Push a `vX.Y.Z` tag. The release workflow runs the tests and publishes the archives
and `checksums.txt` with GoReleaser. Preview locally with `task release:snapshot`.
