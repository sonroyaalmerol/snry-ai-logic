# Pi Agent Reference Snapshot

- Snapshot date: `2026-12-06`
- Source root: `~/.pi/agent`

These files are a read-only reference snapshot, are not built or executed in place, and serve as the behavioral source of truth for porting MWP orchestration and harness glue to Go and the thin Pi adapter.

## Copied Roots

- `~/.pi/agent/AGENTS.md` -> `reference/pi-agent/AGENTS.md`
- `~/.pi/agent/extensions/mwp-sessions/` -> `reference/pi-agent/extensions/mwp-sessions/`
- `~/.pi/agent/extensions/agy-worker/` -> `reference/pi-agent/extensions/agy-worker/`
- `~/.pi/agent/extensions/model-availability/` -> `reference/pi-agent/extensions/model-availability/`
- `~/.pi/agent/extensions/dedicated-compaction/` -> `reference/pi-agent/extensions/dedicated-compaction/`
- `~/.pi/agent/workflows/mwp/` -> `reference/pi-agent/workflows/mwp/`

## Exclusions

- `node_modules`
- `dist`
- `*.log`
- Lockfiles (`package-lock.json`, `pnpm-lock.yaml`, `bun.lockb`)
- `__pycache__`
- `workflows/mwp/runs/`
- Non-text binaries and symlinks

## Audit Notes

- Missing expected files: none (all 21 source-of-truth files present).
- Redactions: none (keyword and 32+ character entropy scans found only identifiers, test mock stubs, regex filters, and prompt instructions; 0 literal secrets).
- Skipped or removed files from copy: none (0 non-text files, 0 symlinks).
