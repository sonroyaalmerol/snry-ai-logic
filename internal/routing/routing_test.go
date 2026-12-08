package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports/portstest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/router"
)

func TestGuardrails_ImplementersAndPrompt(t *testing.T) {
	cfg := modelconfig.Default()
	wantImplementers := []string{
		"antigravity/gemini-4-carbon-medium",
		"zai/glm-5.4",
		"ollama-cloud/kimi-k2.7-code",
		"opencode-go/deepseek-v4.1-flash",
	}
	if !slices.Equal(cfg.Implementers, wantImplementers) {
		t.Fatalf("Implementers = %v, want %v", cfg.Implementers, wantImplementers)
	}

	wantScouts := []string{
		"zai/glm-5.3-flash",
		"ollama-cloud/mimo-v2.6-flash",
		"opencode-go/mimo-v2.6-flash",
	}
	if !slices.Equal(cfg.ScoutKeys(), wantScouts) {
		t.Fatalf("ScoutKeys = %v, want %v", cfg.ScoutKeys(), wantScouts)
	}

	if tier, ok := cfg.TierByAlias("hydrogen"); !ok || cfg.AntigravityKey(tier) != "antigravity/gemini-4-hydrogen-low" {
		t.Fatalf("AntigravityKey(hydrogen) = (%+v, %v)", tier, ok)
	}
	if tier, ok := cfg.TierByAlias("carbon"); !ok || cfg.AntigravityKey(tier) != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("AntigravityKey(carbon) = (%+v, %v)", tier, ok)
	}
	if cfg.IsReviewTier("glm") {
		t.Fatalf("IsReviewTier(glm) should be false")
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

type pickerEnv struct {
	endpoints availability.Endpoints
	models    ports.Models
	doer      availability.Doer
	setZai    func(used float64)
}

func newPickerEnv(t *testing.T) *pickerEnv {
	t.Helper()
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
	t.Cleanup(srv.Close)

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
	return &pickerEnv{
		endpoints: availability.Endpoints{
			GLM:  srv.URL + "/glm",
			Mimo: srv.URL + "/mimo",
			Go:   srv.URL + "/go",
		},
		models: fake.Models(),
		doer:   srv.Client(),
		setZai: func(used float64) {
			mu.Lock()
			zaiQuota = used
			mu.Unlock()
		},
	}
}

func geminiReady(context.Context) (availability.Availability, error) {
	return availability.Availability{Status: availability.StatusReady, Detail: "80% Gemini quota remaining"}, nil
}

func geminiOut(context.Context) (availability.Availability, error) {
	return availability.Availability{Status: availability.StatusDepleted, Detail: "0% Gemini quota remaining"}, nil
}

func TestGuardrails_PickImplementer(t *testing.T) {
	env := newPickerEnv(t)
	ctx := context.Background()

	res, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, geminiReady)
	if err != nil || res.Model != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("PickImplementer(geminiReady) = (%+v, %v), want antigravity/gemini-4-carbon-medium", res, err)
	}

	depleted, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, geminiOut)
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

	env.setZai(80)

	fallback, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, geminiOut)
	if err != nil || fallback.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(geminiOut, zai=80) = (%+v, %v), want zai/glm-5.4", fallback, err)
	}

	skipAgy, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, map[string]bool{"antigravity": true}, geminiReady)
	if err != nil || skipAgy.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(skip antigravity) = (%+v, %v), want zai/glm-5.4", skipAgy, err)
	}

	skipAll, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, map[string]bool{
		"antigravity":  true,
		"zai":          true,
		"ollama-cloud": true,
		"opencode-go":  true,
	}, geminiReady)
	if err != nil || skipAll.Model != "" {
		t.Fatalf("PickImplementer(skip all) = (%+v, %v), want empty model", skipAll, err)
	}

	nilGemini, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, nil)
	if err != nil || nilGemini.Model != "zai/glm-5.4" {
		t.Fatalf("PickImplementer(nil gemini) = (%+v, %v), want zai/glm-5.4", nilGemini, err)
	}
	if len(nilGemini.Notes) == 0 || nilGemini.Notes[0] != "antigravity/gemini-4-carbon-medium: Gemini quota check unavailable" {
		t.Fatalf("nilGemini notes = %v", nilGemini.Notes)
	}
}

