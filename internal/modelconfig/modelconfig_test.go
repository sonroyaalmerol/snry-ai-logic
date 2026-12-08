package modelconfig_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

func TestDefaultMatchesCurrentModels(t *testing.T) {
	cfg := modelconfig.Default()
	want := modelconfig.Config{
		Scouts: []modelconfig.Scout{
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
		Antigravity: modelconfig.Antigravity{
			Provider: "antigravity",
			Tiers: []modelconfig.Tier{
				{Alias: "hydrogen", Model: "gemini-4-hydrogen-low"},
				{Alias: "carbon", Model: "gemini-4-carbon-medium"},
			},
		},
		Reviewer:   modelconfig.Reviewer{Model: "zai/glm-5.4", ProviderLabel: "Z.ai", Label: "GLM-5.4"},
		Compaction: modelconfig.Compaction{Original: "zai/glm-5.3-flash", Alternate: "zai/glm-5.4", ProviderLabel: "Z.ai", Label: "GLM-5.3-Flash"},
		Preferences: []string{
			"zai/glm-5.3-flash",
			"zai/glm-5.4",
			"ollama-cloud/mimo-v2.6-flash",
			"opencode-go/mimo-v2.6-flash",
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("Default() = %+v\nwant %+v", cfg, want)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default().Validate() = %v, want nil", err)
	}
	if got := cfg.ModelAliases(); !reflect.DeepEqual(got, []string{"hydrogen", "carbon", "glm", "mimo", "go"}) {
		t.Fatalf("ModelAliases() = %q, want [hydrogen carbon glm mimo go]", got)
	}
	if got := cfg.ScoutKeys(); !reflect.DeepEqual(got, []string{"zai/glm-5.3-flash", "ollama-cloud/mimo-v2.6-flash", "opencode-go/mimo-v2.6-flash"}) {
		t.Fatalf("ScoutKeys() = %q", got)
	}

	cfg.Scouts[0].Alias = "mutated"
	cfg.Implementers[0] = "mutated/model"
	cfg.Preferences[0] = "mutated/model"
	fresh := modelconfig.Default()
	if fresh.Scouts[0].Alias != "glm" || fresh.Implementers[0] != "antigravity/gemini-4-carbon-medium" || fresh.Preferences[0] != "zai/glm-5.3-flash" {
		t.Fatalf("Default() must return an independent copy, got %+v", fresh)
	}
}

func TestDefaultJSONShape(t *testing.T) {
	raw, err := json.Marshal(modelconfig.Default())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"scouts":[{"alias":"glm","model":"zai/glm-5.3-flash","providerLabel":"Z.ai","label":"GLM Flash"},{"alias":"mimo","model":"ollama-cloud/mimo-v2.6-flash","providerLabel":"Ollama"},{"alias":"go","model":"opencode-go/mimo-v2.6-flash","providerLabel":"OpenCode Go"}],"implementers":["antigravity/gemini-4-carbon-medium","zai/glm-5.4","ollama-cloud/kimi-k2.7-code","opencode-go/deepseek-v4.1-flash"],"antigravity":{"provider":"antigravity","tiers":[{"alias":"hydrogen","model":"gemini-4-hydrogen-low"},{"alias":"carbon","model":"gemini-4-carbon-medium"}]},"reviewer":{"model":"zai/glm-5.4","providerLabel":"Z.ai","label":"GLM-5.4"},"compaction":{"original":"zai/glm-5.3-flash","alternate":"zai/glm-5.4","providerLabel":"Z.ai","label":"GLM-5.3-Flash"},"preferences":["zai/glm-5.3-flash","zai/glm-5.4","ollama-cloud/mimo-v2.6-flash","opencode-go/mimo-v2.6-flash"]}`
	if string(raw) != want {
		t.Fatalf("json = %s\nwant %s", raw, want)
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	for _, dir := range []string{t.TempDir(), ""} {
		cfg, err := modelconfig.Load(dir, nil)
		if err != nil {
			t.Fatalf("Load(%q) err = %v", dir, err)
		}
		if want := modelconfig.Default(); !reflect.DeepEqual(cfg, want) {
			t.Fatalf("Load(%q) = %+v, want the defaults %+v", dir, cfg, want)
		}
	}
}

func TestLoadFileReplacesOnlyItsKey(t *testing.T) {
	cases := []struct {
		name string
		file string
		want func(modelconfig.Config) modelconfig.Config
	}{
		{
			name: "scouts",
			file: `{"scouts":[{"alias":"zz","model":"zai/custom-flash","providerLabel":"Z.ai","label":"Custom"}]}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Scouts = []modelconfig.Scout{{Alias: "zz", Model: "zai/custom-flash", ProviderLabel: "Z.ai", Label: "Custom"}}
				return c
			},
		},
		{
			name: "implementers",
			file: `{"implementers":["zai/glm-5.4","antigravity/gemini-4-carbon-medium"]}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Implementers = []string{"zai/glm-5.4", "antigravity/gemini-4-carbon-medium"}
				return c
			},
		},
		{
			name: "antigravity",
			file: `{"antigravity":{"provider":"agy","tiers":[{"alias":"neon","model":"gemini-x"}]}}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Antigravity = modelconfig.Antigravity{Provider: "agy", Tiers: []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}}}
				return c
			},
		},
		{
			name: "reviewer",
			file: `{"reviewer":{"model":"zai/glm-5.4","label":"GLM-5.4"}}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Reviewer = modelconfig.Reviewer{Model: "zai/glm-5.4", Label: "GLM-5.4"}
				return c
			},
		},
		{
			name: "compaction",
			file: `{"compaction":{"original":"p1/a","alternate":"p2/b"}}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Compaction = modelconfig.Compaction{Original: "p1/a", Alternate: "p2/b"}
				return c
			},
		},
		{
			name: "preferences",
			file: `{"preferences":[]}`,
			want: func(c modelconfig.Config) modelconfig.Config {
				c.Preferences = []string{}
				return c
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, tc.file)
			cfg, err := modelconfig.Load(dir, nil)
			if err != nil {
				t.Fatalf("Load err = %v", err)
			}
			want := tc.want(modelconfig.Default())
			if !reflect.DeepEqual(cfg, want) {
				t.Fatalf("Load = %+v\nwant %+v", cfg, want)
			}
		})
	}
}

func TestLoadEmptyObjectKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "{}")
	cfg, err := modelconfig.Load(dir, json.RawMessage(`{"scouts":null}`))
	if err != nil {
		t.Fatalf("Load err = %v", err)
	}
	if want := modelconfig.Default(); !reflect.DeepEqual(cfg, want) {
		t.Fatalf("Load = %+v, want the defaults %+v", cfg, want)
	}
}

func TestLoadOverrideBeatsFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, `{"scouts":[{"alias":"zz","model":"zai/custom-flash"}],"reviewer":{"model":"zai/glm-5.4","label":"GLM-5.4"}}`)
	override := json.RawMessage(`{"scouts":[{"alias":"yy","model":"opencode-go/custom-go","providerLabel":"OpenCode Go"}]}`)
	cfg, err := modelconfig.Load(dir, override)
	if err != nil {
		t.Fatalf("Load err = %v", err)
	}
	want := modelconfig.Default()
	want.Scouts = []modelconfig.Scout{{Alias: "yy", Model: "opencode-go/custom-go", ProviderLabel: "OpenCode Go"}}
	want.Reviewer = modelconfig.Reviewer{Model: "zai/glm-5.4", Label: "GLM-5.4"}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("Load = %+v\nwant %+v", cfg, want)
	}

	withoutDir, err := modelconfig.Load("", override)
	if err != nil {
		t.Fatalf("Load without agentDir err = %v", err)
	}
	want = modelconfig.Default()
	want.Scouts = []modelconfig.Scout{{Alias: "yy", Model: "opencode-go/custom-go", ProviderLabel: "OpenCode Go"}}
	if !reflect.DeepEqual(withoutDir, want) {
		t.Fatalf("Load without agentDir = %+v\nwant %+v", withoutDir, want)
	}
}

