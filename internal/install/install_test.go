package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

const (
	fakeExe      = "#!/bin/sh\necho snry-mwp\n"
	customModels = `{"scouts":[{"alias":"zz","model":"zai/custom-flash"}]}`
)

var assetBodies = map[string]string{
	"adapters/pi/index.ts":                        "export { findBinary } from \"./bin.ts\";\n",
	"adapters/pi/scout.ts":                        "scout\n",
	"adapters/pi/bin.ts":                          "bin\n",
	"adapters/pi/package.json":                    "{\"name\":\"snry-mwp-pi\"}\n",
	"workflows/mwp/CONTEXT.md":                    "context\n",
	"workflows/mwp/stages/01_research/CONTEXT.md": "research\n",
	"workflows/mwp/stages/02_design/CONTEXT.md":   "design\n",
	"workflows/mwp/stages/03_plan/CONTEXT.md":     "plan\n",
	"workflows/mwp/stages/04_execute/CONTEXT.md":  "execute\n",
	"workflows/mwp/workers/discover.md":           "discover\n",
	"workflows/mwp/workers/review.md":             "review\n",
}

func testAssets() fstest.MapFS {
	assets := fstest.MapFS{}
	for name, body := range assetBodies {
		assets[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return assets
}

type fixture struct {
	env    Env
	assets fstest.MapFS
	root   string
	prefix string
	agent  string
	home   string
	exe    string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	f := fixture{
		root:   root,
		assets: testAssets(),
		prefix: filepath.Join(root, "prefix"),
		agent:  filepath.Join(root, "agent"),
		home:   filepath.Join(root, "home"),
		exe:    filepath.Join(root, "snry-mwp"),
	}
	must(t, os.MkdirAll(f.home, 0o755))
	must(t, os.WriteFile(f.exe, []byte(fakeExe), 0o755))
	f.env = Env{Home: f.home, AgentDir: f.agent, Prefix: f.prefix, Exe: f.exe, Version: "test", Getenv: func(string) string { return "" }, Assets: f.assets}
	return f
}

func (f fixture) bin() string {
	return filepath.Join(f.prefix, "bin", "snry-mwp")
}

func (f fixture) adapter() string {
	return filepath.Join(f.prefix, "adapters", "pi")
}

func (f fixture) link() string {
	return filepath.Join(f.agent, "extensions", piExtension)
}

func (f fixture) contracts() []string {
	var names []string
	for name := range f.assets {
		if strings.HasPrefix(name, contractsDir+"/") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(f.agent, name))
	}
	return paths
}

func (f fixture) wantFiles() []string {
	files := []string{f.bin()}
	for _, name := range adapterFiles {
		files = append(files, filepath.Join(f.adapter(), name))
	}
	return append(files, f.contracts()...)
}

func (f fixture) wantDirs() []string {
	set := map[string]bool{}
	for _, path := range append(append([]string{f.link()}, f.wantFiles()...), f.contracts()...) {
		root, inclusive := f.prefix, true
		if within(path, f.agent) {
			root, inclusive = f.agent, false
		}
		for dir := filepath.Dir(path); within(dir, root); dir = filepath.Dir(dir) {
			if inclusive || dir != root {
				set[dir] = true
			}
		}
	}
	dirs := make([]string, 0, len(set))
	for dir := range set {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return dirs
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func skipWithoutSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the installer needs symlinks")
	}
}

func assertFile(t *testing.T, path, body string, mode fs.FileMode) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("read %s: %v", path, err)
		return
	}
	if string(data) != body {
		t.Errorf("%s = %q, want %q", path, data, body)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != mode {
		t.Errorf("%s mode = %v, %v, want %v", path, info, err, mode)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists (err = %v)", path, err)
	}
}

func readlink(t *testing.T, path string) string {
	t.Helper()
	target, err := os.Readlink(path)
	must(t, err)
	return target
}

func actions(res Result) map[string]Action {
	got := map[string]Action{}
	for _, line := range res.Lines {
		got[line.Path] = line.Action
	}
	return got
}

func linePaths(res Result) []string {
	var paths []string
	for _, line := range res.Lines {
		paths = append(paths, line.Path)
	}
	return paths
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := info.Mode().String()
		switch {
		case d.IsDir():
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entry += " " + target
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += fmt.Sprintf(" %q", data)
		}
		got[path] = entry
		return nil
	})
	must(t, err)
	return got
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(body), 0o600))
}

