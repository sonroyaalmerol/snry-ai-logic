package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/quota"
	"github.com/sonroyaalmerol/snry-ai-logic/router"
	"github.com/sonroyaalmerol/snry-ai-logic/routing"
	"github.com/sonroyaalmerol/snry-ai-logic/workflow"
)

const (
	SummaryLimit          = 6144
	implementerAgyTimeout = 2410 * time.Second
	implementerPiTimeout  = 40 * time.Minute
	implementerMaxBuffer  = 64 * 1024 * 1024
	errorTailRunes        = 1500
)

var (
	implementerQuotaRe = regexp.MustCompile(`(?i)\b(?:402|429|quota|rate[- ]limit|insufficient balance|resource[_ -]exhausted)\b`)
	implementerEditRe  = regexp.MustCompile(`(?i)write|edit|replace|create_file|patch`)
)

type ImplementParams struct {
	Prompt string `json:"prompt"`
	RunID  string `json:"runId,omitempty"`
}

type ImplementResult struct {
	OK     bool
	Killed bool
	Edits  int
	Text   string
	Error  string
}

func RunImplementer(ctx context.Context, runner Runner, cfg Config, agentDir, model, prompt, cwd string, feed *Feed) (ImplementResult, error) {
	if cfg.models().IsAntigravity(model) {
		return runAntigravityImplementer(ctx, runner, model, prompt, cwd, feed)
	}
	return runPiImplementer(ctx, runner, cfg, agentDir, model, prompt, cwd, feed)
}

func runAntigravityImplementer(ctx context.Context, runner Runner, model, prompt, cwd string, feed *Feed) (ImplementResult, error) {
	parse := NewAgyParser()
	var onLine func(string)
	if feed != nil {
		onLine = JSONLines(parse.Parse, feed)
	}
	args := []string{
		"--model", model[strings.Index(model, "/")+1:],
		"--dangerously-skip-permissions",
		"--output-format", "stream-json",
		"--print-timeout", "2400s",
		"--print", prompt,
	}
	result, err := runner.Run(ctx, "agy", args, RunOpts{Cwd: cwd, Timeout: implementerAgyTimeout, MaxBuffer: implementerMaxBuffer}, onLine)
	if err != nil {
		return ImplementResult{}, err
	}
	edits := 0
	var final map[string]any
	for _, line := range strings.Split(result.Stdout, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event["event"] == "result" {
			final, _ = event["result"].(map[string]any)
		}
		step, _ := event["step_update"].(map[string]any)
		if step != nil && step["step_type"] == "tool" && step["state"] == "DONE" && implementerEditRe.MatchString(str(step["tool_name"])) {
			edits++
		}
	}
	text := strings.TrimSpace(str(final["response"]))
	ok := !result.Killed && result.Code == 0 && final != nil && final["status"] == "SUCCESS" && text != ""
	out := ImplementResult{OK: ok, Killed: result.Killed, Edits: edits, Text: text}
	if ok {
		return out, nil
	}
	out.Error = str(final["short_error"])
	if out.Error == "" {
		out.Error = tailRunes(strings.TrimSpace(result.Stderr), errorTailRunes)
	}
	if out.Error == "" {
		if result.Killed {
			out.Error = ErrImplementerTimedOut
		} else {
			out.Error = ErrImplementerUnfinished
		}
	}
	return out, nil
}

