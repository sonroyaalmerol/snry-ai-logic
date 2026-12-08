package rpc_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, line := range strings.Split(b.buf.String(), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

type wire struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *rpc.Error      `json:"error"`
}

func parse(t *testing.T, line string) wire {
	t.Helper()
	var msg wire
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		t.Fatalf("line %q is not json: %v", line, err)
	}
	if msg.JSONRPC != "2.0" {
		t.Fatalf("line %q lacks jsonrpc 2.0", line)
	}
	return msg
}

func feed(t *testing.T, lines ...string) (*rpc.Conn, *lockedBuffer, *io.PipeWriter) {
	t.Helper()
	out := &lockedBuffer{}
	inR, inW := io.Pipe()
	conn := rpc.NewConn(inR, out)
	done := make(chan error, 1)
	go func() { done <- conn.Serve(context.Background()) }()
	t.Cleanup(func() {
		_ = inW.Close()
		conn.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("serve did not return")
		}
	})
	for _, line := range lines {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	return conn, out, inW
}

func waitLines(t *testing.T, out *lockedBuffer, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if lines := out.lines(); len(lines) >= n {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d lines, got %q", n, out.lines())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestConnParseAndInvalidRequests(t *testing.T) {
	_, out, _ := feed(t, `{not json`, `{"jsonrpc":"2.0","id":null}`, `{"jsonrpc":"2.0"}`, `   `, `{"jsonrpc":"2.0","id":"missing-method","result":1}`)
	lines := waitLines(t, out, 3)
	first := parse(t, lines[0])
	if first.Error == nil || first.Error.Code != rpc.CodeParseError || string(first.ID) != "null" {
		t.Fatalf("parse error = %+v", first)
	}
	second := parse(t, lines[1])
	if second.Error == nil || second.Error.Code != rpc.CodeInvalidRequest || string(second.ID) != "null" {
		t.Fatalf("null id = %+v", second)
	}
	third := parse(t, lines[2])
	if third.Error == nil || third.Error.Code != rpc.CodeInvalidRequest || string(third.ID) != "null" {
		t.Fatalf("missing method = %+v", third)
	}
}

func TestConnUnknownMethodAndErrors(t *testing.T) {
	_, out, _ := feed(t,
		`{"jsonrpc":"2.0","id":1,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":"two","method":"boom"}`,
	)
	byID := map[string]wire{}
	for _, line := range waitLines(t, out, 2) {
		msg := parse(t, line)
		byID[string(msg.ID)] = msg
	}
	one := byID["1"]
	if one.Error == nil || one.Error.Code != rpc.CodeMethodNotFound || one.Error.Message != "unknown method nope" || one.Method != "" {
		t.Fatalf("unknown method = %+v", one)
	}
	two := byID[`"two"`]
	if two.Error == nil || two.Error.Code != rpc.CodeMethodNotFound || string(two.ID) != `"two"` {
		t.Fatalf("string id must be echoed verbatim: %+v", two)
	}
}

func TestConnRoundTrip(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	core.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "echo":
			return map[string]any{"method": method, "params": params}, nil
		case "fail":
			return nil, errors.New("Wait for the user <before> trying this worker again & again")
		case "coded":
			return nil, &rpc.Error{Code: -4100, Message: "teapot", Data: map[string]int{"x": 1}}
		case "nothing":
			return nil, nil
		}
		return nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "unknown method " + method}
	})
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method == "ping" {
			return "pong", nil
		}
		return nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "unknown method " + method}
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})

	raw, err := peer.Call(context.Background(), "echo", map[string]any{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	var echoed struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(raw, &echoed); err != nil || echoed.Method != "echo" || echoed.Params["x"] != float64(1) {
		t.Fatalf("echo = %s (%v)", raw, err)
	}
	raw, err = peer.Call(context.Background(), "nothing", nil)
	if err != nil || string(raw) != "null" {
		t.Fatalf("nil result = %s (%v)", raw, err)
	}
	_, err = peer.Call(context.Background(), "fail", nil)
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeServerError || rpcErr.Message != "Wait for the user <before> trying this worker again & again" {
		t.Fatalf("error = %v", err)
	}
	_, err = peer.Call(context.Background(), "coded", nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != -4100 || rpcErr.Message != "teapot" || fmt.Sprint(rpcErr.Data) != "map[x:1]" {
		t.Fatalf("coded error = %+v", rpcErr)
	}
	raw, err = core.Call(context.Background(), "ping", rpc.ScopedParams{Ctx: "t1"})
	if err != nil || string(raw) != `"pong"` {
		t.Fatalf("ping = %s (%v)", raw, err)
	}
	raw, err = core.Call(context.Background(), "nope", nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeMethodNotFound {
		t.Fatalf("unknown = %v", err)
	}
}

func TestCallParamsEncoding(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	seen := make(chan string, 16)
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		seen <- string(params)
		return "ok", nil
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	cases := []struct {
		params any
		want   string
	}{
		{nil, `{}`},
		{json.RawMessage(nil), `{}`},
		{json.RawMessage(`{"a":1}`), `{"a":1}`},
		{rpc.ScopedParams{Ctx: "c"}, `{"ctx":"c"}`},
		{map[string]any{"x": []string{"a"}}, `{"x":["a"]}`},
	}
	for i, c := range cases {
		raw, err := core.Call(context.Background(), "m", c.params)
		if err != nil || string(raw) != `"ok"` {
			t.Fatalf("case %d: result = %s (%v)", i, raw, err)
		}
		select {
		case got := <-seen:
			if got != c.want {
				t.Fatalf("case %d: params = %s, want %s", i, got, c.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("peer never received the call")
		}
	}
	if _, err := core.Call(context.Background(), "m", make(chan int)); err == nil {
		t.Fatal("unencodable params must fail before sending")
	} else {
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeInvalidParams {
			t.Fatalf("unencodable params error = %v", err)
		}
	}
	if err := core.Notify("m", make(chan int)); err == nil {
		t.Fatal("unencodable notification params must fail")
	}
}

func TestConnNotifications(t *testing.T) {
	got := make(chan wire, 4)
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		got <- wire{Method: method, Params: params}
		return nil, nil
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	if err := core.Notify(rpc.MethodToolUpdate, rpc.ToolUpdateParams{Ctx: "t1", CallID: "call-1", Text: "⚙ step"}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-got:
		if msg.Method != "tool.update" || string(msg.Params) != `{"ctx":"t1","callId":"call-1","text":"⚙ step"}` {
			t.Fatalf("notification = %+v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification not delivered")
	}
}

func TestConnInboundCancel(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	out := &lockedBuffer{}
	inR, inW := io.Pipe()
	conn := rpc.NewConn(inR, out)
	conn.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	go func() { _ = conn.Serve(context.Background()) }()
	t.Cleanup(func() {
		_ = inW.Close()
		conn.Close()
	})

	go func() {
		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":7,"method":"hang"}`+"\n"+`{"jsonrpc":"2.0","method":"$/cancel","params":{"id":"other"}}`+"\n")
	}()
	<-started
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","method":"$/cancel","params":{"id":7}}`+"\n")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("handler context was not cancelled")
	}
	lines := waitLines(t, out, 1)
	msg := parse(t, lines[0])
	if msg.Error == nil || msg.Error.Code != rpc.CodeCancelled || msg.Error.Message != rpc.CancelledMessage || string(msg.ID) != "7" {
		t.Fatalf("cancelled response = %+v", msg)
	}
	if extra := out.lines(); len(extra) != 1 {
		t.Fatalf("unexpected extra frames %q", extra)
	}
}

func TestConnOutboundCancelNotifiesPeer(t *testing.T) {
	hanging := make(chan json.RawMessage, 1)
	peerDone := make(chan struct{})
	var hang atomic.Bool
	hang.Store(true)
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if !hang.Swap(false) {
			return "answered", nil
		}
		hanging <- params
		<-ctx.Done()
		close(peerDone)
		return nil, ctx.Err()
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		_, err := core.Call(ctx, "ui.select", rpc.UISelectParams{Title: "pick", Options: []string{"a", "b"}})
		errs <- err
	}()
	var params json.RawMessage
	select {
	case params = <-hanging:
	case <-time.After(5 * time.Second):
		t.Fatal("peer never received the call")
	}
	var p rpc.UISelectParams
	if err := json.Unmarshal(params, &p); err != nil || p.Title != "pick" || len(p.Options) != 2 {
		t.Fatalf("peer params = %s (%v)", params, err)
	}
	cancel()
	select {
	case err := <-errs:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("call error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call did not return after cancellation")
	}
	select {
	case <-peerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("peer handler was not cancelled through $/cancel")
	}
	raw, err := core.Call(context.Background(), "ui.select", rpc.UISelectParams{Title: "again"})
	if err != nil || string(raw) != `"answered"` {
		t.Fatalf("connection must stay usable: %s (%v)", raw, err)
	}
}

func TestConnCloseFailsPendingCalls(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	errs := make(chan error, 1)
	go func() {
		_, err := core.Call(context.Background(), "hang", nil)
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	core.Close()
	select {
	case err := <-errs:
		if !errors.Is(err, rpc.ErrClosed) {
			t.Fatalf("pending call error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending call survived Close")
	}
	if _, err := core.Call(context.Background(), "x", nil); !errors.Is(err, rpc.ErrClosed) {
		t.Fatalf("call after close = %v", err)
	}
	if err := core.Notify("x", nil); !errors.Is(err, rpc.ErrClosed) {
		t.Fatalf("notify after close = %v", err)
	}
}

func TestConnPeerCloseCancelsItsCalls(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	peer := rpc.NewConn(peerIn, peerOut)
	peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	errs := make(chan error, 1)
	go func() {
		_, err := core.Call(context.Background(), "hang", nil)
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	peer.Close()
	select {
	case err := <-errs:
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != rpc.CodeCancelled {
			t.Fatalf("a closing peer must answer its pending calls with a cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending call survived the peer closing")
	}
}

func TestConnTransportCloseEndsServe(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	core.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		return "ok", nil
	})
	errs := make(chan error, 2)
	go func() { errs <- core.Serve(context.Background()) }()
	go func() {
		_, err := core.Call(context.Background(), "hang", nil)
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	_ = peerIn.Close()
	_ = peerOut.Close()
	deadline := time.After(5 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case err := <-errs:
			if err != nil && !errors.Is(err, rpc.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("error %d = %v", i, err)
			}
		case <-deadline:
			t.Fatal("a closed transport must end Serve and fail pending calls")
		}
	}
	core.Close()
}

func TestConnServeReturnsNilOnEOF(t *testing.T) {
	_, out, inW := feed(t, `{}`)
	msg := parse(t, waitLines(t, out, 1)[0])
	if msg.Error == nil || msg.Error.Code != rpc.CodeInvalidRequest || string(msg.ID) != "null" {
		t.Fatalf("response = %+v", msg)
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestConnServeDrainsInboundHandlersAfterEOF(t *testing.T) {
	out := &lockedBuffer{}
	inR, inW := io.Pipe()
	conn := rpc.NewConn(inR, out)
	t.Cleanup(func() {
		_ = inW.Close()
		conn.Close()
	})
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	conn.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		started <- struct{}{}
		<-release
		return "late " + method, nil
	})
	done := make(chan error, 1)
	go func() { done <- conn.Serve(context.Background()) }()
	_, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"init","params":{}}`+"\n"+`{"jsonrpc":"2.0","method":"tool.update","params":{"text":"x"}}`+"\n")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("inbound handlers never started")
		}
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("serve returned at EOF while inbound handlers were still running")
	case <-time.After(50 * time.Millisecond):
	}
	if lines := out.lines(); len(lines) != 0 {
		t.Fatalf("handlers must still be running at EOF, got %q", lines)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after the inbound handlers finished")
	}
	lines := out.lines()
	if len(lines) != 1 {
		t.Fatalf("lines = %q, want only the request response", lines)
	}
	msg := parse(t, lines[0])
	if string(msg.ID) != "1" || msg.Error != nil || string(msg.Result) != `"late init"` {
		t.Fatalf("response = %+v", msg)
	}
}

func TestConnServeBoundsInboundHandlersAtEOF(t *testing.T) {
	out := &lockedBuffer{}
	inR, inW := io.Pipe()
	conn := rpc.NewConn(inR, out)
	t.Cleanup(func() {
		_ = inW.Close()
		conn.Close()
	})
	started := make(chan struct{})
	conn.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	done := make(chan error, 1)
	go func() { done <- conn.Serve(context.Background()) }()
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":"slow","method":"tool.execute","params":{}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("inbound handler never started")
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a handler that observes its context must bound the drain")
	}
	lines := out.lines()
	if len(lines) != 1 {
		t.Fatalf("lines = %q", lines)
	}
	msg := parse(t, lines[0])
	if string(msg.ID) != `"slow"` || msg.Error == nil || msg.Error.Code != rpc.CodeCancelled || msg.Error.Message != rpc.CancelledMessage {
		t.Fatalf("response = %+v", msg)
	}
}

func TestConnServeHonoursContext(t *testing.T) {
	inR, inW := io.Pipe()
	t.Cleanup(func() { _ = inW.Close() })
	conn := rpc.NewConn(inR, &lockedBuffer{})
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() { errs <- conn.Serve(ctx) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case err := <-errs:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve ignored its context")
	}
	if ctxErr := conn.Context().Err(); !errors.Is(ctxErr, context.Canceled) {
		t.Fatalf("context after serve = %v", ctxErr)
	}
}

func TestConnServeWaitsForHandlersAfterCancel(t *testing.T) {
	inR, inW := io.Pipe()
	t.Cleanup(func() { _ = inW.Close() })
	conn := rpc.NewConn(inR, io.Discard)
	t.Cleanup(conn.Close)
	started := make(chan struct{}, 2)
	var finished atomic.Bool
	conn.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		started <- struct{}{}
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		finished.Store(true)
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- conn.Serve(ctx) }()
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"hang"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("inbound handler never started")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve ignored its context")
	}
	if !finished.Load() {
		t.Fatal("serve returned before the cancelled inbound handler finished")
	}
	go func() {
		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"hang"}`+"\n"+`{"jsonrpc":"2.0","method":"tool.update","params":{"text":"late"}}`+"\n")
	}()
	select {
	case <-started:
		t.Fatal("a frame that arrives after Serve was cancelled must be dropped")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestConnSerializedWrites(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	t.Cleanup(func() {
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	core := rpc.NewConn(coreIn, coreOut)
	t.Cleanup(core.Close)
	frames := make(chan string, 128)
	go func() {
		reader := bufio.NewReader(peerIn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				close(frames)
				return
			}
			frames <- line
		}
	}()
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := core.Notify("n", map[string]int{"i": i}); err != nil {
				t.Errorf("notify %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	seen := map[int]bool{}
	for len(seen) < 64 {
		select {
		case line := <-frames:
			var msg wire
			var p struct {
				I int `json:"i"`
			}
			if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.Method != "n" || json.Unmarshal(msg.Params, &p) != nil {
				t.Fatalf("interleaved frame %q (%v)", line, err)
			}
			if seen[p.I] {
				t.Fatalf("duplicate frame for %d", p.I)
			}
			seen[p.I] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("read only %d frames", len(seen))
		}
	}
}
