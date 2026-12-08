package rpc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/compaction"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports/portstest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/quota"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc/rpctest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/runstore"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker/workertest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

const (
	startPrompt = "Refactor the scheduler to inject a clock and add deterministic tests."
	piResponse  = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"See retry.go:4 and retry.go:40."}]}}`
)

type harness struct {
	t         *testing.T
	ctx       context.Context
	agentDir  string
	project   string
	fake      *portstest.Fake
	runner    *workertest.Runner
	adapter   *rpctest.Adapter
	server    *rpc.Server
	core      *rpc.Conn
	peer      *rpc.Conn
	endpoints quota.Endpoints
}

func newHarness(t *testing.T, opts ...rpc.ServerOption) *harness {
	t.Helper()
	h := &harness{
		t:        t,
		ctx:      context.Background(),
		agentDir: t.TempDir(),
		project:  initRepo(t),
	}
	h.startQuotaServer()
	h.fake = portstest.New(h.agentDir, h.project)
	h.fake.SetCurrentModel(&ports.Current{Provider: "zai", ID: "glm-5.4"})
	h.fake.FindFn = func(provider, id string) (ports.ModelRef, bool) {
		return ports.ModelRef{Provider: provider, ID: id}, true
	}
	h.fake.APIKeyFn = func(context.Context, string) (string, error) { return "mock-key", nil }
	h.runner = &workertest.Runner{}
	h.runner.Handler = h.route
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	h.core = rpc.NewConn(coreIn, coreOut)
	h.server = rpc.NewServer(h.core, append([]rpc.ServerOption{rpc.WithRunner(h.runner), rpc.WithEndpoints(h.endpoints)}, opts...)...)
	h.peer = rpc.NewConn(peerIn, peerOut)
	h.adapter = rpctest.NewAdapter(h.fake)
	h.adapter.Attach(h.peer)
	go func() { _ = h.core.Serve(context.Background()) }()
	go func() { _ = h.peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		h.core.Close()
		h.peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	return h
}

func (h *harness) startQuotaServer() {
	h.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/glm":
			_, _ = w.Write([]byte(`{"success":true,"data":{"limits":[{"percentage":0}]}}`))
		case "/mimo":
			_, _ = w.Write([]byte(`{"included":{"session":{"remaining_percent":8}}}`))
		case "/go":
			_, _ = w.Write([]byte(`{"usage":{"rolling":{"status":"ok","percent":0},"weekly":{"status":"ok","percent":0},"monthly":{"status":"ok","percent":0}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	h.t.Cleanup(srv.Close)
	h.endpoints = quota.Endpoints{GLM: srv.URL + "/glm", Mimo: srv.URL + "/mimo", Go: srv.URL + "/go"}
}

func (h *harness) route(call workertest.Call) (worker.Result, error) {
	if call.Name == "git" && slices.Equal(call.Args, []string{"rev-parse", "--verify", "HEAD"}) {
		return worker.ExecRunner{}.Run(context.Background(), call.Name, call.Args, call.Opts, nil)
	}
	switch {
	case call.Name == "agy" && call.Args[0] == "usage":
		return workertest.OK(`{"command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":0.5}]}]}}}`), nil
	case call.Name == "pi":
		return workertest.OK(piResponse), nil
	case len(call.Args) > 0 && call.Args[0] == "rev-parse":
		return workertest.OK(h.project), nil
	}
	return workertest.OK(""), nil
}

func (h *harness) init() int {
	h.t.Helper()
	call[rpc.InitResult](h.t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir})
	call[json.RawMessage](h.t, h.peer, h.ctx, rpc.MethodEventSessionStart, rpc.ScopedParams{Ctx: "session"})
	return len(h.adapter.Received())
}

func call[R any](t *testing.T, conn *rpc.Conn, ctx context.Context, method string, params any) R {
	t.Helper()
	raw, err := conn.Call(ctx, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var res R
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("%s: result %s: %v", method, raw, err)
	}
	return res
}

func callRaw(t *testing.T, conn *rpc.Conn, ctx context.Context, method string, params any) string {
	t.Helper()
	raw, err := conn.Call(ctx, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return string(raw)
}

func failCall(t *testing.T, conn *rpc.Conn, ctx context.Context, method string, params any) *rpc.Error {
	t.Helper()
	_, err := conn.Call(ctx, method, params)
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("%s: error = %v, want *rpc.Error", method, err)
	}
	return rpcErr
}

