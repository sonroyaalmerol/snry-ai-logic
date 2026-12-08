package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/quota"
	"github.com/sonroyaalmerol/snry-ai-logic/router"
	"github.com/sonroyaalmerol/snry-ai-logic/runstore"
	"github.com/sonroyaalmerol/snry-ai-logic/workflow"
)

const (
	reviewTimeout   = 175 * time.Second
	reviewMaxBuffer = 8 * 1024 * 1024
	handoffReserve  = 64
	diagnosticBytes = 1024
	artifactReserve = HandoffLimit - handoffReserve
	unmanagedNote   = "02_implement"
	findingsName    = "findings"
	scoutName       = "scout"
)

type Config struct {
	PiBinary        string
	ScoutExtension  string
	OllamaExtension string
	Models          modelconfig.Config
}

func (c Config) models() modelconfig.Config {
	return c.Models.OrDefault()
}

type Deps struct {
	Host      ports.Host
	Runner    Runner
	Doer      quota.Doer
	Endpoints quota.Endpoints
	Store     runstore.Store
	Config    Config
	Widgets   *Widgets

	Escalator  *router.Escalator
	Classifier *router.Classifier
}

type ToolResult struct {
	Text    string
	Details map[string]any
	IsError bool
}

type AgyParams struct {
	Prompt      string   `json:"prompt"`
	Model       string   `json:"model,omitempty"`
	Stage       string   `json:"stage,omitempty"`
	RunID       string   `json:"runId,omitempty"`
	ReviewPaths []string `json:"reviewPaths,omitempty"`
}

type AgyWorker struct {
	deps     Deps
	mu       sync.Mutex
	awaiting map[availability.Role]bool
}

func NewAgyWorker(deps Deps) *AgyWorker {
	return &AgyWorker{deps: deps.withWidgets(), awaiting: map[availability.Role]bool{}}
}

func (d Deps) withWidgets() Deps {
	if d.Widgets == nil {
		d.Widgets = DefaultWidgets
	}
	return d
}

func (w *AgyWorker) ClearAwaiting() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.awaiting = map[availability.Role]bool{}
}

func (w *AgyWorker) isAwaiting(role availability.Role) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.awaiting[role]
}

func (w *AgyWorker) addAwaiting(role availability.Role) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.awaiting[role] = true
}

func (w *AgyWorker) geminiCheck(ctx context.Context) (quota.Availability, error) {
	return GeminiQuota(ctx, w.deps.Runner)
}

func (w *AgyWorker) BrowseLogs(ctx context.Context) error {
	return BrowseLogs(ctx, w.deps.Host, w.deps.Store.AgentDir)
}

func errText(text string) error {
	return errors.New(text)
}

func GeminiQuota(ctx context.Context, runner Runner) (quota.Availability, error) {
	if runner == nil {
		return quota.GeminiQuota(ctx, nil)
	}
	command := quota.CommandFunc(func(ctx context.Context, name string, args []string) (quota.CommandOutput, error) {
		result, err := runner.Run(ctx, name, args, RunOpts{Timeout: quota.GeminiQuotaTimeout, MaxBuffer: 32 * 1024}, nil)
		if err != nil {
			return quota.CommandOutput{}, err
		}
		return quota.CommandOutput{Stdout: result.Stdout, Code: result.Code}, nil
	})
	return quota.GeminiQuota(ctx, command)
}

func (w *AgyWorker) exec(ctx context.Context, name string, args []string, opts RunOpts) (Result, error) {
	return w.deps.Runner.Run(ctx, name, args, opts, nil)
}

