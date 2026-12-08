package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
)

const maxLineBytes = 64 << 20

var ErrClosed = errors.New("rpc: connection closed")

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string {
	return e.Message
}

type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      uint64          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type pending struct {
	done   chan struct{}
	result json.RawMessage
	err    error
}

type Conn struct {
	r        io.Reader
	w        io.Writer
	lifetime context.Context
	cancel   context.CancelFunc
	closed   <-chan struct{}
	writeMu  sync.Mutex
	handler  Handler
	handlers sync.WaitGroup
	mu       sync.Mutex
	nextID   uint64
	out      map[uint64]*pending
	in       map[string]context.CancelFunc
	shut     sync.Once
}

func NewConn(r io.Reader, w io.Writer) *Conn {
	lifetime, cancel := context.WithCancel(context.Background())
	return &Conn{
		r:        r,
		w:        w,
		lifetime: lifetime,
		cancel:   cancel,
		closed:   lifetime.Done(),
		out:      map[uint64]*pending{},
		in:       map[string]context.CancelFunc{},
	}
}

func (c *Conn) SetHandler(handler Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handler = handler
}

func (c *Conn) Context() context.Context {
	return c.lifetime
}

func marshalParams(params any) (json.RawMessage, error) {
	switch p := params.(type) {
	case nil:
		return json.RawMessage(`{}`), nil
	case json.RawMessage:
		if len(bytes.TrimSpace(p)) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return p, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, &Error{Code: CodeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	return raw, nil
}

func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	id := atomic.AddUint64(&c.nextID, 1)
	p := &pending{done: make(chan struct{})}
	c.mu.Lock()
	select {
	case <-c.closed:
		c.mu.Unlock()
		return nil, ErrClosed
	default:
	}
	c.out[id] = p
	c.mu.Unlock()
	if err := c.write(request{JSONRPC: "2.0", ID: id, Method: method, Params: raw}); err != nil {
		c.drop(id)
		return nil, ErrClosed
	}
	select {
	case <-p.done:
		return p.result, p.err
	case <-ctx.Done():
		c.drop(id)
		_ = c.write(notification{JSONRPC: "2.0", Method: MethodCancel, Params: json.RawMessage(`{"id":` + strconv.FormatUint(id, 10) + `}`)})
		return nil, ctx.Err()
	case <-c.closed:
		c.drop(id)
		return nil, ErrClosed
	}
}

func (c *Conn) Notify(method string, params any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}
	select {
	case <-c.closed:
		return ErrClosed
	default:
	}
	return c.write(notification{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *Conn) drop(id uint64) {
	c.mu.Lock()
	delete(c.out, id)
	c.mu.Unlock()
}

func (c *Conn) write(value any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	encoder := json.NewEncoder(c.w)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return ErrClosed
	}
	return nil
}

func (c *Conn) Serve(ctx context.Context) error {
	finished := make(chan error, 1)
	go func() { finished <- c.read() }()
	select {
	case err := <-finished:
		c.Close()
		c.handlers.Wait()
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case <-ctx.Done():
		c.Close()
		c.handlers.Wait()
		return ctx.Err()
	}
}

func (c *Conn) Close() {
	c.shut.Do(func() {
		c.cancel()
		c.mu.Lock()
		out := c.out
		c.out = map[uint64]*pending{}
		in := c.in
		c.in = map[string]context.CancelFunc{}
		c.mu.Unlock()
		for _, p := range out {
			p.err = ErrClosed
			close(p.done)
		}
		for _, cancel := range in {
			cancel()
		}
	})
}

func (c *Conn) read() error {
	scanner := bufio.NewScanner(c.r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		c.line(scanner.Bytes())
	}
	err := scanner.Err()
	if err == nil {
		return io.EOF
	}
	if errors.Is(err, bufio.ErrTooLong) {
		return fmt.Errorf("rpc: line exceeds %d bytes", maxLineBytes)
	}
	return err
}

func (c *Conn) line(raw []byte) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return
	}
	var msg message
	if err := json.Unmarshal(raw, &msg); err != nil {
		_ = c.write(response{JSONRPC: "2.0", ID: json.RawMessage(`null`), Error: &Error{Code: CodeParseError, Message: "parse error: " + err.Error()}})
		return
	}
	switch {
	case msg.Method == "":
		if isNull(msg.ID) {
			_ = c.write(response{JSONRPC: "2.0", ID: json.RawMessage(`null`), Error: &Error{Code: CodeInvalidRequest, Message: "invalid request: missing method"}})
			return
		}
		c.settle(&msg)
	case isNull(msg.ID):
		c.notify(msg.Method, msg.Params)
	default:
		c.invoke(msg.ID, msg.Method, msg.Params)
	}
}

func isNull(id json.RawMessage) bool {
	return len(id) == 0 || bytes.Equal(bytes.TrimSpace(id), []byte("null"))
}

func (c *Conn) settle(msg *message) {
	id, ok := responseID(msg.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	p := c.out[id]
	delete(c.out, id)
	c.mu.Unlock()
	if p == nil {
		return
	}
	if msg.Error != nil {
		p.err = msg.Error
	} else {
		if len(msg.Result) == 0 {
			msg.Result = json.RawMessage(`null`)
		}
		p.result = msg.Result
	}
	close(p.done)
}

func responseID(raw json.RawMessage) (uint64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0, false
	}
	var id uint64
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if n, err := strconv.ParseUint(text, 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func (c *Conn) admit() bool {
	select {
	case <-c.closed:
		return false
	default:
		c.handlers.Add(1)
		return true
	}
}

func (c *Conn) notify(method string, params json.RawMessage) {
	if method == MethodCancel {
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || isNull(p.ID) {
			return
		}
		c.mu.Lock()
		cancel := c.in[string(bytes.TrimSpace(p.ID))]
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	c.mu.Lock()
	handler := c.handler
	ok := handler != nil && c.admit()
	c.mu.Unlock()
	if !ok {
		return
	}
	go func() {
		defer c.handlers.Done()
		_, _ = handler(c.lifetime, method, params)
	}()
}

func (c *Conn) invoke(id json.RawMessage, method string, params json.RawMessage) {
	key := string(bytes.TrimSpace(id))
	ctx, cancel := context.WithCancel(c.lifetime)
	c.mu.Lock()
	if !c.admit() {
		c.mu.Unlock()
		cancel()
		return
	}
	c.in[key] = cancel
	handler := c.handler
	c.mu.Unlock()
	go func() {
		defer c.handlers.Done()
		defer func() {
			cancel()
			c.mu.Lock()
			delete(c.in, key)
			c.mu.Unlock()
		}()
		var result any
		var err error
		if handler == nil {
			err = &Error{Code: CodeMethodNotFound, Message: "unknown method " + method}
		} else {
			result, err = handler(ctx, method, params)
		}
		resp := response{JSONRPC: "2.0", ID: id}
		switch {
		case err != nil:
			resp.Error = errorOf(err)
		default:
			raw, mErr := json.Marshal(result)
			if mErr != nil {
				resp.Error = &Error{Code: CodeInternalError, Message: mErr.Error()}
			} else {
				resp.Result = raw
			}
		}
		_ = c.write(resp)
	}()
}

func errorOf(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: CodeCancelled, Message: CancelledMessage}
	}
	return &Error{Code: CodeServerError, Message: err.Error()}
}