func (h *harness) received(method string) []rpctest.Received {
	var out []rpctest.Received
	for _, r := range h.adapter.Received() {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

func (h *harness) last(method string) rpctest.Received {
	h.t.Helper()
	got := h.received(method)
	if len(got) == 0 {
		h.t.Fatalf("adapter never received %s (got %v)", method, h.methods())
	}
	return got[len(got)-1]
}

func (h *harness) methods() []string {
	var out []string
	for _, r := range h.adapter.Received() {
		out = append(out, r.Method)
	}
	return out
}

func (h *harness) runDir() string {
	h.t.Helper()
	runs, err := os.ReadDir(runstore.New(h.agentDir).RunsDir())
	must(h.t, err)
	if len(runs) != 1 {
		h.t.Fatalf("runs = %d, want exactly one", len(runs))
	}
	return filepath.Join(runstore.New(h.agentDir).RunsDir(), runs[0].Name())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	must(t, os.WriteFile(filepath.Join(repo, "retry.go"), []byte("package retry\n"), 0o600))
	git(t, repo, "add", "-A")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init")
	return repo
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestServerInitAndDescribe(t *testing.T) {
	h := newHarness(t, rpc.WithVersion("9.9.9"))
	err := failCall(t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	if err.Code != rpc.CodeInvalidRequest || err.Message != "describe before init" {
		t.Fatalf("describe before init = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{})
	if err.Code != rpc.CodeInvalidParams || err.Message != "init requires agentDir" {
		t.Fatalf("init without agentDir = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "x"})
	if err.Code != rpc.CodeInvalidRequest || err.Message != "event.input before init" {
		t.Fatalf("event before init = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Tool: "mwp_start"})
	if err.Code != rpc.CodeInvalidRequest || err.Message != "tool.execute before init" {
		t.Fatalf("tool before init = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, "bogus", nil)
	if err.Code != rpc.CodeMethodNotFound || err.Message != "unknown method bogus" {
		t.Fatalf("unknown method = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodUINotify, rpc.UINotifyParams{Level: "info", Message: "x"})
	if err.Code != rpc.CodeMethodNotFound {
		t.Fatalf("host methods are outbound only: %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodInit, json.RawMessage(`{"agentDir":5}`))
	if err.Code != rpc.CodeInvalidParams || !strings.HasPrefix(err.Message, "invalid params: ") {
		t.Fatalf("bad init params = %+v", err)
	}

	init := call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{
		AgentDir:        h.agentDir,
		PiBinary:        "pi-custom",
		ScoutExtension:  "/scout.ts",
		OllamaExtension: "/ollama.ts",
	})
	if init.Protocol != rpc.Protocol || init.Version != "9.9.9" {
		t.Fatalf("init = %+v", init)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir})
	if err.Code != rpc.CodeInvalidRequest || err.Message != "already initialized" {
		t.Fatalf("second init = %+v", err)
	}

	desc := call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	var tools []string
	for _, tool := range desc.Tools {
		tools = append(tools, tool.Name)
	}
	if !slices.Equal(tools, []string{"mwp_start", "mwp_control", "mwp_handoff", "agy_worker", "implement_worker"}) {
		t.Fatalf("tools = %q", tools)
	}
	var commands []string
	for _, cmd := range desc.Commands {
		commands = append(commands, cmd.Name)
	}
	if !slices.Equal(commands, []string{"mwp", "mwp-begin", "mwp-next", "mwp-pause", "mwp-continue", "mwp-override", "model-replacement-clear", "mwp-workers"}) {
		t.Fatalf("commands = %q", commands)
	}
	reference := engine.New(h.fake, nil, nil, engine.Config{}).Describe()
	for i := range desc.Tools {
		if string(desc.Tools[i].Parameters) != string(reference.Tools[i].Parameters) {
			t.Fatalf("%s schema changed over the wire", desc.Tools[i].Name)
		}
	}
	if len(h.methods()) != 0 {
		t.Fatalf("init and describe must not touch the host: %v", h.methods())
	}
}

func TestServerSessionStartAndInputRoundTrip(t *testing.T) {
	h := newHarness(t)
	base := h.init()
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodEventSessionStart, rpc.ScopedParams{Ctx: "evt-1"}); got != "null" {
		t.Fatalf("session_start = %s", got)
	}
	if got := string(h.last("session.customEntries").Params); got != `{"ctx":"evt-1","type":"mwp-stage"}` {
		t.Fatalf("customEntries = %s", got)
	}
	if got := string(h.last("tools.active").Params); got != `{"ctx":"evt-1"}` {
		t.Fatalf("tools.active = %s", got)
	}
	for _, r := range h.adapter.Received()[base:] {
		if r.Token != "evt-1" {
			t.Fatalf("%s carried ctx %q", r.Method, r.Token)
		}
	}

	raw := callRaw(t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "evt-2", Text: startPrompt, Source: "interactive"})
	if raw != `{"action":"handled","sendAfter":{"text":"/mwp","opts":{"expandPromptTemplates":true}}}` {
		t.Fatalf("input = %s", raw)
	}
	notify := h.last("ui.notify")
	if string(notify.Params) != `{"ctx":"evt-2","level":"info","message":"Opening a fresh MWP Research session."}` {
		t.Fatalf("notify = %s", notify.Params)
	}
	if got := string(h.last("session.isIdle").Params); got != `{"ctx":"evt-2"}` {
		t.Fatalf("isIdle = %s", got)
	}
	if !slices.Equal(h.runner.Names(), []string{"git"}) || !slices.Equal(h.runner.Calls()[0].Args, []string{"rev-parse", "--verify", "HEAD"}) || h.runner.Calls()[0].Opts.Cwd != h.project {
		t.Fatalf("git probe = %+v", h.runner.Calls())
	}
	raw = callRaw(t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "evt-3", Text: "hello", Source: "interactive"})
	if raw != "{}" {
		t.Fatalf("plain input = %s", raw)
	}
	raw = callRaw(t, h.peer, h.ctx, rpc.MethodEventToolCall, rpc.EventToolCallParams{Ctx: "evt-4", ToolName: "bash", Input: map[string]any{"command": "ls"}})
	if raw != "{}" {
		t.Fatalf("tool_call without a stage = %s", raw)
	}
}

func TestServerCommandStartsNewSessionThroughSetupRun(t *testing.T) {
	h := newHarness(t)
	h.init()
	call[json.RawMessage](t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "evt", Text: startPrompt, Source: "interactive"})
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodCommandRun, rpc.CommandRunParams{Ctx: "cmd-1", Name: "mwp", Args: ""}); got != "null" {
		t.Fatalf("command.run = %s", got)
	}
	if got := string(h.last("session.waitForIdle").Params); got != `{"ctx":"cmd-1"}` {
		t.Fatalf("waitForIdle = %s", got)
	}
	newSession := h.last("session.newSession")
	if newSession.Token != "cmd-1" {
		t.Fatalf("newSession ctx = %q", newSession.Token)
	}
	var p rpc.SessionNewSessionParams
	must(t, json.Unmarshal(newSession.Params, &p))
	if len(p.Entries) != 1 || p.Entries[0].Type != "mwp-stage" || p.SetupID == "" {
		t.Fatalf("newSession = %s", newSession.Params)
	}
	var marker ports.Marker
	must(t, json.Unmarshal(p.Entries[0].Data, &marker))
	if marker.Stage != 0 || !workflow.ValidRunID(marker.ID) || marker.Primary == nil || *marker.Primary != (ports.Current{Provider: "zai", ID: "glm-5.4"}) {
		t.Fatalf("marker entry = %s", p.Entries[0].Data)
	}
	if p.Send == nil || *p.Send != (ports.SendSpec{Text: "/mwp-begin --inherit", Opts: ports.SendOpts{ExpandTemplates: true}}) {
		t.Fatalf("send = %+v", p.Send)
	}
	sent := h.adapter.Sent()
	if len(sent) != 1 || sent[0].Method != rpc.MethodSetupRun || string(sent[0].Params) != fmt.Sprintf(`{"ctx":"cmd-1","setupId":%q,"sessionId":%q}`, p.SetupID, h.fake.SessionID()) {
		t.Fatalf("adapter → core requests = %+v", sent)
	}
	run := h.runDir()
	if run != runstore.New(h.agentDir).RunDir(marker.ID) {
		t.Fatalf("run dir = %s, want %s", run, runstore.New(h.agentDir).RunDir(marker.ID))
	}
	state, err := os.ReadFile(filepath.Join(run, "state.json"))
	must(t, err)
	if string(state) != fmt.Sprintf(`{"sessionId":%q,"stage":0}`, h.fake.SessionID()) {
		t.Fatalf("state.json = %s", state)
	}
	info, err := os.Stat(filepath.Join(run, "state.json"))
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %v", info.Mode())
	}
	if entries := h.fake.CustomEntries(workflow.MarkerType); len(entries) != 1 || string(entries[0]) != string(p.Entries[0].Data) {
		t.Fatalf("new session entries = %s", entries)
	}
	if last := h.fake.Messages[len(h.fake.Messages)-1]; last.Text != "/mwp-begin --inherit" || !last.Opts.ExpandTemplates {
		t.Fatalf("new session message = %+v", last)
	}
	err2 := failCall(t, h.peer, h.ctx, rpc.MethodSetupRun, rpc.SetupRunParams{SetupID: p.SetupID, SessionID: "again"})
	if err2.Code != rpc.CodeInvalidParams || err2.Message != "unknown setupId "+p.SetupID {
		t.Fatalf("setup ids are single use: %+v", err2)
	}
}

func TestServerNewSessionOutcomes(t *testing.T) {
	h := newHarness(t)
	h.init()
	h.fake.NewSessionFn = func(context.Context, ports.NewSessionSpec) (bool, error) {
		return true, nil
	}
	call[json.RawMessage](t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "evt", Text: startPrompt, Source: "interactive"})
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodCommandRun, rpc.CommandRunParams{Ctx: "cmd", Name: "mwp"}); got != "null" {
		t.Fatalf("cancelled new session must not fail the command: %s", got)
	}
	notify := h.last("ui.notify")
	var n rpc.UINotifyParams
	must(t, json.Unmarshal(notify.Params, &n))
	if n.Ctx != "cmd" || n.Level != "warning" || !strings.HasPrefix(n.Message, "Research session was not started. Task saved in ") {
		t.Fatalf("notify = %s", notify.Params)
	}

	h.fake.NewSessionFn = func(context.Context, ports.NewSessionSpec) (bool, error) {
		return false, fmt.Errorf("new session rejected <verbatim>")
	}
	call[json.RawMessage](t, h.peer, h.ctx, rpc.MethodEventInput, rpc.EventInputParams{Ctx: "evt", Text: startPrompt, Source: "interactive"})
	err := failCall(t, h.peer, h.ctx, rpc.MethodCommandRun, rpc.CommandRunParams{Ctx: "cmd", Name: "mwp"})
	if err.Code != rpc.CodeServerError || err.Message != "new session rejected <verbatim>" {
		t.Fatalf("new session error = %+v", err)
	}
}

func TestServerToolExecute(t *testing.T) {
	h := newHarness(t)
	base := h.init()
	raw := callRaw(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{
		Ctx:    "tool-1",
		Tool:   "mwp_start",
		CallID: "call-1",
		Params: json.RawMessage(`{"task":"Refactor the scheduler to inject a clock and add deterministic tests."}`),
	})
	if raw != `{"text":"Opening a fresh Research session when this turn settles.","terminate":true}` {
		t.Fatalf("mwp_start = %s", raw)
	}
	for _, r := range h.adapter.Received()[base:] {
		if r.Token != "tool-1" {
			t.Fatalf("%s carried ctx %q, want the tool request token", r.Method, r.Token)
		}
	}
	err := failCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-2", Tool: "mwp_control", CallID: "call-2", Params: json.RawMessage(`{"action":"pause"}`)})
	if err.Code != rpc.CodeServerError || err.Message != "No active workflow stage here. For new work use mwp_start." {
		t.Fatalf("mwp_control error = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-3", Tool: "mwp_start", CallID: "call-3", Params: json.RawMessage(`{"task":"Another task that is long enough to start a workflow"}`)})
	if err.Code != rpc.CodeServerError || err.Message != "A workflow is already queued." {
		t.Fatalf("queued error = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-4", Tool: "nope", CallID: "call-4", Params: json.RawMessage(`{}`)})
	if err.Code != rpc.CodeServerError || err.Message != `unknown tool "nope"` {
		t.Fatalf("unknown tool = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-5", Tool: "mwp_handoff", CallID: "call-5", Params: json.RawMessage(`{"outcome":`)})
	if err.Code != rpc.CodeInvalidParams || !strings.HasPrefix(err.Message, "invalid params: ") {
		t.Fatalf("broken params = %+v", err)
	}
	err = failCall(t, h.peer, h.ctx, rpc.MethodCommandRun, rpc.CommandRunParams{Ctx: "cmd", Name: "nope"})
	if err.Code != rpc.CodeServerError || err.Message != `unknown command "nope"` {
		t.Fatalf("unknown command = %+v", err)
	}
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodCommandRun, rpc.CommandRunParams{Ctx: "cmd", Name: "mwp-next", Args: ""}); got != "null" {
		t.Fatalf("a command that only notifies must succeed: %s", got)
	}
	if got := string(h.last("ui.notify").Params); got != `{"ctx":"cmd","level":"warning","message":"No MWP stage in this session."}` {
		t.Fatalf("mwp-next notify = %s", got)
	}
}

func TestServerScoutStreamsToolUpdates(t *testing.T) {
	h := newHarness(t)
	h.init()
	res := call[engine.ToolResult](t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{
		Ctx:    "tool-scout",
		Tool:   "agy_worker",
		CallID: "call-scout",
		Params: json.RawMessage(`{"prompt":"Map the architecture"}`),
	})
	if res.IsError || res.Terminate || res.Details["model"] != "zai/glm-5.3-flash" || res.Details["exitCode"] != float64(0) {
		t.Fatalf("result = %+v", res)
	}
	if !strings.HasPrefix(res.Text, "See retry.go (line unverified) and retry.go (line unverified).\nActivity log: ") {
		t.Fatalf("text = %q", res.Text)
	}
	updates := h.received(rpc.MethodToolUpdate)
	if len(updates) == 0 {
		t.Fatalf("no tool.update notifications: %v", h.methods())
	}
	var update rpc.ToolUpdateParams
	must(t, json.Unmarshal(updates[len(updates)-1].Params, &update))
	if update.Ctx != "tool-scout" || update.CallID != "call-scout" || !strings.Contains(update.Text, "Scout zai/glm-5.3-flash") || !strings.Contains(update.Text, "log: ") {
		t.Fatalf("update = %+v", update)
	}
	for _, u := range updates {
		if u.Token != "tool-scout" {
			t.Fatalf("tool.update carried ctx %q, want the tool.execute token", u.Token)
		}
	}
	find := h.last("models.find")
	if find.Token != "tool-scout" || string(find.Params) != `{"ctx":"tool-scout","provider":"zai","id":"glm-5.3-flash"}` {
		t.Fatalf("models.find = %s (ctx %q)", find.Params, find.Token)
	}
	key := h.last("models.apiKey")
	if key.Token != "tool-scout" || string(key.Params) != `{"ctx":"tool-scout","provider":"zai"}` {
		t.Fatalf("models.apiKey = %s (ctx %q)", key.Params, key.Token)
	}
	if !slices.Equal(h.runner.Names(), []string{"git", "pi"}) {
		t.Fatalf("commands = %v", h.runner.Names())
	}
}

func TestServerBeforeCompact(t *testing.T) {
	h := newHarness(t)
	h.init()
	h.fake.CompleteFn = func(_ context.Context, req ports.CompleteRequest) (ports.CompleteResponse, error) {
		if req.MaxTokens != compaction.MaxTokens || req.Reasoning != compaction.Reasoning || req.CacheRetention != compaction.CacheRetention || req.SessionID == "" || req.Model != (ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"}) {
			t.Errorf("complete request = %+v", req)
		}
		return ports.CompleteResponse{StopReason: "stop", Content: []ports.ContentBlock{{Type: "text", Text: "SUMMARY"}}, Usage: json.RawMessage(`{"totalTokens":5}`)}, nil
	}
	raw := callRaw(t, h.peer, h.ctx, rpc.MethodEventBeforeCompact, rpc.EventBeforeCompactParams{
		Ctx:   "compact-1",
		Event: compaction.Event{Reason: "manual", CustomInstructions: "focus", PreviousSummary: "earlier", Transcript: "transcript", ModifiedPaths: []string{"b.go", "a.go"}},
	})
	if raw != `{"cancel":false,"summary":"SUMMARY\n\nModified paths tracked by Pi: a.go, b.go","modelId":"glm-5.3-flash","provider":"zai","usage":{"totalTokens":5}}` {
		t.Fatalf("before_compact = %s", raw)
	}
	complete := h.last("models.complete")
	if complete.Token != "compact-1" {
		t.Fatalf("models.complete ctx = %q", complete.Token)
	}
	var req rpc.ModelsCompleteParams
	must(t, json.Unmarshal(complete.Params, &req))
	if req.Ctx != "compact-1" || req.SystemPrompt != compaction.SystemPrompt || len(req.Messages) != 1 || !strings.Contains(req.Messages[0].Content, compaction.UserContent("focus", "earlier", "transcript")) || req.Model.Key() != "zai/glm-5.3-flash" {
		t.Fatalf("models.complete = %s", complete.Params)
	}
	for _, method := range []string{"env.agentDir", "env.now", "env.newId"} {
		if got := h.last(method).Token; got != "compact-1" {
			t.Fatalf("%s ctx = %q", method, got)
		}
	}

	h.fake.AppendEntry(workflow.MarkerType, map[string]any{"id": "run-abc123", "stage": 1})
	raw = callRaw(t, h.peer, h.ctx, rpc.MethodEventBeforeCompact, rpc.EventBeforeCompactParams{
		Ctx:   "compact-2",
		Event: compaction.Event{Reason: "threshold", Transcript: "transcript"},
	})
	if raw != `{"cancel":true}` {
		t.Fatalf("threshold compaction inside a stage = %s", raw)
	}
}

func TestServerAgentEndAndSettledPickReplacement(t *testing.T) {
	h := newHarness(t)
	h.fake.AvailableFn = func() []ports.ModelRef {
		return []ports.ModelRef{{Provider: "ollama-cloud", ID: "mimo-v2.6-flash"}}
	}
	h.fake.SelectFn = func(_ context.Context, _ string, options []string) (string, bool) {
		return options[0], true
	}
	base := h.init()
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodEventAgentEnd, rpc.EventAgentEndParams{Ctx: "end", LastAssistant: engine.AssistantMessage{StopReason: "error", ErrorMessage: "429 quota"}}); got != "null" {
		t.Fatalf("agent_end = %s", got)
	}
	if got := h.methods(); len(got) != base+1 || got[base] != "models.current" || h.adapter.Received()[base].Token != "end" {
		t.Fatalf("agent_end only reads the current model: %v", got)
	}
	before := time.Now().UnixMilli()
	if got := callRaw(t, h.peer, h.ctx, rpc.MethodEventAgentSettled, rpc.EventAgentSettledParams{Ctx: "settled-1"}); got != "null" {
		t.Fatalf("agent_settled = %s", got)
	}
	selectCall := h.last("ui.select")
	var p rpc.UISelectParams
	must(t, json.Unmarshal(selectCall.Params, &p))
	if selectCall.Token != "settled-1" || p.Title != availability.SelectReplacementTitle(availability.RolePrimary, "zai/glm-5.4", "429") {
		t.Fatalf("select = %s", selectCall.Params)
	}
	if len(p.Options) != 2 || !strings.HasPrefix(p.Options[0], "ollama-cloud/mimo-v2.6-flash — ") || p.Options[1] != availability.WaitOption {
		t.Fatalf("options = %q", p.Options)
	}
	if got := string(h.last("models.setModel").Params); got != `{"ctx":"settled-1","model":{"provider":"ollama-cloud","id":"mimo-v2.6-flash"}}` {
		t.Fatalf("set_model = %s", got)
	}
	notify := h.last("ui.notify")
	if string(notify.Params) != `{"ctx":"settled-1","level":"info","message":"Using ollama-cloud/mimo-v2.6-flash for future turns. The failed prompt was not resent."}` {
		t.Fatalf("notify = %s", notify.Params)
	}
	for _, r := range h.adapter.Received()[base+1:] {
		if r.Token != "settled-1" {
			t.Fatalf("%s carried ctx %q", r.Method, r.Token)
		}
	}
	if got := string(h.last("env.now").Params); got != `{"ctx":"settled-1"}` {
		t.Fatalf("env.now = %s", got)
	}
	var saved *availability.Replacement
	saved, err := availability.LoadReplacement(h.agentDir, availability.RolePrimary)
	must(t, err)
	after := time.Now().UnixMilli()
	if saved == nil || saved.Original != "zai/glm-5.4" || saved.Selected != "ollama-cloud/mimo-v2.6-flash" || saved.Blocked != "zai/glm-5.4" || saved.BlockedPool != "zai" || saved.CheckAfter < before+availability.CooldownMillis || saved.CheckAfter > after+availability.CooldownMillis {
		t.Fatalf("replacement = %+v", saved)
	}
}

func TestServerInboundCancelReachesHostCalls(t *testing.T) {
	h := newHarness(t)
	logs := filepath.Join(h.agentDir, "workflows", "mwp", "logs")
	must(t, os.MkdirAll(logs, 0o700))
	must(t, os.WriteFile(filepath.Join(logs, "x.log"), []byte("# Reviewer m\n# started then\n# finished now (1s): done\n"), 0o600))
	h.core.Close()
	h.peer.Close()

	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	t.Cleanup(func() {
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	core := rpc.NewConn(coreIn, coreOut)
	rpc.NewServer(core, rpc.WithRunner(h.runner))
	go func() { _ = core.Serve(context.Background()) }()
	t.Cleanup(core.Close)
	reader := bufio.NewReader(peerIn)
	var writeMu sync.Mutex
	send := func(v any) {
		t.Helper()
		writeMu.Lock()
		defer writeMu.Unlock()
		encoder := json.NewEncoder(peerOut)
		encoder.SetEscapeHTML(false)
		must(t, encoder.Encode(v))
	}
	next := func() wire {
		t.Helper()
		line, err := reader.ReadString('\n')
		must(t, err)
		return parse(t, line)
	}
	roundTrip := func(id int, method string, params any) wire {
		t.Helper()
		send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		for {
			resp := next()
			if resp.Method == "" && string(resp.ID) == fmt.Sprint(id) {
				return resp
			}
			t.Fatalf("unexpected frame while waiting for %d: %+v", id, resp)
		}
	}
	init := roundTrip(1, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir})
	if init.Error != nil || string(init.Result) != `{"protocol":1,"version":"dev"}` {
		t.Fatalf("init = %+v", init)
	}

	send(map[string]any{"jsonrpc": "2.0", "id": 501, "method": rpc.MethodCommandRun, "params": rpc.CommandRunParams{Ctx: "cmd", Name: "mwp-workers"}})
	selectCall := next()
	if selectCall.Method != rpc.MethodUISelect {
		t.Fatalf("expected ui.select, got %+v", selectCall)
	}
	var p rpc.UISelectParams
	must(t, json.Unmarshal(selectCall.Params, &p))
	if p.Ctx != "cmd" || p.Title != worker.SelectWorkerLogs || len(p.Options) != 1 || !strings.HasSuffix(p.Options[0], " — x.log") {
		t.Fatalf("select = %s", selectCall.Params)
	}
	send(map[string]any{"jsonrpc": "2.0", "method": rpc.MethodCancel, "params": map[string]any{"id": 501}})
	cancelNotice := next()
	if cancelNotice.Method != rpc.MethodCancel || string(cancelNotice.Params) != fmt.Sprintf(`{"id":%s}`, selectCall.ID) {
		t.Fatalf("the pending host call must be cancelled too: %+v", cancelNotice)
	}
	result := next()
	if string(result.ID) != "501" || result.Error == nil || result.Error.Code != rpc.CodeCancelled || result.Error.Message != rpc.CancelledMessage {
		t.Fatalf("cancelled command = %+v", result)
	}
	desc := roundTrip(2, rpc.MethodDescribe, nil)
	if desc.Error != nil || !strings.Contains(string(desc.Result), `"name":"mwp-workers"`) || !strings.Contains(string(desc.Result), `"name":"implement_worker"`) {
		t.Fatalf("the server must keep serving after a cancellation: %+v", desc)
	}
}
