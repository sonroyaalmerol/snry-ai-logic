package rpc_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc/rpctest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker/workertest"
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

func (h *harness) listModels(keys ...string) {
	h.t.Helper()
	models := make([]ports.Model, 0, len(keys))
	for _, key := range keys {
		provider, id, _ := strings.Cut(key, "/")
		models = append(models, ports.Model{Provider: provider, ID: id})
	}
	h.fake.AvailableFn = func(context.Context) ([]ports.Model, error) { return models, nil }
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
	if enum != nil || description != worker.AgyModelParamDesc(modelconfig.Config{}) {
		t.Fatalf("null models = %q %q\nwant no enum and %q", enum, description, worker.AgyModelParamDesc(modelconfig.Config{}))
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
		{name: "a scout that is not a key", models: `{"scouts":[{"alias":"zz","model":"zai/x"}]}`, want: `invalid params: models: json: cannot unmarshal object into layer.scouts.0 of type string`},
		{name: "key without a provider", models: `{"reviewer":["glm-5.4"]}`, want: `invalid params: models: reviewer: "glm-5.4": must be provider/id with both parts non-empty`},
		{name: "antigravity entry with a provider", models: `{"antigravity":["antigravity/gemini-x"]}`, want: `invalid params: models: antigravity: "antigravity/gemini-x": must be a bare agy model id without a provider`},
		{name: "duplicate entry", models: `{"scouts":["zai/x","zai/x"]}`, want: `invalid params: models: scouts: "zai/x": duplicate entry`},
		{name: "decider without a provider", models: `{"router":{"enabled":true,"decider":"glm-5.3-flash"}}`, want: `invalid params: models: router: decider: must be provider/id with both parts non-empty`},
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
	writeModels(t, h.agentDir, `{"antigravity":["gemini-x"],"reviewer":["prov/custom-reviewer"]}`)
	rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir})
	desc := rpctest.Call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	enum, description := agyModelParam(t, desc)
	if enum != nil {
		t.Fatalf("the model parameter must not carry an enum: %q", enum)
	}
	if want := "Optional. A model Pi or the agy CLI lists, as provider/id or a bare agy id; an unlisted model is rejected. Omit for automatic selection by quota and preference. Discovery takes a Pi model. Review takes an Antigravity model or a Pi reviewer; without a model the decider picks the best-value listed review model when one is configured, else the first listed review preference (Antigravity gemini-x; reviewer prov/custom-reviewer). An explicit Antigravity model or preferred reviewer makes a standalone call a review."; description != want {
		t.Fatalf("model description = %q\nwant %q", description, want)
	}
	for _, tool := range desc.Tools {
		if tool.Name == "agy_worker" && tool.Description != worker.AgyWorkerDescription(modelconfig.Config{Antigravity: []string{"gemini-x"}, Reviewer: []string{"prov/custom-reviewer"}}) {
			t.Fatalf("agy_worker description = %q", tool.Description)
		}
	}

	h.listModels("prov/custom-reviewer")
	h.runner.Handler = func(call workertest.Call) (worker.Result, error) {
		switch {
		case call.Name == "agy" && call.Args[0] == "models":
			return workertest.OK("gemini-x\tGemini X\n"), nil
		case call.Name == "agy" && call.Args[0] == "--model":
			return workertest.OK(`{"event":"result","result":{"status":"SUCCESS","response":"No actionable findings."}}` + "\n"), nil
		}
		return h.route(call)
	}
	err := rpctest.FailCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-tier", Tool: "agy_worker", CallID: "call-tier", Params: json.RawMessage(`{"prompt":"Audit","model":"gemini-nope"}`)})
	if err.Code != rpc.CodeServerError || err.Message != `model "gemini-nope" is not an available model. Available: Pi models prov/custom-reviewer; Antigravity models gemini-x.` {
		t.Fatalf("a model no harness lists is rejected, never substituted: %+v", err)
	}
	err = rpctest.FailCall(t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{Ctx: "tool-tier", Tool: "agy_worker", CallID: "call-tier", Params: json.RawMessage(`{"prompt":"Audit","model":"gemini-x","stage":"discover"}`)})
	if want := worker.AgyModelChoiceText(modelconfig.Config{Antigravity: []string{"gemini-x"}, Reviewer: []string{"prov/custom-reviewer"}}); err.Code != rpc.CodeServerError || err.Message != want {
		t.Fatalf("the runtime must use the configured preferences: %+v, want %q", err, want)
	}
	res := rpctest.Call[engine.ToolResult](t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{
		Ctx:    "tool-review",
		Tool:   "agy_worker",
		CallID: "call-review",
		Params: json.RawMessage(`{"prompt":"Audit","model":"gemini-x"}`),
	})
	if res.IsError || res.Details["model"] != "gemini-x" {
		t.Fatalf("result = %+v, want the Antigravity review", res)
	}
}

func TestServerInitModelsOverrideBeatsFile(t *testing.T) {
	h := newHarness(t)
	writeModels(t, h.agentDir, `{"scouts":["zai/file-flash"],"antigravity":["gemini-x"]}`)
	override := json.RawMessage(`{"scouts":["zai/custom-flash"]}`)
	rpctest.Call[rpc.InitResult](t, h.peer, h.ctx, rpc.MethodInit, rpc.InitParams{AgentDir: h.agentDir, Models: override})
	desc := rpctest.Call[engine.Description](t, h.peer, h.ctx, rpc.MethodDescribe, nil)
	_, description := agyModelParam(t, desc)
	if want := worker.AgyModelParamDesc(modelconfig.Config{Scouts: []string{"zai/custom-flash"}, Antigravity: []string{"gemini-x"}}); description != want || strings.Contains(description, "file-flash") {
		t.Fatalf("model description = %q\nwant %q, with the file's scouts replaced", description, want)
	}
	h.listModels("zai/custom-flash", "zai/glm-5.3-flash")
	res := rpctest.Call[engine.ToolResult](t, h.peer, h.ctx, rpc.MethodToolExecute, rpc.ToolExecuteParams{
		Ctx:    "tool-scout",
		Tool:   "agy_worker",
		CallID: "call-scout",
		Params: json.RawMessage(`{"prompt":"Map the architecture","model":"zai/custom-flash"}`),
	})
	if res.IsError || res.Details["model"] != "zai/custom-flash" {
		t.Fatalf("result = %+v, want the override scout", res)
	}
	find := h.last("models.find")
	if string(find.Params) != `{"ctx":"tool-scout","provider":"zai","id":"custom-flash"}` {
		t.Fatalf("models.find = %s", find.Params)
	}
}
