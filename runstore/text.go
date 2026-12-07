package runstore

const (
	ErrStageSessionClosed = "This stage session is closed. Resume the current MWP stage instead."
	ErrNoSavedHandoff     = "This stage has not saved a handoff yet"
	ErrReadHandoffInvalid = "Expected a nonempty Markdown handoff of at most 16 KiB"
	ErrSaveHandoffInvalid = "Handoff must be nonempty and at most 16 KiB."

	ErrReadNotExist        = "That file does not exist. Check the path; earlier handoffs live under the run's NN_stage/output/ folders."
	ErrReadResearchBlocked = "Research reads source through agy_worker; directly readable here are the task, run notes, scout results, and research.md."
	ErrReadStageBlocked    = "Readable here: the task, run notes, earlier stage handoffs, and project files (read-only)."

	FollowUpNoteFmt = "\nFollow-up to %s. Its final handoff is in prior.md; resolve references such as \"it\" or \"those\" against it.\n"

	KickoffHeadFmt         = "MWP %s (%s). Read this stage contract: %s. Task: %s%s."
	KickoffPriorHandoffFmt = "; previous handoff: %s"
	KickoffRecoveryFmt     = "Recovery pass: earlier attempts were blocked. Read %s and find a different safe approach that resolves those blockers; do not repeat a rejected approach."
	KickoffPriorRunFmt     = "This continues an earlier run; its findings are in %s."
	KickoffOverridesFmt    = "Operator overrides take precedence over contract defaults: read %s."
	KickoffTail            = "Work autonomously; never wait for the operator. Answer operator questions directly and keep going. If the operator asks to change course (skip ahead, go back, redo a stage, pause, resume, or stop the workflow), call mwp_control. Complete only this stage, then call mwp_handoff with its outcome and stop."
)
