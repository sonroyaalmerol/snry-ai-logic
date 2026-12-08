package worker_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/runstore"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker/workertest"
)

const (
	defaultAgyWorkerDescription = "Read-only worker. Exploration and questions about committed source go to the fast quota-checked scout (Z.ai GLM Flash first). Reviews (staged, or with reviewPaths, or model hydrogen/carbon) go to Antigravity; the picker can offer Z.ai GLM-5.4 for a scoped tracked diff."
	defaultAgyModelParamDesc    = "Discovery: omit for quota selection or request glm (Z.ai), mimo (Ollama), or go (OpenCode Go). Review: hydrogen (default) or carbon; choosing either for standalone work requests an Antigravity audit."
	defaultAgyModelChoice       = "Use glm, mimo, or go for exploration; use hydrogen or carbon for review."
	defaultReviewerWorkerName   = "GLM-5.4 reviewer"
)

func (e *env) useModels(models modelconfig.Config) {
	e.t.Helper()
	deps := worker.Deps{
		Host:      e.fake,
		Runner:    e.runner,
		Doer:      availability.DefaultDoer(),
		Endpoints: e.endpoints,
		Store:     runstore.New(e.agentDir),
		Widgets:   e.widgets,
		Config:    worker.Config{Models: models},
	}
	e.agy = worker.NewAgyWorker(deps)
	e.impl = worker.NewImplementWorker(deps)
}

func piModel(call workertest.Call) string {
	idx := slices.Index(call.Args, "--model")
	if idx < 0 || idx+1 >= len(call.Args) {
		return ""
	}
	return call.Args[idx+1]
}

