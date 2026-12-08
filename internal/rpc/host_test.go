package rpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports/portstest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc/rpctest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

func expectWire(t *testing.T, h *harness, base int, method, want string) string {
	t.Helper()
	got := h.received(method)
	if len(got) <= base {
		t.Fatalf("adapter never received %s: %v", method, h.methods())
	}
	last := got[len(got)-1]
	if string(last.Params) != want {
		t.Fatalf("%s params = %s, want %s", method, last.Params, want)
	}
	return string(last.Params)
}

func TestRemoteHostWireShapes(t *testing.T) {
	h := newHarness(t)
	h.init()
	h.fake.AvailableFn = func(context.Context) ([]ports.Model, error) {
		return []ports.Model{{Provider: "ollama-cloud", ID: "mimo-v2.6-flash", Name: "Mimo v2.6 Flash"}}, nil
	}
	h.fake.CompleteFn = func(context.Context, ports.CompleteRequest) (ports.CompleteResponse, error) {
		return ports.CompleteResponse{StopReason: "stop", Content: []ports.ContentBlock{{Type: "text", Text: "ok"}}, Usage: json.RawMessage(`{"totalTokens":3}`)}, nil
	}
	host := h.server.Host()
	ctx := context.Background()

	host.UI().Notify("warning", "quota is low")
	expectWire(t, h, 0, rpc.MethodUINotify, `{"level":"warning","message":"quota is low"}`)
	host.UI().SetStatus("mwp", "MWP run-abc123: closed; chat freely")
	expectWire(t, h, 0, rpc.MethodUISetStatus, `{"key":"mwp","text":"MWP run-abc123: closed; chat freely"}`)
	host.UI().SetWidget("mwp-workers", nil)
	expectWire(t, h, 0, rpc.MethodUISetWidget, `{"key":"mwp-workers","lines":null}`)
	host.UI().SetWidget("mwp-workers", []string{"⚙ a", "   b"})
	expectWire(t, h, 0, rpc.MethodUISetWidget, `{"key":"mwp-workers","lines":["⚙ a","   b"]}`)
	host.UI().SetWidget("mwp-workers", []string{})
	expectWire(t, h, 0, rpc.MethodUISetWidget, `{"key":"mwp-workers","lines":[]}`)

	h.fake.SelectFn = func(_ context.Context, _ string, options []string) (string, bool) {
		return options[1], true
	}
	selected, ok := host.UI().Select(ctx, "primary: pick", []string{"a", "b"})
	if !ok || selected != "b" {
		t.Fatalf("select = %q, %v", selected, ok)
	}
	expectWire(t, h, 0, rpc.MethodUISelect, `{"title":"primary: pick","options":["a","b"]}`)
	host.UI().Editor(ctx, "/tmp/x.log", "# Reviewer m\n")
	expectWire(t, h, 0, rpc.MethodUIEditor, `{"title":"/tmp/x.log","content":"# Reviewer m\n"}`)
	if !host.UI().HasUI() {
		t.Fatal("hasUI")
	}
	expectWire(t, h, 0, rpc.MethodUIHasUI, `{}`)

	sess := host.Session()
	if sess.SessionID() != h.fake.SessionID() {
		t.Fatalf("session id = %q", sess.SessionID())
	}
	expectWire(t, h, 0, rpc.MethodSessionSessionID, `{}`)
	if sess.Cwd() != h.project {
		t.Fatalf("cwd = %q", sess.Cwd())
	}
	expectWire(t, h, 0, rpc.MethodSessionCwd, `{}`)
	if !sess.IsIdle() {
		t.Fatal("idle")
	}
	expectWire(t, h, 0, rpc.MethodSessionIsIdle, `{}`)
	if err := sess.WaitForIdle(ctx); err != nil {
		t.Fatal(err)
	}
	expectWire(t, h, 0, rpc.MethodSessionWaitForIdle, `{}`)
	h.fake.AppendEntry(workflow.MarkerType, map[string]any{"id": "run-abc123", "stage": 0})
	if entries := sess.CustomEntries(workflow.MarkerType); len(entries) != 1 || string(entries[0]) != `{"id":"run-abc123","stage":0}` {
		t.Fatalf("custom entries = %s", entries)
	}
	expectWire(t, h, 0, rpc.MethodSessionCustomEntries, `{"type":"mwp-stage"}`)
	if sess.LastAssistantStop() != "" {
		t.Fatalf("last stop = %q", sess.LastAssistantStop())
	}
	expectWire(t, h, 0, rpc.MethodSessionLastStop, `{}`)
	sess.AppendEntry(workflow.WorkerReceiptType, map[string]any{"runId": "run-abc123", "stage": "implement", "artifact": "/x.md", "model": "m"})
	expectWire(t, h, 0, rpc.MethodSessionAppendEntry, `{"type":"mwp-worker-receipt","data":{"artifact":"/x.md","model":"m","runId":"run-abc123","stage":"implement"}}`)
	sess.SendUserMessage("/mwp", ports.SendOpts{ExpandTemplates: true})
	expectWire(t, h, 0, rpc.MethodSessionSendMessage, `{"text":"/mwp","opts":{"expandPromptTemplates":true}}`)
	sess.SendUserMessage("Operator override: x", ports.SendOpts{DeliverAs: "steer"})
	expectWire(t, h, 0, rpc.MethodSessionSendMessage, `{"text":"Operator override: x","opts":{"deliverAs":"steer"}}`)
	sess.SendUserMessage("plain", ports.SendOpts{})
	expectWire(t, h, 0, rpc.MethodSessionSendMessage, `{"text":"plain","opts":{}}`)

	cancelled, err := sess.NewSession(ctx, ports.NewSessionSpec{})
	if err != nil || cancelled {
		t.Fatalf("empty new session = %v, %v", cancelled, err)
	}
	expectWire(t, h, 0, rpc.MethodSessionNewSession, `{"entries":[],"send":null}`)
	base := len(h.received(rpc.MethodSessionNewSession))
	var setupSession string
	spec := ports.NewSessionSpec{
		Entries: []ports.Entry{{Type: workflow.MarkerType, Data: json.RawMessage(`{"id":"run-abc123","stage":0}`)}},
		Setup:   func(sessionID string) error { setupSession = sessionID; return nil },
		Send:    &ports.SendSpec{Text: "/mwp-begin --inherit", Opts: ports.SendOpts{ExpandTemplates: true}},
	}
	cancelled, err = sess.NewSession(ctx, spec)
	if err != nil || cancelled || setupSession == "" || setupSession != h.fake.SessionID() {
		t.Fatalf("new session = %v, %v, setup ran in %q", cancelled, err, setupSession)
	}
	newSession := h.received(rpc.MethodSessionNewSession)[base]
	var p rpc.SessionNewSessionParams
	must(t, json.Unmarshal(newSession.Params, &p))
	if p.SetupID == "" || len(p.SetupID) != 36 || string(newSession.Params) != `{"entries":[{"type":"mwp-stage","data":{"id":"run-abc123","stage":0}}],"setupId":"`+p.SetupID+`","send":{"text":"/mwp-begin --inherit","opts":{"expandPromptTemplates":true}}}` {
		t.Fatalf("newSession params = %s", newSession.Params)
	}
	sent := h.adapter.Sent()
	if len(sent) != 1 || sent[0].Method != rpc.MethodSetupRun || string(sent[0].Params) != `{"setupId":"`+p.SetupID+`","sessionId":"`+h.fake.SessionID()+`"}` {
		t.Fatalf("setup.run = %+v", sent)
	}

	models := host.Models()
	if cur := models.Current(); cur == nil || *cur != (ports.Current{Provider: "zai", ID: "glm-5.4"}) {
		t.Fatalf("current = %+v", cur)
	}
	expectWire(t, h, 0, rpc.MethodModelsCurrent, `{}`)
	h.fake.SetCurrentModel(nil)
	if models.Current() != nil {
		t.Fatal("current must be nil without a model")
	}
	h.fake.SetCurrentModel(&ports.Current{Provider: "zai", ID: "glm-5.4"})
	ref, found := models.Find("zai", "glm-5.4")
	if !found || ref != (ports.ModelRef{Provider: "zai", ID: "glm-5.4"}) {
		t.Fatalf("find = %+v, %v", ref, found)
	}
	expectWire(t, h, 0, rpc.MethodModelsFind, `{"provider":"zai","id":"glm-5.4"}`)
	h.fake.FindFn = func(provider, id string) (ports.ModelRef, bool) { return ports.ModelRef{}, false }
	if _, found = models.Find("zai", "nope"); found {
		t.Fatal("find must report a missing model")
	}
	h.fake.FindFn = func(provider, id string) (ports.ModelRef, bool) {
		return ports.ModelRef{Provider: provider, ID: id}, true
	}
	informer, ok := models.(ports.ModelInfoer)
	if !ok {
		t.Fatal("remote models must implement ModelInfoer")
	}
	if _, ok = informer.Info("zai", "glm-5.4"); ok {
		t.Fatal("info must report a missing model without a scripted InfoFn")
	}
	h.fake.InfoFn = func(provider, id string) (ports.ModelInfo, bool) {
		if id != "glm-5.4" {
			return ports.ModelInfo{}, false
		}
		return ports.ModelInfo{CostIn: 0.6, CostOut: 2.2, CacheRead: 0.11, ContextWindow: 200000, MaxTokens: 98304}, true
	}
	info, found := informer.Info("zai", "glm-5.4")
	if !found || info != (ports.ModelInfo{CostIn: 0.6, CostOut: 2.2, CacheRead: 0.11, ContextWindow: 200000, MaxTokens: 98304}) {
		t.Fatalf("info = %+v, %v", info, found)
	}
	expectWire(t, h, 0, rpc.MethodModelsInfo, `{"provider":"zai","id":"glm-5.4"}`)
	if _, found = informer.Info("zai", "nope"); found {
		t.Fatal("info must report a missing model")
	}
	expectWire(t, h, 0, rpc.MethodModelsInfo, `{"provider":"zai","id":"nope"}`)
	h.fake.SetModelRejected(true)
	if models.SetModel(ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"}) {
		t.Fatal("setModel must report rejection")
	}
	h.fake.SetModelRejected(false)
	if !models.SetModel(ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"}) {
		t.Fatal("setModel")
	}
	expectWire(t, h, 0, rpc.MethodModelsSetModel, `{"model":{"provider":"zai","id":"glm-5.3-flash"}}`)
	models.SetThinking("high")
	expectWire(t, h, 0, rpc.MethodModelsSetThinking, `{"level":"high"}`)
	available, err := models.Available(ctx)
	if err != nil || len(available) != 1 || available[0] != (ports.Model{Provider: "ollama-cloud", ID: "mimo-v2.6-flash", Name: "Mimo v2.6 Flash"}) {
		t.Fatalf("available = %+v, %v", available, err)
	}
	expectWire(t, h, 0, rpc.MethodModelsAvailable, `{}`)
	h.fake.APIKeyFn = func(context.Context, string) (string, error) { return "mock-key", nil }
	key, err := models.APIKey(ctx, "zai")
	if err != nil || key != "mock-key" {
		t.Fatalf("apiKey = %q, %v", key, err)
	}
	expectWire(t, h, 0, rpc.MethodModelsAPIKey, `{"provider":"zai"}`)
	h.fake.APIKeyFn = func(context.Context, string) (string, error) { return "", errors.New("no key <for> zai") }
	if _, err = models.APIKey(ctx, "zai"); err == nil || err.Error() != "no key <for> zai" {
		t.Fatalf("apiKey error = %v", err)
	}
	res, err := models.Complete(ctx, ports.CompleteRequest{
		Model:          ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"},
		SystemPrompt:   "s",
		Messages:       []ports.Message{{Role: "user", Content: "c", Timestamp: 1}},
		MaxTokens:      6144,
		Reasoning:      "low",
		CacheRetention: "none",
		SessionID:      "x",
	})
	if err != nil || res.StopReason != "stop" || len(res.Content) != 1 || res.Content[0].Text != "ok" || string(res.Usage) != `{"totalTokens":3}` {
		t.Fatalf("complete = %+v, %v", res, err)
	}
	expectWire(t, h, 0, rpc.MethodModelsComplete, `{"model":{"provider":"zai","id":"glm-5.3-flash"},"systemPrompt":"s","messages":[{"role":"user","content":"c","timestamp":1}],"maxTokens":6144,"reasoning":"low","cacheRetention":"none","sessionId":"x"}`)
	h.fake.CompleteFn = func(context.Context, ports.CompleteRequest) (ports.CompleteResponse, error) {
		return ports.CompleteResponse{}, errors.New("429 quota")
	}
	if _, err = models.Complete(ctx, ports.CompleteRequest{}); err == nil || err.Error() != "429 quota" {
		t.Fatalf("complete error = %v", err)
	}
	h.fake.ClassifyFn = func(context.Context, ports.ClassifyRequest) (ports.ClassifyResult, error) {
		return ports.ClassifyResult{StopReason: "stop", Answers: map[string]ports.ClassifierAnswer{
			"stage":    {Type: "choice", Choice: "execute", Probabilities: map[string]float64{"execute": 0.9, "plan": 0.1}, Confidence: 0.8},
			"followup": {Type: "bool", Probability: 0.1},
		}}, nil
	}
	classifier, ok := models.(ports.ModelClassifier)
	if !ok {
		t.Fatal("remote models must implement ModelClassifier")
	}
	classified, err := classifier.Classify(ctx, ports.ClassifyRequest{
		Model: ports.ModelRef{Provider: "cloudflare-workers-ai", ID: "@cf/cloudflare/clef-flash"},
		State: map[string]any{"prompt": "Change the retry delay"},
		Questions: map[string]ports.ClassifierQuestion{
			"followup": {Type: "bool", Instructions: "Is it a reply?", Criteria: map[string]string{"true": "A reply", "false": "A new request"}},
			"stage":    {Type: "choice", Instructions: "Which stage?", Criteria: map[string]string{"execute": "a concrete change to make now", "plan": "steps missing"}},
		},
	})
	if err != nil || classified.StopReason != "stop" || len(classified.Answers) != 2 || classified.ErrorMessage != "" {
		t.Fatalf("classify = %+v, %v", classified, err)
	}
	if stage := classified.Answers["stage"]; stage.Type != "choice" || stage.Choice != "execute" || stage.Confidence != 0.8 || len(stage.Probabilities) != 2 || stage.Probabilities["execute"] != 0.9 {
		t.Fatalf("choice answer = %+v", stage)
	}
	if followup := classified.Answers["followup"]; followup.Type != "bool" || followup.Probability != 0.1 || followup.Choice != "" || followup.Probabilities != nil {
		t.Fatalf("bool answer = %+v", followup)
	}
	expectWire(t, h, 0, rpc.MethodModelsClassify, `{"model":{"provider":"cloudflare-workers-ai","id":"@cf/cloudflare/clef-flash"},"state":{"prompt":"Change the retry delay"},"questions":{"followup":{"type":"bool","instructions":"Is it a reply?","criteria":{"false":"A new request","true":"A reply"}},"stage":{"type":"choice","instructions":"Which stage?","criteria":{"execute":"a concrete change to make now","plan":"steps missing"}}}}`)
	h.fake.ClassifyFn = func(context.Context, ports.ClassifyRequest) (ports.ClassifyResult, error) {
		return ports.ClassifyResult{}, errors.New("adapter is gone")
	}
	if _, err := classifier.Classify(ctx, ports.ClassifyRequest{}); err == nil || err.Error() != "adapter is gone" {
		t.Fatalf("classify error = %v", err)
	}

	tools := host.Tools()
	all := tools.All()
	if len(all) == 0 || all[0] != "read" {
		t.Fatalf("all = %q", all)
	}
	expectWire(t, h, 0, rpc.MethodToolsAll, `{}`)
	active := tools.Active()
	if len(active) == 0 || active[len(active)-1] != "agy_worker" {
		t.Fatalf("active = %q", active)
	}
	expectWire(t, h, 0, rpc.MethodToolsActive, `{}`)
	tools.SetActive([]string{"read", "mwp_start"})
	if got := h.fake.Active(); len(got) != 2 || got[0] != "read" || got[1] != "mwp_start" {
		t.Fatalf("setActive = %q", got)
	}
	expectWire(t, h, 0, rpc.MethodToolsSetActive, `{"names":["read","mwp_start"]}`)
	tools.SetActive(nil)
	expectWire(t, h, 0, rpc.MethodToolsSetActive, `{"names":null}`)

	env := host.Env()
	if env.AgentDir() != h.agentDir {
		t.Fatalf("agentDir = %q", env.AgentDir())
	}
	expectWire(t, h, 0, rpc.MethodEnvAgentDir, `{}`)
	if skew := time.Since(env.Now()); skew < -time.Second || skew > time.Minute {
		t.Fatalf("now = %v (skew %v)", env.Now(), skew)
	}
	expectWire(t, h, 0, rpc.MethodEnvNow, `{}`)
	if id := env.NewID(); len(id) != 36 || h.fake.NewID() == id {
		t.Fatalf("newId = %q", id)
	}
	expectWire(t, h, 0, rpc.MethodEnvNewID, `{}`)
}

