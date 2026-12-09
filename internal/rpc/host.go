package rpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
)

type tokenKey struct{}

func withToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenKey{}, token)
}

func tokenFrom(ctx context.Context) string {
	token, _ := ctx.Value(tokenKey{}).(string)
	return token
}

type CtxField struct {
	Ctx string `json:"ctx,omitempty"`
}

func (c *CtxField) setCtx(token string) {
	c.Ctx = token
}

type ctxSetter interface {
	setCtx(string)
}

type RemoteHost struct {
	conn *Conn

	mu       sync.Mutex
	inflight []string
	setups   map[string]func(sessionID string) error

	infoMu sync.Mutex
	infos  map[ports.ModelRef]cachedInfo
	now    func() time.Time
}

const infoTTL = time.Minute

type cachedInfo struct {
	info ports.ModelInfo
	at   time.Time
}

var _ ports.Host = (*RemoteHost)(nil)

func newRemoteHost(conn *Conn) *RemoteHost {
	return &RemoteHost{
		conn:   conn,
		setups: map[string]func(sessionID string) error{},
		infos:  map[ports.ModelRef]cachedInfo{},
		now:    time.Now,
	}
}

var remoteCallTimeout = 30 * time.Second

func bounded(conn *Conn) (context.Context, context.CancelFunc) {
	return context.WithTimeout(conn.Context(), remoteCallTimeout)
}

func (h *RemoteHost) UI() ports.UI           { return &remoteUI{h} }
func (h *RemoteHost) Session() ports.Session { return &remoteSession{h} }
func (h *RemoteHost) Models() ports.Models   { return &remoteModels{h} }
func (h *RemoteHost) Tools() ports.Tools     { return &remoteTools{h} }
func (h *RemoteHost) Env() ports.Env         { return &remoteEnv{h} }

func (h *RemoteHost) enter(token string) {
	h.mu.Lock()
	h.inflight = append(h.inflight, token)
	h.mu.Unlock()
}

func (h *RemoteHost) exit(token string) {
	h.mu.Lock()
	for i, v := range slices.Backward(h.inflight) {
		if v == token {
			h.inflight = slices.Delete(h.inflight, i, i+1)
			break
		}
	}
	h.mu.Unlock()
}

func (h *RemoteHost) ambient() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.inflight) == 0 {
		return ""
	}
	return h.inflight[len(h.inflight)-1]
}

func (h *RemoteHost) registerSetup(setup func(sessionID string) error) string {
	id := newID()
	h.mu.Lock()
	h.setups[id] = setup
	h.mu.Unlock()
	return id
}

func (h *RemoteHost) runSetup(id, sessionID string) error {
	h.mu.Lock()
	setup := h.setups[id]
	delete(h.setups, id)
	h.mu.Unlock()
	if setup == nil {
		return &Error{Code: CodeInvalidParams, Message: "unknown setupId " + id}
	}
	return setup(sessionID)
}

func (h *RemoteHost) dropSetup(id string) {
	if id == "" {
		return
	}
	h.mu.Lock()
	delete(h.setups, id)
	h.mu.Unlock()
}

