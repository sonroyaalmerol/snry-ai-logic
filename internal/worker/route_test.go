package worker_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/router"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/runstore"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker/workertest"
)

var livebenchCategories = []string{"reasoning", "coding", "long_agentic", "browser", "data_analysis", "research", "design"}

func uniform(v float64) map[string]float64 {
	out := make(map[string]float64, len(livebenchCategories))
	for _, category := range livebenchCategories {
		out[category] = v
	}
	return out
}

func scoreRow(coding, reasoning float64) map[string]float64 {
	out := uniform(50)
	out["coding"], out["long_agentic"], out["browser"], out["reasoning"] = coding, coding, coding, reasoning
	return out
}

func snapshotFavouring(models map[string]map[string]float64) router.Snapshot {
	return router.Snapshot{
		Release: "2025-06-01",
		Fetched: time.Now(),
		P10:     uniform(50),
		P90:     uniform(90),
		Models:  models,
	}
}

func (e *env) enableRouter(t *testing.T, snap router.Snapshot, mutate func(*modelconfig.Router)) {
	t.Helper()
	must(t, router.WriteSnapshot(router.SnapshotPath(e.agentDir), snap))
	cfg := modelconfig.Default()
	block := &modelconfig.Router{Enabled: true, Decider: "zai/glm-5.3-flash"}
	if mutate != nil {
		mutate(block)
	}
	cfg.Router = block
	classifier := router.NewClassifier()
	deps := worker.Deps{
		Host:       e.fake,
		Runner:     e.runner,
		Doer:       availability.DefaultDoer(),
		Endpoints:  e.endpoints,
		Store:      runstore.New(e.agentDir),
		Widgets:    e.widgets,
		Config:     worker.Config{Models: cfg},
		Escalator:  router.NewEscalator(),
		Classifier: classifier,
	}
	e.agy = worker.NewAgyWorker(deps)
	e.impl = worker.NewImplementWorker(deps)
}

func (e *env) scriptDecider(reply string) *int {
	calls := 0
	e.fake.CompleteFn = func(_ context.Context, req ports.CompleteRequest) (ports.CompleteResponse, error) {
		calls++
		if req.Model != (ports.ModelRef{Provider: "zai", ID: "glm-5.3-flash"}) {
			return ports.CompleteResponse{}, fmt.Errorf("unexpected decider %s", req.Model.Key())
		}
		return ports.CompleteResponse{StopReason: "stop", Content: []ports.ContentBlock{{Type: "text", Text: reply}}}, nil
	}
	return &calls
}

func (e *env) routerNotes(res worker.ToolResult) []string {
	notes, _ := res.Details["router"].([]string)
	return notes
}

func hasPrefix(notes []string, prefix string) bool {
	return slices.ContainsFunc(notes, func(note string) bool { return strings.HasPrefix(note, prefix) })
}

