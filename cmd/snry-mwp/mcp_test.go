package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/mcp"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

var mcpToolOrder = []string{"mwp_start", "mwp_control", "mwp_handoff", "agy_worker", "implement_worker"}

type wireMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *mcp.Error      `json:"error"`
}

func decodeLines(t *testing.T, stdout string) []wireMessage {
	t.Helper()
	var out []wireMessage
	scanner := bufio.NewScanner(strings.NewReader(stdout))
	for scanner.Scan() {
		var msg wireMessage
		must(t, json.Unmarshal(scanner.Bytes(), &msg))
		out = append(out, msg)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan stdout: %v", err)
	}
	return out
}

func TestMCPAnswersScriptedRequests(t *testing.T) {
	t.Setenv(agyhost.StateDirEnv, t.TempDir())
	t.Setenv(agyhost.WorkspaceEnv, "")
	t.Setenv("XDG_CONFIG_HOME", "")
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"nope"}` + "\n" +
		"\n"
	var stdout, stderr bytes.Buffer
	if code := run([]string{cmdMCP}, strings.NewReader(input), &stdout, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("snry-mwp mcp = exit %d, stderr %q", code, stderr.String())
	}
	replies := decodeLines(t, stdout.String())
	if len(replies) != 3 {
		t.Fatalf("replies = %d, want 3:\n%s", len(replies), stdout.String())
	}
	wantInit := fmt.Sprintf(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"snry-mwp","version":%q}}`, version)
	if first := replies[0]; string(first.ID) != "1" || string(first.Result) != wantInit || first.Error != nil {
		t.Fatalf("initialize = %+v, want result %s", first, wantInit)
	}
	var list struct {
		Tools []mcp.Tool `json:"tools"`
	}
	must(t, json.Unmarshal(replies[1].Result, &list))
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || !strings.HasPrefix(string(tool.InputSchema), `{"type":"object"`) {
			t.Fatalf("tool = %+v, want a description and an object schema", tool)
		}
	}
	if string(replies[1].ID) != "2" || !slices.Equal(names, mcpToolOrder) {
		t.Fatalf("tools/list = %s, want %q", replies[1].Result, mcpToolOrder)
	}
	if third := replies[2]; string(third.ID) != "3" || third.Error == nil || third.Error.Code != mcp.CodeMethodNotFound {
		t.Fatalf("unknown method = %+v, want -32601", third)
	}
}

func TestMCPBinaryServesUntilEOF(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(agyhost.StateDirEnv, dir)
	bin := build(t)
	line := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n"
	cmd := binCmd(bin, "", cmdMCP)
	cmd.Stdin = strings.NewReader(line)
	got := runProc(t, cmd)
	want := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-03-26\",\"capabilities\":{\"tools\":{}},\"serverInfo\":{\"name\":\"snry-mwp\",\"version\":%q}}}\n", version)
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("snry-mwp mcp = %+v, want exit %d, stdout %q and no stderr", got, exitOK, want)
	}
	t.Setenv(agyhost.StateDirEnv, "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", dir)
	cmd = binCmd(bin, "", cmdMCP)
	cmd.Stdin = strings.NewReader(line)
	if got := runProc(t, cmd); got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("snry-mwp mcp with the home fallback = %+v", got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".config", "snry-mwp", "agy"))
	if err != nil && !os.IsNotExist(err) || len(entries) != 0 {
		t.Fatalf("listing tools must not write into the state dir: %v %v", err, entries)
	}
}

