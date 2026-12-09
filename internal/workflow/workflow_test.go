package workflow

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
)

func TestPresetBehavior(t *testing.T) {
	for _, tc := range []struct {
		s       string
		lenient bool
		want    Outcome
	}{{"advance", false, OutcomeAdvance}, {"Blocked", false, ""}, {"bogus", false, ""}, {" Blocked ", true, OutcomeBlocked}, {`"done"`, true, OutcomeDone}, {"`advance`", true, OutcomeAdvance}, {"bogus", true, ""}} {
		got, ok := ParseOutcome(tc.s, tc.lenient)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%+v: %q %t", tc, got, ok)
		}
	}
	if NormalizeEnum(" ' DESIGN ' ", true) != "design" || NormalizeEnum(" ' DESIGN ' ", false) != " ' DESIGN ' " {
		t.Fatal("stage normalization")
	}
	const task = "harden the auth middleware against replay"
	if ShouldStartWorkflowWith(task, nil) || !ShouldStartWorkflowWith(task, []string{"harden"}) {
		t.Fatal("extra verb selection")
	}
	p := modelconfig.Config{}.PresetFor("", "")
	for i, s := range Stages {
		if p.NudgeText(s.Label) != NudgeText(i) {
			t.Fatal(s)
		}
	}
}

func TestGuardrails_StagesAndJumpProblem(t *testing.T) {
	if MaxRecoveries != 2 {
		t.Fatalf("MaxRecoveries = %d, want 2", MaxRecoveries)
	}
	if MaxNudges != 2 {
		t.Fatalf("MaxNudges = %d, want 2", MaxNudges)
	}
	wantStages := []string{"research", "design", "plan", "execute"}
	if !slices.Equal(StageNames, wantStages) {
		t.Fatalf("StageNames = %v, want %v", StageNames, wantStages)
	}

	if got := JumpProblem(1, 1, new("x")); !strings.Contains(got, "current stage") || got != ErrJumpCurrentStage {
		t.Fatalf("JumpProblem(1, 1, x) = %q, want %q", got, ErrJumpCurrentStage)
	}
	wantSkip := "Skipping ahead needs a brief: write what Execute should rely on (findings, decisions, the plan) so it replaces the skipped handoffs."
	if got := JumpProblem(0, 3, nil); !strings.Contains(got, "needs a brief") || got != wantSkip {
		t.Fatalf("JumpProblem(0, 3, nil) = %q, want %q", got, wantSkip)
	}
	if got := JumpProblem(0, 3, new("  ")); !strings.Contains(got, "needs a brief") || got != wantSkip {
		t.Fatalf("JumpProblem(0, 3, blank) = %q, want %q", got, wantSkip)
	}
	if got := JumpProblem(0, 3, new("Change retry to 45")); got != "" {
		t.Fatalf("JumpProblem(0, 3, brief) = %q, want empty", got)
	}
	if got := JumpProblem(3, 1, nil); got != "" {
		t.Fatalf("JumpProblem(3, 1, nil) = %q, want empty", got)
	}
	if got := JumpProblem(2, 0, new("redo with ownership focus")); got != "" {
		t.Fatalf("JumpProblem(2, 0, brief) = %q, want empty", got)
	}
}

func TestGuardrails_PlanTransition(t *testing.T) {
	cases := []struct {
		stage      int
		outcome    Outcome
		recoveries int
		override   bool
		want       Transition
	}{
		{0, OutcomeAdvance, 0, false, Transition{Kind: TransitionAdvance, Stage: 1}},
		{2, OutcomeAdvance, 0, false, Transition{Kind: TransitionAdvance, Stage: 3}},
		{0, OutcomeDone, 0, false, Transition{Kind: TransitionFinish}},
		{3, OutcomeAdvance, 0, false, Transition{Kind: TransitionFinish}},
		{3, OutcomeBlocked, 0, false, Transition{Kind: TransitionRecover}},
		{3, OutcomeBlocked, 1, false, Transition{Kind: TransitionRecover}},
		{3, OutcomeBlocked, 2, false, Transition{Kind: TransitionEscalate}},
		{3, OutcomeBlocked, 2, true, Transition{Kind: TransitionRecover}},
	}
	for _, tc := range cases {
		got := PlanTransition(tc.stage, tc.outcome, tc.recoveries, tc.override)
		if got != tc.want {
			t.Fatalf("PlanTransition(%d, %q, %d, %v) = %+v, want %+v", tc.stage, tc.outcome, tc.recoveries, tc.override, got, tc.want)
		}
	}
}