func TestRouter_ImplementWorkerPicksTheFavouredModel(t *testing.T) {
	e := newEnv(t)
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"gemini-4-carbon-medium": scoreRow(80, 80),
		"glm-5.4":                scoreRow(60, 60),
		"kimi-k2.7-code":         scoreRow(95, 70),
		"deepseek-v4.1-flash":    scoreRow(70, 70),
	}), nil)
	calls := e.scriptDecider(`{"c":"coding","p":0.9}`)
	store := runstore.New(e.agentDir)
	run := store.RunDir("run-route1")
	write(t, filepath.Join(run, "cwd.txt"), e.repo+"\n")
	write(t, filepath.Join(run, "task.md"), "Fix retry\n")
	write(t, filepath.Join(run, "03_plan", "output", "plan.md"), "1. edit retry.go\n")
	e.set(func() {
		e.geminiRemaining = 0.8
		e.piResponse = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Done."}]}}`
	})
	e.runner.Handler = func(call workertest.Call) (worker.Result, error) {
		if len(call.Args) > 0 && call.Args[0] == "status" {
			return workertest.OK(""), nil
		}
		return e.exec(call)
	}
	ctx := context.Background()
	params := worker.ImplementParams{Prompt: "Only step 1", RunID: "run-route1"}

	done, err := e.impl.Execute(ctx, params, nil)
	must(t, err)
	if done.IsError || done.Details["model"] != "ollama-cloud/kimi-k2.7-code" || done.Details["edits"] != 0 {
		t.Fatalf("routed result = %+v", done)
	}
	notes := e.routerNotes(done)
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "router[prior]: ollama-cloud/kimi-k2.7-code U=1.00 | antigravity/gemini-4-carbon-medium U=0.75 | opencode-go/deepseek-v4.1-flash U=0.50") || notes[1] != "router: Pareto-dominated: antigravity/gemini-4-carbon-medium, opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("router notes = %q", notes)
	}
	if !strings.HasSuffix(done.Text, "\n\nRouter: "+strings.Join(notes, "; ")) {
		t.Fatalf("the primary must see the router note: %q", done.Text)
	}
	if *calls != 0 {
		t.Fatalf("the execute prior must skip the decider: %d calls", *calls)
	}
	if names := e.runner.Names(); slices.Contains(names, "agy") {
		t.Fatalf("the top-ranked ready model must be probed first, so Gemini is never checked: %v", names)
	}
	if len(e.fake.SetModels) != 0 {
		t.Fatal("the router must never switch the primary model")
	}
	if pi := e.runner.Calls()[0]; pi.Name != "pi" || !slices.Contains(pi.Args, "ollama-cloud/kimi-k2.7-code") {
		t.Fatalf("pi argv = %q", pi.Args)
	}
	updates := widgetLineCalls(e)
	if !slices.ContainsFunc(updates, func(lines []string) bool { return hasPrefix(lines, "   router[prior]: ") }) {
		t.Fatalf("the router note must reach the widget/onUpdate feed: %q", updates)
	}
	logPath, _, _ := strings.Cut(strings.SplitN(done.Text, "; activity log: ", 2)[1], "\n")
	content, err := os.ReadFile(logPath)
	must(t, err)
	if !strings.Contains(string(content), notes[0]+"\n") || !strings.Contains(string(content), notes[1]+"\n") {
		t.Fatalf("activity log must record the router note: %q", content)
	}

	e.runner.Reset()
	retry, err := e.impl.Execute(ctx, params, nil)
	must(t, err)
	if retry.IsError || retry.Details["model"] != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("the second identical dispatch must demote the model already used: %+v", retry)
	}
	notes = e.routerNotes(retry)
	want := "router: retry 1; floor raised to 0.65; demoted ollama-cloud/kimi-k2.7-code"
	if !hasPrefix(notes, "router[prior]: ollama-cloud/kimi-k2.7-code U=1.00 | antigravity/gemini-4-carbon-medium U=0.75") || !slices.Contains(notes, want) {
		t.Fatalf("retry notes = %q, want %q", notes, want)
	}
	if !strings.HasSuffix(retry.Text, "\n\nRouter: "+strings.Join(notes, "; ")) {
		t.Fatalf("retry text = %q", retry.Text)
	}

	e.runner.Reset()
	third, err := e.impl.Execute(ctx, params, nil)
	must(t, err)
	if third.IsError || third.Details["model"] != "zai/glm-5.4" {
		t.Fatalf("the third dispatch must demote both used models behind the rest of the configured order: %+v", third)
	}
	notes = e.routerNotes(third)
	if !slices.Contains(notes, "router: retry 2; floor raised to 0.80; demoted antigravity/gemini-4-carbon-medium, ollama-cloud/kimi-k2.7-code") {
		t.Fatalf("third notes = %q", notes)
	}

	e.runner.Reset()
	e.set(func() {
		e.geminiRemaining = 0
		e.goLimited = true
		e.zaiUsed = 100
	})
	onlyReady, err := e.impl.Execute(ctx, params, nil)
	must(t, err)
	if onlyReady.IsError || onlyReady.Details["model"] != "ollama-cloud/kimi-k2.7-code" {
		t.Fatalf("a demoted model must still be used when it is the only ready one: %+v", onlyReady)
	}
	notes = e.routerNotes(onlyReady)
	probeOrder := []string{"router[prior]: ollama-cloud/kimi-k2.7-code U=1.00", "router: retry 3; floor raised to 0.90; demoted antigravity/gemini-4-carbon-medium, ollama-cloud/kimi-k2.7-code, zai/glm-5.4", "opencode-go/deepseek-v4.1-flash: 0% included headroom", "antigravity/gemini-4-carbon-medium: 0% Gemini quota remaining", "zai/glm-5.4: 0% included headroom"}
	if !slices.Equal(notes, probeOrder) {
		t.Fatalf("not-ready fallbacks must be noted in probe order: %q", notes)
	}

	e.runner.Reset()
	e.set(func() {
		e.ollamaRemaining = 0
		e.zaiUsed = 100
	})
	blocked, err := e.impl.Execute(ctx, worker.ImplementParams{Prompt: "Only step 1, nothing is ready", RunID: "run-route1"}, nil)
	must(t, err)
	if !blocked.IsError || blocked.Details["model"] != nil {
		t.Fatalf("blocked = %+v", blocked)
	}
	if notes := e.routerNotes(blocked); !hasPrefix(notes, "router[prior]: ") {
		t.Fatalf("blocked router notes = %q", notes)
	}
	if !strings.HasPrefix(blocked.Text, "No implementation model has quota right now (router[prior]: ") {
		t.Fatalf("blocked text = %q", blocked.Text)
	}

	e.runner.Reset()
	other, err := e.impl.Execute(ctx, worker.ImplementParams{Prompt: "Only step 2", RunID: "run-route1"}, nil)
	must(t, err)
	notes = e.routerNotes(other)
	if slices.Contains(notes, "router: retry") {
		t.Fatalf("a new task text or run must start without demotions: %q", notes)
	}
	if len(e.fake.SetModels) != 0 || *calls != 0 {
		t.Fatalf("setModel calls = %d, decider calls = %d", len(e.fake.SetModels), *calls)
	}
}

