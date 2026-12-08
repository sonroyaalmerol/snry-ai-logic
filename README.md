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
`<agentDir>/mwp-models.json` only sets role preferences; each top-level key you set
replaces the default (no preferences, so a role uses every listed model in the
harness's order).

| Key | Purpose |
|---|---|
| `scouts` | Discovery models for `agy_worker`, in order. |
| `implementers` | Models `implement_worker` picks from, in order. |
| `antigravity` | Antigravity model ids (bare, as `agy models` prints them) preferred for review. |
| `reviewer` | Non-Antigravity reviewer and quota fallback, as `provider/id`. |
| `compaction` | Models for a manual `/compact`. |
| `preferences` | Order of suggested replacements for the primary model. |
| `router` | Optional model routing with a decision model. |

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
