package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

const (
	agyReadme = "# snry-mwp for the agy CLI\n"
	agyRules  = "---\ntrigger: always_on\n---\n\n# MWP workflow routing\n"
	agyEcho   = "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$SNRY_MWP_AGY_DIR\" \"$1\" \"$2\"\n"
)

var agyBundleFiles = []string{"README.md", "rules/mwp.md", "plugin.json", "mcp_config.json", "hooks.json"}

type agyFixture struct {
	fixture
	state string
	found map[string]bool
}

func newAgyFixture(t *testing.T) agyFixture {
	t.Helper()
	f := agyFixture{fixture: newFixture(t), state: filepath.Join(t.TempDir(), "state"), found: map[string]bool{}}
	f.assets["adapters/agy/README.md"] = &fstest.MapFile{Data: []byte(agyReadme)}
	f.assets["adapters/agy/rules/mwp.md"] = &fstest.MapFile{Data: []byte(agyRules)}
	f.env.Getenv = func(key string) string {
		if key == agyhost.StateDirEnv {
			return f.state
		}
		return ""
	}
	f.env.LookPath = func(name string) (string, error) {
		if f.found[name] {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
	return f
}

func (f agyFixture) bundle() string {
	return filepath.Join(f.prefix, "adapters", "agy")
}

func (f agyFixture) link() string {
	return PluginLink(f.agent)
}

func (f agyFixture) stateContracts() []string {
	var paths []string
	for _, name := range f.contracts() {
		paths = append(paths, filepath.Join(f.state, strings.TrimPrefix(name, f.agent+"/")))
	}
	return paths
}

func (f agyFixture) bundleFiles() []string {
	var paths []string
	for _, name := range agyBundleFiles {
		paths = append(paths, filepath.Join(f.bundle(), name))
	}
	return paths
}

func (f agyFixture) wantFiles() []string {
	return append(append([]string{f.bin()}, f.bundleFiles()...), f.stateContracts()...)
}

func (f agyFixture) wantPaths() []string {
	return append(append(append([]string{f.bin()}, f.bundleFiles()...), f.link()), f.stateContracts()...)
}

func TestAgyResolveHonoursTheEnvironmentBeforeTheHomeDefault(t *testing.T) {
	f := newAgyFixture(t)
	env := f.env
	env.AgentDir = ""
	rec, err := Agy{}.Resolve(env)
	if err != nil || rec.AgentDir != filepath.Join(f.home, ".gemini", "config") || rec.StateDir != f.state {
		t.Fatalf("Resolve = %+v, %v, want the agy config dir under the home and %s", rec, err, f.state)
	}
	env.Getenv = func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return filepath.Join(f.root, "xdg")
		}
		return ""
	}
	rec, err = Agy{}.Resolve(env)
	if err != nil || rec.StateDir != filepath.Join(f.root, "xdg", "snry-mwp", "agy") {
		t.Fatalf("Resolve with XDG_CONFIG_HOME = %+v, %v", rec, err)
	}
	env.Getenv = func(string) string { return "" }
	rec, err = Agy{}.Resolve(env)
	if err != nil || rec.StateDir != filepath.Join(f.home, ".config", "snry-mwp", "agy") {
		t.Fatalf("Resolve with a home = %+v, %v", rec, err)
	}
	env.Home = ""
	if _, err = (Agy{}).Resolve(env); !errors.Is(err, ErrNoAgentDir) {
		t.Fatalf("Resolve without a home = %v, want %v", err, ErrNoAgentDir)
	}
	env.AgentDir = f.agent
	rec, err = Agy{}.Resolve(env)
	if err != nil || rec.AgentDir != f.agent || rec.StateDir != "" {
		t.Fatalf("Resolve with an explicit agent dir but no state dir = %+v, %v", rec, err)
	}
	if _, err := (Agy{}).Plan(env, Options{}, rec); !errors.Is(err, agyhost.ErrNoStateDir) {
		t.Fatalf("Plan without a state dir = %v, want %v", err, agyhost.ErrNoStateDir)
	}
	if _, err := Install(Agy{}, env, Options{}); !errors.Is(err, agyhost.ErrNoStateDir) {
		t.Fatalf("Install without a state dir = %v, want %v", err, agyhost.ErrNoStateDir)
	}
	assertMissing(t, f.prefix)
}

