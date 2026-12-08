package engine

import "time"

const (
	ToolMWPStart   = "mwp_start"
	ToolMWPControl = "mwp_control"
	ToolMWPHandoff = "mwp_handoff"

	CmdMWP                   = "mwp"
	CmdMWPBegin              = "mwp-begin"
	CmdMWPNext               = "mwp-next"
	CmdMWPPause              = "mwp-pause"
	CmdMWPContinue           = "mwp-continue"
	CmdMWPOverride           = "mwp-override"
	CmdModelReplacementClear = "model-replacement-clear"
	CmdMWPWorkers            = "mwp-workers"

	SourceExtension   = "extension"
	SourceInteractive = "interactive"
	DeliverAsSteer    = "steer"
	StopReasonError   = "error"
	StopReasonAborted = "aborted"

	BeginInherit = "--inherit"
	BeginCommand = "/mwp-begin --inherit"
	DispatchMWP  = "/mwp"
	NextAuto     = "/mwp-next --auto"

	gitProbeTimeout = 2500 * time.Millisecond
	gitProbeBuffer  = 4096
)

const (
	ErrUnknownToolFmt    = "unknown tool %q"
	ErrUnknownCommandFmt = "unknown command %q"
	ErrInvalidStageFmt   = "unknown stage %q"

	ErrStageAlreadyActive = "An MWP stage is already active here; use mwp_control to change course."
	ErrWorkflowQueued     = "A workflow is already queued."
	ErrTaskInvalid        = "The workflow requires a nonempty task of at most 16 KiB."
	NeedsContextFmt       = "Starting at %s needs context: the findings and decisions it relies on."
	ErrNoGitHead          = "This workspace has no Git HEAD for the workflow; handle the request directly instead."
	OpeningSessionFmt     = "Opening a fresh %s session when this turn settles."
	NotifyNotStartedFmt   = "%s session was not started. Task saved in %s."

	NotifyInheritFailedFmt  = "Could not inherit %s/%s. No prompt was sent. Choose a model with /model, then run /mwp-begin."
	NotifyCouldNotStartFmt  = "Could not start stage: %s"
	NotifyCannotAdvanceFmt  = "Cannot advance MWP: %s"
	NotifySwitchingFmt      = "Switching to %s as requested."
	NotifyPausedFmt         = "MWP paused after %s. Add guidance with /mwp-override, then /mwp-continue."
	NotifyCompleteFmt       = "MWP complete: %s"
	NotifyEscalatedFmt      = "MWP still blocked after %d recovery passes: %s. Add guidance with /mwp-override <instruction>, then /mwp-continue."
	NotifyRecoveryFmt       = "%s was blocked. Starting recovery pass %d in Research."
	NotifyCannotPauseFmt    = "Cannot pause: %s"
	NotifyWillPauseFmt      = "MWP will pause after %s. Use /mwp-continue to resume."
	NotifyCannotContinueFmt = "Cannot continue: %s"
	NotifyResumedFmt        = "MWP resumed; %s will advance automatically."
	NotifyCannotRecordFmt   = "Cannot record override: %s"

	NotifyRouterSwitchingFmt = "router: switching to %s for this prompt."
	NotifyRouterStartingFmt  = "router: opening a fresh %s session for this prompt."
	RoutedContext            = "Auto-routed by the router from the operator's prompt; no prior findings exist. The task is the brief."

	OverrideNoteFmt = "- (%s) %s\n"
	SteerOverride   = "Operator override: %s"

	ErrNoActiveStage     = "No active workflow stage here. For new work use mwp_start."
	ErrNoStageActive     = "No MWP stage is active."
	ReplyPausingFmt      = "The workflow will pause after %s."
	ReplyResumingNow     = "Resuming; Pi continues when this turn settles. Stop now."
	ReplyResumed         = "Resumed; finish this stage normally."
	ReplyStopped         = "Workflow stopped. All tools are available again; continue the conversation normally."
	RedoNoteFmt          = "- (redo %s) %s\n"
	ReplySwitchingFmt    = "Switching to %s when this turn settles. Stop now."
	ReplyHandoffSavedFmt = "Handoff saved: %s. Stop now; Pi applies outcome \"%s\" automatically when this turn settles."
)
