package worker_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports/portstest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/runstore"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker/workertest"
)

const (
	runID       = "run-abc123"
	reviewDiff  = "diff --git a/retry.go b/retry.go\n--- a/retry.go\n+++ b/retry.go\n@@ -4 +4 @@\n-old\n+new\n"
	reviewTask  = "Review retry change"
	deadlineErr = `AGY_ERROR: {"short_error":"print timeout after 1m30s while the agent was waiting on 1 background task(s)","status":"DEADLINE_EXCEEDED","reason":"print_timeout"}`
)

type env struct {
	t         *testing.T
	agentDir  string
	repo      string
	fake      *portstest.Fake
	runner    *workertest.Runner
	agy       *worker.AgyWorker
	impl      *worker.ImplementWorker
	endpoints availability.Endpoints
	widgets   *worker.Widgets

	mu              sync.Mutex
	zaiUsed         float64
	ollamaRemaining float64
	geminiRemaining float64
	failedReview    bool
	agyFailure      *worker.Result
	agyResponse     string
	piResponse      string
	prompts         [][]string
	piConfigSnap    []string
	goLimited       bool
	onAgy           context.CancelFunc
}

func newEnv(t *testing.T) *env {
	t.Helper()
	agentDir := t.TempDir()
	repo := t.TempDir()
	e := &env{
		t:               t,
		agentDir:        agentDir,
		repo:            repo,
		zaiUsed:         0,
		ollamaRemaining: 8,
		agyResponse:     "No actionable findings.",
		piResponse:      `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"See retry.go:4 and retry.go:40."}]}}`,
	}
	e.startQuotaServer()
	e.fake = portstest.New(agentDir, repo)
	e.fake.FindFn = func(provider, id string) (ports.ModelRef, bool) {
		return ports.ModelRef{Provider: provider, ID: id}, true
	}
	e.fake.APIKeyFn = func(context.Context, string) (string, error) {
		return "mock-key", nil
	}
	e.runner = &workertest.Runner{}
	e.runner.Handler = e.exec
	e.widgets = worker.NewWidgets()
	deps := worker.Deps{
		Host:      e.fake,
		Runner:    e.runner,
		Doer:      availability.DefaultDoer(),
		Endpoints: e.endpoints,
		Store:     runstore.New(agentDir),
		Widgets:   e.widgets,
	}
	e.agy = worker.NewAgyWorker(deps)
	e.impl = worker.NewImplementWorker(deps)
	e.fake.SelectFn = func(_ context.Context, _ string, options []string) (string, bool) {
		e.mu.Lock()
		e.prompts = append(e.prompts, options)
		e.mu.Unlock()
		return options[0], true
	}
	return e
}

