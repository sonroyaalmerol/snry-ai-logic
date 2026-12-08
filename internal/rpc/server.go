package rpc

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/compaction"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
)

type InitParams struct {
	AgentDir        string          `json:"agentDir"`
	PiBinary        string          `json:"piBinary,omitempty"`
	ScoutExtension  string          `json:"scoutExtension,omitempty"`
	OllamaExtension string          `json:"ollamaExtension,omitempty"`
	Models          json.RawMessage `json:"models,omitempty"`
}

type InitResult struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

type ScopedParams struct {
	Ctx string `json:"ctx"`
}

type EventInputParams struct {
	Ctx       string `json:"ctx"`
	Text      string `json:"text"`
	Source    string `json:"source"`
	HasImages bool   `json:"hasImages"`
}

type EventToolCallParams struct {
	Ctx      string         `json:"ctx"`
	ToolName string         `json:"toolName"`
	Input    map[string]any `json:"input"`
}

type EventToolCallResult struct {
	Block  bool           `json:"block,omitempty"`
	Reason string         `json:"reason,omitempty"`
	Input  map[string]any `json:"input,omitempty"`
}

type EventAgentEndParams struct {
	Ctx           string                  `json:"ctx"`
	LastAssistant engine.AssistantMessage `json:"lastAssistant"`
}

type EventAgentSettledParams struct {
	Ctx     string `json:"ctx"`
	Aborted bool   `json:"aborted"`
}

type EventBeforeCompactParams struct {
	Ctx string `json:"ctx"`
	compaction.Event
}

type ToolExecuteParams struct {
	Ctx    string          `json:"ctx"`
	Tool   string          `json:"tool"`
	CallID string          `json:"callId"`
	Params json.RawMessage `json:"params"`
}

type ToolUpdateParams struct {
	Ctx    string `json:"ctx,omitempty"`
	CallID string `json:"callId"`
	Text   string `json:"text"`
}

type CommandRunParams struct {
	Ctx  string `json:"ctx"`
	Name string `json:"name"`
	Args string `json:"args"`
}

type SetupRunParams struct {
	Ctx       string `json:"ctx,omitempty"`
	SetupID   string `json:"setupId"`
	SessionID string `json:"sessionId"`
}

type Server struct {
	conn      *Conn
	host      *RemoteHost
	version   string
	runner    worker.Runner
	doer      availability.Doer
	endpoints availability.Endpoints

	mu     sync.Mutex
	engine *engine.Engine
}

type ServerOption func(*Server)

func WithVersion(version string) ServerOption {
	return func(s *Server) { s.version = version }
}

func WithRunner(runner worker.Runner) ServerOption {
	return func(s *Server) { s.runner = runner }
}

func WithDoer(doer availability.Doer) ServerOption {
	return func(s *Server) { s.doer = doer }
}

func WithEndpoints(endpoints availability.Endpoints) ServerOption {
	return func(s *Server) { s.endpoints = endpoints }
}

func NewServer(conn *Conn, opts ...ServerOption) *Server {
	s := &Server{
		conn:    conn,
		version: Version,
		runner:  worker.ExecRunner{},
		doer:    availability.DefaultDoer(),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.host = newRemoteHost(conn)
	conn.SetHandler(s.Dispatch)
	return s
}

func (s *Server) Host() ports.Host {
	return s.host
}

func invalidParams(err error) error {
	return &Error{Code: CodeInvalidParams, Message: "invalid params: " + err.Error()}
}

func decode(params json.RawMessage, target any) error {
	if err := json.Unmarshal(params, target); err != nil {
		return invalidParams(err)
	}
	return nil
}

func (s *Server) Dispatch(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case MethodInit:
		return s.init(params)
	case MethodDescribe:
		return s.describe()
	case MethodEventSessionStart, MethodEventInput, MethodEventToolCall, MethodEventAgentEnd,
		MethodEventAgentSettled, MethodEventBeforeCompact, MethodToolExecute, MethodCommandRun, MethodSetupRun:
		return s.scoped(ctx, method, params)
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "unknown method " + method}
}

func (s *Server) init(params json.RawMessage) (any, error) {
	var p InitParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	if p.AgentDir == "" {
		return nil, &Error{Code: CodeInvalidParams, Message: "init requires agentDir"}
	}
	models, err := modelconfig.Load(p.AgentDir, p.Models)
	if err != nil {
		return nil, invalidParams(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine != nil {
		return nil, &Error{Code: CodeInvalidRequest, Message: AlreadyInitialized}
	}
	s.engine = engine.New(s.host, s.runner, s.doer, engine.Config{
		AgentDir:        p.AgentDir,
		PiBinary:        p.PiBinary,
		ScoutExtension:  p.ScoutExtension,
		OllamaExtension: p.OllamaExtension,
		Endpoints:       s.endpoints,
		Models:          models,
	})
	return InitResult{Protocol: Protocol, Version: s.version}, nil
}

func (s *Server) current(method string) (*engine.Engine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine == nil {
		return nil, &Error{Code: CodeInvalidRequest, Message: method + " before init"}
	}
	return s.engine, nil
}

func (s *Server) describe() (any, error) {
	current, err := s.current(MethodDescribe)
	if err != nil {
		return nil, err
	}
	return current.Describe(), nil
}

func (s *Server) scoped(ctx context.Context, method string, params json.RawMessage) (any, error) {
	current, err := s.current(method)
	if err != nil {
		return nil, err
	}
	var head ScopedParams
	if err := decode(params, &head); err != nil {
		return nil, err
	}
	ctx = withToken(ctx, head.Ctx)
	s.host.enter(head.Ctx)
	defer s.host.exit(head.Ctx)
	switch method {
	case MethodEventSessionStart:
		current.OnSessionStart(ctx)
		return nil, nil
	case MethodEventInput:
		var p EventInputParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return current.OnInput(ctx, engine.InputEvent{Text: p.Text, Source: p.Source, HasImages: p.HasImages}), nil
	case MethodEventToolCall:
		var p EventToolCallParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		block, input := current.OnToolCall(ctx, engine.ToolCallEvent{ToolName: p.ToolName, Input: p.Input})
		if block != nil {
			return EventToolCallResult{Block: block.Block, Reason: block.Reason}, nil
		}
		return EventToolCallResult{Input: input}, nil
	case MethodEventAgentEnd:
		var p EventAgentEndParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		current.OnAgentEnd(ctx, engine.AgentEndEvent{LastAssistant: p.LastAssistant})
		return nil, nil
	case MethodEventAgentSettled:
		var p EventAgentSettledParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		current.OnAgentSettled(ctx, engine.SettledEvent{Aborted: p.Aborted})
		return nil, nil
	case MethodEventBeforeCompact:
		var p EventBeforeCompactParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return current.OnBeforeCompact(ctx, p.Event), nil
	case MethodToolExecute:
		var p ToolExecuteParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		update := func(text string) {
			_ = s.conn.Notify(MethodToolUpdate, ToolUpdateParams{Ctx: head.Ctx, CallID: p.CallID, Text: text})
		}
		return current.Execute(ctx, p.Tool, p.CallID, p.Params, update)
	case MethodCommandRun:
		var p CommandRunParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return nil, current.RunCommand(ctx, p.Name, p.Args)
	case MethodSetupRun:
		var p SetupRunParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return nil, s.host.runSetup(p.SetupID, p.SessionID)
	}
	return nil, &Error{Code: CodeMethodNotFound, Message: "unknown method " + method}
}