func TestRemoteHostFailsClosed(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := rpc.NewConn(coreIn, coreOut)
	server := rpc.NewServer(core)
	peer := rpc.NewConn(peerIn, peerOut)
	peer.SetHandler(func(context.Context, string, json.RawMessage) (any, error) {
		return nil, errors.New("adapter is gone")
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := json.Marshal(rpc.InitParams{AgentDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Dispatch(ctx, rpc.MethodInit, raw); err != nil {
		t.Fatal(err)
	}
	host := server.Host()
	host.UI().Notify("info", "ignored")
	host.UI().SetStatus("mwp", "ignored")
	host.UI().SetWidget("mwp-workers", []string{"ignored"})
	host.UI().Editor(ctx, "t", "c")
	if host.UI().HasUI() {
		t.Fatal("hasUI must fail closed")
	}
	if selected, ok := host.UI().Select(ctx, "t", []string{"a"}); ok || selected != "" {
		t.Fatal("select must fail closed")
	}
	sess := host.Session()
	if sess.SessionID() != "" || sess.Cwd() != "" || sess.IsIdle() || sess.LastAssistantStop() != "" || sess.CustomEntries(workflow.MarkerType) != nil {
		t.Fatalf("session reads must fail closed")
	}
	sess.AppendEntry(workflow.MarkerType, map[string]any{"id": "run-abc123"})
	sess.SendUserMessage("/mwp", ports.SendOpts{})
	if err := sess.WaitForIdle(ctx); err == nil || err.Error() != "adapter is gone" {
		t.Fatalf("waitForIdle = %v", err)
	}
	if cancelled, err := sess.NewSession(ctx, ports.NewSessionSpec{Setup: func(string) error { return nil }}); err == nil || err.Error() != "adapter is gone" || cancelled {
		t.Fatalf("newSession = %v, %v", cancelled, err)
	}
	models := host.Models()
	if available, err := models.Available(ctx); models.Current() != nil || len(available) != 0 || err == nil || err.Error() != "adapter is gone" {
		t.Fatalf("model reads must fail closed: %+v %v", available, err)
	}
	if _, ok := models.Find("zai", "glm-5.4"); ok {
		t.Fatal("find must fail closed")
	}
	if _, ok := models.(ports.ModelInfoer).Info("zai", "glm-5.4"); ok {
		t.Fatal("info must fail closed")
	}
	if models.SetModel(ports.ModelRef{Provider: "zai", ID: "glm-5.4"}) {
		t.Fatal("setModel must fail closed")
	}
	models.SetThinking("high")
	if _, err := models.APIKey(ctx, "zai"); err == nil {
		t.Fatal("apiKey must surface the transport error")
	}
	if _, err := models.Complete(ctx, ports.CompleteRequest{}); err == nil {
		t.Fatal("complete must surface the transport error")
	}
	if _, err := models.(ports.ModelClassifier).Classify(ctx, ports.ClassifyRequest{}); err == nil {
		t.Fatal("classify must surface the transport error")
	}
	tools := host.Tools()
	if tools.All() != nil || tools.Active() != nil {
		t.Fatal("tool reads must fail closed")
	}
	tools.SetActive([]string{"read"})
	env := host.Env()
	if env.AgentDir() != "" {
		t.Fatal("agentDir must fail closed")
	}
	if skew := time.Since(env.Now()); skew < -time.Second || skew > time.Minute {
		t.Fatalf("now must fall back to the local clock: %v", env.Now())
	}
	if id := env.NewID(); len(id) != 36 || strings.Contains(id, "adapter") {
		t.Fatalf("newId must fall back to a local id: %q", id)
	}
}

type chatOnly struct {
	ports.Models
}

type chatOnlyHost struct {
	*portstest.Fake
}

func (h chatOnlyHost) Models() ports.Models {
	return chatOnly{h.Fake}
}

func TestAdapterClassifyFailsClosedWithoutAClassifier(t *testing.T) {
	fake := portstest.New(t.TempDir(), t.TempDir())
	fake.ClassifyFn = func(context.Context, ports.ClassifyRequest) (ports.ClassifyResult, error) {
		t.Fatal("a host whose models only chat must not be asked to classify")
		return ports.ClassifyResult{}, nil
	}
	adapter := rpctest.NewAdapter(chatOnlyHost{fake})
	res, err := adapter.Serve(context.Background(), rpc.MethodModelsClassify, json.RawMessage(`{"ctx":"c","model":{"provider":"zai","id":"glm-5.3-flash"},"state":{"prompt":"x"},"questions":{"stage":{"type":"choice","instructions":"?","criteria":{"execute":"now"}}}}`))
	classified, ok := res.(ports.ClassifyResult)
	if err != nil || !ok || classified.StopReason != "error" || classified.ErrorMessage != "models do not classify" || classified.Answers != nil {
		t.Fatalf("classify = %+v (%T), %v", res, res, err)
	}

	fake.ClassifyFn = func(_ context.Context, req ports.ClassifyRequest) (ports.ClassifyResult, error) {
		if req.Model != (ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"}) || req.State["prompt"] != "x" || req.Questions["stage"].Criteria == nil {
			t.Fatalf("request = %+v", req)
		}
		return ports.ClassifyResult{StopReason: "error", ErrorMessage: "classifier model not found"}, nil
	}
	res, err = rpctest.NewAdapter(fake).Serve(context.Background(), rpc.MethodModelsClassify, json.RawMessage(`{"ctx":"c","model":{"provider":"zai","id":"glm-5.3-flash"},"state":{"prompt":"x"},"questions":{"stage":{"type":"choice","instructions":"?","criteria":{"execute":"now"}}}}`))
	if classified, ok = res.(ports.ClassifyResult); err != nil || !ok || classified.StopReason != "error" || classified.ErrorMessage != "classifier model not found" || classified.Answers != nil {
		t.Fatalf("classify = %+v, %v", res, err)
	}
}