func TestRouter_ImplementerFavouredNotReadyFallsThrough(t *testing.T) {
	e := newEnv(t)
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"gemini-4-carbon-medium": scoreRow(60, 60),
		"glm-5.4":                scoreRow(70, 70),
		"kimi-k2.7-code":         scoreRow(95, 70),
	}), func(block *modelconfig.Router) {
		step := 0.1
		block.RetryFloorStep = &step
		block.WorkerCandidates = []string{"ollama-cloud/kimi-k2.7-code", "zai/glm-5.4"}
	})
	run := runstore.New(e.agentDir).RunDir("run-route3")
	write(t, filepath.Join(run, "cwd.txt"), e.repo+"\n")
	write(t, filepath.Join(run, "task.md"), "Fix retry\n")
	e.set(func() {
		e.geminiRemaining = 0.8
		e.ollamaRemaining = 0
		e.piResponse = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Done."}]}}`
	})
	e.runner.Handler = func(call workertest.Call) (worker.Result, error) {
		if len(call.Args) > 0 && call.Args[0] == "status" {
			return workertest.OK(""), nil
		}
		return e.exec(call)
	}
	res, err := e.impl.Execute(context.Background(), worker.ImplementParams{Prompt: "Step 1", RunID: "run-route3"}, nil)
	must(t, err)
	if res.IsError || res.Details["model"] != "zai/glm-5.4" {
		t.Fatalf("result = %+v, want the next ranked ready model", res)
	}
	notes := e.routerNotes(res)
	if !hasPrefix(notes, "router[prior]: ollama-cloud/kimi-k2.7-code U=") || !slices.Contains(notes, "ollama-cloud/kimi-k2.7-code: 0% included headroom") {
		t.Fatalf("notes = %q, want the ranking then the not-ready favourite", notes)
	}
	if hasPrefix(notes, "router[prior]: antigravity") || len(notes) != 3 || notes[2] != "ollama-cloud/kimi-k2.7-code: 0% included headroom" {
		t.Fatalf("keys outside workerCandidates must be demoted, not ranked: %q", notes)
	}
	if len(e.fake.SetModels) != 0 {
		t.Fatal("the router must never switch the primary model")
	}
}