func TestGuardrails_HandoffProblem(t *testing.T) {
	if got := HandoffProblem(0, OutcomeAdvance, false, true); !strings.Contains(got, "discovery") || got != ErrResearchNeedsDiscover {
		t.Fatalf("HandoffProblem(0, advance, false, true) = %q, want %q", got, ErrResearchNeedsDiscover)
	}
	if got := HandoffProblem(0, OutcomeDone, true, true); got != "" {
		t.Fatalf("HandoffProblem(0, done, true, true) = %q, want empty", got)
	}
	if got := HandoffProblem(1, OutcomeDone, true, true); !strings.Contains(got, "cannot end") || got != ErrMidStageCannotEnd {
		t.Fatalf("HandoffProblem(1, done, true, true) = %q, want %q", got, ErrMidStageCannotEnd)
	}
	if got := HandoffProblem(2, OutcomeDone, true, true); !strings.Contains(got, "cannot end") || got != ErrMidStageCannotEnd {
		t.Fatalf("HandoffProblem(2, done, true, true) = %q, want %q", got, ErrMidStageCannotEnd)
	}
	if got := HandoffProblem(3, OutcomeDone, true, false); !strings.Contains(got, "implement_worker") || got != ErrExecuteNeedsImplement {
		t.Fatalf("HandoffProblem(3, done, true, false) = %q, want %q", got, ErrExecuteNeedsImplement)
	}
	if got := HandoffProblem(3, OutcomeBlocked, true, false); got != "" {
		t.Fatalf("HandoffProblem(3, blocked, true, false) = %q, want empty", got)
	}
	if got := HandoffProblem(3, OutcomeDone, true, true); got != "" {
		t.Fatalf("HandoffProblem(3, done, true, true) = %q, want empty", got)
	}
}

