package worker

import (
	"fmt"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

func joinOr(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " or " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", or " + items[len(items)-1]
}

func modelLabel(providerLabel, label, key string) string {
	var parts []string
	for _, part := range []string{providerLabel, label} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return key
	}
	return strings.Join(parts, " ")
}

func AgyWorkerDescription(cfg modelconfig.Config) string {
	cfg = cfg.OrDefault()
	reviewer := cfg.Reviewer
	return fmt.Sprintf(ToolAgyWorkerDescriptionFmt,
		modelLabel(cfg.Scouts[0].ProviderLabel, cfg.Scouts[0].Label, cfg.Scouts[0].Model),
		strings.Join(cfg.TierAliases(), "/"),
		modelLabel(reviewer.ProviderLabel, reviewer.Label, reviewer.Model),
	)
}

func AgyModelParamDesc(cfg modelconfig.Config) string {
	cfg = cfg.OrDefault()
	scouts := make([]string, 0, len(cfg.Scouts))
	for _, scout := range cfg.Scouts {
		name := scout.Alias
		if scout.ProviderLabel != "" {
			name += " (" + scout.ProviderLabel + ")"
		}
		scouts = append(scouts, name)
	}
	tiers := cfg.TierAliases()
	if len(tiers) > 0 {
		tiers[0] += " (default)"
	}
	choice := "it"
	switch {
	case len(tiers) == 2:
		choice = "either"
	case len(tiers) >= 3:
		choice = "any"
	}
	return fmt.Sprintf(ParamAgyModelDescFmt, joinOr(scouts), joinOr(tiers), choice)
}

func AgyModelChoiceText(cfg modelconfig.Config) string {
	cfg = cfg.OrDefault()
	return fmt.Sprintf(ErrAgyModelChoiceFmt, joinOr(cfg.ScoutAliases()), joinOr(cfg.TierAliases()))
}

func ReviewerWorkerName(cfg modelconfig.Config) string {
	cfg = cfg.OrDefault()
	if cfg.Reviewer.Label != "" {
		return fmt.Sprintf(ReviewerWorkerFmt, cfg.Reviewer.Label)
	}
	_, id, _ := strings.Cut(cfg.Reviewer.Model, "/")
	return fmt.Sprintf(ReviewerWorkerFmt, id)
}
