# Guardrails mapping

`reference/pi-agent/workflows/mwp/tests/guardrails.mjs` (404 lines) is the behavioral
acceptance test of the original Pi extensions. Every `assert.*` line in it is listed
below with the Go test that pins the same behavior. Line numbers refer to the
reference file; test names are grepped with
`grep -rn "func TestGuardrails_" --include=*_test.go .`.

Result: all 166 `assert.*` calls map to an existing Go test. No gaps were found,
so no tests were added for this mapping. Rows that span a trigger and its assertion
name the asserted line in the text.

## workflow: stage machine (`workflow/workflow_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 27 | `maxRecoveries === 2` | `TestGuardrails_StagesAndJumpProblem` |
| 29 | stage names are `research, design, plan, execute` | `TestGuardrails_StagesAndJumpProblem` |
| 30 | jump to the current stage fails with "current stage" | `TestGuardrails_StagesAndJumpProblem` |
| 31 | skipping ahead without a brief fails with "needs a brief" | `TestGuardrails_StagesAndJumpProblem` |
| 32 | a blank brief is treated like a missing brief | `TestGuardrails_StagesAndJumpProblem` |
| 33 | skipping ahead with a brief is allowed | `TestGuardrails_StagesAndJumpProblem` |
| 34 | going back without a brief is allowed | `TestGuardrails_StagesAndJumpProblem` |
| 35 | going back with a redo brief is allowed | `TestGuardrails_StagesAndJumpProblem` |
| 36 | `planTransition(0, advance, 0)` advances to Design | `TestGuardrails_PlanTransition` |
| 37 | `planTransition(2, advance, 0)` advances to Execute | `TestGuardrails_PlanTransition` |
| 38 | `planTransition(0, done, 0)` finishes | `TestGuardrails_PlanTransition` |
| 39 | `planTransition(3, advance, 0)` finishes | `TestGuardrails_PlanTransition` |
| 40 | Execute blocked with 0 recoveries recovers | `TestGuardrails_PlanTransition` |
| 41 | Execute blocked with 1 recovery recovers | `TestGuardrails_PlanTransition` |
| 42 | Execute blocked with 2 recoveries escalates | `TestGuardrails_PlanTransition` |
| 43 | Execute blocked with 2 recoveries and an override recovers | `TestGuardrails_PlanTransition` |
| 44 | Research advance without a discover receipt fails with "discovery" | `TestGuardrails_HandoffProblem` |
| 45 | Research done with a receipt is allowed | `TestGuardrails_HandoffProblem` |
| 46 | Design done fails with "cannot end" | `TestGuardrails_HandoffProblem` |
| 47 | Plan done fails with "cannot end" | `TestGuardrails_HandoffProblem` |
| 48 | Execute done without an implement receipt fails with "implement_worker" | `TestGuardrails_HandoffProblem` |
| 49 | Execute blocked needs no implement receipt | `TestGuardrails_HandoffProblem` |
| 50 | Execute done with an implement receipt needs no review receipt | `TestGuardrails_HandoffProblem` |
| 52 | Execute exploration binds without a block | `TestGuardrails_BindStageWorker` |
| 53 | Execute exploration leaves `stage` unset | `TestGuardrails_BindStageWorker` |
| 54 | Execute review with `reviewPaths` is blocked | `TestGuardrails_BindStageWorker` |
| 55 | Execute audit with model `carbon` is blocked | `TestGuardrails_BindStageWorker` |
| 126 | Research discovery binds without a block | `TestGuardrails_BindStageWorker` |
| 127 | bound params are `{prompt, stage: "discover", runId}` | `TestGuardrails_BindStageWorker` |
| 128 | a mismatched `runId` is blocked | `TestGuardrails_BindStageWorker` |
| 129 | `stage: "review"` in Research is blocked | `TestGuardrails_BindStageWorker` |
| 130 | the worker in Design is blocked | `TestGuardrails_BindStageWorker` |
| 131 | a multi-package refactor starts the workflow | `TestGuardrails_ShouldStartWorkflow` |
| 132 | "i want you to check and see if there are any obvious bugs" starts it | `TestGuardrails_ShouldStartWorkflow` |
| 133 | an audit for regressions starts it | `TestGuardrails_ShouldStartWorkflow` |
| 134 | checking whether tests passed does not start it | `TestGuardrails_ShouldStartWorkflow` |
| 135 | "what are some obvious bugs" does not start it | `TestGuardrails_ShouldStartWorkflow` |
| 136 | "how would you refactor" does not start it | `TestGuardrails_ShouldStartWorkflow` |
| 137 | a one-line typo fix does not start it | `TestGuardrails_ShouldStartWorkflow` |
| 138 | "implement the chosen plan from earlier" does not start it | `TestGuardrails_ShouldStartWorkflow` |

