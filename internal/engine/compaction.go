package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

const (
	CompactionMaxModifiedPaths = 60
	CompactionMaxTokens        = 6144
)

type CompactionEvent struct {
	Reason             string   `json:"reason"`
	CustomInstructions string   `json:"customInstructions"`
	PreviousSummary    string   `json:"previousSummary"`
	Transcript         string   `json:"transcript"`
	ModifiedPaths      []string `json:"modifiedPaths"`
}

type CompactionResult struct {
	Cancel   bool            `json:"cancel"`
	Summary  string          `json:"summary,omitempty"`
	ModelID  string          `json:"modelId,omitempty"`
	Provider string          `json:"provider,omitempty"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

type cancelError struct {
	reason string
}

func (e *cancelError) Error() string {
	return e.reason
}

func cancelled(reason string) error {
	return &cancelError{reason: reason}
}

func inStageSession(host ports.Host) bool {
	return len(host.Session().CustomEntries(workflow.MarkerType)) > 0
}

func BeforeCompact(ctx context.Context, host ports.Host, doer availability.Doer, endpoints availability.Endpoints, models modelconfig.Compaction, ev CompactionEvent) CompactionResult {
	if ev.Reason != ReasonManual && inStageSession(host) {
		return CompactionResult{Cancel: true}
	}
	if ctx.Err() != nil {
		return cancelResult(ctx, host, ReasonAborted)
	}
	result, err := summarize(ctx, host, doer, endpoints, models, ev)
	if err != nil {
		reason := FailedText(models)
		var c *cancelError
		if errors.As(err, &c) {
			reason = c.reason
		}
		return cancelResult(ctx, host, reason)
	}
	return result
}

func cancelResult(ctx context.Context, host ports.Host, reason string) CompactionResult {
	if ctx.Err() == nil {
		host.UI().Notify(ports.LevelWarning, CancelledText(reason))
	}
	return CompactionResult{Cancel: true}
}

func summarize(ctx context.Context, host ports.Host, doer availability.Doer, endpoints availability.Endpoints, models modelconfig.Compaction, ev CompactionEvent) (CompactionResult, error) {
	current := host.Models().Current()
	candidates := candidates(host.Models(), doer, endpoints, models, current)
	selected, err := availability.ResolveModel(ctx, host, availability.RoleCompaction, models.Original, candidates, false)
	if err != nil {
		return CompactionResult{}, err
	}
	if selected == "" {
		return CompactionResult{}, cancelled(NoEligibleText(models))
	}
	provider, id, _ := strings.Cut(selected, "/")
	if current != nil && strings.ToLower(current.ID) == strings.ToLower(id) {
		return CompactionResult{}, cancelled(ReasonAlsoPrimary)
	}
	model, ok := host.Models().Find(provider, id)
	if !ok {
		return CompactionResult{}, cancelled(ReasonNotRegistered)
	}

	response, err := host.Models().Complete(ctx, request(host, model, ev))
	if err != nil {
		if ctx.Err() == nil && availability.AvailabilityFailure(err.Error()) {
			if _, chooseErr := availability.ChooseReplacement(ctx, host, availability.RoleCompaction, models.Original, selected, candidates, availability.FailureLabel(err.Error()), true); chooseErr != nil {
				return CompactionResult{}, chooseErr
			}
		}
		return CompactionResult{}, err
	}
	if ctx.Err() != nil {
		return CompactionResult{}, cancelled(ReasonAborted)
	}
	if response.StopReason != CompactionStopReason {
		if availability.AvailabilityFailure(response.ErrorMessage) {
			if _, chooseErr := availability.ChooseReplacement(ctx, host, availability.RoleCompaction, models.Original, selected, candidates, availability.FailureLabel(response.ErrorMessage), true); chooseErr != nil {
				return CompactionResult{}, chooseErr
			}
		}
		return CompactionResult{}, cancelled(NotCompletedText(models, response.StopReason))
	}
	summary := strings.TrimSpace(textContent(response.Content))
	if summary == "" {
		return CompactionResult{}, cancelled(EmptySummaryText(models))
	}
	return CompactionResult{Summary: summary + modifiedPaths(ev.ModifiedPaths), ModelID: id, Provider: provider, Usage: response.Usage}, nil
}

func candidates(models ports.Models, doer availability.Doer, endpoints availability.Endpoints, cfg modelconfig.Compaction, current *ports.Current) []availability.Candidate {
	candidates := availability.ModelCandidates(models, doer, endpoints, []string{cfg.Original, cfg.Alternate})
	if current == nil {
		return candidates
	}
	primary := strings.ToLower(current.ID)
	for i := range candidates {
		_, id, _ := strings.Cut(candidates[i].Key, "/")
		if strings.ToLower(id) == primary {
			candidates[i].Availability = func(context.Context) (availability.Availability, error) {
				return availability.Availability{Status: availability.StatusUnavailable, Detail: DetailPrimarySelected}, nil
			}
		}
	}
	return candidates
}

func request(host ports.Host, model ports.ModelRef, ev CompactionEvent) ports.CompleteRequest {
	return ports.CompleteRequest{
		Model:          model,
		SystemPrompt:   SystemPrompt,
		Messages:       []ports.Message{{Role: CompactionRoleUser, Content: UserContent(ev.CustomInstructions, ev.PreviousSummary, ev.Transcript), Timestamp: host.Env().Now().UnixMilli()}},
		MaxTokens:      CompactionMaxTokens,
		Reasoning:      CompactionReasoning,
		CacheRetention: CompactionCacheRetention,
		SessionID:      host.Env().NewID(),
	}
}

func textContent(blocks []ports.ContentBlock) string {
	var texts []string
	for _, block := range blocks {
		if block.Type == CompactionBlockTypeText {
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func modifiedPaths(paths []string) string {
	modified := slices.Compact(slices.Sorted(slices.Values(paths)))
	if len(modified) == 0 {
		return ""
	}
	shown := modified
	suffix := ""
	if len(modified) > CompactionMaxModifiedPaths {
		shown = modified[:CompactionMaxModifiedPaths]
		suffix = MorePathsText(len(modified) - CompactionMaxModifiedPaths)
	}
	return ModifiedPathsText(strings.Join(shown, ", ")) + suffix
}

func (e *Engine) OnBeforeCompact(ctx context.Context, ev CompactionEvent) CompactionResult {
	return BeforeCompact(ctx, e.host, e.doer, e.cfg.Endpoints, e.cfg.Models.Compaction, ev)
}
