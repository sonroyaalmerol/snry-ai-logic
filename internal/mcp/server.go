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
)

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	LatestProtocolVersion = "2025-06-18"
	MethodInitialize      = "initialize"
	MethodPing            = "ping"
	MethodToolsList       = "tools/list"
	MethodToolsCall       = "tools/call"
	NotificationProgress  = "notifications/progress"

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

type server struct {
	ctx     context.Context
	w       io.Writer
	writeMu sync.Mutex
	handler Handler
	info    ServerInfo
}

func Serve(ctx context.Context, r io.Reader, w io.Writer, h Handler, info ServerInfo) error {
	s := &server{ctx: ctx, w: w, handler: h, info: info}
	finished := make(chan error, 1)
	go func() { finished <- s.read(r) }()
	select {
	case err := <-finished:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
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
		return
	}
	s.invoke(&msg)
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
		result, err = s.toolsCall(msg.Params)
	case "":
		err = &Error{Code: CodeInvalidRequest, Message: "invalid request: missing method"}
	default:
		err = &Error{Code: CodeMethodNotFound, Message: "unknown method " + msg.Method}
	}
	resp := response{JSONRPC: "2.0", ID: msg.ID}
	if err != nil {
		resp.Error = err
	} else {
		resp.Result = result
	}
	_ = s.write(resp)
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

func (s *server) toolsCall(params json.RawMessage) (json.RawMessage, *Error) {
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
	token := bytes.TrimSpace(p.Meta.ProgressToken)
	progress := func(string) {}
	if !isNull(token) {
		counter := &progressCounter{s: s, token: token}
		progress = counter.send
	}
	res, err := s.handler.Call(s.ctx, p.Name, args, progress)
	if err != nil {
		return marshal(callResult{Content: []contentBlock{{Type: "text", Text: err.Error()}}, IsError: true})
	}
	return marshal(callResult{Content: []contentBlock{{Type: "text", Text: res.Text}}, IsError: res.IsError})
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
