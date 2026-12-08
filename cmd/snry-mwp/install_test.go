package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/install"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

func TestInstallUsageErrors(t *testing.T) {
	bin := build(t)
	isolateHome(t)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{cmdInstall, "--bogus"}, "snry-mwp: unknown install flag \"--bogus\"\n\n"},
		{[]string{cmdUninstall, "--bogus"}, "snry-mwp: unknown uninstall flag \"--bogus\"\n\n"},
		{[]string{cmdInstall, flagPrefix}, "snry-mwp: install flag --prefix needs a value\n\n"},
		{[]string{cmdInstall, flagPrefix, ""}, "snry-mwp: install flag --prefix needs a value\n\n"},
		{[]string{cmdInstall, flagAgentDir, flagForce}, "snry-mwp: install flag --agent-dir needs a value\n\n"},
		{[]string{cmdUninstall, flagPrefix}, "snry-mwp: uninstall flag --prefix needs a value\n\n"},
		{[]string{cmdInstall, defaultTarget, "claude"}, "snry-mwp: install takes at most one target\n\n"},
		{[]string{cmdUninstall, defaultTarget, "claude"}, "snry-mwp: uninstall takes at most one target\n\n"},
		{[]string{cmdInstall, flagHost}, "snry-mwp: install flag --host needs a value\n\n"},
		{[]string{cmdInstall, flagHost, ""}, "snry-mwp: install flag --host needs a value\n\n"},
		{[]string{cmdInstall, flagHost, flagForce}, "snry-mwp: install flag --host needs a value\n\n"},
		{[]string{cmdUninstall, flagHost}, "snry-mwp: uninstall flag --host needs a value\n\n"},
		{[]string{cmdInstall, flagHost, "agy", "pi"}, "snry-mwp: install takes --host or a positional target, not both: \"agy\" and \"pi\" differ\n\n"},
		{[]string{cmdUninstall, "agy", flagHost, "pi"}, "snry-mwp: uninstall takes --host or a positional target, not both: \"pi\" and \"agy\" differ\n\n"},
		{[]string{cmdInstall, flagHost, "nope", flagPrefix, "x"}, "snry-mwp: unknown target \"nope\"\n\n"},
		{[]string{cmdUninstall, flagHost, "nope"}, "snry-mwp: unknown target \"nope\"\n\n"},
		{[]string{cmdUninstall, flagForce}, "snry-mwp: uninstall takes no --force\n\n"},
		{[]string{cmdUninstall, flagForce, flagDryRun}, "snry-mwp: uninstall takes no --force\n\n"},
		{[]string{cmdInstall, "nope", flagPrefix, "x"}, "snry-mwp: unknown target \"nope\"\n\n"},
		{[]string{cmdUninstall, "nope"}, "snry-mwp: unknown target \"nope\"\n\n"},
	}
	for _, c := range cases {
		got := runBin(t, bin, "", c.args...)
		if got.Code != exitUsage || got.Stdout != "" || !strings.HasPrefix(got.Stderr, c.want) || !strings.HasSuffix(got.Stderr, usageText) {
			t.Errorf("snry-mwp %v = %+v, want exit %d, no stdout and stderr starting with %q and ending with the usage", c.args, got, exitUsage, c.want)
		}
	}
	for _, want := range []string{
		"install [target] [--host HOST] [--prefix DIR] [--agent-dir DIR] [--force] [--dry-run]",
		"uninstall [target] [--host HOST] [--prefix DIR] [--agent-dir DIR] [--dry-run]",
		"--host selects the target like the positional argument",
		"Models come from what Pi and the agy CLI list; the optional mwp-models.json only sets role preferences",
		fmt.Sprintf(InstallTargetsFmt, strings.Join(install.Names(), ", "), defaultTarget),
	} {
		if !strings.Contains(usageText, want) {
			t.Errorf("usage must document %q: %s", want, usageText)
		}
	}
	if defaultTarget != "pi" || !strings.Contains(strings.Join(install.Names(), ","), defaultTarget) {
		t.Fatalf("the default target %q must be one of %v", defaultTarget, install.Names())
	}
}