func TestLoadSkipsBlankOverride(t *testing.T) {
	for _, raw := range []string{"", "null", "   ", "\nnull\r\n"} {
		cfg, err := modelconfig.Load(t.TempDir(), json.RawMessage(raw))
		if err != nil {
			t.Fatalf("Load(override %q) err = %v", raw, err)
		}
		if want := modelconfig.Default(); !reflect.DeepEqual(cfg, want) {
			t.Fatalf("Load(override %q) = %+v, want the defaults", raw, cfg)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		override string
		wantErr  string
	}{
		{"unknown top-level field in the file", `{"bogus":1}`, "", `mwp-models.json: json: unknown field "bogus"`},
		{"unknown field in a scout", `{"scouts":[{"alias":"x","model":"a/b","tier":1}]}`, "", `mwp-models.json: json: unknown field "tier"`},
		{"unknown field in a tier", `{"antigravity":{"provider":"p","tiers":[{"alias":"x","model":"m","id":"m"}]}}`, "", `mwp-models.json: json: unknown field "id"`},
		{"unknown field under antigravity", `{"antigravity":{"provider":"p","extra":true}}`, "", `mwp-models.json: json: unknown field "extra"`},
		{"unknown field in the reviewer", `{"reviewer":{"model":"zai/a","name":"x"}}`, "", `mwp-models.json: json: unknown field "name"`},
		{"unknown field in compaction", `{"compaction":{"original":"zai/a","alternate":"zai/b","id":"x"}}`, "", `mwp-models.json: json: unknown field "id"`},
		{"wrong type", `{"scouts":"glm"}`, "", `mwp-models.json: json: cannot unmarshal string`},
		{"scout key without a provider", `{"scouts":[{"alias":"x","model":"glm-5.3-flash"}]}`, "", `mwp-models.json: scouts.x: "glm-5.3-flash" must be provider/id with both parts non-empty`},
		{"scout key without an id", `{"scouts":[{"alias":"x","model":"zai/"}]}`, "", `mwp-models.json: scouts.x: "zai/" must be provider/id`},
		{"implementer key without a provider", `{"implementers":["glm-5.4"]}`, "", `mwp-models.json: implementers: "glm-5.4" must be provider/id`},
		{"implementer key without an id", `{"implementers":["zai/"]}`, "", `mwp-models.json: implementers: "zai/" must be provider/id`},
		{"reviewer key without a provider", `{"reviewer":{"model":"glm-5.4"}}`, "", `mwp-models.json: reviewer: "glm-5.4" must be provider/id`},
		{"compaction original without a provider", `{"compaction":{"original":"glm","alternate":"zai/b"}}`, "", `mwp-models.json: compaction.original: "glm" must be provider/id`},
		{"compaction alternate missing", `{"compaction":{"original":"zai/a"}}`, "", `mwp-models.json: compaction.alternate: "" must be provider/id`},
		{"preference key without a provider", `{"preferences":["glm-5.3-flash"]}`, "", `mwp-models.json: preferences: "glm-5.3-flash" must be provider/id`},
		{"tier model with a provider", `{"antigravity":{"provider":"p","tiers":[{"alias":"x","model":"p/m"}]}}`, "", `mwp-models.json: antigravity.tiers.x: model "p/m" must be a bare model id`},
		{"tier model empty", `{"antigravity":{"provider":"p","tiers":[{"alias":"x","model":""}]}}`, "", `mwp-models.json: antigravity.tiers.x: model "" must be a bare model id`},
		{"duplicate scout alias", `{"scouts":[{"alias":"x","model":"a/b"},{"alias":"x","model":"c/d"}]}`, "", `mwp-models.json: scouts: duplicate alias "x"`},
		{"duplicate tier alias", `{"antigravity":{"provider":"p","tiers":[{"alias":"x","model":"m"},{"alias":"x","model":"n"}]}}`, "", `mwp-models.json: antigravity.tiers: duplicate alias "x"`},
		{"alias shared by a tier and a scout", `{"antigravity":{"provider":"p","tiers":[{"alias":"glm","model":"m"}]}}`, "", `mwp-models.json: scouts: duplicate alias "glm"`},
		{"uppercase alias", `{"scouts":[{"alias":"GLM","model":"a/b"}]}`, "", `mwp-models.json: scouts: alias "GLM" must match ^[a-z0-9][a-z0-9-]*$`},
		{"alias starting with a dash", `{"scouts":[{"alias":"-x","model":"a/b"}]}`, "", `mwp-models.json: scouts: alias "-x" must match`},
		{"empty alias", `{"scouts":[{"alias":"","model":"a/b"}]}`, "", `mwp-models.json: scouts: alias "" must match`},
		{"empty scouts", `{"scouts":[]}`, "", `mwp-models.json: scouts must not be empty`},
		{"empty implementers", `{"implementers":[]}`, "", `mwp-models.json: implementers must not be empty`},
		{"empty tiers", `{"antigravity":{"provider":"antigravity","tiers":[]}}`, "", `mwp-models.json: antigravity.tiers must not be empty`},
		{"empty antigravity provider", `{"antigravity":{"provider":"","tiers":[{"alias":"x","model":"m"}]}}`, "", `mwp-models.json: antigravity.provider must not be empty`},
		{"malformed file", `{"scouts":[}`, "", `mwp-models.json: invalid character '}' looking for beginning of value`},
		{"truncated file", `{"scouts":[`, "", `mwp-models.json: empty or incomplete JSON`},
		{"array file", `[]`, "", `mwp-models.json: json: cannot unmarshal array`},
		{"string file", `"glm"`, "", `mwp-models.json: json: cannot unmarshal string`},
		{"trailing data in the file", `{} {}`, "", `mwp-models.json: unexpected data after the JSON object`},
		{"unknown top-level field in the override", "", `{"bogus":1}`, `models: json: unknown field "bogus"`},
		{"validation error in the override", "", `{"reviewer":{"model":"glm-5.4"}}`, `models: reviewer: "glm-5.4" must be provider/id`},
		{"malformed override", "", `{"scouts":`, `models: empty or incomplete JSON`},
		{"syntax error in the override", "", `{"scouts": [}`, `models: invalid character '}'`},
		{"empty chains in the override", "", `{"scouts":[]}`, `models: scouts must not be empty`},
		{"the override layer names validation errors", `{"reviewer":{"model":"glm-5.4"}}`, `{"implementers":[]}`, `models: implementers must not be empty`},
		{"a null override leaves the file as the subject", `{"reviewer":{"model":"glm-5.4"}}`, `null`, `mwp-models.json: reviewer: "glm-5.4" must be provider/id`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.file != "" {
				writeFile(t, dir, tc.file)
			}
			_, err := modelconfig.Load(dir, json.RawMessage(tc.override))
			if err == nil {
				t.Fatalf("Load(file %q, override %q) succeeded, want an error containing %q", tc.file, tc.override, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Load(file %q, override %q) err = %q, want it to contain %q", tc.file, tc.override, err, tc.wantErr)
			}
		})
	}
}

func TestLoadEmptyFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "")
	_, err := modelconfig.Load(dir, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "mwp-models.json: ") {
		t.Fatalf("Load with an empty file err = %v, want a mwp-models.json: error", err)
	}
}

func TestLoadFileReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(modelconfig.Path(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := modelconfig.Load(dir, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "mwp-models.json:") {
		t.Fatalf("Load with an unreadable file err = %v, want a mwp-models.json: error", err)
	}
}

func TestPath(t *testing.T) {
	if got := modelconfig.Path(filepath.Join("agent", "dir")); got != filepath.Join("agent", "dir", "mwp-models.json") {
		t.Fatalf("Path = %q", got)
	}
	if modelconfig.FileName != "mwp-models.json" {
		t.Fatalf("FileName = %q", modelconfig.FileName)
	}
}

func TestHelpers(t *testing.T) {
	cfg := modelconfig.Default()

	if scout, ok := cfg.ScoutByAlias("mimo"); !ok || scout.Model != "ollama-cloud/mimo-v2.6-flash" || scout.ProviderLabel != "Ollama" || scout.Label != "" {
		t.Fatalf("ScoutByAlias(mimo) = (%+v, %v)", scout, ok)
	}
	if _, ok := cfg.ScoutByAlias("hydrogen"); ok {
		t.Fatal("ScoutByAlias(hydrogen) must be false: a tier is not a scout")
	}
	if _, ok := cfg.ScoutByAlias(""); ok {
		t.Fatal("ScoutByAlias(empty) must be false")
	}

	if tier, ok := cfg.TierByAlias("carbon"); !ok || tier.Model != "gemini-4-carbon-medium" {
		t.Fatalf("TierByAlias(carbon) = (%+v, %v)", tier, ok)
	}
	if _, ok := cfg.TierByAlias("glm"); ok {
		t.Fatal("TierByAlias(glm) must be false: a scout is not a tier")
	}

	if got := cfg.ScoutAliases(); !reflect.DeepEqual(got, []string{"glm", "mimo", "go"}) {
		t.Fatalf("ScoutAliases = %q", got)
	}
	if got := cfg.TierAliases(); !reflect.DeepEqual(got, []string{"hydrogen", "carbon"}) {
		t.Fatalf("TierAliases = %q", got)
	}
	if got := cfg.DefaultTier(); got != (modelconfig.Tier{Alias: "hydrogen", Model: "gemini-4-hydrogen-low"}) {
		t.Fatalf("DefaultTier = %+v", got)
	}
	if !cfg.IsReviewTier("hydrogen") || !cfg.IsReviewTier("carbon") || cfg.IsReviewTier("glm") || cfg.IsReviewTier("") {
		t.Fatalf("IsReviewTier mismatch")
	}
	if got := cfg.AntigravityKey(modelconfig.Tier{Alias: "carbon", Model: "gemini-4-carbon-medium"}); got != "antigravity/gemini-4-carbon-medium" {
		t.Fatalf("AntigravityKey = %q", got)
	}
	if got := cfg.AntigravityKey(cfg.DefaultTier()); got != "antigravity/gemini-4-hydrogen-low" {
		t.Fatalf("AntigravityKey(default) = %q", got)
	}
	for _, key := range []string{"antigravity/gemini-4-carbon-medium", "antigravity/anything"} {
		if !cfg.IsAntigravity(key) {
			t.Fatalf("IsAntigravity(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"zai/glm-5.4", "antigravity-fork/x", "antigravity", "", "/x"} {
		if cfg.IsAntigravity(key) {
			t.Fatalf("IsAntigravity(%q) = true, want false", key)
		}
	}

	custom := cfg
	custom.Antigravity.Provider = "agy"
	if !custom.IsAntigravity("agy/gemini-x") || custom.IsAntigravity("antigravity/gemini-4-carbon-medium") {
		t.Fatal("IsAntigravity must follow antigravity.provider")
	}
	custom.Antigravity.Tiers = []modelconfig.Tier{{Alias: "neon", Model: "gemini-x"}, {Alias: "argon", Model: "gemini-y"}}
	if got := custom.DefaultTier(); got.Alias != "neon" {
		t.Fatalf("DefaultTier = %+v, want the first configured tier", got)
	}
	if got := custom.ModelAliases(); !reflect.DeepEqual(got, []string{"neon", "argon", "glm", "mimo", "go"}) {
		t.Fatalf("ModelAliases = %q", got)
	}

	zero := modelconfig.Config{}
	if !zero.IsZero() || cfg.IsZero() {
		t.Fatal("IsZero mismatch")
	}
	if got := zero.DefaultTier(); got != (modelconfig.Tier{}) {
		t.Fatalf("DefaultTier on a zero config = %+v, want an empty tier", got)
	}
	if got := zero.OrDefault(); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("OrDefault on a zero config = %+v, want the defaults", got)
	}
	if got := cfg.OrDefault(); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("OrDefault on a full config = %+v, want it unchanged", got)
	}
	partial := cfg
	partial.Scouts = nil
	if !partial.IsZero() || !reflect.DeepEqual(partial.OrDefault(), cfg) {
		t.Fatal("OrDefault must treat a config without scouts as zero")
	}
}

func writeFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(modelconfig.Path(dir), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
