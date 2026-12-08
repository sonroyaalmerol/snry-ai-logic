package modelconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	FileName    = "mwp-models.json"
	overrideKey = "models"
)

const aliasPattern = `^[a-z0-9][a-z0-9-]*$`

var aliasRe = regexp.MustCompile(aliasPattern)

var (
	errEmptyJSON = errors.New("empty or incomplete JSON")
	errTrailing  = errors.New("unexpected data after the JSON object")
)

type Scout struct {
	Alias         string `json:"alias"`
	Model         string `json:"model"`
	ProviderLabel string `json:"providerLabel,omitempty"`
	Label         string `json:"label,omitempty"`
}

type Tier struct {
	Alias string `json:"alias"`
	Model string `json:"model"`
}

type Antigravity struct {
	Provider string `json:"provider"`
	Tiers    []Tier `json:"tiers"`
}

type Reviewer struct {
	Model         string `json:"model"`
	ProviderLabel string `json:"providerLabel,omitempty"`
	Label         string `json:"label,omitempty"`
}

type Compaction struct {
	Original      string `json:"original"`
	Alternate     string `json:"alternate"`
	ProviderLabel string `json:"providerLabel,omitempty"`
	Label         string `json:"label,omitempty"`
}

type Config struct {
	Scouts       []Scout     `json:"scouts"`
	Implementers []string    `json:"implementers"`
	Antigravity  Antigravity `json:"antigravity"`
	Reviewer     Reviewer    `json:"reviewer"`
	Compaction   Compaction  `json:"compaction"`
	Preferences  []string    `json:"preferences"`
	Router       *Router     `json:"router,omitempty"`
}

type layer struct {
	Scouts       *[]Scout     `json:"scouts"`
	Implementers *[]string    `json:"implementers"`
	Antigravity  *Antigravity `json:"antigravity"`
	Reviewer     *Reviewer    `json:"reviewer"`
	Compaction   *Compaction  `json:"compaction"`
	Preferences  *[]string    `json:"preferences"`
	Router       *Router      `json:"router"`
}

func Default() Config {
	return Config{
		Scouts: []Scout{
			{Alias: "glm", Model: "zai/glm-5.3-flash", ProviderLabel: "Z.ai", Label: "GLM Flash"},
			{Alias: "mimo", Model: "ollama-cloud/mimo-v2.6-flash", ProviderLabel: "Ollama"},
			{Alias: "go", Model: "opencode-go/mimo-v2.6-flash", ProviderLabel: "OpenCode Go"},
		},
		Implementers: []string{
			"antigravity/gemini-4-carbon-medium",
			"zai/glm-5.4",
			"ollama-cloud/kimi-k2.7-code",
			"opencode-go/deepseek-v4.1-flash",
		},
		Antigravity: Antigravity{
			Provider: "antigravity",
			Tiers: []Tier{
				{Alias: "hydrogen", Model: "gemini-4-hydrogen-low"},
				{Alias: "carbon", Model: "gemini-4-carbon-medium"},
			},
		},
		Reviewer:   Reviewer{Model: "zai/glm-5.4", ProviderLabel: "Z.ai", Label: "GLM-5.4"},
		Compaction: Compaction{Original: "zai/glm-5.3-flash", Alternate: "zai/glm-5.4", ProviderLabel: "Z.ai", Label: "GLM-5.3-Flash"},
		Preferences: []string{
			"zai/glm-5.3-flash",
			"zai/glm-5.4",
			"ollama-cloud/mimo-v2.6-flash",
			"opencode-go/mimo-v2.6-flash",
		},
	}
}

func Path(agentDir string) string {
	return filepath.Join(agentDir, FileName)
}

func Load(agentDir string, override json.RawMessage) (Config, error) {
	cfg := Default()
	subject := FileName
	if agentDir != "" {
		data, err := os.ReadFile(Path(agentDir))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return Config{}, fmt.Errorf("%s: %w", FileName, err)
		default:
			if err := cfg.apply(data, FileName); err != nil {
				return Config{}, err
			}
		}
	}
	if !blank(override) {
		subject = overrideKey
		if err := cfg.apply(override, subject); err != nil {
			return Config{}, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", subject, err)
	}
	return cfg, nil
}

func blank(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed == "" || trimmed == "null"
}

func (c *Config) apply(raw []byte, subject string) error {
	var l layer
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = errEmptyJSON
		}
		return fmt.Errorf("%s: %w", subject, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errTrailing
		}
		return fmt.Errorf("%s: %w", subject, err)
	}
	if l.Scouts != nil {
		c.Scouts = *l.Scouts
	}
	if l.Implementers != nil {
		c.Implementers = *l.Implementers
	}
	if l.Antigravity != nil {
		c.Antigravity = *l.Antigravity
	}
	if l.Reviewer != nil {
		c.Reviewer = *l.Reviewer
	}
	if l.Compaction != nil {
		c.Compaction = *l.Compaction
	}
	if l.Preferences != nil {
		c.Preferences = *l.Preferences
	}
	if l.Router != nil {
		c.Router = l.Router
	}
	return nil
}