func TestPickImplementerFollowsConfigOrder(t *testing.T) {
	env := newPickerEnv(t)
	ctx := context.Background()
	cfg := modelconfig.Default()
	cfg.Implementers = []string{"zai/glm-5.4", "zai/glm-5.4", "antigravity/gemini-4-carbon-medium", "opencode-go/deepseek-v4.1-flash"}

	env.setZai(80)
	res, err := PickImplementer(ctx, cfg, env.models, env.doer, env.endpoints, nil, geminiReady)
	if err != nil || res.Model != "zai/glm-5.4" {
		t.Fatalf("non-Antigravity first with Gemini ready = (%+v, %v), want zai/glm-5.4", res, err)
	}

	env.setZai(0)
	res, err = PickImplementer(ctx, cfg, env.models, env.doer, env.endpoints, nil, geminiOut)
	if err != nil || res.Model != "" {
		t.Fatalf("everything depleted = (%+v, %v), want no model", res, err)
	}
	wantPrefixes := []string{"zai/glm-5.4", "antigravity/gemini-4-carbon-medium", "opencode-go/deepseek-v4.1-flash"}
	if len(res.Notes) != len(wantPrefixes) {
		t.Fatalf("notes = %q, want %d entries in config order without duplicates", res.Notes, len(wantPrefixes))
	}
	for i, prefix := range wantPrefixes {
		if !strings.HasPrefix(res.Notes[i], prefix+": ") {
			t.Fatalf("notes[%d] = %q, want the %s attempt first", i, res.Notes[i], prefix)
		}
	}

	custom := modelconfig.Default()
	custom.Antigravity.Provider = "agy"
	custom.Implementers = []string{"agy/gemini-x", "zai/glm-5.4"}
	env.setZai(80)
	res, err = PickImplementer(ctx, custom, env.models, env.doer, env.endpoints, nil, geminiOut)
	if err != nil || res.Model != "zai/glm-5.4" || len(res.Notes) != 1 || !strings.HasPrefix(res.Notes[0], "agy/gemini-x: 0% Gemini quota remaining") {
		t.Fatalf("custom Antigravity provider, Gemini out = (%+v, %v), want zai/glm-5.4 after the agy/gemini-x note", res, err)
	}
	res, err = PickImplementer(ctx, custom, env.models, env.doer, env.endpoints, nil, geminiReady)
	if err != nil || res.Model != "agy/gemini-x" {
		t.Fatalf("custom Antigravity provider, Gemini ready = (%+v, %v), want agy/gemini-x", res, err)
	}
	res, err = PickImplementer(ctx, custom, env.models, env.doer, env.endpoints, map[string]bool{"agy": true}, geminiReady)
	if err != nil || res.Model != "zai/glm-5.4" {
		t.Fatalf("custom Antigravity provider skipped = (%+v, %v), want zai/glm-5.4", res, err)
	}

	plain := modelconfig.Default()
	plain.Antigravity.Provider = "agy"
	plain.Implementers = []string{"antigravity/gemini-4-carbon-medium"}
	res, err = PickImplementer(ctx, plain, env.models, env.doer, env.endpoints, nil, geminiReady)
	if err != nil || res.Model != "" || len(res.Notes) != 1 || res.Notes[0] != "antigravity/gemini-4-carbon-medium: model or credential unavailable" {
		t.Fatalf("a key outside the configured Antigravity provider must skip the Gemini check and go through ModelCandidates, got (%+v, %v)", res, err)
	}
}

func rankStub(ranked []string, notes ...string) func(context.Context, string, string, []string) router.Decision {
	return func(_ context.Context, stage, prompt string, keys []string) router.Decision {
		decision := router.Decision{Notes: notes, Source: "stub"}
		for _, key := range ranked {
			decision.Ranked = append(decision.Ranked, router.Scored{Key: key})
		}
		if stage != "" || prompt != "" {
			decision.Notes = append(decision.Notes, fmt.Sprintf("stub saw %q %q %v", stage, prompt, keys))
		}
		return decision
	}
}

func TestGuardrails_PickImplementerWithRouterOff(t *testing.T) {
	env := newPickerEnv(t)
	ctx := context.Background()
	env.setZai(80)
	for _, gemini := range []GeminiCheck{geminiReady, geminiOut, nil} {
		plain, err := PickImplementer(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, gemini)
		if err != nil {
			t.Fatal(err)
		}
		withOpts, err := PickImplementerWith(ctx, modelconfig.Default(), env.models, env.doer, env.endpoints, nil, gemini, PickOptions{Stage: "execute", Prompt: "Fix it", Demote: map[string]bool{"zai/glm-5.4": true}})
		if err != nil || !reflect.DeepEqual(withOpts, plain) {
			t.Fatalf("without a router func the options must be inert: %+v vs %+v (%v)", withOpts, plain, err)
		}
	}
}

