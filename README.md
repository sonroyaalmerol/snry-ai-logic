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
| `--write-models` | Write the default `mwp-models.json` if it does not exist. |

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

Models come from `<agentDir>/mwp-models.json`. The file is optional; each top-level
key you set replaces its default. Run `snry-mwp install --write-models` to start
from the defaults.

| Key | Purpose |
|---|---|
| `scouts` | Discovery models for `agy_worker`, in order. |
| `implementers` | Models `implement_worker` picks from, in order. |
| `antigravity` | Antigravity provider and review tiers. |
| `reviewer` | Non-Antigravity reviewer and quota fallback. |
| `compaction` | Models for a manual `/compact`. |
| `preferences` | Order of suggested replacements for the primary model. |
| `router` | Optional model routing with a decision model. |

Model ids are `provider/id`. Unknown fields and invalid values are rejected; check a
file with `snry-mwp describe --agent-dir DIR`, which exits 1 on errors.

Routing example:

```json
{"router": {"enabled": true, "decider": "cloudflare-workers-ai/@cf/cloudflare/clef-flash", "deciderMode": "classify"}}
```

`deciderMode` is `complete` (default, a chat model) or `classify` (a decision model).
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