func (w *AgyWorker) Execute(ctx context.Context, params AgyParams, onUpdate Update) (ToolResult, error) {
	host := w.deps.Host
	store := w.deps.Store
	cwd := host.Session().Cwd()
	stage := params.Stage
	runID := params.RunID
	model := params.Model
	reviewPaths := params.ReviewPaths

	if (stage == StageReview && runID == "") || (runID != "" && (stage == "" || !workflow.ValidRunID(runID))) {
		return ToolResult{}, errText(ErrAgyRunID)
	}
	models := w.deps.Config.models()
	_, isScout := models.ScoutByAlias(model)
	discovery := stage == StageDiscover || (stage == "" && len(reviewPaths) == 0 && !models.IsReviewTier(model))
	if model != "" && discovery != isScout {
		return ToolResult{}, errText(AgyModelChoiceText(models))
	}
	tier := models.DefaultTier()
	if requested, ok := models.TierByAlias(model); ok {
		tier = requested
	}
	role := availability.RoleReview
	if discovery {
		role = availability.RoleResearch
	}
	if w.isAwaiting(role) {
		return ToolResult{}, errText(ErrWaitForUser)
	}

	var original string
	if discovery {
		original = models.Scouts[0].Model
		if scout, ok := models.ScoutByAlias(model); ok {
			original = scout.Model
		}
	} else {
		original = models.AntigravityKey(tier)
	}

	var candidates []availability.Candidate
	if discovery {
		candidates = availability.ModelCandidates(host.Models(), w.deps.Doer, w.deps.Endpoints, models.ScoutKeys())
	} else {
		candidates = append(candidates, availability.Candidate{Key: original, Availability: w.geminiCheck})
		for _, candidate := range availability.ModelCandidates(host.Models(), w.deps.Doer, w.deps.Endpoints, []string{models.Reviewer.Model}) {
			candidates = append(candidates, availability.Candidate{
				Key: candidate.Key,
				Availability: func(ctx context.Context) (quota.Availability, error) {
					if stage == "" {
						git, err := w.exec(ctx, "git", []string{"rev-parse", "--verify", "HEAD"}, RunOpts{Cwd: cwd, Timeout: committedProbeTime, MaxBuffer: 4096})
						if err != nil {
							return quota.Availability{}, err
						}
						if git.Code != 0 {
							return quota.Availability{Status: quota.StatusUnavailable, Detail: DetailNoCommittedSrc}, nil
						}
					}
					return candidate.Availability(ctx)
				},
			})
		}
	}

	var routed routeTask
	var routerNotes []string
	if model == "" && w.deps.routingEnabled() {
		var err error
		routed, candidates, original, routerNotes, err = w.routeDispatch(ctx, params, discovery, original, candidates)
		if err != nil {
			return ToolResult{}, err
		}
	}

	selected, err := availability.ResolveModel(ctx, host, role, original, candidates, false)
	if err != nil {
		return ToolResult{}, err
	}
	if selected == "" {
		w.addAwaiting(role)
		return ToolResult{}, errText(fmt.Sprintf(ErrNoRoleModelFmt, role))
	}
	if routed.key != "" {
		routed.record(w.deps, selected)
	}

	useReviewer := !discovery && selected == models.Reviewer.Model
	committedOnly := useReviewer && stage == "" && len(reviewPaths) == 0
	modelID := selected
	if models.IsAntigravity(selected) {
		modelID = tier.Model
	}
	workerName := WorkerAntigravity
	switch {
	case discovery:
		workerName = WorkerDiscovery
	case useReviewer:
		workerName = ReviewerWorkerName(models)
	}

	workspace := store.Workspace()
	run := ""
	if runID != "" {
		run = store.RunDir(runID)
	}
	managed := false
	if run != "" {
		_, err := os.ReadFile(filepath.Join(run, "state.json"))
		switch {
		case err == nil:
			managed = true
		case errors.Is(err, os.ErrNotExist):
		default:
			return ToolResult{}, err
		}
	}

	task := fmt.Sprintf(BaseTaskFmt, params.Prompt)
	if stage != "" {
		contract, err := os.ReadFile(filepath.Join(workspace, "workers", stage+".md"))
		if err != nil {
			return ToolResult{}, err
		}
		task += fmt.Sprintf(StageContractFmt, string(contract))
		if run != "" {
			cwdNote, err := os.ReadFile(filepath.Join(run, "cwd.txt"))
			if err != nil {
				return ToolResult{}, err
			}
			if string(cwdNote) != cwd {
				return ToolResult{}, errText(ErrRunDifferentDir)
			}
			if stage == StageReview {
				note := filepath.Join(run, unmanagedNote, "output", "change.md")
				if managed {
					note = store.ArtifactPath(runID, workflow.StageExecute)
				}
				changeNote, err := ReadChangeNote(note)
				if err != nil {
					return ToolResult{}, err
				}
				task += fmt.Sprintf(ImplementationHandoffFmt, changeNote)
			}
		}
	}

	diff := ""
	if committedOnly {
		task += CommittedOnlyNote
	} else if stage == StageReview || (!discovery && len(reviewPaths) > 0) {
		diff, err = ReviewDiff(ctx, w.deps.Runner, cwd, reviewPaths)
		if err != nil {
			return ToolResult{}, err
		}
		task += fmt.Sprintf(ScopedDiffReviewFmt, diff)
	}

	workerLabel := LabelReviewer
	if discovery {
		workerLabel = LabelScout
	}
	logPath := StandaloneLogPath(store.AgentDir, time.Now(), discovery)
	if run != "" && managed && stage != "" {
		folder := workflow.Stages[workflow.StageExecute].Folder
		kind := StageReview
		if discovery {
			folder = workflow.Stages[workflow.StageResearch].Folder
			kind = scoutName
		}
		logPath = filepath.Join(run, folder, "output", fmt.Sprintf("%s-%d.log", kind, time.Now().UnixMilli()))
	}
	feed := CreateFeed(host.UI(), w.deps.Widgets, workerLabel+" "+modelID, logPath, onUpdate)
	for _, note := range routerNotes {
		feed.Add(note)
	}

	var result Result
	if discovery || useReviewer {
		result, err = RunScout(ctx, w.deps.Runner, w.deps.Config, store.AgentDir, modelID, task, cwd, diff, feed)
	} else {
		args := []string{
			"--model", modelID,
			"--mode", "plan",
			"--sandbox",
			"--output-format", "stream-json",
			"--print-timeout", "170s",
			"--print", task + AgyPromptSuffix,
		}
		result, err = w.deps.Runner.Run(ctx, "agy", args, RunOpts{Cwd: cwd, Timeout: reviewTimeout, MaxBuffer: reviewMaxBuffer}, JSONLines(NewAgyParser().Parse, feed))
	}
	feed.Finish(FeedDone)
	if err != nil {
		return ToolResult{}, err
	}

	stdout := strings.TrimSpace(result.Stdout)
	stderr := strings.TrimSpace(result.Stderr)
	code := result.Code
	if !discovery && !useReviewer && code == 0 && !result.Killed && !result.Truncated {
		stdout, stderr, code = agyFinalResult(result.Stdout, stderr, code)
	}

	details := map[string]any{"model": modelID, "exitCode": code}
	suffix := ""
	if routed.key != "" {
		details["router"] = routerNotes
		suffix = routerSuffix(routerNotes)
	}
	if stage != "" && code == 0 && !result.Killed && !result.Truncated && stdout != "" {
		return w.saveStagedResult(host, store, saveStagedOpts{
			runID:     runID,
			stage:     stage,
			discovery: discovery,
			managed:   managed,
			run:       run,
			cwd:       cwd,
			stdout:    stdout,
			modelID:   modelID,
			details:   details,
			suffix:    suffix,
		})
	}

	var text string
	switch {
	case result.Truncated:
		text = fmt.Sprintf(ExceededOutputFmt, workerName)
		if stage == "" {
			text += "\n" + firstNonEmpty(stdout, stderr)
		}
	case result.Killed:
		if ctx.Err() != nil {
			text = fmt.Sprintf(CancelledFmt, workerName)
		} else {
			text = fmt.Sprintf(TimedOutFmt, workerName)
		}
	case code != 0:
		diagnostic := firstNonEmpty(stderr, stdout)
		if stage != "" {
			diagnostic = TruncateHead(stderr, diagnosticBytes).Content
		}
		if diagnostic == "" {
			diagnostic = fmt.Sprintf(ExitedWithCodeFmt, workerName, code)
		}
		text = diagnostic
	default:
		text = stdout
		if text == "" {
			text = fmt.Sprintf(NoFindingsFmt, workerName)
		}
		if committedOnly {
			text = ScopeCommittedOnly + text
		}
	}

	if ctx.Err() == nil && !result.Truncated && !result.Killed && code != 0 && !availability.TimeoutFailure(text) && availability.AvailabilityFailure(text) {
		w.addAwaiting(role)
		reason := availability.FailureLabel(text)
		replacement, err := availability.ChooseReplacement(ctx, host, role, original, selected, candidates, reason, true)
		if err != nil {
			return ToolResult{}, err
		}
		if replacement != "" {
			text += fmt.Sprintf(SelectedReplacementFmt, replacement)
		} else {
			text += NoReplacementSelected
		}
	}
	text += fmt.Sprintf(ActivityLogFmt, feed.Path())
	text += suffix
	return ToolResult{
		Text:    text,
		Details: details,
		IsError: code != 0 || result.Killed || result.Truncated || (stage != "" && stdout == ""),
	}, nil
}