func runPiImplementer(ctx context.Context, runner Runner, cfg Config, agentDir, model, prompt, cwd string, feed *Feed) (ImplementResult, error) {
	config, err := os.MkdirTemp("", ImplementConfigPrefix)
	if err != nil {
		return ImplementResult{}, err
	}
	defer os.RemoveAll(config)
	if err := writePiConfig(config, agentDir, ImplementerSettingsJSON); err != nil {
		return ImplementResult{}, err
	}
	args := []string{"--agent-dir", config, "--no-approve", "--no-extensions"}
	args = append(args, providerExtension(model, cfg.ollamaExtension(agentDir))...)
	args = append(args,
		"--no-mcp", "--no-skills", "--no-prompt-templates", "--no-session",
		"--tools", ImplementerTools, "--model", model, "--thinking", "medium",
		"--mode", "json", "--print", prompt,
	)
	var onLine func(string)
	if feed != nil {
		onLine = JSONLines(PiEventLines, feed)
	}
	result, err := runner.Run(ctx, cfg.piBinary(), args, RunOpts{Cwd: cwd, Timeout: implementerPiTimeout, MaxBuffer: implementerMaxBuffer}, onLine)
	if err != nil {
		return ImplementResult{}, err
	}
	var message map[string]any
	edits := 0
	for _, line := range strings.Split(result.Stdout, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event["type"] == "message_end" {
			if candidate, ok := event["message"].(map[string]any); ok && candidate["role"] == "assistant" {
				message = candidate
			}
		}
		isError, _ := event["isError"].(bool)
		toolName := str(event["toolName"])
		if event["type"] == "tool_execution_end" && !isError && (toolName == "edit" || toolName == "write") {
			edits++
		}
	}
	text := strings.TrimSpace(strings.Join(textBlocks(message["content"]), "\n"))
	ok := !result.Killed && result.Code == 0 && message != nil && message["stopReason"] == "stop" && text != ""
	out := ImplementResult{OK: ok, Killed: result.Killed, Edits: edits, Text: text}
	if ok {
		return out, nil
	}
	out.Error = str(message["errorMessage"])
	if out.Error == "" {
		out.Error = tailRunes(strings.TrimSpace(result.Stderr), errorTailRunes)
	}
	if out.Error == "" {
		if result.Killed {
			out.Error = ErrImplementerTimedOut
		} else {
			out.Error = ErrImplementerUnfinished
		}
	}
	return out, nil
}

func tailRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[len(runes)-n:])
}

type ImplementWorker struct {
	deps    Deps
	mu      sync.Mutex
	skipped map[string]bool
}

func NewImplementWorker(deps Deps) *ImplementWorker {
	return &ImplementWorker{deps: deps.withWidgets(), skipped: map[string]bool{}}
}

func (w *ImplementWorker) skipSet() map[string]bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[string]bool, len(w.skipped))
	maps.Copy(out, w.skipped)
	return out
}

func (w *ImplementWorker) ClearSkipped() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.skipped = map[string]bool{}
}

func (w *ImplementWorker) skipProvider(provider string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.skipped[provider] = true
}

func (w *ImplementWorker) geminiCheck(ctx context.Context) (quota.Availability, error) {
	return GeminiQuota(ctx, w.deps.Runner)
}