func TestRouter_AgyDiscoveryFavoursTheRankedScout(t *testing.T) {
	e := newEnv(t)
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"glm-5.3-flash":   scoreRow(60, 60),
		"mimo-v2.6-flash": scoreRow(50, 95),
	}), nil)
	calls := e.scriptDecider(`{"c":"reasoning","p":0.9,"alt":"language"}`)
	ctx := context.Background()

	explored, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the routed architecture"}, nil)
	must(t, err)
	if explored.IsError || explored.Details["model"] != "ollama-cloud/mimo-v2.6-flash" {
		t.Fatalf("explored = %+v, want scout #2", explored)
	}
	notes := e.routerNotes(explored)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "router[classifier]: ollama-cloud/mimo-v2.6-flash U=") {
		t.Fatalf("router notes = %q", notes)
	}
	if !strings.HasSuffix(explored.Text, "\n\nRouter: "+notes[0]) {
		t.Fatalf("explored text = %q", explored.Text)
	}
	if *calls != 1 || len(e.promptLabels()) != 0 {
		t.Fatalf("one decider call and no picker expected: %d %q", *calls, e.promptLabels())
	}
	pi, _ := e.runner.Last()
	if !slices.Contains(pi.Args, "ollama-cloud/mimo-v2.6-flash") {
		t.Fatalf("pi argv = %q", pi.Args)
	}

	e.runner.Reset()
	again, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the routed architecture"}, nil)
	must(t, err)
	if again.IsError || again.Details["model"] != "opencode-go/mimo-v2.6-flash" {
		t.Fatalf("the second identical dispatch must demote the scout already used: %+v", again)
	}
	notes = e.routerNotes(again)
	want := []string{"router[cache]: ollama-cloud/mimo-v2.6-flash U=", "router: retry 1; floor raised to 0.50; demoted ollama-cloud/mimo-v2.6-flash"}
	if len(notes) != 2 || !strings.HasPrefix(notes[0], want[0]) || notes[1] != want[1] {
		t.Fatalf("second notes = %q", notes)
	}
	if *calls != 1 {
		t.Fatalf("the classifier cache must make the second dispatch free: %d calls", *calls)
	}

	e.runner.Reset()
	e.resetPrompts()
	e.set(func() { e.goLimited = true })
	forced, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the routed architecture", Model: "mimo"}, nil)
	must(t, err)
	if forced.IsError || forced.Details["model"] != "ollama-cloud/mimo-v2.6-flash" || forced.Details["router"] != nil {
		t.Fatalf("an explicit model bypasses the router: %+v", forced)
	}
	if *calls != 1 {
		t.Fatalf("an explicit model must not call the decider: %d", *calls)
	}

	e.runner.Reset()
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"glm-5.3-flash":   scoreRow(60, 60),
		"mimo-v2.6-flash": scoreRow(50, 95),
	}), func(block *modelconfig.Router) {
		block.WorkerCandidates = []string{"zai/glm-5.3-flash"}
	})
	calls = e.scriptDecider(`{"c":"reasoning","p":0.9}`)
	limited, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the routed architecture"}, nil)
	must(t, err)
	if limited.IsError || limited.Details["model"] != "zai/glm-5.3-flash" {
		t.Fatalf("workerCandidates must restrict the ranking: %+v", limited)
	}
	if notes := e.routerNotes(limited); len(notes) != 1 || !strings.HasPrefix(notes[0], "router[classifier]: zai/glm-5.3-flash U=") {
		t.Fatalf("notes = %q", notes)
	}

	e.set(func() {
		e.zaiUsed = 100
		e.ollamaRemaining = 0
	})
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"glm-5.3-flash":   scoreRow(60, 60),
		"mimo-v2.6-flash": scoreRow(50, 95),
	}), nil)
	_, err = e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the exhausted architecture"}, nil)
	if err == nil || err.Error() != "No research model selected. No model request was sent." {
		t.Fatalf("err = %v, want the regular no-model error", err)
	}
	if len(e.fake.SetModels) != 0 {
		t.Fatal("the router must never switch the primary model")
	}
}

