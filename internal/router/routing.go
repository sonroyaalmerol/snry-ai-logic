package router

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/inventory"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
)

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
	Router func(ctx context.Context, stage, prompt string, keys []string) Decision
	Demote map[string]bool
	Meter  *availability.Meter
}

func PickImplementer(
	ctx context.Context,
	cfg modelconfig.Config,
	inv inventory.Set,
	models ports.Models,
	doer availability.Doer,
	endpoints availability.Endpoints,
	skip map[string]bool,
	gemini GeminiCheck,
) (ImplementerChoice, error) {
	return PickImplementerWith(ctx, cfg, inv, models, doer, endpoints, skip, gemini, PickOptions{})
}

func PickImplementerWith(
	ctx context.Context,
	cfg modelconfig.Config,
	inv inventory.Set,
	models ports.Models,
	doer availability.Doer,
	endpoints availability.Endpoints,
	skip map[string]bool,
	gemini GeminiCheck,
	opts PickOptions,
) (ImplementerChoice, error) {
	notes := []string{}
	keys, missing := inv.ImplementerCandidates(cfg.Implementers)
	if missing != nil {
		return ImplementerChoice{Model: "", Notes: append(notes, missing.Error())}, nil
	}
	var order []string
	for _, key := range keys {
		if skip[availability.ProviderOf(key)] {
			continue
		}
		order = append(order, key)
	}
	if len(order) == 0 {
		return ImplementerChoice{Model: "", Notes: append(notes, DetailEveryProviderSkipped)}, nil
	}
	order, excluded := cfg.RouterConfig().FilterEligible(order)
	var eligNote string
	if len(excluded) > 0 {
		eligNote = fmt.Sprintf("router: ineligible (%s): %s", modelconfig.IneligibleProprietary, strings.Join(excluded, ", "))
	}
	if len(order) == 0 {
		if eligNote != "" {
			notes = append(notes, eligNote)
		}
		return ImplementerChoice{Model: "", Notes: append(notes, DetailNoEligibleImplementer)}, nil
	}
	if opts.Router != nil {
		decision := opts.Router(ctx, opts.Stage, opts.Prompt, order)
		order = ApplyOrder(order, decision, opts.Demote)
		notes = append(notes, decision.Notes...)
	}
	if eligNote != "" && !slices.Contains(notes, eligNote) {
		notes = append(notes, eligNote)
	}
	var fallbackKeys []string
	for _, key := range order {
		if !modelconfig.IsAntigravity(key) {
			fallbackKeys = append(fallbackKeys, key)
		}
	}
	var probed []availability.Candidate
	geminiCheck := antigravityCheck(gemini)
	if opts.Meter != nil {
		geminiCheck = opts.Meter.Antigravity()
		probed = opts.Meter.Candidates(fallbackKeys)
	} else {
		probed = availability.ModelCandidates(models, doer, endpoints, fallbackKeys)
	}
	byKey := make(map[string]availability.Candidate, len(fallbackKeys))
	for _, candidate := range probed {
		byKey[candidate.Key] = candidate
	}
	candidates := make([]availability.Candidate, 0, len(order))
	for _, key := range order {
		if modelconfig.IsAntigravity(key) {
			candidates = append(candidates, availability.Candidate{Key: key, Availability: geminiCheck})
			continue
		}
		if candidate, ok := byKey[key]; ok {
			candidates = append(candidates, candidate)
			delete(byKey, key)
		}
	}

	notes = append(notes, inv.Unavailable()...)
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

func antigravityCheck(gemini GeminiCheck) func(context.Context) (availability.Availability, error) {
	if gemini != nil {
		return availability.Shared(gemini)
	}
	return func(context.Context) (availability.Availability, error) {
		return availability.Availability{
			Status: availability.StatusUnavailable,
			Detail: DetailGeminiCheckUnavailable,
		}, nil
	}
}