## routing: implementer chain (`routing/routing_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 57 | implementers are carbon, GLM-5.4, Kimi, DeepSeek in order | `TestGuardrails_ImplementersAndPrompt` |
| 58 | `providerOf("ollama-cloud/kimi-k2.7-code")` is `ollama-cloud` | `TestGuardrails_ImplementersAndPrompt` |
| 60 | the implementer brief says "Do not commit" | `TestGuardrails_ImplementersAndPrompt` |
| 61 | task, plan, then instructions, in that order | `TestGuardrails_ImplementersAndPrompt` |
| 73 | Gemini ready picks Antigravity Carbon | `TestGuardrails_PickImplementer` |
| 75 | the first note names the failed Antigravity model | `TestGuardrails_PickImplementer` |
| 76 | a depleted Z.ai plan falls through the chain | `TestGuardrails_PickImplementer` |
| 77 | the notes include the Z.ai GLM-5.4 attempt | `TestGuardrails_PickImplementer` |
| 79 | Gemini out with Z.ai quota left picks GLM-5.4 | `TestGuardrails_PickImplementer` |
| 80 | a failed Antigravity pass skips to GLM-5.4 | `TestGuardrails_PickImplementer` |
| 82 | every provider skipped yields no model | `TestGuardrails_PickImplementer` |

## runstore: kickoff, read gating, receipts (`runstore/store_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 87 | a Plan kickoff names the previous Design handoff | `TestGuardrails_Kickoff` |
| 88 | the kickoff says "never wait for the operator" | `TestGuardrails_Kickoff` |
| 89 | a plain kickoff has no recovery or overrides text | `TestGuardrails_Kickoff` |
| 93 | a recovery kickoff names `recovery-1.md` | `TestGuardrails_Kickoff` |
| 94 | the kickoff says overrides take precedence | `TestGuardrails_Kickoff` |
| 95 | a Research kickoff has no previous handoff | `TestGuardrails_Kickoff` |
| 96 | without `prior.md` the kickoff is not a follow-up | `TestGuardrails_Kickoff` |
| 111 | Plan reads `research.md` | `TestGuardrails_StageReadProblem` |
| 112 | Plan reads scout results | `TestGuardrails_StageReadProblem` |
| 113 | Plan reads `design.md` | `TestGuardrails_StageReadProblem` |
| 114 | Plan reads project source | `TestGuardrails_StageReadProblem` |
| 115 | Design reads project source | `TestGuardrails_StageReadProblem` |
| 116 | `.git/config` fails with "Readable here" | `TestGuardrails_StageReadProblem` |
| 117 | the run's `cwd.txt` fails with "Readable here" | `TestGuardrails_StageReadProblem` |
| 118 | a missing file fails with "does not exist" | `TestGuardrails_StageReadProblem` |
| 119 | Research reading source fails with "through agy_worker" | `TestGuardrails_StageReadProblem` |
| 120 | Research reads its own scout results | `TestGuardrails_StageReadProblem` |
| 123 | with `prior.md` the kickoff "continues an earlier run" | `TestGuardrails_Kickoff` |
| 141 | no receipt before any worker pass | `TestGuardrails_ReceiptsAndResearchInputs` |
| 143 | a discover receipt is found | `TestGuardrails_ReceiptsAndResearchInputs` |
| 144 | no review receipt | `TestGuardrails_ReceiptsAndResearchInputs` |
| 145 | another run's receipt is ignored | `TestGuardrails_ReceiptsAndResearchInputs` |
| 157 | research inputs are the run's scout artifacts, in order | `TestGuardrails_ReceiptsAndResearchInputs` |