func TestModelTextRendersDefaults(t *testing.T) {
	cfg := modelconfig.Default()
	if got := worker.AgyWorkerDescription(cfg); got != defaultAgyWorkerDescription {
		t.Fatalf("AgyWorkerDescription = %q\nwant %q", got, defaultAgyWorkerDescription)
	}
	if got := worker.AgyModelParamDesc(cfg); got != defaultAgyModelParamDesc {
		t.Fatalf("AgyModelParamDesc = %q\nwant %q", got, defaultAgyModelParamDesc)
	}
	if got := worker.AgyModelChoiceText(cfg); got != defaultAgyModelChoice {
		t.Fatalf("AgyModelChoiceText = %q\nwant %q", got, defaultAgyModelChoice)
	}
	if got := worker.ReviewerWorkerName(cfg); got != defaultReviewerWorkerName {
		t.Fatalf("ReviewerWorkerName = %q\nwant %q", got, defaultReviewerWorkerName)
	}

	zero := modelconfig.Config{}
	if worker.AgyWorkerDescription(zero) != defaultAgyWorkerDescription || worker.AgyModelParamDesc(zero) != defaultAgyModelParamDesc || worker.AgyModelChoiceText(zero) != defaultAgyModelChoice || worker.ReviewerWorkerName(zero) != defaultReviewerWorkerName {
		t.Fatalf("a zero config must render the default texts")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestModelTextRendersCustomConfig(t *testing.T) {
	cfg := modelconfig.Default()
	cfg.Scouts = []modelconfig.Scout{
		{Alias: "zz", Model: "zai/custom-flash"},
		{Alias: "only-label", Model: "p/only-label", Label: "Label Only"},
		{Alias: "only-provider", Model: "p/only-provider", ProviderLabel: "Provider Only"},
		{Alias: "both", Model: "p/both", ProviderLabel: "Prov", Label: "Lbl"},
	}
	cfg.Antigravity.Tiers = []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}}
	cfg.Reviewer = modelconfig.Reviewer{Model: "prov/custom-reviewer"}
	if got, want := worker.AgyWorkerDescription(cfg), "Read-only worker. Exploration and questions about committed source go to the fast quota-checked scout (zai/custom-flash first). Reviews (staged, or with reviewPaths, or model neon) go to Antigravity; the picker can offer prov/custom-reviewer for a scoped tracked diff."; got != want {
		t.Fatalf("AgyWorkerDescription = %q\nwant %q", got, want)
	}
	if got, want := worker.AgyModelParamDesc(cfg), "Discovery: omit for quota selection or request zz, only-label, only-provider (Provider Only), or both (Prov). Review: neon (default); choosing it for standalone work requests an Antigravity audit."; got != want {
		t.Fatalf("AgyModelParamDesc = %q\nwant %q", got, want)
	}
	if got, want := worker.AgyModelChoiceText(cfg), "Use zz, only-label, only-provider, or both for exploration; use neon for review."; got != want {
		t.Fatalf("AgyModelChoiceText = %q\nwant %q", got, want)
	}
	if got, want := worker.ReviewerWorkerName(cfg), "custom-reviewer reviewer"; got != want {
		t.Fatalf("ReviewerWorkerName = %q\nwant %q", got, want)
	}

	cfg.Scouts = cfg.Scouts[:2]
	cfg.Antigravity.Tiers = []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}, {Alias: "argon", Model: "gemini-y"}, {Alias: "xenon", Model: "gemini-z"}}
	cfg.Reviewer = modelconfig.Reviewer{Model: "prov/custom-reviewer", ProviderLabel: "Prov", Label: "Custom-Reviewer"}
	if got, want := worker.AgyWorkerDescription(cfg), "Read-only worker. Exploration and questions about committed source go to the fast quota-checked scout (zai/custom-flash first). Reviews (staged, or with reviewPaths, or model neon/argon/xenon) go to Antigravity; the picker can offer Prov Custom-Reviewer for a scoped tracked diff."; got != want {
		t.Fatalf("AgyWorkerDescription = %q\nwant %q", got, want)
	}
	if got, want := worker.AgyModelParamDesc(cfg), "Discovery: omit for quota selection or request zz or only-label. Review: neon (default), argon, or xenon; choosing any for standalone work requests an Antigravity audit."; got != want {
		t.Fatalf("AgyModelParamDesc = %q\nwant %q", got, want)
	}
	if got, want := worker.AgyModelChoiceText(cfg), "Use zz or only-label for exploration; use neon, argon, or xenon for review."; got != want {
		t.Fatalf("AgyModelChoiceText = %q\nwant %q", got, want)
	}
	if got, want := worker.ReviewerWorkerName(cfg), "Custom-Reviewer reviewer"; got != want {
		t.Fatalf("ReviewerWorkerName = %q\nwant %q", got, want)
	}
	cfg.Reviewer = modelconfig.Reviewer{Model: "prov/custom-reviewer", ProviderLabel: "Prov"}
	if got, want := worker.ReviewerWorkerName(cfg), "custom-reviewer reviewer"; got != want {
		t.Fatalf("ReviewerWorkerName without a label = %q\nwant %q", got, want)
	}

	cfg.Scouts = []modelconfig.Scout{{Alias: "zz", Model: "zai/custom-flash", ProviderLabel: "Z.ai", Label: "Custom"}}
	cfg.Antigravity.Tiers = []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}, {Alias: "argon", Model: "gemini-y"}}
	if got, want := worker.AgyModelParamDesc(cfg), "Discovery: omit for quota selection or request zz (Z.ai). Review: neon (default) or argon; choosing either for standalone work requests an Antigravity audit."; got != want {
		t.Fatalf("AgyModelParamDesc = %q\nwant %q", got, want)
	}
	if got, want := worker.AgyModelChoiceText(cfg), "Use zz for exploration; use neon or argon for review."; got != want {
		t.Fatalf("AgyModelChoiceText = %q\nwant %q", got, want)
	}
}