func TestInstallCreatesTheBinaryTheAdapterTheLinkAndTheContracts(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	res, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	wantPaths := append([]string{f.bin()}, filepath.Join(f.adapter(), adapterFiles[0]))
	wantPaths = append(wantPaths, filepath.Join(f.adapter(), adapterFiles[1]), filepath.Join(f.adapter(), adapterFiles[2]), filepath.Join(f.adapter(), adapterFiles[3]), f.link())
	wantPaths = append(wantPaths, f.contracts()...)
	if res.Target != "pi" || !slices.Equal(linePaths(res), wantPaths) {
		t.Fatalf("install result = %+v, want the paths %s", res, strings.Join(wantPaths, " "))
	}
	for _, line := range res.Lines {
		want := ActionInstall
		if line.Path == f.link() {
			want = ActionLink
			if line.Target != f.adapter() {
				t.Errorf("link line = %+v", line)
			}
		} else if line.Target != "" {
			t.Errorf("file line = %+v", line)
		}
		if line.Action != want {
			t.Errorf("line = %+v, want %s", line, want)
		}
	}
	assertFile(t, f.bin(), fakeExe, 0o755)
	for name, body := range assetBodies {
		root := f.agent
		if strings.HasPrefix(name, piAdapterDir+"/") {
			root = f.prefix
		}
		assertFile(t, filepath.Join(root, name), body, 0o644)
	}
	if readlink(t, f.link()) != f.adapter() {
		t.Fatalf("link = %s, want %s", readlink(t, f.link()), f.adapter())
	}
	m, err := LoadManifest(f.prefix)
	must(t, err)
	rec := m.Targets["pi"]
	if m.Version != "test" || rec.AgentDir != f.agent {
		t.Fatalf("manifest = %+v", m)
	}
	if !slices.Equal(rec.Files, f.wantFiles()) {
		t.Errorf("recorded files = %s, want %s", strings.Join(rec.Files, " "), strings.Join(f.wantFiles(), " "))
	}
	if !slices.Equal(rec.Links, []Link{{Path: f.link(), Target: f.adapter()}}) {
		t.Errorf("recorded links = %+v", rec.Links)
	}
	if !slices.Equal(rec.Dirs, f.wantDirs()) {
		t.Errorf("recorded dirs = %s, want %s", strings.Join(rec.Dirs, " "), strings.Join(f.wantDirs(), " "))
	}
	if slices.Contains(rec.Dirs, f.agent) || slices.Contains(rec.Dirs, f.root) || slices.Contains(rec.Dirs, f.home) {
		t.Errorf("the agent directory and anything above the prefix must not be recorded: %s", strings.Join(rec.Dirs, " "))
	}
}

func TestInstallIsIdempotentAndPrunesWhatThePlanNoLongerHas(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	first, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	second, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	if !slices.Equal(linePaths(first), linePaths(second)) {
		t.Fatalf("second install = %s, want the paths of the first: %s", strings.Join(linePaths(second), " "), strings.Join(linePaths(first), " "))
	}
	for _, line := range second.Lines {
		if line.Action != ActionKeep {
			t.Errorf("second install line = %+v, want %s", line, ActionKeep)
		}
	}
	stale := filepath.Join(f.agent, "workflows/mwp/stages/02_design/CONTEXT.md")
	delete(f.assets, "workflows/mwp/stages/02_design/CONTEXT.md")
	third, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	assertMissing(t, stale)
	assertMissing(t, filepath.Dir(stale))
	if got := actions(third); got[stale] != ActionPrune || got[filepath.Dir(stale)] != ActionPrune {
		t.Errorf("third install actions = %v, want the stale file and its empty directory pruned", got)
	}
	m, err := LoadManifest(f.prefix)
	must(t, err)
	rec := m.Targets["pi"]
	if slices.Contains(rec.Files, stale) || slices.Contains(rec.Dirs, filepath.Dir(stale)) {
		t.Errorf("the stale paths must leave the manifest: %+v", rec)
	}
	if !slices.Equal(rec.Files, f.wantFiles()) || !slices.Equal(rec.Dirs, f.wantDirs()) {
		t.Errorf("record = %s / %s, want %s / %s", strings.Join(rec.Files, " "), strings.Join(rec.Dirs, " "), strings.Join(f.wantFiles(), " "), strings.Join(f.wantDirs(), " "))
	}
}