func TestAgyInstallCreatesThePluginTheLinkAndTheContracts(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newAgyFixture(t)
	res, err := Install(Agy{}, f.env, Options{WriteModels: true})
	must(t, err)
	if res.Target != "agy" || !slices.Equal(linePaths(res), append(f.wantPaths(), filepath.Join(f.state, modelconfig.FileName))) {
		t.Fatalf("install result = %+v, want the paths %s", res, strings.Join(f.wantPaths(), " "))
	}
	got := actions(res)
	for _, line := range res.Lines {
		switch {
		case line.Path == f.link():
			if line.Action != ActionLink || line.Target != f.bundle() {
				t.Errorf("link line = %+v", line)
			}
		case line.Path == filepath.Join(f.state, modelconfig.FileName):
			if line.Action != ActionInstall {
				t.Errorf("models line = %+v", line)
			}
		case strings.Contains(line.Path, " ") || line.Target != "" || line.Action != ActionInstall:
			t.Errorf("file line = %+v", line)
		}
	}
	if got[f.bin()] != ActionInstall {
		t.Errorf("the binary = %s", got[f.bin()])
	}
	assertFile(t, filepath.Join(f.bundle(), "README.md"), agyReadme, 0o644)
	assertFile(t, filepath.Join(f.bundle(), "rules", "mwp.md"), agyRules, 0o644)
	for _, rel := range []string{"CONTEXT.md", "stages/01_research/CONTEXT.md", "workers/review.md"} {
		if path := filepath.Join(f.state, "workflows", "mwp", rel); got[path] != ActionInstall {
			t.Errorf("contract %s = %s, want %s", path, got[path], ActionInstall)
		}
	}
	assertMissing(t, filepath.Join(f.agent, "workflows"))
	if readlink(t, f.link()) != f.bundle() {
		t.Fatalf("link = %s, want %s", readlink(t, f.link()), f.bundle())
	}
	assertAgyPluginFiles(t, f)
	m, err := LoadManifest(f.prefix)
	must(t, err)
	rec := m.Targets["agy"]
	if m.Version != "test" || rec.AgentDir != f.agent || rec.StateDir != f.state || len(m.Targets) != 1 {
		t.Fatalf("manifest = %+v, want only agy in %s with state dir %s", m, f.agent, f.state)
	}
	if !slices.Equal(rec.Files, f.wantFiles()) {
		t.Errorf("recorded files = %s, want %s", strings.Join(rec.Files, " "), strings.Join(f.wantFiles(), " "))
	}
	if !slices.Equal(rec.Links, []Link{{Path: f.link(), Target: f.bundle()}}) {
		t.Errorf("recorded links = %+v", rec.Links)
	}
	for _, dir := range []string{filepath.Dir(f.link()), filepath.Join(f.state, "workflows", "mwp", "stages", "01_research")} {
		if !slices.Contains(rec.Dirs, dir) {
			t.Errorf("recorded dirs lack %s: %s", dir, strings.Join(rec.Dirs, " "))
		}
	}
	for _, dir := range []string{f.state, f.agent, f.root, f.home} {
		if slices.Contains(rec.Dirs, dir) {
			t.Errorf("the state dir, the agent dir and anything above the prefix must not be recorded: %s", strings.Join(rec.Dirs, " "))
		}
	}
	if res.Record.AgentDir != f.agent || res.Record.StateDir != f.state || !slices.Equal(res.Record.Files, rec.Files) {
		t.Errorf("result record = %+v, want the saved record", res.Record)
	}
	cfg, err := modelconfig.Load(f.state, nil)
	must(t, err)
	if !reflect.DeepEqual(cfg, modelconfig.Default()) {
		t.Fatalf("the seeded models file must load the defaults: %+v", cfg)
	}
	second, err := Install(Agy{}, f.env, Options{WriteModels: true})
	must(t, err)
	if !slices.Equal(linePaths(second), linePaths(res)) {
		t.Fatalf("second install = %s, want the paths of the first: %s", strings.Join(linePaths(second), " "), strings.Join(linePaths(res), " "))
	}
	for _, line := range second.Lines {
		if line.Action != ActionKeep {
			t.Errorf("second install line = %+v, want %s", line, ActionKeep)
		}
	}
	f.env.Version = "next"
	third, err := Install(Agy{}, f.env, Options{})
	must(t, err)
	if got := actions(third); got[filepath.Join(f.bundle(), "plugin.json")] != ActionInstall || got[filepath.Join(f.bundle(), "hooks.json")] != ActionKeep {
		t.Errorf("a new version = %s for plugin.json (want %s) and %s for hooks.json (want %s)", got[filepath.Join(f.bundle(), "plugin.json")], ActionInstall, got[filepath.Join(f.bundle(), "hooks.json")], ActionKeep)
	}
	data, err := os.ReadFile(filepath.Join(f.bundle(), "plugin.json"))
	must(t, err)
	if !strings.Contains(string(data), `"version": "next"`) {
		t.Errorf("plugin.json after the upgrade = %s", data)
	}
}