func (c Config) Validate() error {
	if len(c.Scouts) == 0 {
		return errors.New("scouts must not be empty")
	}
	if len(c.Implementers) == 0 {
		return errors.New("implementers must not be empty")
	}
	if c.Antigravity.Provider == "" {
		return errors.New("antigravity.provider must not be empty")
	}
	if len(c.Antigravity.Tiers) == 0 {
		return errors.New("antigravity.tiers must not be empty")
	}
	aliases := make(map[string]bool, len(c.Scouts)+len(c.Antigravity.Tiers))
	for _, tier := range c.Antigravity.Tiers {
		if err := checkAlias(tier.Alias, aliases); err != nil {
			return fmt.Errorf("antigravity.tiers: %w", err)
		}
		if tier.Model == "" || strings.Contains(tier.Model, "/") {
			return fmt.Errorf("antigravity.tiers.%s: model %q must be a bare model id without a provider", tier.Alias, tier.Model)
		}
	}
	for _, scout := range c.Scouts {
		if err := checkAlias(scout.Alias, aliases); err != nil {
			return fmt.Errorf("scouts: %w", err)
		}
		if err := checkKey(scout.Model); err != nil {
			return fmt.Errorf("scouts.%s: %w", scout.Alias, err)
		}
	}
	for _, key := range c.Implementers {
		if err := checkKey(key); err != nil {
			return fmt.Errorf("implementers: %w", err)
		}
	}
	if err := checkKey(c.Reviewer.Model); err != nil {
		return fmt.Errorf("reviewer: %w", err)
	}
	if err := checkKey(c.Compaction.Original); err != nil {
		return fmt.Errorf("compaction.original: %w", err)
	}
	if err := checkKey(c.Compaction.Alternate); err != nil {
		return fmt.Errorf("compaction.alternate: %w", err)
	}
	for _, key := range c.Preferences {
		if err := checkKey(key); err != nil {
			return fmt.Errorf("preferences: %w", err)
		}
	}
	if c.Router != nil {
		if err := c.Router.Validate(); err != nil {
			return fmt.Errorf("router: %w", err)
		}
	}
	return nil
}

func checkKey(key string) error {
	provider, id, ok := strings.Cut(key, "/")
	if !ok || provider == "" || id == "" {
		return fmt.Errorf("%q must be provider/id with both parts non-empty", key)
	}
	return nil
}

func checkAlias(alias string, seen map[string]bool) error {
	if !aliasRe.MatchString(alias) {
		return fmt.Errorf("alias %q must match %s", alias, aliasPattern)
	}
	if seen[alias] {
		return fmt.Errorf("duplicate alias %q", alias)
	}
	seen[alias] = true
	return nil
}

func (c Config) ScoutByAlias(alias string) (Scout, bool) {
	for _, scout := range c.Scouts {
		if scout.Alias == alias {
			return scout, true
		}
	}
	return Scout{}, false
}

func (c Config) TierByAlias(alias string) (Tier, bool) {
	for _, tier := range c.Antigravity.Tiers {
		if tier.Alias == alias {
			return tier, true
		}
	}
	return Tier{}, false
}

func (c Config) ScoutAliases() []string {
	out := make([]string, 0, len(c.Scouts))
	for _, scout := range c.Scouts {
		out = append(out, scout.Alias)
	}
	return out
}

func (c Config) TierAliases() []string {
	out := make([]string, 0, len(c.Antigravity.Tiers))
	for _, tier := range c.Antigravity.Tiers {
		out = append(out, tier.Alias)
	}
	return out
}

func (c Config) ModelAliases() []string {
	out := c.TierAliases()
	return append(out, c.ScoutAliases()...)
}

func (c Config) ScoutKeys() []string {
	out := make([]string, 0, len(c.Scouts))
	for _, scout := range c.Scouts {
		out = append(out, scout.Model)
	}
	return out
}

func (c Config) DefaultTier() Tier {
	if len(c.Antigravity.Tiers) == 0 {
		return Tier{}
	}
	return c.Antigravity.Tiers[0]
}

func (c Config) IsReviewTier(alias string) bool {
	_, ok := c.TierByAlias(alias)
	return ok
}

func (c Config) AntigravityKey(tier Tier) string {
	return c.Antigravity.Provider + "/" + tier.Model
}

func (c Config) IsAntigravity(key string) bool {
	provider, _, ok := strings.Cut(key, "/")
	return ok && c.Antigravity.Provider != "" && provider == c.Antigravity.Provider
}

func (c Config) IsZero() bool {
	return len(c.Scouts) == 0
}

func (c Config) OrDefault() Config {
	if c.IsZero() {
		return Default()
	}
	return c
}