func (e *env) startQuotaServer() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/glm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data":    map[string]any{"limits": []any{map[string]any{"percentage": e.zaiUsed}}},
			})
		case "/mimo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"included":  map[string]any{"session": map[string]any{"remaining_percent": e.ollamaRemaining}},
				"purchased": map[string]any{"balance_usd": 20},
			})
		case "/go":
			if e.goLimited {
				_ = json.NewEncoder(w).Encode(map[string]any{"usage": map[string]any{"rolling": map[string]any{"status": "rate-limited"}}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"usage": map[string]any{
					"rolling": map[string]any{"status": "ok", "percent": 0},
					"weekly":  map[string]any{"status": "ok", "percent": 0},
					"monthly": map[string]any{"status": "ok", "percent": 0},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	e.t.Cleanup(srv.Close)
	e.endpoints = availability.Endpoints{GLM: srv.URL + "/glm", Mimo: srv.URL + "/mimo", Go: srv.URL + "/go"}
}

func (e *env) exec(call workertest.Call) (worker.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case call.Name == "agy" && call.Args[0] == "usage":
		return workertest.OK(fmt.Sprintf(`{"command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":%v}]}]}}}`, e.geminiRemaining)), nil
	case call.Name == "agy":
		if e.onAgy != nil {
			e.onAgy()
		}
		if e.agyFailure != nil {
			return *e.agyFailure, nil
		}
		if e.failedReview {
			return worker.Result{Code: 3, Stderr: "429 quota"}, nil
		}
		return workertest.OK(`{"event":"step_update","step_update":{"step_type":"tool","state":"ACTIVE","tool_name":"view_file","tool_info":{"parameters":{"AbsolutePath":"retry.go"}}}}` + "\n" + fmt.Sprintf(`{"event":"result","result":{"status":"SUCCESS","response":%q}}`, e.agyResponse)), nil
	case call.Name == "pi":
		e.piConfigSnap = snapshotDir(call.Args[1])
		return workertest.OK(e.piResponse), nil
	case len(call.Args) > 0 && call.Args[0] == "rev-parse":
		return workertest.OK(e.repo), nil
	case slices.Contains(call.Args, "diff"):
		return workertest.OK(reviewDiff), nil
	}
	return workertest.OK(""), nil
}

func snapshotDir(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (e *env) set(fn func()) {
	e.mu.Lock()
	fn()
	e.mu.Unlock()
}

func (e *env) promptLabels() [][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.prompts)
}

func (e *env) resetPrompts() {
	e.mu.Lock()
	e.prompts = nil
	e.mu.Unlock()
}

func (e *env) stagedRun(state bool) string {
	t := e.t
	run := runstore.New(e.agentDir).RunDir(runID)
	must(t, os.MkdirAll(filepath.Join(run, "04_execute", "output"), 0o700))
	must(t, os.WriteFile(filepath.Join(run, "cwd.txt"), []byte(e.repo), 0o600))
	if state {
		must(t, os.WriteFile(filepath.Join(run, "state.json"), []byte("{}"), 0o600))
	}
	must(t, os.WriteFile(filepath.Join(run, "04_execute", "output", "execution.md"), []byte("Test scope: retry.go"), 0o600))
	must(t, os.MkdirAll(filepath.Join(e.agentDir, "workflows", "mwp", "workers"), 0o700))
	must(t, os.WriteFile(filepath.Join(e.agentDir, "workflows", "mwp", "workers", "review.md"), []byte("REVIEW CONTRACT: review only."), 0o600))
	must(t, os.WriteFile(filepath.Join(e.agentDir, "workflows", "mwp", "workers", "discover.md"), []byte("DISCOVER CONTRACT."), 0o600))
	return run
}

func reviewParams(paths ...string) worker.AgyParams {
	return worker.AgyParams{Prompt: reviewTask, Stage: "review", RunID: runID, ReviewPaths: paths}
}

func standaloneParams() worker.AgyParams {
	return worker.AgyParams{Prompt: "Audit the retry logic", Model: "hydrogen"}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func expectError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error containing %q, got nil", contains)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), contains)
	}
}

func expectResultError(t *testing.T, res worker.ToolResult, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error containing %q, got result %+v", contains, res)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), contains)
	}
}

func widgetLineCalls(e *env) [][]string {
	var out [][]string
	for _, call := range e.fake.Widgets {
		if call.Key == worker.WidgetKey {
			out = append(out, call.Lines)
		}
	}
	return out
}

func distinctLogMtimes(t *testing.T, agentDir string) {
	t.Helper()
	dir := worker.LogDirectory(agentDir)
	entries, err := os.ReadDir(dir)
	must(t, err)
	stamp := time.Now().Add(-time.Duration(len(entries)) * time.Second)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		must(t, os.Chtimes(filepath.Join(dir, entry.Name()), stamp, stamp))
		stamp = stamp.Add(time.Second)
	}
}

func nextMillisecond() {
	start := time.Now().UnixMilli()
	for time.Now().UnixMilli() == start {
		time.Sleep(20 * time.Microsecond)
	}
}

func lastWidgetLines(e *env) []string {
	calls := e.fake.Widgets
	if len(calls) == 0 {
		return []string{"missing"}
	}
	return calls[len(calls)-1].Lines
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	return repo
}

func write(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func commitAll(t *testing.T, repo string) {
	t.Helper()
	git(t, repo, "add", "-A")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "snapshot")
}

func hasLabel(labels []string, prefix string) bool {
	return slices.ContainsFunc(labels, func(label string) bool { return strings.HasPrefix(label, prefix) })
}

func labelsFrom(options []string) []string {
	out := make([]string, 0, len(options))
	for _, option := range options {
		out = append(out, strings.SplitN(option, " — ", 2)[0])
	}
	return out
}