func assertAgyPluginFiles(t *testing.T, f agyFixture) {
	t.Helper()
	var manifest pluginManifest
	assertJSONFile(t, filepath.Join(f.bundle(), agyManifestName), &manifest)
	want := pluginManifest{Name: "snry-mwp", DisplayName: "snry MWP", Version: "test", Description: agyDescription}
	if manifest != want {
		t.Errorf("plugin.json = %+v, want %+v", manifest, want)
	}
	var config mcpConfig
	assertJSONFile(t, filepath.Join(f.bundle(), agyMCPName), &config)
	wantServer := mcpConfig{MCPServers: map[string]mcpServer{"mwp": {Command: f.bin(), Args: []string{"mcp"}, Env: map[string]string{agyhost.StateDirEnv: f.state}, TimeoutSeconds: 3000}}}
	if !reflect.DeepEqual(config, wantServer) {
		t.Errorf("mcp_config.json = %+v, want %+v", config, wantServer)
	}
	hooks := map[string]pluginHooks{}
	assertJSONFile(t, filepath.Join(f.bundle(), agyHooksName), &hooks)
	hook := func(event string) hookCommand {
		return hookCommand{Type: "command", Command: "env " + agyhost.StateDirEnv + "=" + f.state + " " + f.bin() + " hook " + event, Timeout: 30}
	}
	wantHooks := map[string]pluginHooks{"snry-mwp": {
		PreToolUse:   []hookMatchers{{Matcher: ".*", Hooks: []hookCommand{hook("pre-tool-use")}}},
		SessionStart: []hookCommand{hook("session-start")},
		Stop:         []hookCommand{hook("stop")},
	}}
	if !reflect.DeepEqual(hooks, wantHooks) {
		t.Errorf("hooks.json = %+v, want %+v", hooks, wantHooks)
	}
	raw := map[string]map[string]json.RawMessage{}
	assertJSONFile(t, filepath.Join(f.bundle(), agyHooksName), &raw)
	var groups []map[string]json.RawMessage
	must(t, json.Unmarshal(raw["snry-mwp"]["PreToolUse"], &groups))
	if len(groups) != 1 || string(groups[0]["matcher"]) != `".*"` || string(groups[0]["hooks"]) == "" {
		t.Errorf("hooks.json PreToolUse = %+v, want one matcher group with a .* matcher and hooks", groups)
	}
	for _, event := range []string{"SessionStart", "Stop"} {
		var handlers []map[string]json.RawMessage
		must(t, json.Unmarshal(raw["snry-mwp"][event], &handlers))
		if len(handlers) != 1 {
			t.Fatalf("hooks.json %s = %d handlers, want 1", event, len(handlers))
		}
		for _, key := range []string{"matcher", "hooks"} {
			if _, ok := handlers[0][key]; ok {
				t.Errorf("hooks.json %s must be a flat list of handlers but carries %q: %s", event, key, handlers[0])
			}
		}
		if _, ok := handlers[0]["command"]; !ok {
			t.Errorf("hooks.json %s handler lacks a command: %s", event, handlers[0])
		}
	}
}

func assertJSONFile(t *testing.T, path string, value any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("read %s: %v", path, err)
		return
	}
	if !json.Valid(data) || !strings.HasSuffix(string(data), "}\n") || !strings.Contains(string(data), "\t") {
		t.Errorf("%s = %q, want indented JSON with one trailing newline", path, data)
	}
	must(t, json.Unmarshal(data, value))
}