func (w *ImplementWorker) Execute(ctx context.Context, params ImplementParams, onUpdate Update) (ToolResult, error) {
	host := w.deps.Host
	store := w.deps.Store
	runner := w.deps.Runner
	if params.RunID == "" {
		return ToolResult{}, errText(ErrImplementerStage)
	}
	run := store.RunDir(params.RunID)
	cwdNote, err := os.ReadFile(filepath.Join(run, "cwd.txt"))
	if err != nil {
		return ToolResult{}, err
	}
	cwd := host.Session().Cwd()
	if strings.TrimSpace(string(cwdNote)) != cwd {
		return ToolResult{}, errText(ErrRunDifferentDir2)
	}
	taskBytes, err := os.ReadFile(filepath.Join(run, "task.md"))
	if err != nil {
		return ToolResult{}, err
	}
	plan := NoPlanFile
	if planBytes, err := os.ReadFile(filepath.Join(run, "03_plan", "output", "plan.md")); err == nil {
		plan = string(planBytes)
	}
	skipped := w.skipSet()
	cfg := w.deps.Config.models()
	prompt := routing.ImplementerPrompt(string(taskBytes), plan, params.Prompt)
	pick := routing.PickOptions{}
	var routed routeTask
	var decision router.Decision
	if w.deps.routingEnabled() {
		brief := strings.TrimSpace(string(taskBytes)) + "\n\n" + strings.TrimSpace(params.Prompt)
		routed = w.deps.routeTask(params.RunID, RouterStageExecute, brief, cfg.Implementers)
		pick = routing.PickOptions{
			Stage:  RouterStageExecute,
			Prompt: brief,
			Demote: routed.exclude,
			Router: func(ctx context.Context, _, text string, keys []string) router.Decision {
				decision = routed.decide(ctx, w.deps, text, keys)
				return decision
			},
		}
	}
	choice, err := routing.PickImplementerWith(ctx, cfg, host.Models(), w.deps.Doer, w.deps.Endpoints, skipped, w.geminiCheck, pick)
	if err != nil {
		return ToolResult{}, err
	}
	if choice.Model == "" {
		details := map[string]any{"notes": choice.Notes}
		if routed.key != "" {
			details["router"] = routed.notes(decision)
		}
		return ToolResult{
			Text:    fmt.Sprintf(NoImplementationModelFmt, strings.Join(choice.Notes, "; ")),
			Details: details,
			IsError: true,
		}, nil
	}
	model := choice.Model
	var routerNotes []string
	suffix := ""
	if routed.key != "" {
		routed.record(w.deps, model)
		routerNotes = append(routed.notes(decision), choice.Notes[len(decision.Notes):]...)
		suffix = routerSuffix(routerNotes)
	}
	logPath := filepath.Join(run, "04_execute", "output", fmt.Sprintf(ImplementLogFmt, time.Now().UnixMilli()))
	feed := CreateFeed(host.UI(), w.deps.Widgets, fmt.Sprintf(ImplementerFeedLabelFmt, model), logPath, onUpdate)
	for _, note := range routerNotes {
		feed.Add(note)
	}
	result, runErr := RunImplementer(ctx, runner, w.deps.Config, store.AgentDir, model, prompt, cwd, feed)
	feed.Finish(FeedDone)
	if runErr != nil {
		return ToolResult{}, runErr
	}
	status, err := runner.Run(ctx, "git", []string{"status", "--short"}, RunOpts{Cwd: cwd, Timeout: 5 * time.Second, MaxBuffer: 64 * 1024}, nil)
	if err != nil {
		return ToolResult{}, err
	}
	changed := strings.TrimSpace(status.Stdout)
	if changed == "" {
		changed = NoWorkingTreeChanges
	}
	details := map[string]any{"model": model, "edits": result.Edits}
	if routed.key != "" {
		details["router"] = routerNotes
	}
	if !result.OK {
		if ctx.Err() == nil && !result.Killed && implementerQuotaRe.MatchString(result.Error) {
			w.skipProvider(routing.ProviderOf(model))
		}
		next := ""
		if w.skipSet()[routing.ProviderOf(model)] {
			next = ProviderSkippedNote
		}
		return ToolResult{
			Text:    fmt.Sprintf(ImplementerFailedFmt, model, result.Error, next, feed.Path(), changed) + suffix,
			Details: details,
			IsError: true,
		}, nil
	}
	report := TruncateHead(result.Text, SummaryLimit).Content
	artifact, err := WriteWorkerArtifact(filepath.Join(run, "04_execute", "output"), ImplementStage, fmt.Sprintf(ImplementArtifactFmt, model, report, changed))
	if err != nil {
		return ToolResult{}, err
	}
	host.Session().AppendEntry(workflow.WorkerReceiptType, map[string]any{
		"runId":    params.RunID,
		"stage":    ImplementStage,
		"artifact": artifact,
		"model":    model,
	})
	return ToolResult{
		Text:    fmt.Sprintf(ImplementationDoneFmt, model, result.Edits, artifact, feed.Path(), report, changed) + suffix,
		Details: details,
	}, nil
}