func TestInstallAndUninstallLeaveRunsAndTheModelsFileAlone(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	run := filepath.Join(f.agent, "workflows/mwp/runs/run-x/state.json")
	models := filepath.Join(f.agent, modelconfig.FileName)
	writeFile(t, run, "run\n")
	writeFile(t, models, customModels)
	_, err := Install(Pi{}, f.env, Options{WriteModels: true})
	must(t, err)
	res, err := Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	assertFile(t, run, "run\n", 0o600)
	assertFile(t, models, customModels, 0o600)
	if _, err := os.Stat(f.agent); err != nil {
		t.Errorf("the agent directory must stay: %v", err)
	}
	for _, line := range res.Lines {
		if strings.HasPrefix(line.Path, filepath.Dir(run)) || line.Path == models {
			t.Errorf("uninstall touched %s", line.Path)
		}
	}
}

func TestInstallWriteModels(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	path := filepath.Join(f.agent, modelconfig.FileName)
	_, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	assertMissing(t, path)
	res, err := Install(Pi{}, f.env, Options{WriteModels: true})
	must(t, err)
	if got := actions(res)[path]; got != ActionInstall {
		t.Fatalf("the absent models file = %s, want %s", got, ActionInstall)
	}
	cfg, err := modelconfig.Load(f.agent, nil)
	must(t, err)
	if !reflect.DeepEqual(cfg, modelconfig.Default()) {
		t.Fatalf("loaded config = %+v, want the defaults", cfg)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.HasSuffix(string(data), "}\n") || !strings.Contains(string(data), "\t") {
		t.Errorf("models file = %q, %v, want indented JSON with one trailing newline", data, err)
	}
	m, err := LoadManifest(f.prefix)
	must(t, err)
	if slices.Contains(m.Targets["pi"].Files, path) {
		t.Errorf("the models file must not be recorded: %s", strings.Join(m.Targets["pi"].Files, " "))
	}
	res, err = Install(Pi{}, f.env, Options{WriteModels: true})
	must(t, err)
	if got := actions(res)[path]; got != ActionKeep {
		t.Errorf("the seeded models file = %s, want %s", got, ActionKeep)
	}
	must(t, os.Remove(path))
	writeFile(t, path, customModels)
	res, err = Install(Pi{}, f.env, Options{WriteModels: true})
	must(t, err)
	if got := actions(res)[path]; got != ActionKeep {
		t.Errorf("the custom models file = %s, want %s", got, ActionKeep)
	}
	assertFile(t, path, customModels, 0o600)
}

func TestInstallLinkConflicts(t *testing.T) {
	skipWithoutSymlinks(t)
	elsewhere := func(t *testing.T, f fixture) string {
		t.Helper()
		dir := filepath.Join(f.root, "elsewhere")
		writeFile(t, filepath.Join(dir, "index.ts"), "other\n")
		return dir
	}
	plantDir := func(t *testing.T, f fixture, names ...string) {
		t.Helper()
		for _, name := range names {
			if strings.HasSuffix(name, "/") {
				must(t, os.MkdirAll(filepath.Join(f.link(), name), 0o755))
				continue
			}
			writeFile(t, filepath.Join(f.link(), name), "old\n")
		}
	}
	cases := []struct {
		name    string
		force   bool
		plant   func(t *testing.T, f fixture) string
		conflic bool
		hint    bool
		want    Action
	}{
		{"a foreign symlink", false, func(t *testing.T, f fixture) string {
			dir := elsewhere(t, f)
			must(t, os.MkdirAll(filepath.Dir(f.link()), 0o755))
			must(t, os.Symlink(dir, f.link()))
			return dir
		}, true, true, ""},
		{"a foreign symlink with force", true, func(t *testing.T, f fixture) string {
			dir := elsewhere(t, f)
			must(t, os.MkdirAll(filepath.Dir(f.link()), 0o755))
			must(t, os.Symlink(dir, f.link()))
			return dir
		}, false, false, ActionRelink},
		{"a regular file", false, func(t *testing.T, f fixture) string {
			writeFile(t, f.link(), "mine\n")
			return ""
		}, true, true, ""},
		{"a regular file with force", true, func(t *testing.T, f fixture) string {
			writeFile(t, f.link(), "mine\n")
			return ""
		}, false, false, ActionRelink},
		{"a directory holding an unknown file", false, func(t *testing.T, f fixture) string {
			plantDir(t, f, "index.ts", "nope.txt")
			return ""
		}, true, false, ""},
		{"a directory holding an unknown file with force", true, func(t *testing.T, f fixture) string {
			plantDir(t, f, "index.ts", "nope.txt")
			return ""
		}, true, false, ""},
		{"a directory with node_modules with force", true, func(t *testing.T, f fixture) string {
			plantDir(t, f, "index.ts", "node_modules/")
			return ""
		}, true, false, ""},
		{"a directory holding only the adapter files with force", true, func(t *testing.T, f fixture) string {
			plantDir(t, f, adapterFiles...)
			return ""
		}, false, false, ActionRelink},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.plant(t, f)
			res, err := Install(Pi{}, f.env, Options{Force: c.force})
			if c.conflic {
				if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), f.link()) {
					t.Fatalf("install = %v, want %v naming %s", err, ErrConflict, f.link())
				}
				if c.hint != strings.Contains(err.Error(), "--force") {
					t.Errorf("the conflict suggests --force = %v, want %v: %v", !c.hint, c.hint, err)
				}
				assertMissing(t, f.bin())
				assertMissing(t, ManifestPath(f.prefix))
				info, err := os.Lstat(f.link())
				must(t, err)
				if info.Mode()&os.ModeSymlink != 0 {
					if c.name == "a foreign symlink" && readlink(t, f.link()) != filepath.Join(f.root, "elsewhere") {
						t.Errorf("the foreign link was changed: %s", readlink(t, f.link()))
					}
				}
				if data, err := os.ReadFile(filepath.Join(f.link(), "nope.txt")); err == nil && string(data) != "old\n" {
					t.Errorf("the foreign directory was changed: %q", data)
				}
				return
			}
			must(t, err)
			if got := actions(res)[f.link()]; got != c.want {
				t.Errorf("link action = %s, want %s", got, c.want)
			}
			if readlink(t, f.link()) != f.adapter() {
				t.Errorf("link = %s, want %s", readlink(t, f.link()), f.adapter())
			}
		})
	}
}

