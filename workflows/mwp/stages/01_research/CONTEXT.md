# Research

**Inputs:** The run's `task.md`, the committed source exposed by the scout, and any `recovery-<n>.md` or `overrides.md` named in the kickoff.

Use `agy_worker` with a focused `prompt`; Pi supplies the active Research run and stage. The tool prefers the first model in the configured scout chain, checks included quota before dispatch, and offers eligible replacements in scout-chain order if needed. Read the exact handoff path returned by the tool. Run more scoped passes in this session whenever evidence is missing; each pass gets a separate artifact. On a failed model request, stop; a replacement selected in the UI applies to a future attempt.

On a recovery pass, investigate what the earlier blocker needs: ownership, call order, alternative mechanisms, or a narrower safe goal that still serves the task. Record which earlier approaches are ruled out.

Save `research.md` with evidence, relevant paths and symbols, constraints, and unknowns. Keep it short. No design commitment or project edits. Outcome: `done` when the task is audit-only or needs no change; otherwise `advance`. Use `blocked` only if the scout cannot run.