func (w *AgyWorker) routeDispatch(ctx context.Context, params AgyParams, discovery bool, original string, candidates []availability.Candidate) (routeTask, []availability.Candidate, string, []string, error) {
	models := w.deps.Config.models()
	stage := RouterStageReview
	var rankKeys []string
	if discovery {
		stage = RouterStageDiscover
		rankKeys = candidateKeys(candidates)
	} else {
		rankKeys = []string{original, models.Reviewer.Model}
	}
	task := w.deps.routeTask(params.RunID, stage, params.Prompt, rankKeys)
	decision := task.decide(ctx, w.deps, params.Prompt, rankKeys)
	notes := task.notes(decision)
	ordered := router.ApplyOrder(rankKeys, decision, task.exclude)
	if !discovery {
		if len(ordered) == 0 || ordered[0] != models.Reviewer.Model || models.Reviewer.Model == original {
			return task, candidates, original, notes, nil
		}
		var reviewer []availability.Candidate
		for _, cand := range candidates {
			if cand.Key == models.Reviewer.Model {
				reviewer = append(reviewer, cand)
			}
		}
		ready, notes, err := firstReady(ctx, reviewer, notes)
		if err != nil {
			return task, candidates, original, notes, err
		}
		if ready != "" {
			original = ready
		}
		return task, candidates, original, notes, nil
	}
	candidates = orderCandidates(candidates, ordered)
	ready, notes, err := firstReady(ctx, candidates, notes)
	if err != nil {
		return task, candidates, original, notes, err
	}
	if ready != "" {
		original = ready
	}
	return task, candidates, original, notes, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func agyFinalResult(stdoutText, stderr string, code int) (string, string, int) {
	var output map[string]any
	failed := false
	for _, line := range strings.Split(stdoutText, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			failed = true
			break
		}
		if event["event"] == "result" {
			output, _ = event["result"].(map[string]any)
		}
	}
	response, isString := output["response"].(string)
	if !failed && output["status"] == "SUCCESS" && isString && strings.TrimSpace(response) != "" {
		return strings.TrimSpace(response), stderr, code
	}
	if stderr == "" {
		stderr = ErrAgyNoResult
	}
	return "", stderr, 1
}

