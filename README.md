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

Run `install` again with the same flags (or `task install` from a checkout), then
restart Pi or run `/reload`. Use `--force` if the extension link was made by hand.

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
| `maxTokens` | Output token caps for Pi workers, keyed by exact `provider/id` (e.g. `{"provider/model": 8192}`). Use a positive limit accepted by the endpoint when its catalog advertises too many tokens. A workflow override replaces the whole map. |
| `excludeProviders` | Providers never used for any role, primary suggestion or compaction (bare provider names; `antigravity` excludes agy models). The router decider is exempt. |
| `router` | Optional model routing with a decision model. |
| `presets` | Ordered overrides for primary model behavior (below). |

Model ids are `provider/id`, except `antigravity` entries, which are bare agy model
ids. Role lists and `router.workerCandidates` also accept `*` globs (such as
`ollama-cloud/*`), which expand to every matching inventory model in inventory order
without duplicates. A preference or glob no harness lists is ignored and reported in a
`config: not in inventory (ignored): …` note, never substituted; when a configured
chain omits an available quota provider altogether, a
`config: no <provider> models in <role> chain` note reports the gap.
Unknown fields and invalid values are rejected; check a
file with `snry-mwp describe --agent-dir DIR`, which exits 1 on errors.

Routing example:

```json
{"excludeProviders": ["cloudflare-workers-ai"], "router": {"enabled": true, "decider": "cloudflare-workers-ai/@cf/cloudflare/clef-flash", "deciderMode": "classify"}}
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

### Router model rules

The router classifies each model id into a family, an open-weight flag and a tier
(`light`, `standard`, `frontier`) from the id alone: Pi exposes only cost and context
window, quota providers use shadow prices, and the LiveBench parser keeps numerical
scores without license or organization metadata. A quota provider's shadow price is
scaled by the model's list price relative to the median listed quota candidate, taken
from the model itself or, when its provider lists it free (e.g. `ollama-cloud`), from
the same model id on another provider, so premium models burn quota at a higher
cost. Known proprietary families are
`claude`, `gpt`, the `o[134]` series, `gemini`, `grok`, `mistral-large` (except
`mistral-large-4`)/`mistral-medium`/`magistral-medium`/`codestral`, proprietary `qwen`
(`qwen-max`, `qwen*-max`, `qwen-plus`, `qwen-turbo`), `muse` (`muse-spark`, `muse-*`
other than `muse-*-open`), `command`, `sonar`, `nova` and `reka`; known open families
include `gpt-oss`, open `qwen`/`qwq`, `longcat`, `step`/`stepfun`, `hunyuan`,
`muse-*-open`, `kimi`, `glm`, `deepseek`, `minimax`, `mimo`, `llama`, `gemma` and the
open Mistral models (including `mistral-large-4`). Unknown ids are treated as open and
standard tier. A model is `light` when its id
has a whole token `mini`, `nano`, `flash`, `haiku`, `lite`, `small`, `tiny`, `air` or
`fast`, or its largest parameter token (`8b`, `20b`) is at most 32b.

Providers listed in `openWeightProviders` (default `opencode-go` and `ollama-cloud`) only
serve open-weight models. Known proprietary models behind them are excluded before
ranking and reported in a `router: ineligible` note, while an explicitly requested
model bypasses the check. Unknown families on open-weight-only providers are allowed by
default and listed in a
`router: unclassified family on open-weight-only provider (allowed): …` note;
`unknownFamilies` maps `provider/id` globs to `allow` or `deny` (longest glob wins) so
you can block unclassified ids per provider without waiting for a table update. Set
`openWeightProviders` to `[]` to disable the rule.
`modelClasses` maps `provider/id` globs to `open` or `proprietary` and overrides the
family classification; when several globs match, the longest wins.

`tiers` maps globs to a tier and wins over the id heuristics, longest glob first.
`maxTier` caps a stage: `execute` and `discover` default to `standard`, other stages are
uncapped. The cap is soft: when nothing within the ceiling passes the stage's quality
floor, the router allows higher tiers and says so in a note. Above-ceiling models stay as
fallbacks after the ranked ones; ineligible models are never fallbacks.

Each retry of a stage raises the quality floor by `retryFloorStep` (default 0.15, capped
at 0.9) and lifts the ceiling one tier, up to `frontier`.

To rank quality, the router resolves an id to a LiveBench entry by trying the configured
alias, the id after the first and last `/`, a case-insensitive match, the name without a
`:tag`, without a date suffix (`-20251103`, `-2025-11-03`) and without `-latest`,
`-preview` or `-highspeed`. When a snapshot is loaded, candidate order is: ranked known
models, other known models (such as above-ceiling or below-floor entries) in configured
order, demoted known models, and finally unscored models (those missing from LiveBench,
noted under `router: unscored (not in LiveBench; tried last): …`, with demoted unscored
models last). `unscored` defaults to `"fallback"` so an incomplete snapshot cannot
exhaust a chain; set `unscored` to `"drop"` to omit unscored models whenever at least
one scored candidate remains. Without a usable snapshot, configured order is kept ahead
of demoted models.

After an implementer quota failure, the whole provider is skipped for the rest of the
session and its remaining candidates are reported in a
`router: skipped this session after a quota failure (<provider>): …` note rather than
appearing in the candidate or not-ready listings. Overload responses are retried up to
twice with a short backoff when no edits were made. Persistent overloads and
deterministic model rejections skip that model and immediately try the next eligible
implementer; the final failure lists every model tried and its error.

Keep `decider` and any classifier cheap and explicit: a small `classify`-mode model is
enough, frontier models are reserved for the roles that need them.

```json
{"router": {
  "enabled": true,
  "decider": "cloudflare-workers-ai/@cf/cloudflare/clef-flash",
  "deciderMode": "classify",
  "unscored": "fallback",
  "openWeightProviders": ["opencode-go", "ollama-cloud"],
  "unknownFamilies": {"opencode-go/*": "deny"},
  "modelClasses": {"opencode-go/big-*": "proprietary"},
  "tiers": {"openai-codex/*": "standard", "openai-codex/gpt-6.2-*": "frontier"},
  "maxTier": {"execute": "standard", "discover": "standard", "default": "frontier"},
  "workerCandidates": ["opencode-go/*", "ollama-cloud/*"]
}}
```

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

## Remote scouting

Discovery scouts can inspect operator-defined remote hosts over SSH with `scout_remote`
and operator-defined Kubernetes contexts with `scout_kube`. Targets are never supplied
by the model: the operator lists them in a JSON file. Call `scout_remote` with
`{"op":"targets"}` to see the allowed SSH and kube target names.

The targets file is read from the first existing path:

1. `<agentDir>/mwp-targets.json`, where `agentDir` is the Pi agent directory
   (`SNRY_MWP_AGENT_DIR`, else `~/.pi/agent`).
2. `$XDG_CONFIG_HOME/snry-mwp/targets.json`, else `~/.config/snry-mwp/targets.json`.

It must be a regular file owned by the current user, not a symlink, and not writable
by group or others (`0600` is recommended). A missing file means no remote targets are
configured, and both tools refuse to run.

```json
{
  "ssh": {
    "prod": {
      "host": "deploy.example.com",
      "user": "deploy",
      "port": 22,
      "description": "Production web host",
      "password_cmd": ["pass", "show", "deploy/prod-ssh"],
      "sudo": "password",
      "sudo_password_cmd": ["pass", "show", "deploy/prod-sudo"],
      "persist": "10m"
    }
  },
  "kube": {
    "prod": {
      "context": "prod-cluster",
      "kubeconfig": "~/.kube/config",
      "namespaces": ["app", "ops"],
      "description": "Read-only production context"
    }
  }
}
```

`password_cmd` and `sudo_password_cmd` are argument lists, not shell strings. They run
with the operator's environment, must print the password on stdout, and should not
log it. Examples:

```json
"password_cmd": ["pass", "show", "deploy/prod-ssh"]
"password_cmd": ["secret-tool", "lookup", "service", "ssh", "user", "deploy"]
"sudo_password_cmd": ["ksshaskpass"]
```

SSH password authentication requires OpenSSH 8.4 or newer and an askpass helper that
snry-mwp provides; older clients fail closed. Host keys are strictly checked, so run
`ssh <host>` once yourself to trust a new host key before a scout uses it. Set
`persist` (for example `"10m"`) to reuse a ControlMaster connection; otherwise every
call connects again. One `password_cmd` run happens per call.

Sudo modes are `none` (default), `nopasswd` (runs `sudo -n`) and `password` (runs
`sudo -k -S` and sends the password from `sudo_password_cmd` on stdin). Ask for sudo
only when a task needs it.

Kubernetes access is read-only: `get`, `describe`, `logs`, `top`, `events`,
`api-resources`, `explain`, `version` and `auth can-i`. Commands run against the
configured context and, when the target lists namespaces, only those namespaces are
allowed. Secret resources allow only `get` without YAML or JSON output, or
`describe`. Prefer a dedicated context backed by a read-only ServiceAccount rather
than a cluster-admin kubeconfig.

Risks: the path deny-list is lexical, so a remote symlink can still point at a denied
path; persisted ControlMaster sockets stay under the runtime directory for their
`ControlPersist` window; probe and log output can contain live secrets or credentials
that were never fetched by `password_cmd` (for example in `ps` or application logs);
and agy-CLI scouts do not get these tools. Treat all remote output as untrusted data,
summarize it, and never quote secrets.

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