## quota and availability (`quota/quota_test.go`, `availability/availability_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 159 | mimo with a zero balance has 0 headroom | `TestGuardrails_QuotaHeadroom` |
| 160 | mimo with 6 of 60 has 10 headroom | `TestGuardrails_QuotaHeadroom` |
| 161 | a rate-limited Go window has 0 headroom | `TestGuardrails_QuotaHeadroom` |
| 162 | no picker and nothing saved without a UI | `TestGuardrails_ChooseReplacementNoUI` |
| 163 | `loadReplacement("research")` stays undefined | `TestGuardrails_ChooseReplacementNoUI` |
| 184 | scout selection prefers mimo | `TestGuardrails_SelectScout` |
| 186 | mimo depleted falls back to Go | `TestGuardrails_SelectScout` |
| 187 | a forced GLM without quota rejects with "verified included quota" | `TestGuardrails_SelectScout` |
| 189 | GLM is picked again once its quota recovers | `TestGuardrails_SelectScout` |
| 190 | quota checks use https on api.z.ai, ollama.com, opencode.ai | `TestGuardrails_ScoutHTTPSHosts` |
| 331 | an Antigravity deadline is a timeout | `TestGuardrails_TimeoutFailure` |
| 332 | "429 quota" is not a timeout | `TestGuardrails_TimeoutFailure` |

## worker: artifacts, citations, parsers, processes (`worker/guardrails_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 150 | the first scout artifact is `scout.md` | `TestGuardrails_WriteWorkerArtifact` |
| 151 | the second pass gets a different path | `TestGuardrails_WriteWorkerArtifact` |
| 152 | the first artifact keeps its content | `TestGuardrails_WriteWorkerArtifact` |
| 153 | the second artifact keeps its content | `TestGuardrails_WriteWorkerArtifact` |
| 192 | unverifiable lines become "(line unverified)" | `TestGuardrails_Citations` |
| 313 | `tool_execution_start` renders "→ bash go test ./..." | `TestGuardrails_EventParsers` |
| 314 | a failed edit renders "✗ edit failed: no match" | `TestGuardrails_EventParsers` |
| 315 | an assistant message renders "💬 Fixed the retry" | `TestGuardrails_EventParsers` |
| 316 | `message_update` renders nothing | `TestGuardrails_EventParsers` |
| 318 | an active Antigravity delta renders nothing | `TestGuardrails_EventParsers` |
| 319 | a done Antigravity delta renders "💬 No findings." | `TestGuardrails_EventParsers` |
| 323 | a streamed command exits 0 | `TestGuardrails_ExecStream` |
| 324 | both lines arrive | `TestGuardrails_ExecStream` |
| 325 | lines arrive at least 150 ms apart | `TestGuardrails_ExecStream` |
| 327 | a slow command is killed at its timeout | `TestGuardrails_ExecStream` |

