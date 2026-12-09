package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc/rpctest"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
)

const (
	mainGo     = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	killWait   = 10 * time.Second
	rpcTimeout = 30 * time.Second
)

const goldenDescribe = "../../internal/engine/testdata/describe-default.json"

const hookArgs = "snry-mwp: usage: snry-mwp hook <event> with event one of " + hookEvents + "\n\n"

type output struct {
	Stdout string
	Stderr string
	Code   int
}

type serveProc struct {
	cmd      *exec.Cmd
	stdin    *os.File
	stdout   *os.File
	stderr   bytes.Buffer
	conn     *rpc.Conn
	served   chan error
	readDone chan struct{}
}

func TestVersion(t *testing.T) {
	got := runBin(t, build(t), "", cmdVersion)
	if got.Code != 0 || got.Stdout != version+"\n" || got.Stderr != "" {
		t.Fatalf("version = %+v", got)
	}
}

func TestUsageErrors(t *testing.T) {
	bin := build(t)
	scoutArgs := "snry-mwp: " + ErrScoutArgs + "\n\n"
	describeArgs := "snry-mwp: " + ErrDescribeArgs + "\n\n"
	cases := []struct {
		args []string
		want string
	}{
		{nil, "snry-mwp: " + ErrMissingCommand + "\n\n"},
		{[]string{"bogus"}, "snry-mwp: unknown command \"bogus\"\n\n"},
		{[]string{cmdServe, "x"}, "snry-mwp: serve takes no arguments\n\n"},
		{[]string{cmdVersion, "x"}, "snry-mwp: version takes no arguments\n\n"},
		{[]string{cmdMCP, "x"}, "snry-mwp: mcp takes no arguments\n\n"},
		{[]string{cmdHook}, hookArgs},
		{[]string{cmdHook, ""}, hookArgs},
		{[]string{cmdHook, "pre-tool-use", "x"}, hookArgs},
		{[]string{cmdDescribe, "x"}, describeArgs},
		{[]string{cmdDescribe, flagAgentDir}, describeArgs},
		{[]string{cmdDescribe, flagAgentDir, ""}, describeArgs},
		{[]string{cmdDescribe, flagAgentDir, "dir", "x"}, describeArgs},
		{[]string{cmdDescribe, "--other", "dir"}, describeArgs},
		{[]string{cmdScout}, scoutArgs},
		{[]string{cmdScout, scoutFiles}, scoutArgs},
		{[]string{cmdScout, scoutFiles, `{"query":"x"}`, "y"}, scoutArgs},
		{[]string{cmdScout, "rm", "{}"}, "snry-mwp: unknown scout tool \"rm\"\n\n"},
		{[]string{cmdScout, scoutFiles, "{"}, "snry-mwp: invalid scout params: "},
		{[]string{cmdScout, scoutFiles, "[]"}, "snry-mwp: invalid scout params: "},
		{[]string{cmdScout, scoutFiles, "null"}, "snry-mwp: scout params must include \"query\"\n\n"},
		{[]string{cmdScout, scoutFiles, "{}"}, "snry-mwp: scout params must include \"query\"\n\n"},
		{[]string{cmdScout, scoutFiles, `{"query":null}`}, "snry-mwp: scout params must include \"query\"\n\n"},
		{[]string{cmdScout, scoutSearch, `{"path":"x"}`}, "snry-mwp: scout params must include \"query\"\n\n"},
		{[]string{cmdScout, scoutRead, `{"line":3}`}, "snry-mwp: scout params must include \"path\"\n\n"},
		{[]string{cmdScout, scoutRead, `{"path":"a.go","line":"3"}`}, "snry-mwp: invalid scout params: "},
		{[]string{cmdScout, scoutRemote, "{}"}, "snry-mwp: scout params must include \"op\"\n\n"},
		{[]string{cmdScout, scoutRemote, `{"op":"list"}`}, "snry-mwp: scout params must include \"target\"\n\n"},
		{[]string{cmdScout, scoutKube, "{}"}, "snry-mwp: scout params must include \"target\"\n\n"},
	}
	for _, c := range cases {
		got := runBin(t, bin, "", c.args...)
		if got.Code != exitUsage || got.Stdout != "" || !strings.HasPrefix(got.Stderr, c.want) || !strings.HasSuffix(got.Stderr, usageText) {
			t.Errorf("snry-mwp %v = %+v, want exit %d, no stdout and stderr starting with %q and ending with the usage", c.args, got, exitUsage, c.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	golden, err := os.ReadFile(goldenDescribe)
	must(t, err)
	bin := build(t)
	empty := t.TempDir()
	for name, args := range map[string][]string{
		"without args":            {cmdDescribe},
		"with an empty agent dir": {cmdDescribe, flagAgentDir, empty},
	} {
		got := runBin(t, bin, "", args...)
		if got.Code != exitOK || got.Stderr != "" {
			t.Fatalf("snry-mwp %s = %+v, want exit %d and no stderr", name, got, exitOK)
		}
		if got.Stdout != string(golden) {
			t.Fatalf("snry-mwp describe %s = %q, want the golden file %s", name, got.Stdout, goldenDescribe)
		}
	}
	var desc engine.Description
	if err := json.Unmarshal(golden, &desc); err != nil {
		t.Fatalf("golden describe is not json: %v", err)
	}
	want := engine.Describe(modelconfig.Config{})
	if !reflect.DeepEqual(desc, want) || !strings.HasSuffix(string(golden), "}\n") {
		t.Fatalf("describe = %s, want %+v and one trailing newline", golden, want)
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	must(t, encoder.Encode(want))
	if string(golden) != buf.String() {
		t.Fatalf("describe = %q, want %q", golden, buf.String())
	}
}

func TestDescribeAgentDir(t *testing.T) {
	bin := build(t)
	dir := t.TempDir()
	path := filepath.Join(dir, modelconfig.FileName)
	must(t, os.WriteFile(path, []byte(`{"scouts":["zz"]}`), 0o600))
	got := runBin(t, bin, "", cmdDescribe, flagAgentDir, dir)
	if got.Code != exitFail || got.Stdout != "" || got.Stderr != "mwp-models.json: scouts: \"zz\": must be provider/id with both parts non-empty\n" {
		t.Fatalf("describe with an invalid file = %+v, want exit %d, no stdout and the reason on stderr", got, exitFail)
	}
	must(t, os.WriteFile(path, []byte(`{"scouts":["zai/custom-flash"],"antigravity":["gemini-x"],"reviewer":["prov/custom-reviewer"]}`), 0o600))
	got = runBin(t, bin, "", cmdDescribe, flagAgentDir, dir)
	if got.Code != exitOK || got.Stderr != "" || !strings.HasSuffix(got.Stdout, "}\n") {
		t.Fatalf("describe with a custom file = %+v", got)
	}
	for _, want := range []string{`"model":{"type":"string","minLength":1,"maxLength":200,"description":`, "zai/custom-flash first, then the other preferred scouts", "the first listed review preference (Antigravity gemini-x; reviewer prov/custom-reviewer)", "Models come from what Pi and the agy CLI list"} {
		if !strings.Contains(got.Stdout, want) {
			t.Fatalf("describe with a custom file lacks %q: %s", want, got.Stdout)
		}
	}
	if strings.Contains(got.Stdout, `"zz"`) {
		t.Fatalf("describe with a custom file must not carry a stale or invalid entry: %s", got.Stdout)
	}
	if plain := runBin(t, bin, dir, cmdDescribe); plain.Code != exitOK || strings.Contains(plain.Stdout, `"zz"`) {
		t.Fatalf("describe without --agent-dir must ignore the current directory: %+v", plain)
	}
}

func TestServeInitAndDescribe(t *testing.T) {
	p := startServe(t, build(t))
	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()
	init := rpctest.Call[rpc.InitResult](t, p.conn, ctx, rpc.MethodInit, rpc.InitParams{AgentDir: t.TempDir()})
	if init.Protocol != rpc.Protocol || init.Version != version {
		t.Fatalf("init = %+v", init)
	}
	desc := rpctest.Call[engine.Description](t, p.conn, ctx, rpc.MethodDescribe, nil)
	if len(desc.Tools) != 5 || len(desc.Commands) != 8 {
		t.Fatalf("describe listed %d tools and %d commands", len(desc.Tools), len(desc.Commands))
	}
	for _, tool := range desc.Tools {
		if tool.Name == "" || len(tool.Parameters) == 0 {
			t.Fatalf("tool spec = %+v", tool)
		}
	}
	for _, command := range desc.Commands {
		if command.Name == "" || command.Description == "" {
			t.Fatalf("command spec = %+v", command)
		}
	}
	if err := p.finish(); err != nil {
		t.Fatalf("serve: %v\n%s", err, p.stderr.String())
	}
	if p.stderr.Len() != 0 {
		t.Fatalf("serve wrote to stderr: %s", p.stderr.String())
	}
}

func TestServeAnswersInitPipedBeforeEOF(t *testing.T) {
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": rpc.MethodInit, "params": rpc.InitParams{AgentDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := binCmd(build(t), "", cmdServe)
	cmd.Stdin = bytes.NewReader(append(line, '\n'))
	got := runProc(t, cmd)
	want := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocol\":%d,\"version\":%q}}\n", rpc.Protocol, version)
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("snry-mwp serve = %+v, want exit %d, stdout %q and no stderr", got, exitOK, want)
	}
}

func TestServeStopsCleanlyOnSIGTERM(t *testing.T) {
	p := startServe(t, build(t))
	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()
	rpctest.Call[rpc.InitResult](t, p.conn, ctx, rpc.MethodInit, rpc.InitParams{AgentDir: t.TempDir()})
	must(t, p.cmd.Process.Signal(syscall.SIGTERM))
	if err := p.wait(); err != nil {
		t.Fatalf("serve did not exit cleanly on SIGTERM: %v\n%s", err, p.stderr.String())
	}
	if p.stderr.Len() != 0 {
		t.Fatalf("serve wrote to stderr: %s", p.stderr.String())
	}
}

func TestScout(t *testing.T) {
	bin := build(t)
	repo := initRepo(t)
	skillRoot := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(skillRoot, "golang"), 0o700))
	must(t, os.WriteFile(filepath.Join(skillRoot, "golang", "SKILL.md"), []byte("---\nname: golang\ndescription: Go style\n---\nbody"), 0o600))
	t.Setenv("SNRY_MWP_SKILL_ROOTS", skillRoot)
	t.Setenv("SNRY_MWP_SKILLS", "")
	t.Setenv("SNRY_MWP_AGENT_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cases := []struct {
		name string
		dir  string
		args []string
		want output
	}{
		{"files", repo, []string{cmdScout, scoutFiles, `{"query":""}`}, output{Stdout: "main.go\n"}},
		{"files filtered", repo, []string{cmdScout, scoutFiles, `{"query":"ain.g"}`}, output{Stdout: "main.go\n"}},
		{"files unmatched", repo, []string{cmdScout, scoutFiles, `{"query":"zilch"}`}, output{Stdout: worker.NoMatchingPaths + "\n"}},
		{"files outside a repository", t.TempDir(), []string{cmdScout, scoutFiles, `{"query":""}`}, output{Stderr: worker.ErrScoutListPaths + "\n", Code: exitFail}},
		{"search", repo, []string{cmdScout, scoutSearch, `{"query":"Println"}`}, output{Stdout: "main.go:6:\tfmt.Println(\"hi\")\n"}},
		{"search scoped", repo, []string{cmdScout, scoutSearch, `{"query":"fmt","path":"main.go"}`}, output{Stdout: "main.go:3:import \"fmt\"\nmain.go:6:\tfmt.Println(\"hi\")\n"}},
		{"search unmatched", repo, []string{cmdScout, scoutSearch, `{"query":"zilch"}`}, output{Stdout: worker.NoMatchingLines + "\n"}},
		{"search escaping scope", repo, []string{cmdScout, scoutSearch, `{"query":"fmt","path":"../x"}`}, output{Stderr: worker.ErrScoutScope + "\n", Code: exitFail}},
		{"read", repo, []string{cmdScout, scoutRead, `{"path":"main.go","line":6,"limit":1}`}, output{Stdout: "main.go:6: \tfmt.Println(\"hi\")\n"}},
		{"read line defaults to 1", repo, []string{cmdScout, scoutRead, `{"path":"main.go","limit":2}`}, output{Stdout: "main.go:1: package main\nmain.go:2: \n"}},
		{"read past the end", repo, []string{cmdScout, scoutRead, `{"path":"main.go","line":99}`}, output{Stdout: worker.NoLinesInRange + "\n"}},
		{"read uncommitted", repo, []string{cmdScout, scoutRead, `{"path":"extra.go"}`}, output{Stderr: worker.ErrScoutReadFile + "\n", Code: exitFail}},
		{"read private path", repo, []string{cmdScout, scoutRead, `{"path":".git/config"}`}, output{Stderr: worker.ErrScoutReadPath + "\n", Code: exitFail}},
		{"skill", repo, []string{cmdScout, scoutSkill, `{"name":"golang"}`}, output{Stdout: "golang/SKILL.md:1: ---\ngolang/SKILL.md:2: name: golang\ngolang/SKILL.md:3: description: Go style\ngolang/SKILL.md:4: ---\ngolang/SKILL.md:5: body\n"}},
		{"skill unknown", repo, []string{cmdScout, scoutSkill, `{"name":"nope"}`}, output{Stderr: worker.ErrScoutSkillName + "\n", Code: exitFail}},
		{"remote without targets", repo, []string{cmdScout, scoutRemote, `{"op":"targets"}`}, output{Stderr: worker.ErrNoTargetsText + "\n", Code: exitFail}},
	}
	for _, c := range cases {
		if got := runBin(t, bin, c.dir, c.args...); got != c.want {
			t.Errorf("%s: snry-mwp %v = %+v, want %+v", c.name, c.args[1:], got, c.want)
		}
	}
}

