Extract the MWP workflow orchestration and harness glue currently living in ~/.pi/agent into one cohesive, harness-independent project in this repo (~/snry-ai-logic, Go module github.com/sonroyaalmerol/snry-ai-logic).

Goal:
- Core orchestration "business logic" in Go, independent of Pi: stage machine (Research→Design→Plan→Execute), outcomes (advance/done/blocked), recovery policy (maxRecoveries=2, then escalation note), jumps/pause/resume/stop/overrides, handoff validation (16 KiB cap; Research needs discover receipt; Execute done needs implement receipt; Design/Plan cannot end the run), stage read-gating rules, kickoff/prompt construction, run directory/artifact layout (runs/<id>/..., state.json, task.md, prior.md, overrides.md, recovery-<n>.md), worker routing (scout chain zai/glm-5.3-flash → ollama-cloud/mimo-v2.6-flash → opencode-go/mimo-v2.6-flash; implementers antigravity/gemini-4-carbon-medium → zai/glm-5.4 → ollama-cloud/kimi-k2.7-code → opencode-go/deepseek-v4.1-flash; the primary reviews in Execute; Antigravity hydrogen/carbon review only outside the workflow), quota/availability policy (no automatic retry after failed requests; timeouts are not quota failures), worker process running and activity-event parsing/logging (pi --mode json events, agy stream-json).
- Clear ports/interfaces for harness concerns (model selection, UI notify/select/widget, session spawning, tool/command registration, message sending, file access) so Pi is just one adapter.
- A thin Pi adapter (TypeScript extension) that delegates to the Go core (e.g. a CLI / JSON-RPC subprocess binary), able to replace ~/.pi/agent/extensions/{mwp-sessions,agy-worker,model-availability,dedicated-compaction} and workflows/mwp contracts. "Compile into a single thing" = one project packaging core + adapter + stage contracts + tests, installable as a unit.

Source of truth (read-only): ~/.pi/agent/extensions/mwp-sessions/{index,intent}.ts, ~/.pi/agent/extensions/agy-worker/{index,scout,quota,implement,artifact,activity}.ts, ~/.pi/agent/extensions/model-availability/{index,policy}.ts, ~/.pi/agent/extensions/dedicated-compaction/index.ts, ~/.pi/agent/workflows/mwp/{CONTEXT.md,stages/*/CONTEXT.md,workers/*.md,tests/guardrails.mjs,tests/live.py}, ~/.pi/agent/AGENTS.md. Port guardrails.mjs behaviors to Go tests.

Constraints:
- Do NOT interrupt or break running Pi sessions: do not modify, move, or delete anything under ~/.pi/agent. Build everything in ~/snry-ai-logic; cutover of the live Pi install is a separate later step, documented in a README.
- Do not touch ~/pbs-plus.
- Go: tabs, no code comments, idiomatic Go 1.26, stdlib-first. Commit after each working, tested state with conventional commits.
- Preserve existing behavior and user decisions exactly (fully autonomous; no operator dialogs except the quota picker).

## Addendum: configurable model selection

The model ids listed above are no longer hardcoded. `modelconfig/` is the single
source: `Default()` holds the scout chain, the implementer chain, the Antigravity
provider and its hydrogen/carbon review tiers, the GLM reviewer, the two dedicated
compaction models and the preferred replacement order, with the values above. An
optional `<agentDir>/mwp-models.json` replaces any top-level key of the defaults, and
an optional `init.models` object replaces keys of that; it exists for embedding and
tests, while the file is the operator-facing source. Validation is fatal: chains must
not be empty, every key is `provider/id` (tier ids are bare), aliases match
`^[a-z0-9][a-z0-9-]*$` and are unique, and unknown fields are rejected. An invalid
config makes `init` answer `-32602` and `snry-mwp describe --agent-dir DIR` exit 1;
the Pi adapter runs that command at load time so the `agy_worker` schema and
descriptions follow the file. The config reaches routing, the workers, availability,
compaction, the Execute stage gating and `describe` through `engine.Config`; the stage
contracts under `workflows/mwp/` name no models. README's "Model configuration"
section documents the schema and rules in full.