func TestInstallAndUninstall(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	prefix, agent := filepath.Join(root, "prefix"), filepath.Join(root, "agent")
	adapter := filepath.Join(prefix, "adapters", "pi")
	link := filepath.Join(agent, "extensions", "snry-mwp-pi")
	var stdout, stderr bytes.Buffer
	code := run([]string{cmdInstall, flagPrefix, prefix, flagAgentDir, agent}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install = %d, %q", code, stderr.String())
	}
	trailer := fmt.Sprintf(InstallDoneFmt, version, defaultTarget)
	for _, want := range []string{
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(prefix, "bin", "snry-mwp")),
		fmt.Sprintf(InstallLinkFmt, install.ActionLink, link, adapter),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(agent, "workflows", "mwp", "stages", "04_execute", "CONTEXT.md")),
		trailer,
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("install stdout lacks %q: %s", want, stdout.String())
		}
	}
	if !strings.HasSuffix(stdout.String(), trailer) {
		t.Errorf("install stdout = %q, want it to end with %q", stdout.String(), trailer)
	}
	if target, err := os.Readlink(link); err != nil || target != adapter {
		t.Fatalf("link = %q, %v, want %s", target, err, adapter)
	}
	info, err := os.Stat(filepath.Join(prefix, "bin", "snry-mwp"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("binary = %v, %v, want mode 0755", info, err)
	}
	for _, rel := range []string{"CONTEXT.md", "stages/01_research/CONTEXT.md", "stages/04_execute/CONTEXT.md", "workers/discover.md"} {
		if _, err := os.Stat(filepath.Join(agent, "workflows", "mwp", rel)); err != nil {
			t.Errorf("contract %s: %v", rel, err)
		}
	}
	stdout.Reset()
	code = run([]string{cmdInstall, flagPrefix, prefix, flagAgentDir, agent, flagDryRun}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), fmt.Sprintf(InstallDryRunFmt, version, defaultTarget)) || strings.Contains(stdout.String(), string(install.ActionLink)+" ") {
		t.Fatalf("dry-run upgrade = %d, %q %q, want only kept lines and the dry-run trailer", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	code = run([]string{cmdUninstall, flagPrefix, prefix, flagAgentDir, agent, flagDryRun}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || !strings.HasSuffix(stdout.String(), fmt.Sprintf(UninstallDryRunFmt, defaultTarget)) || !strings.Contains(stdout.String(), fmt.Sprintf(InstallLinkFmt, install.ActionUnlink, link, adapter)) {
		t.Fatalf("dry-run uninstall = %d, %q", code, stdout.String())
	}
	if !fileExists(link) || !fileExists(filepath.Join(prefix, "manifest.json")) {
		t.Fatal("a dry-run uninstall removed the link or the manifest")
	}
	stdout.Reset()
	code = run([]string{cmdUninstall, flagPrefix, prefix, flagAgentDir, agent}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), fmt.Sprintf(UninstallDoneFmt, defaultTarget)) {
		t.Fatalf("uninstall = %d, %q %q", code, stdout.String(), stderr.String())
	}
	if fileExists(link) || fileExists(prefix) || !fileExists(agent) {
		t.Error("uninstall must remove the link and the prefix and keep the agent directory")
	}
}

func TestInstallConflictExitsOne(t *testing.T) {
	bin := build(t)
	isolateHome(t)
	root := t.TempDir()
	prefix, agent := filepath.Join(root, "prefix"), filepath.Join(root, "agent")
	adapter := filepath.Join(prefix, "adapters", "pi")
	link := filepath.Join(agent, "extensions", "snry-mwp-pi")
	must(t, os.MkdirAll(filepath.Dir(link), 0o755))
	must(t, os.Symlink(root, link))
	got := runBin(t, bin, "", cmdInstall, flagPrefix, prefix, flagAgentDir, agent)
	want := "install conflict: " + link + " is a symlink to " + root + "; pass --force to replace it\n"
	if got.Code != exitFail || got.Stdout != "" || got.Stderr != want {
		t.Fatalf("install over a foreign link = %+v, want exit %d and %q", got, exitFail, want)
	}
	if target, err := os.Readlink(link); err != nil || target != root || fileExists(filepath.Join(prefix, "bin", "snry-mwp")) {
		t.Fatalf("a failed install must leave the link and write nothing: %q, %v", target, err)
	}
	got = runBin(t, bin, "", cmdInstall, flagPrefix, prefix, flagAgentDir, agent, flagForce)
	if got.Code != exitOK || !strings.Contains(got.Stdout, fmt.Sprintf(InstallLinkFmt, install.ActionRelink, link, adapter)) {
		t.Fatalf("install --force = %+v, want exit %d and a relink line", got, exitOK)
	}
	if target, err := os.Readlink(link); err != nil || target != adapter {
		t.Fatalf("link = %q, %v, want %s", target, err, adapter)
	}
}

func TestInstallDefaultsToThePiTargetAndItsAgentDir(t *testing.T) {
	isolateHome(t)
	agent := t.TempDir()
	prefix := filepath.Join(t.TempDir(), "prefix")
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	var stdout, stderr bytes.Buffer
	code := run([]string{cmdInstall, flagPrefix, prefix}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install = %d, %q", code, stderr.String())
	}
	if target, err := os.Readlink(filepath.Join(agent, "extensions", "snry-mwp-pi")); err != nil || target != filepath.Join(prefix, "adapters", "pi") {
		t.Fatalf("link = %q, %v, want the adapter under %s", target, err, prefix)
	}
	if fileExists(filepath.Join(agent, modelconfig.FileName)) {
		t.Errorf("install must not write %s: the models come from what Pi lists", modelconfig.FileName)
	}
	m, err := install.LoadManifest(prefix)
	must(t, err)
	if rec := m.Targets[defaultTarget]; rec.AgentDir != agent || m.Version != version || len(m.Targets) != 1 {
		t.Fatalf("manifest = %+v, want only %s in %s at version %s", m, defaultTarget, agent, version)
	}
}

func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "agent"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg"))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestInstallFlagsHostPrecedence(t *testing.T) {
	cases := []struct {
		args      []string
		uninstall bool
		target    string
		err       string
	}{
		{args: nil, target: defaultTarget},
		{args: []string{"agy"}, target: "agy"},
		{args: []string{flagHost, "agy"}, target: "agy"},
		{args: []string{flagHost, "pi", "pi"}, target: "pi"},
		{args: []string{"pi", flagHost, "pi"}, target: "pi"},
		{args: []string{flagHost, "pi", "agy"}, err: fmt.Sprintf(ErrInstallHostConflictFmt, cmdInstall, flagHost, "pi", "agy")},
		{args: []string{"agy", flagHost, "pi"}, err: fmt.Sprintf(ErrInstallHostConflictFmt, cmdInstall, flagHost, "pi", "agy")},
		{uninstall: true, args: []string{flagHost, "agy"}, target: "agy"},
		{uninstall: true, args: nil, target: defaultTarget},
		{uninstall: true, args: []string{flagHost, "agy", "pi"}, err: fmt.Sprintf(ErrInstallHostConflictFmt, cmdUninstall, flagHost, "agy", "pi")},
	}
	for _, c := range cases {
		opts, err := installFlags(c.args, c.uninstall)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("installFlags(%q, %v) = %+v, %v, want the error %q", c.args, c.uninstall, opts, err, c.err)
			}
			continue
		}
		if err != nil || opts.target != c.target || opts.host != "" && opts.host != c.target {
			t.Errorf("installFlags(%q, %v) = %+v, %v, want target %q", c.args, c.uninstall, opts, err, c.target)
		}
	}
}