func TestAgyWorkerCustomScout(t *testing.T) {
	e := newEnv(t)
	cfg := modelconfig.Default()
	cfg.Scouts = []modelconfig.Scout{{Alias: "zz", Model: "zai/custom-flash", ProviderLabel: "Z.ai", Label: "Custom"}}
	e.useModels(cfg)
	ctx := context.Background()

	forced, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the architecture", Model: "zz"}, nil)
	must(t, err)
	if forced.IsError || forced.Details["model"] != "zai/custom-flash" {
		t.Fatalf("forced = %+v", forced)
	}
	pi, _ := e.runner.Last()
	if pi.Name != "pi" || piModel(pi) != "zai/custom-flash" {
		t.Fatalf("pi argv = %q", pi.Args)
	}
	if len(e.promptLabels()) != 0 {
		t.Fatalf("a ready requested scout needs no picker: %q", e.promptLabels())
	}

	_, err = e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map", Model: "glm", Stage: "discover"}, nil)
	expectResultError(t, worker.ToolResult{}, err, "Use zz for exploration; use hydrogen or carbon for review.")
	_, err = e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map", Model: "zz", Stage: "review", RunID: runID}, nil)
	expectResultError(t, worker.ToolResult{}, err, "Use zz for exploration; use hydrogen or carbon for review.")

	e.runner.Reset()
	unrequested, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Map the architecture"}, nil)
	must(t, err)
	if unrequested.Details["model"] != "zai/custom-flash" {
		t.Fatalf("unrequested = %+v", unrequested)
	}
	pi, _ = e.runner.Last()
	if piModel(pi) != "zai/custom-flash" {
		t.Fatalf("pi argv = %q", pi.Args)
	}
}

func TestAgyWorkerCustomTier(t *testing.T) {
	e := newEnv(t)
	e.set(func() { e.geminiRemaining = 0.8 })
	cfg := modelconfig.Default()
	cfg.Antigravity.Tiers = []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}}
	e.useModels(cfg)
	e.stagedRun(true)
	ctx := context.Background()

	review, err := e.agy.Execute(ctx, worker.AgyParams{Prompt: "Audit the retry logic", Model: "neon"}, nil)
	must(t, err)
	if review.IsError || review.Details["model"] != "gemini-x" || review.Details["exitCode"] != 0 {
		t.Fatalf("review = %+v", review)
	}
	last, _ := e.runner.Last()
	if last.Name != "agy" || !slices.Equal(last.Args[:2], []string{"--model", "gemini-x"}) {
		t.Fatalf("agy argv = %q", last.Args)
	}

	_, err = e.agy.Execute(ctx, standaloneParams(), nil)
	expectResultError(t, worker.ToolResult{}, err, "Use glm, mimo, or go for exploration; use neon for review.")
	e.runner.Reset()
	staged, err := e.agy.Execute(ctx, reviewParams("retry.go"), nil)
	must(t, err)
	if staged.IsError || staged.Details["model"] != "gemini-x" {
		t.Fatalf("a staged review without a model uses the default tier: %+v", staged)
	}
	if calls := e.runner.Calls(); calls[len(calls)-1].Name != "agy" || !slices.Equal(calls[len(calls)-1].Args[:2], []string{"--model", "gemini-x"}) {
		t.Fatalf("agy argv = %q", calls[len(calls)-1].Args)
	}
}