func TestGuardrails_PickImplementerFollowsTheRouter(t *testing.T) {
	env := newPickerEnv(t)
	ctx := context.Background()
	env.setZai(80)
	cfg := modelconfig.Default()
	var seen []string
	var seenStage, seenPrompt string
	routerFn := func(_ context.Context, stage, prompt string, keys []string) router.Decision {
		seenStage, seenPrompt, seen = stage, prompt, keys
		return router.Decision{
			Source: "stub",
			Notes:  []string{"router[stub]: opencode-go/deepseek-v4.1-flash U=0.90 | zai/glm-5.4 U=0.80"},
			Ranked: []router.Scored{{Key: "opencode-go/deepseek-v4.1-flash", U: 0.9}, {Key: "ollama-cloud/kimi-k2.7-code", U: 0.7}, {Key: "zai/glm-5.4", U: 0.5}},
		}
	}
	res, err := PickImplementerWith(ctx, cfg, env.models, env.doer, env.endpoints, nil, geminiReady, PickOptions{Stage: "execute", Prompt: "Fix the parser", Router: routerFn})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if seenStage != "execute" || seenPrompt != "Fix the parser" || !slices.Equal(seen, cfg.Implementers) {
		t.Fatalf("router called with %q %q %v", seenStage, seenPrompt, seen)
	}
	if res.Model != "zai/glm-5.4" {
		t.Fatalf("the top-ranked ready model must win: %+v", res)
	}
	if len(res.Notes) != 3 || res.Notes[0] != "router[stub]: opencode-go/deepseek-v4.1-flash U=0.90 | zai/glm-5.4 U=0.80" || !strings.HasPrefix(res.Notes[1], "opencode-go/deepseek-v4.1-flash: ") || !strings.HasPrefix(res.Notes[2], "ollama-cloud/kimi-k2.7-code: ") {
		t.Fatalf("router notes must lead, then the not-ready models in ranked order: %q", res.Notes)
	}

	reversed := PickOptions{Router: rankStub([]string{"opencode-go/deepseek-v4.1-flash", "ollama-cloud/kimi-k2.7-code", "antigravity/gemini-4-carbon-medium", "zai/glm-5.4"})}
	res, err = PickImplementerWith(ctx, cfg, env.models, env.doer, env.endpoints, nil, geminiReady, reversed)
	if err != nil || res.Model != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("a reversed ranking with only antigravity and zai ready = (%+v, %v), want antigravity third", res, err)
	}
	if len(res.Notes) != 2 || !strings.HasPrefix(res.Notes[0], "opencode-go/deepseek-v4.1-flash: ") || !strings.HasPrefix(res.Notes[1], "ollama-cloud/kimi-k2.7-code: ") {
		t.Fatalf("notes = %q", res.Notes)
	}

	res, err = PickImplementerWith(ctx, cfg, env.models, env.doer, env.endpoints, nil, geminiOut, PickOptions{Router: rankStub(nil), Demote: map[string]bool{"zai/glm-5.4": true, "antigravity/gemini-4-carbon-medium": true}})
	if err != nil || res.Model != "zai/glm-5.4" || len(res.Notes) != 3 || !strings.HasPrefix(res.Notes[0], "ollama-cloud/") || !strings.HasPrefix(res.Notes[1], "opencode-go/") || !strings.HasPrefix(res.Notes[2], "antigravity/") {
		t.Fatalf("a demoted model must still be used when it is the only ready one: (%+v, %v)", res, err)
	}

	res, err = PickImplementerWith(ctx, cfg, env.models, env.doer, env.endpoints, map[string]bool{"zai": true}, geminiOut, PickOptions{Router: rankStub([]string{"zai/glm-5.4"})})
	if err != nil || res.Model != "" || len(res.Notes) != 3 || slices.Contains(res.Notes, "zai/glm-5.4") {
		t.Fatalf("ranked keys outside the candidate list must not be picked: (%+v, %v)", res, err)
	}

	skipped := PickOptions{Stage: "execute", Prompt: "Fix it", Router: rankStub([]string{"zai/glm-5.4"}, "router[stub]: zai/glm-5.4 U=1.00")}
	res, err = PickImplementerWith(ctx, cfg, env.models, env.doer, env.endpoints, map[string]bool{"antigravity": true}, geminiReady, skipped)
	if err != nil || res.Model != "zai/glm-5.4" || len(res.Notes) != 2 || res.Notes[0] != "router[stub]: zai/glm-5.4 U=1.00" || res.Notes[1] != `stub saw "execute" "Fix it" [zai/glm-5.4 ollama-cloud/kimi-k2.7-code opencode-go/deepseek-v4.1-flash]` {
		t.Fatalf("a ready top pick leaves only the router notes: (%+v, %v)", res, err)
	}
}