## worker: Antigravity orchestration (`worker/guardrails_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 232 | `../auth.json` is rejected with "explicit repository-relative" | `TestGuardrails_AgyWorkerStagedReview` |
| 233 | no scout runs before the path rejection | `TestGuardrails_AgyWorkerStagedReview` |
| 235 | a failed review falls back to `zai/glm-5.4` | `TestGuardrails_AgyWorkerStagedReview` |
| 236 | the picker offers `zai/glm-5.4` | `TestGuardrails_AgyWorkerStagedReview` |
| 237 | the replacement file records the selection | `TestGuardrails_AgyWorkerStagedReview` |
| 238 | the review leaves a worker receipt | `TestGuardrails_AgyWorkerStagedReview` |
| 240 | `review.md` keeps the unverified citations | `TestGuardrails_AgyWorkerStagedReview` |
| 241 | the fallback text drops the unverified lines | `TestGuardrails_AgyWorkerStagedReview` |
| 247 | an exhausted review is an error | `TestGuardrails_AgyWorkerStagedReview` |
| 248 | commands run as `agy, git, git, git, agy` | `TestGuardrails_AgyWorkerStagedReview` |
| 250 | Antigravity gets `plan`, `--sandbox`, no `--disable-slash-commands` | `TestGuardrails_AgyWorkerStagedReview` |
| 251 | the prompt forbids Git, shell, tests and other tools | `TestGuardrails_AgyWorkerStagedReview` |
| 252 | the prompt carries the scoped diff | `TestGuardrails_AgyWorkerStagedReview` |
| 253 | the error text includes the 429 | `TestGuardrails_AgyWorkerStagedReview` |
| 254 | the hydrogen model is blocked in the replacement file | `TestGuardrails_AgyWorkerStagedReview` |
| 255 | the next attempt waits for the user | `TestGuardrails_AgyWorkerStagedReview` |
| 256 | no command runs while waiting | `TestGuardrails_AgyWorkerStagedReview` |
| 263 | an exhausted standalone audit is an error | `TestGuardrails_AgyWorkerStandalone` |
| 264 | it says "Do not retry this turn" | `TestGuardrails_AgyWorkerStandalone` |
| 265 | the picker offers `zai/glm-5.4` | `TestGuardrails_AgyWorkerStandalone` |
| 266 | nothing is resent after the 429 | `TestGuardrails_AgyWorkerStandalone` |
| 267 | the next standalone attempt waits for the user | `TestGuardrails_AgyWorkerStandalone` |
| 272 | Gemini out falls back to `zai/glm-5.4` | `TestGuardrails_AgyWorkerStandalone` |
| 273 | the result is scoped to committed HEAD | `TestGuardrails_AgyWorkerStandalone` |
| 274 | the scout prompt says "Review committed Git HEAD only" | `TestGuardrails_AgyWorkerStandalone` |
| 275 | no diff command runs | `TestGuardrails_AgyWorkerStandalone` |
| 281 | an empty Antigravity result is an error | `TestGuardrails_AgyWorkerStandalone` |
| 282 | it says "did not return a completed text result" | `TestGuardrails_AgyWorkerStandalone` |
| 285 | a healthy standalone audit succeeds | `TestGuardrails_AgyWorkerStandalone` |
| 286 | its model is `gemini-4-hydrogen-low` | `TestGuardrails_AgyWorkerStandalone` |
| 287 | the text before the activity log is the response | `TestGuardrails_AgyWorkerStandalone` |
| 288 | the prompt forbids subagents, background tasks and timers | `TestGuardrails_AgyWorkerStandalone` |
| 289 | Antigravity runs with `stream-json` | `TestGuardrails_AgyWorkerStandalone` |
| 290 | the result names a `review.log` activity log | `TestGuardrails_AgyWorkerStandalone` |
| 292 | the log has the tool call, SUCCESS and `# finished` | `TestGuardrails_AgyWorkerStandalone` |
| 293 | the `mwp-workers` widget shows the reviewer | `TestGuardrails_AgyWorkerStandalone` |
| 294 | the widget clears when the worker finishes | `TestGuardrails_AgyWorkerStandalone` |
| 296 | a watched audit succeeds | `TestGuardrails_AgyWorkerStandalone` |
| 297 | live updates show the worker's tool calls | `TestGuardrails_AgyWorkerStandalone` |
| 300 | `/mwp-workers` lists the reviewer | `TestGuardrails_AgyWorkerStandalone` |
| 301 | the opened log shows the tool call | `TestGuardrails_AgyWorkerStandalone` |
| 302 | Antigravity ran with `170s` | `TestGuardrails_AgyWorkerStandalone` |
| 307 | exploration succeeds | `TestGuardrails_AgyWorkerExplore` |
| 308 | exploration never goes to Antigravity | `TestGuardrails_AgyWorkerExplore` |
| 309 | exploration uses the scout | `TestGuardrails_AgyWorkerExplore` |
| 310 | exploration opens no picker | `TestGuardrails_AgyWorkerExplore` |
| 340 | a timed-out audit is an error | `TestGuardrails_AgyWorkerTimeout` |
| 341 | a timeout opens no picker | `TestGuardrails_AgyWorkerTimeout` |
| 342 | no replacement was selected | `TestGuardrails_AgyWorkerTimeout` |
| 343 | nothing is blocked in the replacement file | `TestGuardrails_AgyWorkerTimeout` |
| 345 | the worker is not locked after a timeout | `TestGuardrails_AgyWorkerTimeout` |

## compaction: fail closed (`compaction/compaction_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 358 | overflow inside a stage session cancels | `TestGuardrails_CompactionFailClosed` |
| 359 | threshold inside a stage session cancels | `TestGuardrails_CompactionFailClosed` |
| 360 | the dedicated model as primary cancels | `TestGuardrails_CompactionFailClosed` |
| 361 | no request was sent so far | `TestGuardrails_CompactionFailClosed` |
| 362 | a failed request without a UI cancels | `TestGuardrails_CompactionFailClosed` |
| 363 | exactly one request was sent | `TestGuardrails_CompactionFailClosed` |
| 364-370 | one statement: with a UI the picker sees exactly `zai/glm-5.4` and `Wait` (inner assertion on 367), and the result cancels | `TestGuardrails_CompactionFailClosed` |
| 371 | choosing Wait sends no request | `TestGuardrails_CompactionFailClosed` |