func TestRouter_AgyReviewUsesTheReviewerOnlyWhenFirstAndReady(t *testing.T) {
	e := newEnv(t)
	e.stagedRun(true)
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"gemini-4-hydrogen-low": scoreRow(60, 60),
		"glm-5.4":               scoreRow(95, 95),
	}), nil)
	calls := e.scriptDecider(`{"c":"coding","p":0.9}`)
	e.set(func() { e.geminiRemaining = 0.8 })
	ctx := context.Background()
	params := worker.AgyParams{Prompt: "Review the retry change", Stage: "review", RunID: runID, ReviewPaths: []string{"retry.go"}}

	review, err := e.agy.Execute(ctx, params, nil)
	must(t, err)
	if review.IsError || review.Details["model"] != "zai/glm-5.4" {
		t.Fatalf("review = %+v, want the reviewer", review)
	}
	notes := e.routerNotes(review)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "router[classifier]: zai/glm-5.4 U=") {
		t.Fatalf("router notes = %q", notes)
	}
	if !strings.HasSuffix(review.Text, "\n\nRouter: "+notes[0]) {
		t.Fatalf("staged text = %q", review.Text)
	}
	if names := e.runner.Names(); slices.Contains(names, "agy") || !slices.Contains(names, "pi") {
		t.Fatalf("the reviewer runs through pi, not Antigravity: %v", names)
	}
	if *calls != 1 {
		t.Fatalf("decider calls = %d", *calls)
	}

	e.set(func() { e.zaiUsed = 100 })
	e.runner.Reset()
	fallback, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Review the other change", Stage: "review", RunID: runID, ReviewPaths: []string{"retry.go"}}, nil)
	must(t, err)
	if fallback.Details["model"] != "gemini-4-hydrogen-low" {
		t.Fatalf("a not-ready reviewer must fall back to Antigravity: %+v", fallback)
	}
	notes = e.routerNotes(fallback)
	if !hasPrefix(notes, "router[classifier]: zai/glm-5.4 U=") || !slices.Contains(notes, "zai/glm-5.4: 0% included headroom") {
		t.Fatalf("notes = %q, want the ranking and the not-ready reviewer", notes)
	}

	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"gemini-4-hydrogen-low": scoreRow(95, 95),
		"glm-5.4":               scoreRow(60, 60),
	}), nil)
	calls = e.scriptDecider(`{"c":"coding","p":0.9}`)
	e.runner.Reset()
	antigravity, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Review the antigravity change", Stage: "review", RunID: runID, ReviewPaths: []string{"retry.go"}}, nil)
	must(t, err)
	if antigravity.Details["model"] != "gemini-4-hydrogen-low" {
		t.Fatalf("the reviewer must be skipped when it does not rank first: %+v", antigravity)
	}
	if notes := e.routerNotes(antigravity); !hasPrefix(notes, "router[classifier]: antigravity/gemini-4-hydrogen-low U=") {
		t.Fatalf("notes = %q", notes)
	}

	explicit, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Review the retry change", Model: "carbon"}, nil)
	must(t, err)
	if explicit.Details["model"] != "gemini-4-carbon-medium" || explicit.Details["router"] != nil {
		t.Fatalf("an explicit tier bypasses the router: %+v", explicit)
	}
	if len(e.fake.SetModels) != 0 {
		t.Fatal("the router must never switch the primary model")
	}
}

func TestRouter_DisabledLeavesTheAgyWorkerAlone(t *testing.T) {
	e := newEnv(t)
	e.enableRouter(t, snapshotFavouring(map[string]map[string]float64{
		"glm-5.3-flash":   scoreRow(60, 60),
		"mimo-v2.6-flash": scoreRow(50, 95),
	}), func(block *modelconfig.Router) { block.Enabled = false })
	calls := e.scriptDecider(`{"c":"reasoning","p":0.9}`)
	explored, err := e.agy.Execute(context.Background(), worker.AgyParams{Prompt: "Map the plain architecture"}, nil)
	must(t, err)
	if explored.IsError || explored.Details["model"] != "zai/glm-5.3-flash" || explored.Details["router"] != nil || strings.Contains(explored.Text, "Router:") {
		t.Fatalf("disabled router = %+v", explored)
	}
	if *calls != 0 || len(e.fake.SetModels) != 0 {
		t.Fatalf("disabled router must not call the decider: %d", *calls)
	}

	e.set(func() {
		e.zaiUsed = 0
		e.ollamaRemaining = 8
		e.goLimited = false
	})
	bare := worker.Deps{Host: e.fake, Runner: e.runner, Doer: availability.DefaultDoer(), Endpoints: e.endpoints, Store: runstore.New(e.agentDir), Config: worker.Config{Models: func() modelconfig.Config {
		cfg := modelconfig.Default()
		cfg.Router = &modelconfig.Router{Enabled: true, Decider: "zai/glm-5.3-flash"}
		return cfg
	}()}}
	plain, err := worker.NewAgyWorker(bare).Execute(context.Background(), worker.AgyParams{Prompt: "Map the bare architecture"}, nil)
	if err != nil || plain.Details["model"] != "zai/glm-5.3-flash" || plain.Details["router"] != nil || *calls != 0 {
		t.Fatalf("without an escalator the router stays off: (%+v, %v) calls %d", plain, err, *calls)
	}
}