func TestGuardrails_BindStageWorker(t *testing.T) {
	execMarker := ports.Marker{ID: "run-abc123", Stage: 3}
	explore := WorkerParams{Prompt: "Where is BindTask defined?", RunID: new("run-abc123")}
	if blk := BindStageWorker(execMarker, &explore); blk != nil {
		t.Fatalf("expected nil block for Execute exploration, got %+v", blk)
	}
	if explore.Stage != nil || explore.RunID != nil {
		t.Fatalf("expected Stage and RunID to be nil in Execute exploration, got Stage=%v RunID=%v", explore.Stage, explore.RunID)
	}

	if blk := BindStageWorker(execMarker, &WorkerParams{Prompt: "Review", ReviewPaths: []string{"retry.go"}}); blk == nil || !blk.Block || blk.Reason != ErrExecuteWorkerReview {
		t.Fatalf("expected Execute reviewPaths block, got %+v", blk)
	}
	for _, model := range []string{"antigravity/gemini-4-hydrogen-low", "antigravity/"} {
		if blk := BindStageWorker(execMarker, &WorkerParams{Prompt: "Audit", Model: new(model)}); blk == nil || !blk.Block || blk.Reason != ErrExecuteWorkerReview {
			t.Fatalf("Execute with the Antigravity key %q = %+v, want a review block", model, blk)
		}
	}
	for _, model := range []string{"zai/glm-5.3-flash", "gemini-4-hydrogen-low", "unknown-model"} {
		audit := WorkerParams{Prompt: "Audit", Model: new(model)}
		if blk := BindStageWorker(execMarker, &audit); blk != nil || audit.RunID != nil || audit.Model == nil || *audit.Model != model {
			t.Fatalf("Execute exploration with model %q = %+v, params %+v; want it to pass and keep the model", model, blk, audit)
		}
	}

	var emptyPaths WorkerParams
	if err := json.Unmarshal([]byte(`{"prompt":"Review","reviewPaths":[]}`), &emptyPaths); err != nil {
		t.Fatal(err)
	}
	if blk := BindStageWorker(execMarker, &emptyPaths); blk == nil || !blk.Block {
		t.Fatalf("expected empty reviewPaths array to block in Execute, got %+v", blk)
	}

	resMarker := ports.Marker{ID: "run-abc123", Stage: 0}
	bound := WorkerParams{Prompt: "Check PrepareQueue cleanup"}
	if blk := BindStageWorker(resMarker, &bound); blk != nil {
		t.Fatalf("expected Research discovery bind to succeed, got %+v", blk)
	}
	if bound.Stage == nil || *bound.Stage != "discover" || bound.RunID == nil || *bound.RunID != "run-abc123" {
		t.Fatalf("unexpected mutated params: %+v", bound)
	}
	raw, err := json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := `{"prompt":"Check PrepareQueue cleanup","stage":"discover","runId":"run-abc123"}`
	if string(raw) != wantJSON {
		t.Fatalf("marshaled bound = %s, want %s", raw, wantJSON)
	}

	wrongRun := bound
	wrongRun.RunID = new("run-def456")
	if blk := BindStageWorker(resMarker, &wrongRun); blk == nil || !blk.Block || blk.Reason != ErrWorkerResearchOnly {
		t.Fatalf("expected mismatched runId block, got %+v", blk)
	}

	wrongStage := bound
	wrongStage.Stage = new("review")
	if blk := BindStageWorker(resMarker, &wrongStage); blk == nil || !blk.Block || blk.Reason != ErrWorkerResearchOnly {
		t.Fatalf("expected review stage block in Research, got %+v", blk)
	}

	if blk := BindStageWorker(ports.Marker{ID: "run-abc123", Stage: 1}, &WorkerParams{Prompt: "Check source"}); blk == nil || !blk.Block || blk.Reason != ErrWorkerResearchOnly {
		t.Fatalf("expected Design stage block, got %+v", blk)
	}
}