func TestUninstallRemovesWhatInstallRecorded(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	keep := filepath.Join(f.agent, "workflows/mwp/runs/run-x/keep")
	writeFile(t, keep, "keep\n")
	_, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	res, err := Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	got := actions(res)
	for _, path := range f.wantFiles() {
		assertMissing(t, path)
		if got[path] != ActionUninstall {
			t.Errorf("%s = %s, want %s", path, got[path], ActionUninstall)
		}
	}
	for _, path := range f.contracts() {
		assertMissing(t, path)
	}
	if got[f.link()] != ActionUnlink || got[ManifestPath(f.prefix)] != ActionUninstall {
		t.Errorf("link and manifest actions = %s, %s", got[f.link()], got[ManifestPath(f.prefix)])
	}
	assertMissing(t, f.prefix)
	assertMissing(t, f.link())
	assertMissing(t, filepath.Dir(f.link()))
	assertMissing(t, filepath.Join(f.agent, "workflows/mwp/stages"))
	assertMissing(t, filepath.Join(f.agent, "workflows/mwp/workers"))
	assertFile(t, keep, "keep\n", 0o600)
	for _, dir := range []string{f.agent, filepath.Join(f.agent, "workflows"), filepath.Join(f.agent, "workflows/mwp")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("%s must survive: %v", dir, err)
		}
	}
	again, err := Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	if len(again.Lines) != 0 {
		t.Errorf("a second uninstall = %+v, want no actions", again.Lines)
	}
	assertFile(t, keep, "keep\n", 0o600)
}

func TestUninstallKeepsTheSharedBinaryWhileAnotherTargetRemains(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	_, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	m, err := LoadManifest(f.prefix)
	must(t, err)
	other := filepath.Join(f.root, "other-agent")
	m.Targets["other"] = TargetRecord{AgentDir: other, Files: []string{f.bin()}}
	must(t, SaveManifest(f.prefix, m))
	_, err = Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	assertFile(t, f.bin(), fakeExe, 0o755)
	assertMissing(t, filepath.Join(f.adapter(), "index.ts"))
	assertMissing(t, filepath.Join(f.prefix, "adapters"))
	assertMissing(t, f.link())
	m, err = LoadManifest(f.prefix)
	must(t, err)
	if len(m.Targets) != 1 || m.Targets["other"].AgentDir != other {
		t.Fatalf("manifest targets = %+v, want only the other target", m.Targets)
	}
}