func (h *RemoteHost) call(ctx context.Context, method string, params any, result any) error {
	token := tokenFrom(ctx)
	if token == "" {
		token = h.ambient()
	}
	if setter, ok := params.(ctxSetter); ok {
		setter.setCtx(token)
	}
	raw, err := h.conn.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(raw, result)
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type UINotifyParams struct {
	CtxField
	Level   string `json:"level"`
	Message string `json:"message"`
}

type UISetStatusParams struct {
	CtxField
	Key  string `json:"key"`
	Text string `json:"text"`
}

type UISetWidgetParams struct {
	CtxField
	Key   string   `json:"key"`
	Lines []string `json:"lines"`
}

type UISelectParams struct {
	CtxField
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

type UISelectResult struct {
	Selected string `json:"selected"`
	OK       bool   `json:"ok"`
}

type UIEditorParams struct {
	CtxField
	Title   string `json:"title"`
	Content string `json:"content"`
}

type remoteUI struct {
	*RemoteHost
}

var _ ports.UI = (*remoteUI)(nil)

func (u *remoteUI) Notify(level, msg string) {
	ctx, cancel := bounded(u.conn)
	defer cancel()
	_ = u.call(ctx, MethodUINotify, &UINotifyParams{Level: level, Message: msg}, nil)
}

func (u *remoteUI) SetStatus(key, text string) {
	ctx, cancel := bounded(u.conn)
	defer cancel()
	_ = u.call(ctx, MethodUISetStatus, &UISetStatusParams{Key: key, Text: text}, nil)
}

func (u *remoteUI) SetWidget(key string, lines []string) {
	ctx, cancel := bounded(u.conn)
	defer cancel()
	_ = u.call(ctx, MethodUISetWidget, &UISetWidgetParams{Key: key, Lines: lines}, nil)
}

func (u *remoteUI) Select(ctx context.Context, title string, options []string) (string, bool) {
	var res UISelectResult
	if err := u.call(ctx, MethodUISelect, &UISelectParams{Title: title, Options: options}, &res); err != nil {
		return "", false
	}
	return res.Selected, res.OK
}

func (u *remoteUI) Editor(ctx context.Context, title, content string) {
	_ = u.call(ctx, MethodUIEditor, &UIEditorParams{Title: title, Content: content}, nil)
}

func (u *remoteUI) HasUI() bool {
	var has bool
	ctx, cancel := bounded(u.conn)
	defer cancel()
	if err := u.call(ctx, MethodUIHasUI, &CtxField{}, &has); err != nil {
		return false
	}
	return has
}

type SessionCustomEntriesParams struct {
	CtxField
	Type string `json:"type"`
}

type SessionAppendEntryParams struct {
	CtxField
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type SessionSendMessageParams struct {
	CtxField
	Text string         `json:"text"`
	Opts ports.SendOpts `json:"opts"`
}

type SessionNewSessionParams struct {
	CtxField
	Entries []ports.Entry   `json:"entries"`
	SetupID string          `json:"setupId,omitempty"`
	Send    *ports.SendSpec `json:"send"`
}

type SessionNewSessionResult struct {
	Cancelled bool `json:"cancelled"`
}

type remoteSession struct {
	*RemoteHost
}

var _ ports.Session = (*remoteSession)(nil)

func (s *remoteSession) SessionID() string {
	var id string
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionSessionID, &CtxField{}, &id)
	return id
}

func (s *remoteSession) Cwd() string {
	var dir string
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionCwd, &CtxField{}, &dir)
	return dir
}

func (s *remoteSession) IsIdle() bool {
	var idle bool
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionIsIdle, &CtxField{}, &idle)
	return idle
}

func (s *remoteSession) WaitForIdle(ctx context.Context) error {
	return s.call(ctx, MethodSessionWaitForIdle, &CtxField{}, nil)
}

func (s *remoteSession) CustomEntries(customType string) []json.RawMessage {
	var entries []json.RawMessage
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionCustomEntries, &SessionCustomEntriesParams{Type: customType}, &entries)
	return entries
}

func (s *remoteSession) LastAssistantStop() string {
	var stop string
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionLastStop, &CtxField{}, &stop)
	return stop
}

func (s *remoteSession) AppendEntry(customType string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte("null")
	}
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionAppendEntry, &SessionAppendEntryParams{Type: customType, Data: raw}, nil)
}

func (s *remoteSession) SendUserMessage(text string, opts ports.SendOpts) {
	ctx, cancel := bounded(s.conn)
	defer cancel()
	_ = s.call(ctx, MethodSessionSendMessage, &SessionSendMessageParams{Text: text, Opts: opts}, nil)
}

func (s *remoteSession) NewSession(ctx context.Context, spec ports.NewSessionSpec) (bool, error) {
	entries := spec.Entries
	if entries == nil {
		entries = []ports.Entry{}
	}
	p := SessionNewSessionParams{Entries: entries, Send: spec.Send}
	if spec.Setup != nil {
		p.SetupID = s.registerSetup(spec.Setup)
	}
	var res SessionNewSessionResult
	if err := s.call(ctx, MethodSessionNewSession, &p, &res); err != nil {
		s.dropSetup(p.SetupID)
		return false, err
	}
	return res.Cancelled, nil
}