func TestGuardrails_ShouldStartWorkflow(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"Refactor the scheduler to inject a clock and add deterministic tests.", true},
		{"i want you to check and see if there are any obvious bugs and issues that exists in this project", true},
		{"Could you audit this codebase for regressions?", true},
		{"Can you check whether the tests passed in this project?", false},
		{"What are some obvious bugs in this project?", false},
		{"How would you refactor the backup scheduler?", false},
		{"Fix this one-line typo in scheduler.go.", false},
		{"Now let's implement the chosen plan from earlier.", false},
		{"Now let’s implement the chosen plan from earlier.", false},
		{"Let’s refactor the scheduler across packages and verify tests.", true},
		{"yes go ahead and resolve", true},
		{"now i need you to resolve this issue: playback returns 403 from googlevideo", true},
		{"go ahead and push", false},
		{"resolve all risks", false},
		{"ok, fix it", false},
	}
	for _, tc := range cases {
		if got := ShouldStartWorkflow(tc.input); got != tc.want {
			t.Fatalf("ShouldStartWorkflow(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestGuardrails_ShouldStartFollowUp(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"resolve all risks", true},
		{"yes go ahead and resolve the remaining issues", true},
		{"resolve all issues first ten push", true},
		{"now i need you to resolve this issue: 403 on /api", true},
		{"go ahead and push", false},
		{"ok, fix it", false},
		{"fix it", false},
		{"should we resolve all risks?", false},
		{"what are the remaining risks?", false},
		{"fix the typo in all docs", false},
		{"commit", false},
		{"continue", false},
	}
	for _, tc := range cases {
		if got := ShouldStartFollowUpWith(tc.input, nil); got != tc.want {
			t.Fatalf("ShouldStartFollowUpWith(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
	if got := ShouldStartWorkflow("resolve all risks"); got {
		t.Fatalf("the fresh path must not start on a short three-word follow-up")
	}
}

func TestHandoffByteCap(t *testing.T) {
	if HandoffBytes != 16384 {
		t.Fatalf("HandoffBytes = %d, want 16384", HandoffBytes)
	}
}

func TestStatusAndNudgeTexts(t *testing.T) {
	if got := StatusStage("run-abc123", StageResearch); got != "MWP run-abc123: Research" {
		t.Fatalf("StatusStage = %q", got)
	}
	if got := StatusPausing("run-abc123", StageDesign); got != "MWP run-abc123: Design (pausing)" {
		t.Fatalf("StatusPausing = %q", got)
	}
	if got := StatusPausedAfter("run-abc123", StagePlan); got != "MWP run-abc123: paused after Plan" {
		t.Fatalf("StatusPausedAfter = %q", got)
	}
	if got := StatusComplete("run-abc123"); got != "MWP run-abc123: complete" {
		t.Fatalf("StatusComplete = %q", got)
	}
	if got := StatusEscalated("run-abc123"); got != "MWP run-abc123: needs operator guidance" {
		t.Fatalf("StatusEscalated = %q", got)
	}
	if got := StatusClosed("run-abc123"); got != "MWP run-abc123: closed; chat freely" {
		t.Fatalf("StatusClosed = %q", got)
	}
	wantNudge := "The Plan stage is not finished. Continue autonomously; do not wait for the operator. When done, call mwp_handoff with outcome advance, done, or blocked as the stage contract defines."
	if got := NudgeText(StagePlan); got != wantNudge {
		t.Fatalf("NudgeText = %q, want %q", got, wantNudge)
	}
	wantEnded := "MWP Execute ended without a handoff. Add guidance with /mwp-override, then ask it to continue."
	if got := EndedWithoutHandoffText(StageExecute); got != wantEnded {
		t.Fatalf("EndedWithoutHandoffText = %q, want %q", got, wantEnded)
	}
}

func TestBindStageWorkerKeepsAnExplicitModelThroughResearch(t *testing.T) {
	resMarker := ports.Marker{ID: "run-abc123", Stage: 0}
	for _, model := range []string{"zai/glm-5.3-flash", "gemini-4-hydrogen-low"} {
		bound := WorkerParams{Prompt: "Check source", Model: new(model)}
		if blk := BindStageWorker(resMarker, &bound); blk != nil {
			t.Fatalf("expected Research discovery bind to succeed for %q, got %+v", model, blk)
		}
		raw, err := json.Marshal(bound)
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"prompt":"Check source","model":"` + model + `","stage":"discover","runId":"run-abc123"}`; string(raw) != want {
			t.Fatalf("marshaled bound = %s, want %s", raw, want)
		}
	}
	if blk := BindStageWorker(resMarker, &WorkerParams{Prompt: "Check source", Stage: new("review"), Model: new("gemini-4-hydrogen-low")}); blk == nil || !blk.Block || blk.Reason != ErrWorkerResearchOnly {
		t.Fatalf("a review stage stays blocked in Research whatever the model: %+v", blk)
	}
}

func TestGuardrails_IsVague(t *testing.T) {
	vague := []string{
		"it",
		"that",
		"them",
		"those",
		"what we discussed",
		"the plan",
		"our chosen design",
		"the previous proposal",
		"our fix",
		"the agreed option",
		"it now",
		"that please",
		"the plan from earlier",
		"our design as planned",
		"  the\n  plan   ",
	}
	for _, input := range vague {
		if !IsVague(input) {
			t.Errorf("IsVague(%q) = false, want true", input)
		}
	}
	clear := []string{
		"",
		"the scheduler",
		"the plan for the retry loop",
		"implement the plan",
		"that scheduler drops tasks",
		"those tests",
		"it failed again, rewrite it",
		"the plan, then refactor the scheduler across packages and verify tests",
	}
	for _, input := range clear {
		if IsVague(input) {
			t.Errorf("IsVague(%q) = true, want false", input)
		}
	}
}