func TestMCPRequiresAStateDir(t *testing.T) {
	t.Setenv(agyhost.StateDirEnv, "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	_, homeErr := os.UserHomeDir()
	if homeErr == nil {
		t.Skip("the home directory resolves without HOME")
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{cmdMCP}, strings.NewReader(""), &stdout, &stderr); code != exitFail || stdout.Len() != 0 || stderr.String() != fmt.Sprintf(ErrHomeFmt+"\n", homeErr) {
		t.Fatalf("snry-mwp mcp without a state dir = exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	t.Setenv("HOME", t.TempDir())
	stderr.Reset()
	if code := run([]string{cmdMCP}, strings.NewReader(""), &stdout, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("the home fallback must serve: exit %d, stderr %q", code, stderr.String())
	}
}

func TestHookAllowsWithoutMarker(t *testing.T) {
	t.Setenv(agyhost.StateDirEnv, t.TempDir())
	cases := map[string]string{
		"agy":       `{"conversationId":"c","cwd":"/tmp","hookEventName":"PreToolUse","toolCall":{"id":"t","name":"write_to_file","args":{"TargetFile":"x"}}}`,
		"claude":    `{"tool_name":"write_file","tool_input":{"file_path":"x"},"cwd":"/tmp"}`,
		"no tool":   `{"cwd":"/tmp"}`,
		"malformed": `{`,
		"empty":     ``,
	}
	for name, payload := range cases {
		var stdout, stderr bytes.Buffer
		code := run([]string{cmdHook, "pre-tool-use"}, strings.NewReader(payload), &stdout, &stderr)
		if code != exitOK || stdout.Len() != 0 {
			t.Fatalf("%s: snry-mwp hook pre-tool-use = exit %d, stdout %q, stderr %q; want exit 0 and no stdout", name, code, stdout.String(), stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{cmdHook, "pre-tool-use"}, strings.NewReader(cases["agy"]), &stdout, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("a payload without a marker must not log: exit %d, stderr %q", code, stderr.String())
	}
	if code := run([]string{cmdHook, "PreToolUse"}, strings.NewReader(cases["claude"]), &stdout, &stderr); code != exitOK {
		t.Fatalf("event names are case-insensitive: exit %d", code)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{cmdHook, "bogus"}, strings.NewReader(cases["claude"]), &stdout, &stderr); code != exitOK || stdout.Len() != 0 || stderr.String() != "snry-mwp: hook: unknown event \"bogus\"; expected pre-tool-use, session-start or stop\n" {
		t.Fatalf("unknown event = exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestHookGatesTheStageStartedOverMCP(t *testing.T) {
	stateDir := t.TempDir()
	repo := initRepo(t)
	t.Setenv(agyhost.StateDirEnv, stateDir)
	t.Setenv(agyhost.WorkspaceEnv, repo)
	task := "Refactor the scheduler to inject a clock and add deterministic tests."
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mwp_start","arguments":{"task":` + strconv.Quote(task) + `}}}` + "\n"
	var stdout, stderr bytes.Buffer
	if code := run([]string{cmdMCP}, strings.NewReader(input), &stdout, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("snry-mwp mcp = exit %d, stderr %q", code, stderr.String())
	}
	replies := decodeLines(t, stdout.String())
	if len(replies) != 2 || replies[1].Error != nil {
		t.Fatalf("replies = %+v", replies)
	}
	var started struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	must(t, json.Unmarshal(replies[1].Result, &started))
	if started.IsError || len(started.Content) != 1 || !strings.Contains(started.Content[0].Text, "MWP Research (run-") || !strings.Contains(started.Content[0].Text, agyhost.InstructionsHeading) {
		t.Fatalf("mwp_start = %+v", started)
	}
	runs, err := os.ReadDir(filepath.Join(stateDir, "workflows", "mwp", "runs"))
	must(t, err)
	if len(runs) != 1 {
		t.Fatalf("runs = %v", runs)
	}

	write := fmt.Sprintf(`{"conversationId":"c","cwd":%q,"hookEventName":"PreToolUse","toolCall":{"id":"t","name":"write_to_file","args":{"TargetFile":%q}}}`, repo, filepath.Join(repo, "main.go"))
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{cmdHook, "pre-tool-use"}, strings.NewReader(write), &stdout, &stderr); code != exitOK {
		t.Fatalf("hook exit = %d", code)
	}
	want := `{"decision":"deny","reason":` + strconv.Quote(workflow.ErrPreExecuteToolBlocked) + "}\n"
	if stdout.String() != want || stderr.String() != "snry-mwp: hook: denied: "+workflow.ErrPreExecuteToolBlocked+"\n" {
		t.Fatalf("hook stdout = %q stderr = %q, want %q", stdout.String(), stderr.String(), want)
	}
	view := fmt.Sprintf(`{"cwd":%q,"hookEventName":"PreToolUse","toolCall":{"id":"t","name":"view_file","args":{"AbsolutePath":%q}}}`, repo, filepath.Join(repo, "main.go"))
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{cmdHook, "pre-tool-use"}, strings.NewReader(view), &stdout, &stderr); code != exitOK || stdout.String() != `{"decision":"deny","reason":`+strconv.Quote(workflow.ErrReadResearchBlocked)+"}\n" {
		t.Fatalf("Research reads source through agy_worker: exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	payload := fmt.Sprintf(`{"cwd":%q,"hookEventName":"SessionStart"}`, repo)
	if code := run([]string{cmdHook, "session-start"}, strings.NewReader(payload), &stdout, &stderr); code != exitOK {
		t.Fatalf("session-start exit = %d stderr %q", code, stderr.String())
	}
	var context struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	must(t, json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &context))
	if len(context.InjectSteps) != 1 || !strings.HasPrefix(context.InjectSteps[0].SystemMessage.SystemMessage, "MWP stage Research of run run-") || stderr.Len() != 0 {
		t.Fatalf("session-start = %q stderr %q", stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	payload = fmt.Sprintf(`{"cwd":%q,"hookEventName":"Stop","continuationActive":false,"error":null}`, repo)
	if code := run([]string{cmdHook, "stop"}, strings.NewReader(payload), &stdout, &stderr); code != exitOK {
		t.Fatalf("stop exit = %d stderr %q", code, stderr.String())
	}
	var decision struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	must(t, json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &decision))
	if decision.Decision != "continue" || decision.Reason != workflow.NudgeText(workflow.StageResearch) || stderr.Len() != 0 {
		t.Fatalf("stop = %q stderr %q", stdout.String(), stderr.String())
	}
	sessions, err := os.ReadDir(filepath.Join(stateDir, "sessions"))
	must(t, err)
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = repo
	out, err := cmd.Output()
	must(t, err)
	toplevel := strings.TrimSpace(string(out))
	if len(sessions) != 1 || sessions[0].Name() != agyhost.SessionKey(toplevel)+".json" {
		t.Fatalf("sessions = %v", sessions)
	}
}
