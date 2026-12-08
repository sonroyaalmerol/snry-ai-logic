package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
)

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeCancelled      = -32800

	LatestProtocolVersion = "2025-06-18"
	MethodInitialize      = "initialize"
	MethodPing            = "ping"
	MethodToolsList       = "tools/list"
	MethodToolsCall       = "tools/call"
	NotificationProgress  = "notifications/progress"
	NotificationCancelled = "notifications/cancelled"

	CancelledMessage = "request cancelled"

	maxLineBytes = 16 << 20
)

var ProtocolVersions = []string{LatestProtocolVersion, "2025-03-26", "2024-11-05"}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string {
	return e.Message
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type Result struct {
	Text    string
	IsError bool
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Handler interface {
	Tools() []Tool
	Call(ctx context.Context, name string, args json.RawMessage, progress func(string)) (Result, error)
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

type serverCapabilities struct {
	Tools struct{} `json:"tools"`
}

type initializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    serverCapabilities `json:"capabilities"`
	ServerInfo      ServerInfo         `json:"serverInfo"`
}

type toolsListResult struct {
	Tools []Tool `json:"tools"`
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Meta      struct {
		ProgressToken json.RawMessage `json:"progressToken"`
	} `json:"_meta"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

type progressParams struct {
	ProgressToken json.RawMessage `json:"progressToken"`
	Progress      int             `json:"progress"`
	Message       string          `json:"message"`
}

type progressCounter struct {
	mu    sync.Mutex
	s     *server
	token json.RawMessage
	n     int
}

type pendingCall struct {
	id        json.RawMessage
	name      string
	args      json.RawMessage
	token     json.RawMessage
	ctx       context.Context
	cancel    context.CancelFunc
	cancelled atomic.Bool
}

type server struct {
	ctx     context.Context
	w       io.Writer
	writeMu sync.Mutex
	handler Handler
	info    ServerInfo

	queueMu sync.Mutex
	queue   []*pendingCall
	running bool
	calls   map[string]*pendingCall
	wg      sync.WaitGroup
}

func Serve(ctx context.Context, r io.Reader, w io.Writer, h Handler, info ServerInfo) error {
	s := &server{ctx: ctx, w: w, handler: h, info: info, calls: map[string]*pendingCall{}}
	finished := make(chan error, 1)
	go func() { finished <- s.read(r) }()
	var err error
	select {
	case err = <-finished:
		if errors.Is(err, io.EOF) {
			err = nil
		}
	case <-ctx.Done():
		err = ctx.Err()
	}
	s.wg.Wait()
	return err
}

func (s *server) read(r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		s.line(scanner.Bytes())
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("mcp: line exceeds %d bytes", maxLineBytes)
		}
		return err
	}
	return io.EOF
}

func (s *server) line(raw []byte) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return
	}
	var msg message
	if err := json.Unmarshal(raw, &msg); err != nil {
		_ = s.write(response{JSONRPC: "2.0", ID: json.RawMessage(`null`), Error: &Error{Code: CodeParseError, Message: "parse error: " + err.Error()}})
		return
	}
	if isNull(msg.ID) {
		s.notification(&msg)
		return
	}
	s.invoke(&msg)
}

func (s *server) notification(msg *message) {
	if msg.Method != NotificationCancelled {
		return
	}
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(msg.Params, &p); err != nil || isNull(p.RequestID) {
		return
	}
	s.queueMu.Lock()
	call := s.calls[idKey(p.RequestID)]
	s.queueMu.Unlock()
	if call == nil {
		return
	}
	call.cancelled.Store(true)
	call.cancel()
}

func (s *server) invoke(msg *message) {
	var result json.RawMessage
	var err *Error
	switch msg.Method {
	case MethodInitialize:
		result, err = s.initialize(msg.Params)
	case MethodPing:
		result = json.RawMessage(`{}`)
	case MethodToolsList:
		result, err = s.toolsList()
	case MethodToolsCall:
		call, cerr := newCall(msg.ID, msg.Params)
		if cerr != nil {
			_ = s.write(s.errorReply(msg.ID, cerr))
			return
		}
		s.enqueue(call)
		return
	case "":
		err = &Error{Code: CodeInvalidRequest, Message: "invalid request: missing method"}
	default:
		err = &Error{Code: CodeMethodNotFound, Message: "unknown method " + msg.Method}
	}
	if err != nil {
		_ = s.write(s.errorReply(msg.ID, err))
		return
	}
	_ = s.write(response{JSONRPC: "2.0", ID: msg.ID, Result: result})
}

func (s *server) initialize(params json.RawMessage) (json.RawMessage, *Error) {
	var p initializeParams
	if len(bytes.TrimSpace(params)) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: "invalid params: " + err.Error()}
		}
	}
	version := LatestProtocolVersion
	if slices.Contains(ProtocolVersions, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}
	return marshal(initializeResult{ProtocolVersion: version, Capabilities: serverCapabilities{}, ServerInfo: s.info})
}

func (s *server) toolsList() (json.RawMessage, *Error) {
	src := s.handler.Tools()
	tools := make([]Tool, 0, len(src))
	for _, tool := range src {
		if len(bytes.TrimSpace(tool.InputSchema)) == 0 {
			tool.InputSchema = json.RawMessage(`{"type":"object"}`)
		}
		tools = append(tools, tool)
	}
	return marshal(toolsListResult{Tools: tools})
}

func newCall(id, params json.RawMessage) (*pendingCall, *Error) {
	var p callParams
	if len(bytes.TrimSpace(params)) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: "invalid params: " + err.Error()}
		}
	}
	if p.Name == "" {
		return nil, &Error{Code: CodeInvalidParams, Message: "invalid params: missing tool name"}
	}
	args := p.Arguments
	if isNull(args) {
		args = json.RawMessage(`{}`)
	}
	if args[0] != '{' {
		return nil, &Error{Code: CodeInvalidParams, Message: "invalid params: arguments must be an object"}
	}
	return &pendingCall{id: id, name: p.Name, args: args, token: bytes.TrimSpace(p.Meta.ProgressToken)}, nil
}

func (s *server) enqueue(call *pendingCall) {
	call.ctx, call.cancel = context.WithCancel(s.ctx)
	key := idKey(call.id)
	s.queueMu.Lock()
	s.calls[key] = call
	s.queue = append(s.queue, call)
	if !s.running {
		s.running = true
		s.wg.Add(1)
		go s.drain()
	}
	s.queueMu.Unlock()
}

func (s *server) drain() {
	defer s.wg.Done()
	for {
		s.queueMu.Lock()
		if len(s.queue) == 0 {
			s.running = false
			s.queueMu.Unlock()
			return
		}
		call := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		if len(s.queue) == 0 {
			s.queue = nil
		}
		s.queueMu.Unlock()
		s.finish(call, s.runCall(call))
	}
}

func (s *server) runCall(call *pendingCall) *response {
	if call.cancelled.Load() {
		return s.cancelledReply(call.id)
	}
	progress := func(string) {}
	if !isNull(call.token) {
		counter := &progressCounter{s: s, token: call.token}
		progress = counter.send
	}
	res, err := s.handler.Call(call.ctx, call.name, call.args, progress)
	if err != nil {
		if call.cancelled.Load() {
			return s.cancelledReply(call.id)
		}
		result, _ := marshal(callResult{Content: []contentBlock{{Type: "text", Text: err.Error()}}, IsError: true})
		return &response{JSONRPC: "2.0", ID: call.id, Result: result}
	}
	result, _ := marshal(callResult{Content: []contentBlock{{Type: "text", Text: res.Text}}, IsError: res.IsError})
	return &response{JSONRPC: "2.0", ID: call.id, Result: result}
}

func (s *server) finish(call *pendingCall, reply *response) {
	_ = s.write(reply)
	s.queueMu.Lock()
	delete(s.calls, idKey(call.id))
	s.queueMu.Unlock()
	call.cancel()
}

func (s *server) errorReply(id json.RawMessage, err *Error) response {
	return response{JSONRPC: "2.0", ID: id, Error: err}
}

func (s *server) cancelledReply(id json.RawMessage) *response {
	return &response{JSONRPC: "2.0", ID: id, Error: &Error{Code: CodeCancelled, Message: CancelledMessage}}
}

func idKey(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return string(trimmed)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return string(trimmed)
	}
	return string(canonical)
}

func (c *progressCounter) send(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	_ = c.s.write(notification{JSONRPC: "2.0", Method: NotificationProgress, Params: progressParams{ProgressToken: c.token, Progress: c.n, Message: message}})
}

func isNull(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) == 0 || bytes.Equal(raw, []byte("null"))
}

func marshal(value any) (json.RawMessage, *Error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, &Error{Code: CodeInternalError, Message: err.Error()}
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func (s *server) write(value any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	encoder := json.NewEncoder(s.w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