func TestAgyWorkerCustomReviewer(t *testing.T) {
	e := newEnv(t)
	e.set(func() { e.geminiRemaining = 0 })
	cfg := modelconfig.Default()
	cfg.Reviewer = modelconfig.Reviewer{Model: "zai/custom-reviewer", ProviderLabel: "Z.ai", Label: "Custom-Reviewer"}
	e.useModels(cfg)
	ctx := context.Background()
	e.resetPrompts()
	e.runner.Reset()

	review, err := e.agy.Execute(ctx, standaloneParams(), nil)
	must(t, err)
	if review.IsError || review.Details["model"] != "zai/custom-reviewer" {
		t.Fatalf("review = %+v", review)
	}
	if prompts := e.promptLabels(); len(prompts) != 1 || !slices.Equal(labelsFrom(prompts[0]), []string{"zai/custom-reviewer", "Wait"}) {
		t.Fatalf("picker options = %q, want the custom reviewer and Wait", prompts)
	}
	pi, _ := e.runner.Last()
	if pi.Name != "pi" || piModel(pi) != "zai/custom-reviewer" {
		t.Fatalf("pi argv = %q", pi.Args)
	}

	e.set(func() {
		e.piResponse = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":" "}]}}`
	})
	quiet, err := e.agy.Execute(ctx, standaloneParams(), nil)
	must(t, err)
	if quiet.IsError || !strings.Contains(quiet.Text, "Custom-Reviewer reviewer returned no findings.") {
		t.Fatalf("quiet = %+v", quiet)
	}
}

func TestImplementWorkerCustomChain(t *testing.T) {
	e := newEnv(t)
	e.set(func() {
		e.geminiRemaining = 0.8
		e.zaiUsed = 100
	})
	cfg := modelconfig.Default()
	cfg.Implementers = []string{"zai/glm-5.4", "antigravity/gemini-4-carbon-medium"}
	e.useModels(cfg)
	run := runstore.New(e.agentDir).RunDir("run-cstm1")
	write(t, filepath.Join(run, "cwd.txt"), e.repo+"\n")
	write(t, filepath.Join(run, "task.md"), "Fix retry\n")
	ctx := context.Background()

	e.runner.Reset()
	e.set(func() { e.zaiUsed = 50 })
	done, err := e.impl.Execute(ctx, worker.ImplementParams{Prompt: "Only step 1", RunID: "run-cstm1"}, nil)
	must(t, err)
	if done.IsError || done.Details["model"] != "zai/glm-5.4" {
		t.Fatalf("done = %+v, want the first configured implementer", done)
	}
	if names := e.runner.Names(); !slices.Equal(names, []string{"pi", "git"}) {
		t.Fatalf("commands = %v, want no Gemini check before the non-Antigravity implementer", names)
	}

	e.runner.Reset()
	e.set(func() {
		e.zaiUsed = 100
		e.geminiRemaining = 0
	})
	blocked, err := e.impl.Execute(ctx, worker.ImplementParams{Prompt: "Only step 1", RunID: "run-cstm1"}, nil)
	must(t, err)
	if !blocked.IsError || blocked.Details["model"] != nil {
		t.Fatalf("blocked = %+v", blocked)
	}
	notes, _ := blocked.Details["notes"].([]string)
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "zai/glm-5.4: ") || !strings.HasPrefix(notes[1], "antigravity/gemini-4-carbon-medium: ") {
		t.Fatalf("notes = %q, want the configured order", notes)
	}
	if names := e.runner.Names(); !slices.Equal(names, []string{"agy"}) {
		t.Fatalf("commands = %v, want the Gemini check after the depleted chain head", names)
	}

	runner := &workertest.Runner{}
	runner.Handler = func(workertest.Call) (worker.Result, error) {
		return worker.Result{Code: 1, Killed: true}, nil
	}
	custom := modelconfig.Default()
	custom.Antigravity.Provider = "agy"
	custom.Implementers = []string{"agy/gemini-x"}
	if _, err := worker.RunImplementer(ctx, runner, worker.Config{Models: custom}, e.agentDir, "agy/gemini-x", "prompt", e.repo, nil); err != nil {
		t.Fatal(err)
	}
	call, _ := runner.Last()
	if call.Name != "agy" || !slices.Equal(call.Args, []string{"--model", "gemini-x", "--dangerously-skip-permissions", "--output-format", "stream-json", "--print-timeout", "2400s", "--print", "prompt"}) {
		t.Fatalf("a key on the configured Antigravity provider runs agy: %q", call.Args)
	}
}