type saveStagedOpts struct {
	runID     string
	stage     string
	discovery bool
	managed   bool
	run       string
	cwd       string
	stdout    string
	modelID   string
	details   map[string]any
	suffix    string
}

func (w *AgyWorker) saveStagedResult(host ports.Host, store runstore.Store, opts saveStagedOpts) (ToolResult, error) {
	run := opts.run
	if run == "" {
		_, root, err := store.CreateRun(runstore.CreateRunOpts{Cwd: opts.cwd})
		if err != nil {
			return ToolResult{}, err
		}
		run = root
		if err := os.MkdirAll(filepath.Join(run, unmanagedNote, "output"), 0o700); err != nil {
			return ToolResult{}, err
		}
	}
	folder := StageFolderReview
	name := StageReview
	if opts.discovery {
		folder = StageFolderDiscover
		name = findingsName
	}
	if opts.managed {
		if opts.discovery {
			folder = workflow.Stages[workflow.StageResearch].Folder
			name = scoutName
		} else {
			folder = workflow.Stages[workflow.StageExecute].Folder
		}
	}
	bounded := TruncateHead(opts.stdout, artifactReserve)
	content := bounded.Content
	if bounded.Truncated {
		content += HandoffTruncNote
	}
	artifact, err := WriteWorkerArtifact(filepath.Join(run, folder, "output"), name, content+"\n")
	if err != nil {
		return ToolResult{}, err
	}
	if opts.managed && opts.runID != "" {
		host.Session().AppendEntry(workflow.WorkerReceiptType, map[string]any{
			"runId":    opts.runID,
			"stage":    opts.stage,
			"artifact": artifact,
			"model":    opts.modelID,
		})
	}
	return ToolResult{
		Text:    fmt.Sprintf(StageCompleteFmt, opts.stage, filepath.Base(run), artifact) + opts.suffix,
		Details: opts.details,
	}, nil
}
