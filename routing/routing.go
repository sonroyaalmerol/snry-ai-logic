package routing

import (
	"context"
	"fmt"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/availability"
	"github.com/sonroyaalmerol/snry-ai-logic/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/quota"
)

const (
	AntigravityImplementer = "antigravity/gemini-4-carbon-medium"

	ScoutGLM  = "zai/glm-5.3-flash"
	ScoutMimo = "ollama-cloud/mimo-v2.6-flash"
	ScoutGo   = "opencode-go/mimo-v2.6-flash"

	AgyTierHydrogen = "hydrogen"
	AgyTierCarbon   = "carbon"

	AgyModelHydrogen = "gemini-4-hydrogen-low"
	AgyModelCarbon   = "gemini-4-carbon-medium"
)

var ScoutChain = []string{
	ScoutGLM,
	ScoutMimo,
	ScoutGo,
}

var Implementers = []string{
	AntigravityImplementer,
	"zai/glm-5.4",
	"ollama-cloud/kimi-k2.7-code",
	"opencode-go/deepseek-v4.1-flash",
}

func AgyModel(tier string) (string, bool) {
	switch tier {
	case AgyTierHydrogen:
		return AgyModelHydrogen, true
	case AgyTierCarbon:
		return AgyModelCarbon, true
	default:
		return "", false
	}
}

func ScoutModel(route quota.Route) (string, bool) {
	switch route {
	case quota.RouteGLM:
		return ScoutGLM, true
	case quota.RouteMimo:
		return ScoutMimo, true
	case quota.RouteGo:
		return ScoutGo, true
	default:
		return "", false
	}
}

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

type GeminiCheck func(ctx context.Context) (quota.Availability, error)

type ImplementerChoice struct {
	Model string
	Notes []string
}

func PickImplementer(
	ctx context.Context,
	models ports.Models,
	doer quota.Doer,
	endpoints quota.Endpoints,
	skip map[string]bool,
	gemini GeminiCheck,
) (ImplementerChoice, error) {
	notes := []string{}
	var hasAntigravity bool
	var fallbackKeys []string
	for _, key := range Implementers {
		if skip[ProviderOf(key)] {
			continue
		}
		if key == AntigravityImplementer {
			hasAntigravity = true
			continue
		}
		fallbackKeys = append(fallbackKeys, key)
	}

	var candidates []availability.Candidate
	if hasAntigravity {
		if gemini != nil {
			candidates = append(candidates, availability.Candidate{
				Key:          AntigravityImplementer,
				Availability: gemini,
			})
		} else {
			candidates = append(candidates, availability.Candidate{
				Key: AntigravityImplementer,
				Availability: func(context.Context) (quota.Availability, error) {
					return quota.Availability{
						Status: quota.StatusUnavailable,
						Detail: DetailGeminiCheckUnavailable,
					}, nil
				},
			})
		}
	}
	candidates = append(candidates, availability.ModelCandidates(models, doer, endpoints, fallbackKeys)...)

	for _, candidate := range candidates {
		avail, err := candidate.Availability(ctx)
		if err != nil {
			return ImplementerChoice{}, err
		}
		if avail.Status == quota.StatusReady {
			return ImplementerChoice{Model: candidate.Key, Notes: notes}, nil
		}
		notes = append(notes, fmt.Sprintf("%s: %s", candidate.Key, avail.Detail))
	}
	return ImplementerChoice{Model: "", Notes: notes}, nil
}