type ModelsFindParams struct {
	CtxField
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

type ModelsFindResult struct {
	Model ports.ModelRef `json:"model"`
	OK    bool           `json:"ok"`
}

type ModelsInfoResult struct {
	Info ports.ModelInfo `json:"info"`
	OK   bool            `json:"ok"`
}

type ModelsSetModelParams struct {
	CtxField
	Model ports.ModelRef `json:"model"`
}

type ModelsSetThinkingParams struct {
	CtxField
	Level string `json:"level"`
}

type ModelsAPIKeyParams struct {
	CtxField
	Provider string `json:"provider"`
}

type ModelsCompleteParams struct {
	CtxField
	ports.CompleteRequest
}

type ModelsClassifyParams struct {
	CtxField
	ports.ClassifyRequest
}

type remoteModels struct {
	*RemoteHost
}

var _ ports.Models = (*remoteModels)(nil)
var _ ports.ModelInfoer = (*remoteModels)(nil)
var _ ports.ModelClassifier = (*remoteModels)(nil)

func (m *remoteModels) Current() *ports.Current {
	var cur *ports.Current
	ctx, cancel := bounded(m.conn)
	defer cancel()
	if err := m.call(ctx, MethodModelsCurrent, &CtxField{}, &cur); err != nil {
		return nil
	}
	return cur
}

func (m *remoteModels) Find(provider, id string) (ports.ModelRef, bool) {
	var res ModelsFindResult
	ctx, cancel := bounded(m.conn)
	defer cancel()
	if err := m.call(ctx, MethodModelsFind, &ModelsFindParams{Provider: provider, ID: id}, &res); err != nil {
		return ports.ModelRef{}, false
	}
	return res.Model, res.OK
}

func (m *remoteModels) Info(provider, id string) (ports.ModelInfo, bool) {
	ref := ports.ModelRef{Provider: provider, ID: id}
	m.infoMu.Lock()
	entry, cached := m.infos[ref]
	m.infoMu.Unlock()
	if cached && m.now().Sub(entry.at) < infoTTL {
		return entry.info, true
	}
	var res ModelsInfoResult
	ctx, cancel := bounded(m.conn)
	defer cancel()
	if err := m.call(ctx, MethodModelsInfo, &ModelsFindParams{Provider: provider, ID: id}, &res); err != nil {
		return ports.ModelInfo{}, false
	}
	if res.OK {
		m.infoMu.Lock()
		m.infos[ref] = cachedInfo{info: res.Info, at: m.now()}
		m.infoMu.Unlock()
	}
	return res.Info, res.OK
}

func (m *remoteModels) SetModel(model ports.ModelRef) bool {
	var ok bool
	ctx, cancel := bounded(m.conn)
	defer cancel()
	if err := m.call(ctx, MethodModelsSetModel, &ModelsSetModelParams{Model: model}, &ok); err != nil {
		return false
	}
	return ok
}

func (m *remoteModels) SetThinking(level string) {
	ctx, cancel := bounded(m.conn)
	defer cancel()
	_ = m.call(ctx, MethodModelsSetThinking, &ModelsSetThinkingParams{Level: level}, nil)
}

func (m *remoteModels) APIKey(ctx context.Context, provider string) (string, error) {
	var key string
	if err := m.call(ctx, MethodModelsAPIKey, &ModelsAPIKeyParams{Provider: provider}, &key); err != nil {
		return "", err
	}
	return key, nil
}

func (m *remoteModels) Available(ctx context.Context) ([]ports.Model, error) {
	var models []ports.Model
	if err := m.call(ctx, MethodModelsAvailable, &CtxField{}, &models); err != nil {
		return nil, err
	}
	return models, nil
}

func (m *remoteModels) Complete(ctx context.Context, req ports.CompleteRequest) (ports.CompleteResponse, error) {
	var res ports.CompleteResponse
	if err := m.call(ctx, MethodModelsComplete, &ModelsCompleteParams{CompleteRequest: req}, &res); err != nil {
		return ports.CompleteResponse{}, err
	}
	return res, nil
}

func (m *remoteModels) Classify(ctx context.Context, req ports.ClassifyRequest) (ports.ClassifyResult, error) {
	var res ports.ClassifyResult
	if err := m.call(ctx, MethodModelsClassify, &ModelsClassifyParams{ClassifyRequest: req}, &res); err != nil {
		return ports.ClassifyResult{}, err
	}
	return res, nil
}

type ToolsSetActiveParams struct {
	CtxField
	Names []string `json:"names"`
}

type remoteTools struct {
	*RemoteHost
}

var _ ports.Tools = (*remoteTools)(nil)

func (t *remoteTools) All() []string {
	var names []string
	ctx, cancel := bounded(t.conn)
	defer cancel()
	_ = t.call(ctx, MethodToolsAll, &CtxField{}, &names)
	return names
}

func (t *remoteTools) Active() []string {
	var names []string
	ctx, cancel := bounded(t.conn)
	defer cancel()
	_ = t.call(ctx, MethodToolsActive, &CtxField{}, &names)
	return names
}

func (t *remoteTools) SetActive(names []string) {
	ctx, cancel := bounded(t.conn)
	defer cancel()
	_ = t.call(ctx, MethodToolsSetActive, &ToolsSetActiveParams{Names: names}, nil)
}

type remoteEnv struct {
	*RemoteHost
}

var _ ports.Env = (*remoteEnv)(nil)

func (e *remoteEnv) AgentDir() string {
	var dir string
	ctx, cancel := bounded(e.conn)
	defer cancel()
	_ = e.call(ctx, MethodEnvAgentDir, &CtxField{}, &dir)
	return dir
}

func (e *remoteEnv) Now() time.Time {
	var millis int64
	ctx, cancel := bounded(e.conn)
	defer cancel()
	if err := e.call(ctx, MethodEnvNow, &CtxField{}, &millis); err != nil {
		return time.Now()
	}
	return time.UnixMilli(millis)
}

func (e *remoteEnv) NewID() string {
	var id string
	ctx, cancel := bounded(e.conn)
	defer cancel()
	if err := e.call(ctx, MethodEnvNewID, &CtxField{}, &id); err != nil {
		return newID()
	}
	return id
}