func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "snry-mwp")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func binCmd(bin, dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	return cmd
}

func runProc(t *testing.T, cmd *exec.Cmd) output {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	code := exitOK
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("snry-mwp %v: %v", cmd.Args[1:], err)
		}
		code = exitErr.ExitCode()
	}
	return output{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}
}

func runBin(t *testing.T, bin, dir string, args ...string) output {
	t.Helper()
	return runProc(t, binCmd(bin, dir, args...))
}

func startServe(t *testing.T, bin string) *serveProc {
	t.Helper()
	inRead, inWrite, err := os.Pipe()
	must(t, err)
	outRead, outWrite, err := os.Pipe()
	must(t, err)
	p := &serveProc{
		cmd:      exec.Command(bin, cmdServe),
		stdin:    inWrite,
		stdout:   outRead,
		served:   make(chan error, 1),
		readDone: make(chan struct{}),
	}
	p.cmd.Stdin = inRead
	p.cmd.Stdout = outWrite
	p.cmd.Stderr = &p.stderr
	must(t, p.cmd.Start())
	must(t, inRead.Close())
	must(t, outWrite.Close())
	p.conn = rpc.NewConn(outRead, inWrite)
	go func() {
		p.served <- p.conn.Serve(context.Background())
		close(p.readDone)
	}()
	t.Cleanup(p.stop)
	return p
}

func (p *serveProc) finish() error {
	_ = p.stdin.Close()
	return p.wait()
}

func (p *serveProc) wait() error {
	select {
	case <-p.readDone:
	case <-time.After(killWait):
		_ = p.cmd.Process.Kill()
		<-p.readDone
	}
	return p.cmd.Wait()
}

func (p *serveProc) stop() {
	p.conn.Close()
	_ = p.stdin.Close()
	if p.cmd.ProcessState == nil {
		_ = p.wait()
	}
	_ = p.stdout.Close()
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	must(t, os.WriteFile(filepath.Join(repo, "main.go"), []byte(mainGo), 0o600))
	git(t, repo, "add", "main.go")
	git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init")
	must(t, os.WriteFile(filepath.Join(repo, "extra.go"), []byte("package extra\n"), 0o600))
	return repo
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
