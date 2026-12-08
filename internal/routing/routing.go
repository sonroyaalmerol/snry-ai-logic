package routing

import (
	"context"
	"fmt"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/router"
)

func ProviderOf(key string) string {
	provider, _, _ := strings.Cut(key, "/")
	return provider
}

func ImplementerPrompt(task, plan, instructions string) string {
	parts := []string{
		ImplementerPromptRole,
		ImplementerPromptRules,
		fmt.Sprintf(ImplementerPromptTaskFmt, strings.TrimSpace(task)),
		fmt.Sprintf(ImplementerPromptPlanFmt, strings.TrimSpace(plan)),
		fmt.Sprintf(ImplementerPromptInstructionsFmt, strings.TrimSpace(instructions)),
		ImplementerPromptDirect,
		ImplementerPromptReport,
	}
	return strings.Join(parts, "\n\n")
}

type GeminiCheck func(ctx context.Context) (availability.Availability, error)

type ImplementerChoice struct {
	Model string
	Notes []string
}

type PickOptions struct {
	Stage  string
	Prompt string
	Router func(ctx context.Context, stage, prompt string, keys []string) router.Decision
	Demote map[string]bool
}

func PickImplementer(
	ctx context.Context,
	cfg modelconfig.Config,
	models ports.Models,
	doer availability.Doer,
	endpoints availability.Endpoints,
	skip map[string]bool,
	gemini GeminiCheck,
) (ImplementerChoice, error) {
	return PickImplementerWith(ctx, cfg, models, doer, endpoints, skip, gemini, PickOptions{})
}

func PickImplementerWith(
	ctx context.Context,
	cfg modelconfig.Config,
	models ports.Models,
	doer availability.Doer,
	endpoints availability.Endpoints,
	skip map[string]bool,
	gemini GeminiCheck,
	opts PickOptions,
) (ImplementerChoice, error) {
	notes := []string{}
	var order []string
	var fallbackKeys []string
	seen := make(map[string]bool, len(cfg.Implementers))
	for _, key := range cfg.Implementers {
		if seen[key] || skip[ProviderOf(key)] {
			continue
		}
		seen[key] = true
		order = append(order, key)
		if !cfg.IsAntigravity(key) {
			fallbackKeys = append(fallbackKeys, key)
		}
	}
	if opts.Router != nil {
		decision := opts.Router(ctx, opts.Stage, opts.Prompt, order)
		order = router.ApplyOrder(order, decision, opts.Demote)
		merged := make([]string, 0, len(decision.Notes)+len(notes))
		merged = append(merged, decision.Notes...)
		notes = append(merged, notes...)
	}
	byKey := make(map[string]availability.Candidate, len(fallbackKeys))
	for _, candidate := range availability.ModelCandidates(models, doer, endpoints, fallbackKeys) {
		byKey[candidate.Key] = candidate
	}
	candidates := make([]availability.Candidate, 0, len(order))
	for _, key := range order {
		if cfg.IsAntigravity(key) {
			candidates = append(candidates, antigravityCandidate(key, gemini))
			continue
		}
		if candidate, ok := byKey[key]; ok {
			candidates = append(candidates, candidate)
			delete(byKey, key)
		}
	}

	for _, candidate := range candidates {
		avail, err := candidate.Availability(ctx)
		if err != nil {
			return ImplementerChoice{}, err
		}
		if avail.Status == availability.StatusReady {
			return ImplementerChoice{Model: candidate.Key, Notes: notes}, nil
		}
		notes = append(notes, fmt.Sprintf("%s: %s", candidate.Key, avail.Detail))
	}
	return ImplementerChoice{Model: "", Notes: notes}, nil
}

func antigravityCandidate(key string, gemini GeminiCheck) availability.Candidate {
	if gemini != nil {
		return availability.Candidate{Key: key, Availability: gemini}
	}
	return availability.Candidate{
		Key: key,
		Availability: func(context.Context) (availability.Availability, error) {
			return availability.Availability{
				Status: availability.StatusUnavailable,
				Detail: DetailGeminiCheckUnavailable,
			}, nil
		},
	}
}