## engine: primary model replacement (`engine/availability_test.go`)

| Lines | Assertion | Go test |
|---|---|---|
| 380 | inside the picker callback: the depleted Z.ai pool is never offered | `TestGuardrails_PrimaryReplacementAndRestore` |
| 390-392 | `agent_end` with a 429 then `agent_settled` switches exactly once, to `ollama-cloud/mimo-v2.6-flash` (asserted on 392) | `TestGuardrails_PrimaryReplacementAndRestore` |
| 393-394 | the next input reuses the replacement, so `switches.length` stays 1 (asserted on 394) | `TestGuardrails_PrimaryReplacementAndRestore` |
| 395-398 | once `checkAfter` is 0 the next input restores `zai/glm-5.4` (asserted on 398) | `TestGuardrails_PrimaryReplacementAndRestore` |
| 399 | `loadReplacement("primary")` is undefined after the restore | `TestGuardrails_PrimaryReplacementAndRestore` |

## Other `TestGuardrails_*` tests

These carry the guardrail name but pin behavior that `guardrails.mjs` does not assert
directly. They were required by the port plan for the composed engine and the
surrounding policy, and are listed so every guardrail-named test has a home. The
remaining `Test*` files cover unit behavior and storage details beyond `guardrails.mjs`
and are not listed.

| Go test | Package | Pins |
|---|---|---|
| `TestGuardrails_MWPStart` | `engine` | `mwp_start` validation, queueing until the turn settles, run creation, marker, `/mwp-begin --inherit` dispatch, active tools and kickoff |
| `TestGuardrails_MWPStartEntryStageAndUsage` | `engine` | entry stage with context seeds the previous artifact; `/mwp` usage errors; a running stage rejects a new task |
| `TestGuardrails_MWPManualCommand` | `engine` | `/mwp <task>` trims the task and seeds no Research artifact |
| `TestGuardrails_MWPHandoffAdvance` | `engine` | advance needs a handoff and a discover receipt, opens Design in a fresh session, releases `advance.lock`, and Design and Plan cannot end |
| `TestGuardrails_MWPHandoffFinishAndFollowUp` | `engine` | Execute `done` completes the run; a follow-up `/mwp` carries `prior.md` |
| `TestGuardrails_MWPHandoffRecoverAndEscalate` | `engine` | recovery notes, the jump seed, escalation after two passes, and an operator-approved third pass |
| `TestGuardrails_MWPPauseContinue` | `engine` | pause and continue statuses, and a held advance while paused |
| `TestGuardrails_AdvanceLockContention` | `engine` | a held `advance.lock` blocks the transition with a warning |
| `TestGuardrails_MWPControl` | `engine` | `mwp_control` jump validation, pause, resume, jump back, stop, and gating after stop |
| `TestGuardrails_ToolCallGating` | `engine` | per-stage `tool_call` gating and worker binding through Research, Design and Execute |
| `TestGuardrails_AutoStartViaInput` | `engine` | auto-start rules on `input`, and one queued workflow per session |
| `TestGuardrails_NudgesCapAtTwo` | `engine` | at most two nudges per stage session, none after error, abort or a saved handoff |
| `TestGuardrails_MWPBeginInherit` | `engine` | `/mwp-begin --inherit` restores the primary model and thinking level once |
| `TestGuardrails_MWPBeginFailures` | `engine` | a failed inherit and a missing primary model send no kickoff |
| `TestGuardrails_MWPOverrideCommand` | `engine` | `/mwp-override` usage, notes and the steer message |
| `TestGuardrails_CommandsOutsideStage` | `engine` | stage commands outside or after a stage |
| `TestGuardrails_OnInputClearsAwaiting` | `engine` | only interactive input clears the worker's wait state |
| `TestGuardrails_PrimaryNoModelAndFailures` | `engine` | an unconfigured primary, a rejected switch, and no picker without a UI |
| `TestGuardrails_AgentEndIgnoresNonAvailabilityErrors` | `engine` | only availability failures for the current model open the picker |
| `TestGuardrails_ModelReplacementClearCommand` | `engine` | `/model-replacement-clear` usage and notices |
| `TestGuardrails_InputHandlerOrder` | `engine` | `input` runs availability before the sessions handler |
| `TestGuardrails_SettledRunsBothHandlers` | `engine` | `agent_settled` runs the availability handler, then still nudges |