func TestUninstallWithoutAManifestFallsBackToThePlan(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	_, err := Install(Pi{}, f.env, Options{WriteModels: true})
	must(t, err)
	must(t, os.Remove(ManifestPath(f.prefix)))
	res, err := Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	assertMissing(t, f.prefix)
	assertMissing(t, f.link())
	assertMissing(t, filepath.Join(f.agent, "workflows/mwp/stages/01_research/CONTEXT.md"))
	if info, err := os.Stat(filepath.Join(f.agent, "workflows/mwp/stages")); err != nil || !info.IsDir() {
		t.Errorf("without a record no agent directory is known to be ours, so the empty stage directory stays: %v", err)
	}
	models, err := os.ReadFile(filepath.Join(f.agent, modelconfig.FileName))
	must(t, err)
	if string(models) == "" || actions(res)[filepath.Join(f.agent, modelconfig.FileName)] != "" {
		t.Errorf("the seeded models file must stay without an action: %q", models)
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

func TestDryRunChangesNothing(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	before := snapshot(t, f.root)
	res, err := Install(Pi{}, f.env, Options{DryRun: true})
	must(t, err)
	if !slices.Equal(linePaths(res), append(append([]string{}, f.wantFiles()[:1+len(adapterFiles)]...), append([]string{f.link()}, f.contracts()...)...)) {
		t.Errorf("dry-run paths = %s", strings.Join(linePaths(res), " "))
	}
	if !reflect.DeepEqual(before, snapshot(t, f.root)) {
		t.Fatal("a dry run on fresh directories changed the filesystem")
	}
	_, err = Install(Pi{}, f.env, Options{})
	must(t, err)
	extra := filepath.Join(f.agent, "workflows/mwp/stages/05_extra/CONTEXT.md")
	f.assets["workflows/mwp/stages/05_extra/CONTEXT.md"] = &fstest.MapFile{Data: []byte("extra\n")}
	stale := filepath.Join(f.agent, "workflows/mwp/stages/02_design/CONTEXT.md")
	delete(f.assets, "workflows/mwp/stages/02_design/CONTEXT.md")
	before = snapshot(t, f.root)
	res, err = Install(Pi{}, f.env, Options{DryRun: true})
	must(t, err)
	if got := actions(res); got[extra] != ActionInstall || got[stale] != ActionPrune {
		t.Errorf("dry-run actions = %v, want %s installed and %s pruned", got, extra, stale)
	}
	if !reflect.DeepEqual(before, snapshot(t, f.root)) {
		t.Fatal("a dry-run upgrade changed the filesystem")
	}
	res, err = Uninstall(Pi{}, f.env, Options{DryRun: true})
	must(t, err)
	if got := actions(res); got[f.link()] != ActionUnlink || got[f.prefix] != ActionPrune || got[f.bin()] != ActionUninstall {
		t.Errorf("dry-run uninstall actions = %v, want the link unlinked, the binary uninstalled and the prefix pruned", got)
	}
	if !reflect.DeepEqual(before, snapshot(t, f.root)) {
		t.Fatal("a dry-run uninstall changed the filesystem")
	}
}

func TestLookup(t *testing.T) {
	target, err := Lookup("pi")
	if err != nil || target.Name() != "pi" {
		t.Fatalf("Lookup(pi) = %v, %v", target, err)
	}
	if target, err = Lookup("agy"); err != nil || target.Name() != "agy" {
		t.Fatalf("Lookup(agy) = %v, %v", target, err)
	}
	if _, err := Lookup("nope"); !errors.Is(err, ErrUnknownTarget) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("Lookup(nope) = %v, want %v naming the target", err, ErrUnknownTarget)
	}
	if !slices.Equal(Names(), []string{"pi", "agy"}) {
		t.Fatalf("names = %s, want pi agy", strings.Join(Names(), " "))
	}
	if _, ok := Target(Pi{}).(Hinter); ok {
		t.Fatal("the pi target must not offer hints")
	}
	if _, ok := Target(Agy{}).(Hinter); !ok {
		t.Fatal("the agy target must offer hints")
	}
}

func TestPiResolveHonoursTheEnvironmentBeforeTheHomeDefault(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	custom := filepath.Join(f.root, "custom-agent")
	env := f.env
	env.AgentDir = ""
	env.Getenv = func(key string) string {
		if key == piAgentDirEnv {
			return custom
		}
		return ""
	}
	rec, err := Pi{}.Resolve(env)
	if err != nil || rec.AgentDir != custom {
		t.Fatalf("Resolve with %s = %+v, %v, want %s", piAgentDirEnv, rec, err, custom)
	}
	if rec, err = (Pi{}).Resolve(f.env); err != nil || rec.AgentDir != f.agent {
		t.Fatalf("Resolve with an explicit agent dir = %+v, %v, want %s", rec, err, f.agent)
	}
	env.Getenv = func(string) string { return "" }
	if rec, err = (Pi{}).Resolve(env); err != nil || rec.AgentDir != filepath.Join(f.home, ".pi", "agent") {
		t.Fatalf("Resolve with a home = %+v, %v, want %s", rec, err, filepath.Join(f.home, ".pi", "agent"))
	}
	env.Home = ""
	if _, err = (Pi{}).Resolve(env); !errors.Is(err, ErrNoAgentDir) {
		t.Fatalf("Resolve without a home = %v, want %v", err, ErrNoAgentDir)
	}
	env.Home, env.Getenv = f.home, func(key string) string {
		if key == piAgentDirEnv {
			return custom
		}
		return ""
	}
	_, err = Install(Pi{}, env, Options{})
	must(t, err)
	if readlink(t, filepath.Join(custom, "extensions", piExtension)) != f.adapter() {
		t.Errorf("install used %s, want the agent dir from %s", readlink(t, f.link()), piAgentDirEnv)
	}
	assertMissing(t, f.agent)
}

func TestDefaultPrefix(t *testing.T) {
	xdg := func(key string) string {
		if key == dataHomeEnv {
			return "/xd"
		}
		return ""
	}
	if DefaultPrefix(xdg, "/home/u") != "/xd/snry-mwp" {
		t.Fatalf("DefaultPrefix with XDG_DATA_HOME = %q", DefaultPrefix(xdg, "/home/u"))
	}
	none := func(string) string { return "" }
	if DefaultPrefix(none, "/home/u") != "/home/u/.local/share/snry-mwp" || DefaultPrefix(nil, "/home/u") != "/home/u/.local/share/snry-mwp" {
		t.Fatal("DefaultPrefix must fall back to ~/.local/share/snry-mwp")
	}
}

func TestInstallRepairsTheBinaryModeAndNeedsABinary(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	_, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	must(t, os.Chmod(f.bin(), 0o600))
	res, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	if got := actions(res)[f.bin()]; got != ActionInstall {
		t.Errorf("a binary with the wrong mode = %s, want %s", got, ActionInstall)
	}
	assertFile(t, f.bin(), fakeExe, 0o755)
	must(t, os.Remove(f.exe))
	if _, err := Install(Pi{}, f.env, Options{}); err == nil || !strings.Contains(err.Error(), f.exe) {
		t.Fatalf("install without a binary = %v, want an error naming %s", err, f.exe)
	}
	res, err = Install(Pi{}, f.env, Options{DryRun: true})
	must(t, err)
	if got := actions(res)[f.bin()]; got != ActionInstall {
		t.Errorf("a dry run without a binary = %s, want %s", got, ActionInstall)
	}
	assertFile(t, f.bin(), fakeExe, 0o755)
}

func TestUninstallLeavesAForeignLinkAlone(t *testing.T) {
	skipWithoutSymlinks(t)
	f := newFixture(t)
	_, err := Install(Pi{}, f.env, Options{})
	must(t, err)
	elsewhere := filepath.Join(f.root, "elsewhere")
	must(t, os.Remove(f.link()))
	must(t, os.Symlink(elsewhere, f.link()))
	res, err := Uninstall(Pi{}, f.env, Options{})
	must(t, err)
	if got := actions(res); got[f.link()] != ActionKeep {
		t.Errorf("the foreign link = %s, want %s", got[f.link()], ActionKeep)
	}
	if readlink(t, f.link()) != elsewhere {
		t.Errorf("the foreign link now points at %s", readlink(t, f.link()))
	}
	assertMissing(t, f.prefix)
}

func TestInstallRejectsACorruptManifest(t *testing.T) {
	f := newFixture(t)
	writeFile(t, ManifestPath(f.prefix), "{")
	if _, err := Install(Pi{}, f.env, Options{}); err == nil || !strings.Contains(err.Error(), ManifestPath(f.prefix)) {
		t.Fatalf("install over a corrupt manifest = %v, want an error naming %s", err, ManifestPath(f.prefix))
	}
	assertMissing(t, f.bin())
	m, err := LoadManifest(f.root)
	must(t, err)
	if len(m.Targets) != 0 || m.Targets == nil {
		t.Fatalf("a missing manifest = %+v, want an empty target map", m)
	}
}