func TestAgyPlanEmbedsTheBinaryPathBeforeAnythingIsWritten(t *testing.T) {
	f := newAgyFixture(t)
	rec, err := Agy{}.Resolve(f.env)
	must(t, err)
	ops, err := Agy{}.Plan(f.env, Options{DryRun: true}, rec)
	must(t, err)
	want := append([]string{f.bin()}, filepath.Join(f.bundle(), agyBundleFiles[0]))
	want = append(want, filepath.Join(f.bundle(), agyBundleFiles[1]), filepath.Join(f.bundle(), agyBundleFiles[2]), filepath.Join(f.bundle(), agyBundleFiles[3]), filepath.Join(f.bundle(), agyBundleFiles[4]), f.link())
	want = append(want, f.stateContracts()...)
	var paths []string
	for _, op := range ops {
		paths = append(paths, op.Path)
		if op.Asset == "" && op.Kind == OpFile && filepath.Base(op.Path) != agyManifestName {
			if !strings.Contains(string(op.Data), f.bin()) {
				t.Errorf("%s does not name the binary: %s", op.Path, op.Data)
			}
			if !strings.Contains(string(op.Data), f.state) {
				t.Errorf("%s does not name the state dir: %s", op.Path, op.Data)
			}
		}
	}
	if !slices.Equal(paths, want) {
		t.Fatalf("plan = %s, want %s", strings.Join(paths, " "), strings.Join(want, " "))
	}
	res, err := Install(Agy{}, f.env, Options{DryRun: true, WriteModels: true})
	must(t, err)
	if !slices.Equal(linePaths(res), append(slices.Clone(want), filepath.Join(f.state, modelconfig.FileName))) {
		t.Fatalf("dry-run paths = %s", strings.Join(linePaths(res), " "))
	}
	assertMissing(t, f.prefix)
	assertMissing(t, f.agent)
	assertMissing(t, f.state)
}

