package routing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/ports/portstest"
	"github.com/sonroyaalmerol/snry-ai-logic/quota"
)

func TestGuardrails_ImplementersAndPrompt(t *testing.T) {
	wantImplementers := []string{
		"antigravity/gemini-4-carbon-medium",
		"zai/glm-5.4",
		"ollama-cloud/kimi-k2.7-code",
		"opencode-go/deepseek-v4.1-flash",
	}
	if !slices.Equal(Implementers, wantImplementers) {
		t.Fatalf("Implementers = %v, want %v", Implementers, wantImplementers)
	}

	wantScouts := []string{
		"zai/glm-5.3-flash",
		"ollama-cloud/mimo-v2.6-flash",
		"opencode-go/mimo-v2.6-flash",
	}
	if !slices.Equal(ScoutChain, wantScouts) {
		t.Fatalf("ScoutChain = %v, want %v", ScoutChain, wantScouts)
	}

	if got, ok := AgyModel("hydrogen"); !ok || got != "gemini-4-hydrogen-low" {
		t.Fatalf("AgyModel(hydrogen) = (%q, %v)", got, ok)
	}
	if got, ok := AgyModel("carbon"); !ok || got != "gemini-4-carbon-medium" {
		t.Fatalf("AgyModel(carbon) = (%q, %v)", got, ok)
	}
	if _, ok := AgyModel("glm"); ok {
		t.Fatalf("AgyModel(glm) should be false")
	}

	if got := ProviderOf("ollama-cloud/kimi-k2.7-code"); got != "ollama-cloud" {
		t.Fatalf("ProviderOf = %q, want ollama-cloud", got)
	}

	brief := ImplementerPrompt("  Fix retry  ", "\n1. edit retry.go\n", " Only step 1 ")
	if !strings.Contains(brief, "Do not commit") {
		t.Fatalf("ImplementerPrompt missing 'Do not commit': %q", brief)
	}
	idxTask := strings.Index(brief, "Fix retry")
	idxPlan := strings.Index(brief, "1. edit retry.go")
	idxInst := strings.Index(brief, "Only step 1")
	if !(idxTask >= 0 && idxTask < idxPlan && idxPlan < idxInst) {
		t.Fatalf("unexpected ordering in brief: task=%d plan=%d inst=%d", idxTask, idxPlan, idxInst)
	}

	wantExact := strings.Join([]string{
		"You are the implementation worker for an autonomous coding workflow. An orchestrator reviews your result.",
		"Implement the plan in this repository: edit files, then run the plan's checks and fix failures you caused. Follow the repository's conventions. Do not commit, push, or switch branches unless the task says so. Do not touch unrelated files or revert changes you did not make.",
		"Task:\nFix retry",
		"Plan:\n1. edit retry.go",
		"Orchestrator instructions (these take precedence for this pass):\nOnly step 1",
		"Make the changes directly: do not write a plan document, ask for approval, or start subagents, background tasks, or timers.",
		"Finish with a concise report (at most 400 words): files changed, checks run with results, deviations from the plan and why, and anything unfinished or uncertain. Do not claim checks you did not run.",
	}, "\n\n")
	if brief != wantExact {
		t.Fatalf("ImplementerPrompt exact mismatch:\ngot:\n%s\nwant:\n%s", brief, wantExact)
	}
}

func TestGuardrails_PickImplementer(t *testing.T) {
	var (
		mu       sync.Mutex
		zaiQuota = 0.0
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/glm" {
			mu.Lock()
			zq := zaiQuota
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"limits": []any{
						map[string]any{"type": "TOKENS_LIMIT", "percentage": 100 - zq},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	endpoints := quota.Endpoints{
		GLM:  srv.URL + "/glm",
		Mimo: srv.URL + "/mimo",
		Go:   srv.URL + "/go",
	}

	authed := map[string]bool{
		"zai/glm-5.4":                     true,
		"ollama-cloud/kimi-k2.7-code":     true,
		"opencode-go/deepseek-v4.1-flash": true,
	}
	fake := portstest.New(t.TempDir(), t.TempDir())
	fake.FindFn = func(provider, id string) (ports.ModelRef, bool) {
		ref := ports.ModelRef{Provider: provider, ID: id}
		return ref, authed[ref.Key()]
	}
	fake.APIKeyFn = func(context.Context, string) (string, error) {
		return "key", nil
	}

	geminiReady := func(context.Context) (quota.Availability, error) {
		return quota.Availability{Status: quota.StatusReady, Detail: "80% Gemini quota remaining"}, nil
	}
	geminiOut := func(context.Context) (quota.Availability, error) {
		return quota.Availability{Status: quota.StatusDepleted, Detail: "0% Gemini quota remaining"}, nil
	}

	ctx := context.Background()

	res, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, nil, geminiReady)
	if err != nil || res.Model != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("PickImplementer(geminiReady) = (%+v, %v), want antigravity/gemini-4-carbon-medium", res, err)
	}

	depleted, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, nil, geminiOut)
	if err != nil {
		t.Fatalf("PickImplementer(depleted) err = %v", err)
	}
	if len(depleted.Notes) == 0 || !strings.HasPrefix(depleted.Notes[0], "antigravity/gemini-4-carbon-medium") {
		t.Fatalf("depleted notes = %v, want first note for antigravity", depleted.Notes)
	}
	if depleted.Model == "zai/glm-5.4" || depleted.Model != "" {
		t.Fatalf("depleted Model = %q, want empty", depleted.Model)
	}
	if !slices.ContainsFunc(depleted.Notes, func(n string) bool { return strings.HasPrefix(n, "zai/glm-5.4") }) {
		t.Fatalf("depleted notes missing zai/glm-5.4: %v", depleted.Notes)
	}

	mu.Lock()
	zaiQuota = 80
	mu.Unlock()

	fallback, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, nil, geminiOut)
	if err != nil || fallback.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(geminiOut, zai=80) = (%+v, %v), want zai/glm-5.4", fallback, err)
	}

	skipAgy, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, map[string]bool{"antigravity": true}, geminiReady)
	if err != nil || skipAgy.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(skip antigravity) = (%+v, %v), want zai/glm-5.4", skipAgy, err)
	}

	skipAll, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, map[string]bool{
		"antigravity":  true,
		"zai":          true,
		"ollama-cloud": true,
		"opencode-go":  true,
	}, geminiReady)
	if err != nil || skipAll.Model != "" {
		t.Fatalf("PickImplementer(skip all) = (%+v, %v), want empty model", skipAll, err)
	}

	nilGemini, err := PickImplementer(ctx, fake.Models(), srv.Client(), endpoints, nil, nil)
	if err != nil || nilGemini.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(nil gemini) = (%+v, %v), want zai/glm-5.4", nilGemini, err)
	}
	if len(nilGemini.Notes) == 0 || nilGemini.Notes[0] != "antigravity/gemini-4-carbon-medium: Gemini quota check unavailable" {
		t.Fatalf("nilGemini notes = %v", nilGemini.Notes)
	}
}