func TestInstallHostFlagMatchesThePositionalTarget(t *testing.T) {
	isolateHome(t)
	prefix := t.TempDir()
	var flagged, positional, stderr bytes.Buffer
	if code := run([]string{cmdInstall, flagHost, defaultTarget, flagPrefix, prefix, flagDryRun}, bytes.NewReader(nil), &flagged, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install --host pi --dry-run = %d, %q", code, stderr.String())
	}
	if code := run([]string{cmdInstall, defaultTarget, flagPrefix, prefix, flagDryRun}, bytes.NewReader(nil), &positional, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install pi --dry-run = %d, %q", code, stderr.String())
	}
	if flagged.String() != positional.String() || !strings.HasSuffix(flagged.String(), fmt.Sprintf(InstallDryRunFmt, version, defaultTarget)) || strings.Contains(flagged.String(), "note: ") {
		t.Fatalf("--host pi = %q, want the positional pi plan %q without notes", flagged.String(), positional.String())
	}
}

func TestInstallAgyHost(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	prefix, config, state := filepath.Join(root, "prefix"), filepath.Join(root, "agy-config"), filepath.Join(root, "state")
	t.Setenv("SNRY_MWP_AGY_DIR", state)
	path := filepath.Join(root, "bin")
	t.Setenv("PATH", path)
	var stdout, stderr bytes.Buffer
	code := run([]string{cmdInstall, flagHost, "agy", flagPrefix, prefix, flagAgentDir, config}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install --host agy = %d, %q", code, stderr.String())
	}
	bundle := filepath.Join(prefix, "adapters", "agy")
	bin := filepath.Join(prefix, "bin", "snry-mwp")
	link := filepath.Join(config, "plugins", "snry-mwp")
	wants := []string{
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, bin),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(bundle, "README.md")),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(bundle, "rules", "mwp.md")),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(bundle, "plugin.json")),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(bundle, "mcp_config.json")),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(bundle, "hooks.json")),
		fmt.Sprintf(InstallLinkFmt, install.ActionLink, link, bundle),
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(state, "workflows", "mwp", "stages", "04_execute", "CONTEXT.md")),
		fmt.Sprintf(InstallDoneFmt, version, "agy") + fmt.Sprintf(InstallHintFmt, install.HintNoAgy) + fmt.Sprintf(InstallHintFmt, install.HintNoPi),
	}
	for _, want := range wants {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("install --host agy stdout lacks %q: %s", want, stdout.String())
		}
	}
	if fileExists(filepath.Join(state, modelconfig.FileName)) {
		t.Errorf("install must not write a models file into %s: the models come from what agy lists", state)
	}
	if strings.Contains(stdout.String(), filepath.Join(config, "workflows")) {
		t.Errorf("the contracts must go to the state dir, not the agy config dir: %s", stdout.String())
	}
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	must(t, json.Unmarshal(readFile(t, filepath.Join(bundle, "plugin.json")), &manifest))
	if manifest.Name != "snry-mwp" || manifest.Version != version {
		t.Errorf("plugin.json = %+v, want snry-mwp at %s", manifest, version)
	}
	var mcp struct {
		MCPServers map[string]struct {
			Command        string            `json:"command"`
			Args           []string          `json:"args"`
			Env            map[string]string `json:"env"`
			TimeoutSeconds int               `json:"timeoutSeconds"`
		} `json:"mcpServers"`
	}
	must(t, json.Unmarshal(readFile(t, filepath.Join(bundle, "mcp_config.json")), &mcp))
	if server := mcp.MCPServers["mwp"]; len(mcp.MCPServers) != 1 || server.Command != bin || !slices.Equal(server.Args, []string{"mcp"}) || server.Env[agyhost.StateDirEnv] != state || server.TimeoutSeconds < 2700 {
		t.Errorf("mcp_config.json = %+v, want the server mwp running %s mcp with %s=%s and a long timeout", mcp, bin, agyhost.StateDirEnv, state)
	}
	var hooks struct {
		Plugin struct {
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
			SessionStart []struct {
				Command string `json:"command"`
			} `json:"SessionStart"`
			Stop []struct {
				Command string `json:"command"`
			} `json:"Stop"`
		} `json:"snry-mwp"`
	}
	must(t, json.Unmarshal(readFile(t, filepath.Join(bundle, "hooks.json")), &hooks))
	if len(hooks.Plugin.PreToolUse) != 1 || len(hooks.Plugin.PreToolUse[0].Hooks) != 1 || len(hooks.Plugin.SessionStart) != 1 || len(hooks.Plugin.Stop) != 1 {
		t.Fatalf("hooks.json = %s, want the snry-mwp plugin with one handler per event", readFile(t, filepath.Join(bundle, "hooks.json")))
	}
	commands := map[string]string{
		"PreToolUse":   hooks.Plugin.PreToolUse[0].Hooks[0].Command,
		"SessionStart": hooks.Plugin.SessionStart[0].Command,
		"Stop":         hooks.Plugin.Stop[0].Command,
	}
	if hooks.Plugin.PreToolUse[0].Matcher != ".*" {
		t.Errorf("PreToolUse matcher = %q, want .*", hooks.Plugin.PreToolUse[0].Matcher)
	}
	for event, args := range map[string]string{"PreToolUse": "hook pre-tool-use", "SessionStart": "hook session-start", "Stop": "hook stop"} {
		command := commands[event]
		if !strings.Contains(command, bin+" "+args) || !strings.Contains(command, "env "+agyhost.StateDirEnv+"="+state+" ") {
			t.Errorf("hooks.json %s = %q, want %s %s with %s=%s in the environment", event, command, bin, args, agyhost.StateDirEnv, state)
		}
	}
	if target, err := os.Readlink(link); err != nil || target != bundle {
		t.Fatalf("link = %q, %v, want %s", target, err, bundle)
	}
	if _, err := os.Stat(filepath.Join(state, modelconfig.FileName)); !os.IsNotExist(err) {
		t.Errorf("install --host agy must not write %s: %v", modelconfig.FileName, err)
	}
	m, err := install.LoadManifest(prefix)
	must(t, err)
	if rec := m.Targets["agy"]; rec.AgentDir != config || rec.StateDir != state || m.Version != version || len(m.Targets) != 1 {
		t.Fatalf("manifest = %+v, want only agy in %s with state dir %s at version %s", m, config, state, version)
	}
	for name, body := range map[string]string{"agy": "#!/bin/sh\nexit 0\n", "pi": "#!/bin/sh\nexit 0\n"} {
		must(t, os.MkdirAll(path, 0o755))
		must(t, os.WriteFile(filepath.Join(path, name), []byte(body), 0o755))
	}
	stdout.Reset()
	code = run([]string{cmdInstall, "agy", flagPrefix, prefix, flagAgentDir, config, flagDryRun}, bytes.NewReader(nil), &stdout, &stderr)
	wantHint := fmt.Sprintf(InstallHintFmt, fmt.Sprintf(install.HintValidateFmt, bundle))
	scout := fmt.Sprintf(InstallHintFmt, fmt.Sprintf(install.HintNoScoutFmt, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "extensions", "agy-worker", "scout.ts")))
	if code != exitOK || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), fmt.Sprintf(InstallDryRunFmt, version, "agy")+wantHint+scout) || strings.Contains(stdout.String(), install.HintNoAgy) || strings.Contains(stdout.String(), install.HintNoPi) || strings.Contains(stdout.String(), string(install.ActionLink)+" ") {
		t.Fatalf("dry-run upgrade = %d, %q %q, want kept lines, the dry-run trailer, the validate note and the scout note", code, stdout.String(), stderr.String())
	}
	must(t, os.MkdirAll(filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "extensions", "agy-worker"), 0o755))
	must(t, os.WriteFile(filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "extensions", "agy-worker", "scout.ts"), []byte("scout\n"), 0o644))
	stdout.Reset()
	code = run([]string{cmdInstall, "agy", flagPrefix, prefix, flagAgentDir, config, flagDryRun}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || !strings.HasSuffix(stdout.String(), fmt.Sprintf(InstallDryRunFmt, version, "agy")+wantHint) {
		t.Fatalf("dry-run with every prerequisite = %d, %q, want only the validate note", code, stdout.String())
	}
	keep := filepath.Join(state, "workflows", "mwp", "runs", "run-x", "state.json")
	must(t, os.MkdirAll(filepath.Dir(keep), 0o755))
	must(t, os.WriteFile(keep, []byte("{}\n"), 0o600))
	modelsFile := filepath.Join(state, modelconfig.FileName)
	must(t, os.WriteFile(modelsFile, []byte("{\"antigravity\":[\"gemini-x\"]}\n"), 0o600))
	stdout.Reset()
	code = run([]string{cmdUninstall, flagHost, "agy", flagPrefix, prefix, flagAgentDir, config}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), fmt.Sprintf(UninstallDoneFmt, "agy")) || !strings.Contains(stdout.String(), fmt.Sprintf(InstallLinkFmt, install.ActionUnlink, link, bundle)) || strings.Contains(stdout.String(), "note: ") {
		t.Fatalf("uninstall --host agy = %d, %q %q", code, stdout.String(), stderr.String())
	}
	if fileExists(link) || fileExists(prefix) || !fileExists(config) || !fileExists(keep) {
		t.Error("uninstall must remove the link and the prefix and keep the agy config dir and runs")
	}
	if got := readFile(t, modelsFile); string(got) != "{\"antigravity\":[\"gemini-x\"]}\n" {
		t.Errorf("uninstall must keep the operator's models file: %q", got)
	}
}

func TestInstallAgyHostUsesTheConfigHomeDefaultForState(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	prefix, config := filepath.Join(root, "prefix"), filepath.Join(root, "agy-config")
	state := filepath.Join(root, "xdg-config", "snry-mwp", "agy")
	t.Setenv("SNRY_MWP_AGY_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("PATH", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := run([]string{cmdInstall, flagHost, "agy", flagPrefix, prefix, flagAgentDir, config, flagDryRun}, bytes.NewReader(nil), &stdout, &stderr)
	for _, want := range []string{
		fmt.Sprintf(InstallLineFmt, install.ActionInstall, filepath.Join(state, "workflows", "mwp", "CONTEXT.md")),
		fmt.Sprintf(InstallDryRunFmt, version, "agy"),
	} {
		if code != exitOK || stderr.Len() != 0 || !strings.Contains(stdout.String(), want) {
			t.Fatalf("dry-run stdout lacks %q: %d %q %q", want, code, stdout.String(), stderr.String())
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("a dry run created %s", state)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return data
}
