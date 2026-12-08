package rpc_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc/rpctest"
)

func agyModelParam(t *testing.T, desc engine.Description) ([]string, string) {
	t.Helper()
	for _, tool := range desc.Tools {
		if tool.Name != "agy_worker" {
			continue
		}
		var spec struct {
			Properties struct {
				Model struct {
					Enum        []string `json:"enum"`
					Description string   `json:"description"`
				} `json:"model"`
			} `json:"properties"`
		}
		must(t, json.Unmarshal(tool.Parameters, &spec))
		return spec.Properties.Model.Enum, spec.Properties.Model.Description
	}
	t.Fatalf("describe listed no agy_worker: %+v", desc.Tools)
	return nil, ""
}

func writeModels(t *testing.T, agentDir, body string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(agentDir, modelconfig.FileName), []byte(body), 0o600))
}

func TestServerInitOmitsUnsetModels(t *testing.T) {
	raw, err := json.Marshal(rpc.InitParams{AgentDir: "x"})
	must(t, err)
	if string(raw) != `{"agentDir":"x"}` {
		t.Fatalf("InitParams without models = %s", raw)
	}
	h := newHarness(t)
	rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir, Models: json.RawMessage(`null`)})
	enum, description := agyModelParam(t, rpctest.Call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil))
	if !slices.Equal(enum, modelconfig.Default().ModelAliases()) || description != "Discovery: omit for quota selection or request glm (Z.ai), mimo (Ollama), or go (OpenCode Go). Review: hydrogen (default) or carbon; choosing either for standalone work requests an Antigravity audit." {
		t.Fatalf("null models = %q %q, want the defaults", enum, description)
	}
}

func TestServerInitRejectsInvalidModels(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		name   string
		models string
		file   string
		want   string
	}{
		{name: "unknown top-level field", models: `{"bogus":1}`, want: `invalid params: models: json: unknown field "bogus"`},
		{name: "unknown nested field", models: `{"reviewer":{"model":"zai/x","bogus":1}}`, want: `invalid params: models: json: unknown field "bogus"`},
		{name: "key without a provider", models: `{"reviewer":{"model":"glm-5.4"}}`, want: `invalid params: models: reviewer: "glm-5.4" must be provider/id with both parts non-empty`},
		{name: "tier model with a provider", models: `{"antigravity":{"provider":"antigravity","tiers":[{"alias":"neon","model":"antigravity/gemini-x"}]}}`, want: `invalid params: models: antigravity.tiers.neon: model "antigravity/gemini-x" must be a bare model id without a provider`},
		{name: "duplicate alias", models: `{"scouts":[{"alias":"hydrogen","model":"zai/x"}]}`, want: `invalid params: models: scouts: duplicate alias "hydrogen"`},
		{name: "empty chain", models: `{"implementers":[]}`, want: `invalid params: models: implementers must not be empty`},
		{name: "empty scouts in the file", file: `{"scouts":[]}`, want: `invalid params: mwp-models.json: scouts must not be empty`},
		{name: "malformed file", file: `{`, want: `invalid params: mwp-models.json: empty or incomplete JSON`},
		{name: "unknown field in the file", file: `{"bogus":1}`, want: `invalid params: mwp-models.json: json: unknown field "bogus"`},
	}
	for _, c := range cases {
		if c.file != "" {
			writeModels(t, h.agentDir, c.file)
		}
		var models json.RawMessage
		if c.models != "" {
			models = json.RawMessage(c.models)
		}
		err := rpctest.FailCall(t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir, Models: models})
		if err.Code != rpc.CodeInvalidParams || err.Message != c.want {
			t.Errorf("%s: init = %+v, want (-32602, %q)", c.name, err, c.want)
		}
	}
	if err := rpctest.FailCall(t, h.peer, h.ctx, rpc.MethodDescribe, nil); err.Code != rpc.CodeInvalidRequest || err.Message != "describe before init" {
		t.Fatalf("a rejected init must not initialize: %+v", err)
	}
	if len(h.methods()) != 0 {
		t.Fatalf("a rejected init must not touch the host: %v", h.methods())
	}
	init := rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: t.TempDir()})
	if init.Protocol != rpc.Protocol {
		t.Fatalf("init after rejections = %+v", init)
	}
}

func TestServerInitModelsFileAppearsInDescribe(t *testing.T) {
	h := newHarness(t)
	writeModels(t, h.agentDir, `{"antigravity":{"provider":"antigravity","tiers":[{"alias":"neon","model":"gemini-x"}]},"reviewer":{"model":"prov/custom-reviewer","providerLabel":"Prov","label":"Custom-Reviewer"}}`)
	rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir})
	desc := rpctest.Call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	enum, description := agyModelParam(t, desc)
	if !slices.Equal(enum, []string{"neon", "glm", "mimo", "go"}) {
		t.Fatalf("enum = %q", enum)
	}
	if want := "Discovery: omit for quota selection or request glm (Z.ai), mimo (Ollama), or go (OpenCode Go). Review: neon (default); choosing it for standalone work requests an Antigravity audit."; description != want {
		t.Fatalf("model description = %q\nwant %q", description, want)
	}
	for _, tool := range desc.Tools {
		if tool.Name == "agy_worker" && !strings.Contains(tool.Description, "model neon) go to Antigravity; the picker can offer Prov Custom-Reviewer for a scoped tracked diff.") {
			t.Fatalf("agy_worker description = %q", tool.Description)
		}
	}
	err := rpctest.FailCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-tier", Tool: "agy_worker", CallID: "call-tier", Params: json.RawMessage(`{"prompt":"Audit","model":"hydrogen"}`)})
	if err.Code != rpc.CodeServerError || err.Message != "Use glm, mimo, or go for exploration; use neon for review." {
		t.Fatalf("the runtime must use the configured tiers: %+v", err)
	}
}

func TestServerInitModelsOverrideBeatsFile(t *testing.T) {
	h := newHarness(t)
	writeModels(t, h.agentDir, `{"scouts":[{"alias":"file","model":"zai/file-flash"}],"antigravity":{"provider":"antigravity","tiers":[{"alias":"neon","model":"gemini-x"}]}}`)
	override := json.RawMessage(`{"scouts":[{"alias":"zz","model":"zai/custom-flash","providerLabel":"Z.ai","label":"Custom"}]}`)
	rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir, Models: override})
	desc := rpctest.Call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	enum, description := agyModelParam(t, desc)
	if !slices.Equal(enum, []string{"neon", "zz"}) {
		t.Fatalf("enum = %q, want the file tiers and the override scouts", enum)
	}
	if want := "Discovery: omit for quota selection or request zz (Z.ai). Review: neon (default); choosing it for standalone work requests an Antigravity audit."; description != want {
		t.Fatalf("model description = %q\nwant %q", description, want)
	}
	res := rpctest.Call[engine.ToolResult](t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{
		Ctx:    "tool-scout",
		Tool:   "agy_worker",
		CallID: "call-scout",
		Params: json.RawMessage(`{"prompt":"Map the architecture","model":"zz"}`),
	})
	if res.IsError || res.Details["model"] != "zai/custom-flash" {
		t.Fatalf("result = %+v, want the override scout", res)
	}
	find := h.last("models.find")
	if string(find.Params) != `{"ctx":"tool-scout","provider":"zai","id":"custom-flash"}` {
		t.Fatalf("models.find = %s", find.Params)
	}
}
