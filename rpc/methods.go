package rpc

const (
	Protocol = 1
	Version  = "dev"
)

const (
	MethodInit               = "init"
	MethodDescribe           = "describe"
	MethodEventSessionStart  = "event.session_start"
	MethodEventInput         = "event.input"
	MethodEventToolCall      = "event.tool_call"
	MethodEventAgentEnd      = "event.agent_end"
	MethodEventAgentSettled  = "event.agent_settled"
	MethodEventBeforeCompact = "event.before_compact"
	MethodToolExecute        = "tool.execute"
	MethodCommandRun         = "command.run"
	MethodSetupRun           = "setup.run"
)

const (
	MethodUINotify             = "ui.notify"
	MethodUISetStatus          = "ui.setStatus"
	MethodUISetWidget          = "ui.setWidget"
	MethodUISelect             = "ui.select"
	MethodUIEditor             = "ui.editor"
	MethodUIHasUI              = "ui.hasUI"
	MethodSessionSessionID     = "session.sessionId"
	MethodSessionCwd           = "session.cwd"
	MethodSessionIsIdle        = "session.isIdle"
	MethodSessionWaitForIdle   = "session.waitForIdle"
	MethodSessionCustomEntries = "session.customEntries"
	MethodSessionLastStop      = "session.lastAssistantStop"
	MethodSessionAppendEntry   = "session.appendEntry"
	MethodSessionSendMessage   = "session.sendUserMessage"
	MethodSessionNewSession    = "session.newSession"
	MethodModelsCurrent        = "models.current"
	MethodModelsFind           = "models.find"
	MethodModelsInfo           = "models.info"
	MethodModelsSetModel       = "models.setModel"
	MethodModelsSetThinking    = "models.setThinking"
	MethodModelsAvailable      = "models.available"
	MethodModelsAPIKey         = "models.apiKey"
	MethodModelsComplete       = "models.complete"
	MethodModelsClassify       = "models.classify"
	MethodToolsAll             = "tools.all"
	MethodToolsActive          = "tools.active"
	MethodToolsSetActive       = "tools.setActive"
	MethodEnvAgentDir          = "env.agentDir"
	MethodEnvNow               = "env.now"
	MethodEnvNewID             = "env.newId"
)

const (
	MethodToolUpdate = "tool.update"
	MethodCancel     = "$/cancel"
)

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeCancelled      = -32001
	CodeServerError    = -32000
)

const (
	CancelledMessage   = "request cancelled"
	AlreadyInitialized = "already initialized"
)