func TestAgyHookCommandsRunThroughTheShellWithTheStateDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook commands run through a POSIX shell")
	}
	f := newAgyFixture(t)
	prefix := filepath.Join(f.root, "pre fix'x")
	f.env.Prefix = prefix
	f.state = filepath.Join(f.root, "state dir")
	f.env.Getenv = func(key string) string {
		if key == agyhost.StateDirEnv {
			return f.state
		}
		return ""
	}
	must(t, os.WriteFile(f.exe, []byte(agyEcho), 0o755))
	_, err := Install(Agy{}, f.env, Options{})
	must(t, err)
	var hooks map[string]pluginHooks
	assertJSONFile(t, filepath.Join(prefix, "adapters", "agy", agyHooksName), &hooks)
	bin := filepath.Join(prefix, "bin", "snry-mwp")
	plugin := hooks["snry-mwp"]
	if len(plugin.PreToolUse) != 1 || len(plugin.PreToolUse[0].Hooks) != 1 || len(plugin.SessionStart) != 1 || len(plugin.Stop) != 1 {
		t.Fatalf("hooks.json = %+v, want one handler per event", plugin)
	}
	for _, c := range []struct {
		event   string
		args    string
		command string
	}{
		{"PreToolUse", "pre-tool-use", plugin.PreToolUse[0].Hooks[0].Command},
		{"SessionStart", "session-start", plugin.SessionStart[0].Command},
		{"Stop", "stop", plugin.Stop[0].Command},
	} {
		want := "env 'SNRY_MWP_AGY_DIR=" + f.state + "' '" + strings.ReplaceAll(bin, "'", `'\''`) + "' hook " + c.args
		if c.command != want {
			t.Errorf("%s = %q, want the command %q", c.event, c.command, want)
			continue
		}
		cmd := exec.Command("sh", "-c", c.command)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		cmd.Dir = filepath.Join(prefix, "adapters", "agy")
		out, err := cmd.CombinedOutput()
		wantOut := f.state + "|hook|" + c.args + "\n"
		if err != nil || string(out) != wantOut {
			t.Errorf("sh -c %q in the plugin dir = %q, %v, want %q", c.command, out, err, wantOut)
		}
	}
	var config mcpConfig
	assertJSONFile(t, filepath.Join(prefix, "adapters", "agy", agyMCPName), &config)
	if server := config.MCPServers["mwp"]; server.Command != bin {
		t.Errorf("mcp_config.json command = %q, want %q", server.Command, bin)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"/plain/path-1.0":       "/plain/path-1.0",
		"SNRY_MWP_AGY_DIR=/a b": "'SNRY_MWP_AGY_DIR=/a b'",
		"/it's/here":            "'/it'\\''s/here'",
		"":                      "''",
		"$HOME/x;y":             "'$HOME/x;y'",
		"\"quoted\"":            "'\"quoted\"'",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAgyUninstallRemovesWhatInstallRecorded(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newAgyFixture(t)
	keep := filepath.Join(f.state, "workflows", "mwp", "runs", "run-x", "keep")
	session := filepath.Join(f.state, "sessions", "abc.json")
	writeFile(t, keep, "keep\n")
	writeFile(t, session, "{}\n")
	_, err := Install(Agy{}, f.env, Options{WriteModels: true})
	must(t, err)
	res, err := Uninstall(Agy{}, f.env, Options{})
	must(t, err)
	got := actions(res)
	for _, path := range f.wantFiles() {
		assertMissing(t, path)
		if got[path] != ActionUninstall {
			t.Errorf("%s = %s, want %s", path, got[path], ActionUninstall)
		}
	}
	if got[f.link()] != ActionUnlink || got[ManifestPath(f.prefix)] != ActionUninstall || got[f.prefix] != ActionPrune {
		t.Errorf("link, manifest and prefix actions = %s, %s, %s", got[f.link()], got[ManifestPath(f.prefix)], got[f.prefix])
	}
	assertMissing(t, f.prefix)
	assertMissing(t, f.link())
	assertMissing(t, filepath.Dir(f.link()))
	assertMissing(t, filepath.Join(f.state, "workflows", "mwp", "stages"))
	assertMissing(t, filepath.Join(f.state, "workflows", "mwp", "workers"))
	assertFile(t, keep, "keep\n", 0o600)
	assertFile(t, session, "{}\n", 0o600)
	models, err := os.ReadFile(filepath.Join(f.state, modelconfig.FileName))
	must(t, err)
	if string(models) == "" || got[filepath.Join(f.state, modelconfig.FileName)] != "" {
		t.Errorf("the seeded models file must stay without an action: %q", models)
	}
	for _, dir := range []string{f.agent, f.state, filepath.Join(f.state, "workflows"), filepath.Join(f.state, "workflows", "mwp"), filepath.Join(f.state, "sessions")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("%s must survive: %v", dir, err)
		}
	}
	again, err := Uninstall(Agy{}, f.env, Options{})
	must(t, err)
	if len(again.Lines) != 0 {
		t.Errorf("a second uninstall = %+v, want no actions", again.Lines)
	}
	assertFile(t, keep, "keep\n", 0o600)
}

func TestAgyUninstallKeepsTheStateDirWithoutAManifestAndDriesRun(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newAgyFixture(t)
	_, err := Install(Agy{}, f.env, Options{WriteModels: true})
	must(t, err)
	before := snapshot(t, f.root)
	dry, err := Uninstall(Agy{}, f.env, Options{DryRun: true})
	must(t, err)
	if got := actions(dry); got[f.link()] != ActionUnlink || got[f.prefix] != ActionPrune || got[f.bin()] != ActionUninstall || got[filepath.Join(f.state, "workflows", "mwp", "CONTEXT.md")] != ActionUninstall {
		t.Errorf("dry-run uninstall actions = %v, want the link unlinked, the binary and the contracts uninstalled and the prefix pruned", got)
	}
	if !reflect.DeepEqual(before, snapshot(t, f.root)) {
		t.Fatal("a dry-run uninstall changed the filesystem")
	}
	must(t, os.Remove(ManifestPath(f.prefix)))
	res, err := Uninstall(Agy{}, f.env, Options{})
	must(t, err)
	assertMissing(t, f.prefix)
	assertMissing(t, f.link())
	assertMissing(t, filepath.Join(f.state, "workflows", "mwp", "stages", "01_research", "CONTEXT.md"))
	if info, err := os.Stat(filepath.Join(f.state, "workflows", "mwp", "stages")); err != nil || !info.IsDir() {
		t.Errorf("without a record no state directory is known to be ours, so the empty stage directory stays: %v", err)
	}
	got := actions(res)
	for _, path := range f.wantFiles() {
		if got[path] != ActionUninstall {
			t.Errorf("%s = %s, want %s", path, got[path], ActionUninstall)
		}
	}
	if got[f.link()] != ActionUnlink || got[f.prefix] != ActionPrune {
		t.Errorf("link and prefix actions = %s, %s, want %s and %s", got[f.link()], got[f.prefix], ActionUnlink, ActionPrune)
	}
}

