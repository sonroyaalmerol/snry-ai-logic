package rpctest

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
)

type Received struct {
	Method string
	Token  string
	Params json.RawMessage
}

type Sent struct {
	Method string
	Params json.RawMessage
}

type Adapter struct {
	Conn *rpc.Conn
	Host ports.Host

	mu       sync.Mutex
	received []Received
	sent     []Sent
}

func NewAdapter(host ports.Host) *Adapter {
	return &Adapter{Host: host}
}

func (a *Adapter) Attach(conn *rpc.Conn) {
	a.Conn = conn
	conn.SetHandler(a.Dispatch)
}

func (a *Adapter) Dispatch(ctx context.Context, method string, params json.RawMessage) (any, error) {
	var head rpc.ScopedParams
	_ = json.Unmarshal(params, &head)
	a.mu.Lock()
	a.received = append(a.received, Received{Method: method, Token: head.Ctx, Params: slices.Clone(params)})
	a.mu.Unlock()
	return a.Serve(ctx, method, params)
}

func (a *Adapter) Received() []Received {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.received)
}

func (a *Adapter) Sent() []Sent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.sent)
}

func (a *Adapter) Send(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.sent = append(a.sent, Sent{Method: method, Params: raw})
	a.mu.Unlock()
	return a.Conn.Call(ctx, method, params)
}

func decode(params json.RawMessage, target any) error {
	if err := json.Unmarshal(params, target); err != nil {
		return &rpc.Error{Code: rpc.CodeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	return nil
}

func (a *Adapter) Serve(ctx context.Context, method string, params json.RawMessage) (any, error) {
	host := a.Host
	switch method {
	case rpc.MethodUINotify:
		var p rpc.UINotifyParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.UI().Notify(p.Level, p.Message)
		return nil, nil
	case rpc.MethodUISetStatus:
		var p rpc.UISetStatusParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.UI().SetStatus(p.Key, p.Text)
		return nil, nil
	case rpc.MethodUISetWidget:
		var p rpc.UISetWidgetParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.UI().SetWidget(p.Key, p.Lines)
		return nil, nil
	case rpc.MethodUISelect:
		var p rpc.UISelectParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		selected, ok := host.UI().Select(ctx, p.Title, p.Options)
		return rpc.UISelectResult{Selected: selected, OK: ok}, nil
	case rpc.MethodUIEditor:
		var p rpc.UIEditorParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.UI().Editor(ctx, p.Title, p.Content)
		return nil, nil
	case rpc.MethodUIHasUI:
		return host.UI().HasUI(), nil
	case rpc.MethodSessionSessionID:
		return host.Session().SessionID(), nil
	case rpc.MethodSessionCwd:
		return host.Session().Cwd(), nil
	case rpc.MethodSessionIsIdle:
		return host.Session().IsIdle(), nil
	case rpc.MethodSessionWaitForIdle:
		return nil, host.Session().WaitForIdle(ctx)
	case rpc.MethodSessionCustomEntries:
		var p rpc.SessionCustomEntriesParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return host.Session().CustomEntries(p.Type), nil
	case rpc.MethodSessionLastStop:
		return host.Session().LastAssistantStop(), nil
	case rpc.MethodSessionAppendEntry:
		var p rpc.SessionAppendEntryParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.Session().AppendEntry(p.Type, p.Data)
		return nil, nil
	case rpc.MethodSessionSendMessage:
		var p rpc.SessionSendMessageParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.Session().SendUserMessage(p.Text, p.Opts)
		return nil, nil
	case rpc.MethodSessionNewSession:
		return a.newSession(ctx, params)
	case rpc.MethodModelsCurrent:
		return host.Models().Current(), nil
	case rpc.MethodModelsFind:
		var p rpc.ModelsFindParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		model, ok := host.Models().Find(p.Provider, p.ID)
		return rpc.ModelsFindResult{Model: model, OK: ok}, nil
	case rpc.MethodModelsInfo:
		var p rpc.ModelsFindParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		informer, ok := host.Models().(ports.ModelInfoer)
		if !ok {
			return rpc.ModelsInfoResult{}, nil
		}
		info, found := informer.Info(p.Provider, p.ID)
		return rpc.ModelsInfoResult{Info: info, OK: found}, nil
	case rpc.MethodModelsSetModel:
		var p rpc.ModelsSetModelParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return host.Models().SetModel(p.Model), nil
	case rpc.MethodModelsSetThinking:
		var p rpc.ModelsSetThinkingParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.Models().SetThinking(p.Level)
		return nil, nil
	case rpc.MethodModelsAvailable:
		models, err := host.Models().Available(ctx)
		return models, err
	case rpc.MethodModelsAPIKey:
		var p rpc.ModelsAPIKeyParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return host.Models().APIKey(ctx, p.Provider)
	case rpc.MethodModelsComplete:
		var p rpc.ModelsCompleteParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		return host.Models().Complete(ctx, p.CompleteRequest)
	case rpc.MethodModelsClassify:
		var p rpc.ModelsClassifyParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		classifier, ok := host.Models().(ports.ModelClassifier)
		if !ok {
			return ports.ClassifyResult{StopReason: "error", ErrorMessage: "models do not classify"}, nil
		}
		return classifier.Classify(ctx, p.ClassifyRequest)
	case rpc.MethodToolsAll:
		return host.Tools().All(), nil
	case rpc.MethodToolsActive:
		return host.Tools().Active(), nil
	case rpc.MethodToolsSetActive:
		var p rpc.ToolsSetActiveParams
		if err := decode(params, &p); err != nil {
			return nil, err
		}
		host.Tools().SetActive(p.Names)
		return nil, nil
	case rpc.MethodEnvAgentDir:
		return host.Env().AgentDir(), nil
	case rpc.MethodEnvNow:
		return host.Env().Now().UnixMilli(), nil
	case rpc.MethodEnvNewID:
		return host.Env().NewID(), nil
	}
	return nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "unknown method " + method}
}

func (a *Adapter) newSession(ctx context.Context, params json.RawMessage) (any, error) {
	var p rpc.SessionNewSessionParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	spec := ports.NewSessionSpec{Entries: p.Entries, Send: p.Send}
	if p.SetupID != "" {
		spec.Setup = func(sessionID string) error {
			_, err := a.Send(ctx, rpc.MethodSetupRun, rpc.SetupRunParams{Ctx: p.Ctx, SetupID: p.SetupID, SessionID: sessionID})
			return err
		}
	}
	cancelled, err := a.Host.Session().NewSession(ctx, spec)
	if err != nil {
		return nil, err
	}
	return rpc.SessionNewSessionResult{Cancelled: cancelled}, nil
}