func TestAgyInstallLinkConflicts(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newAgyFixture(t)
	elsewhere := filepath.Join(f.root, "elsewhere")
	writeFile(t, filepath.Join(elsewhere, "plugin.json"), "other\n")
	must(t, os.MkdirAll(filepath.Dir(f.link()), 0o755))
	must(t, os.Symlink(elsewhere, f.link()))
	if _, err := Install(Agy{}, f.env, Options{}); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), f.link()) {
		t.Fatalf("install over a foreign link = %v, want %v naming %s", err, ErrConflict, f.link())
	}
	assertMissing(t, f.bin())
	assertMissing(t, f.state)
	res, err := Install(Agy{}, f.env, Options{Force: true})
	must(t, err)
	if got := actions(res); got[f.link()] != ActionRelink {
		t.Errorf("install --force: link = %s, want %s", got[f.link()], ActionRelink)
	}
	if readlink(t, f.link()) != f.bundle() {
		t.Errorf("link = %s, want %s", readlink(t, f.link()), f.bundle())
	}
}

func TestAgyHints(t *testing.T) {
	f := newAgyFixture(t)
	rec, err := Agy{}.Resolve(f.env)
	must(t, err)
	piDir := filepath.Join(f.home, ".pi", "agent")
	scout := filepath.Join(piDir, scoutExtension)
	if hints := (Agy{}).Hints(f.env, rec); !slices.Equal(hints, []string{HintNoAgy, HintNoPi}) {
		t.Fatalf("hints without agy or pi = %q", hints)
	}
	f.found["agy"] = true
	wantValidate := fmt.Sprintf(HintValidateFmt, f.bundle())
	if hints := (Agy{}).Hints(f.env, rec); !slices.Equal(hints, []string{wantValidate, HintNoPi}) {
		t.Fatalf("hints with agy but no pi = %q", hints)
	}
	f.found["pi"] = true
	wantScout := fmt.Sprintf(HintNoScoutFmt, scout)
	if hints := (Agy{}).Hints(f.env, rec); !slices.Equal(hints, []string{wantValidate, wantScout}) {
		t.Fatalf("hints with agy and pi but no scout = %q", hints)
	}
	writeFile(t, scout, "scout\n")
	if hints := (Agy{}).Hints(f.env, rec); !slices.Equal(hints, []string{wantValidate}) {
		t.Fatalf("hints with everything present = %q", hints)
	}
	custom := filepath.Join(f.root, "custom-pi")
	f.env.Getenv = func(key string) string {
		switch key {
		case agyhost.StateDirEnv:
			return f.state
		case "PI_CODING_AGENT_DIR":
			return custom
		}
		return ""
	}
	writeFile(t, filepath.Join(custom, scoutExtension), "scout\n")
	if hints := (Agy{}).Hints(f.env, rec); !slices.Equal(hints, []string{wantValidate}) {
		t.Fatalf("hints must honour PI_CODING_AGENT_DIR: %q", hints)
	}
	fakeBin := t.TempDir()
	writeFile(t, filepath.Join(fakeBin, "agy"), "#!/bin/sh\nexit 0\n")
	must(t, os.Chmod(filepath.Join(fakeBin, "agy"), 0o755))
	t.Setenv("PATH", fakeBin)
	env := f.env
	env.LookPath = nil
	env.Prefix = "/nowhere"
	if hints := (Agy{}).Hints(env, rec); !slices.Equal(hints, []string{fmt.Sprintf(HintValidateFmt, filepath.Join("/nowhere", "adapters", "agy")), HintNoPi}) {
		t.Fatalf("hints without an injected look path = %q, want agy found through PATH and pi missing", hints)
	}
}
