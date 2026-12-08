package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		{[]string{cmdUninstall, flagForce}, "snry-mwp: uninstall takes no --force\n\n"},
		{[]string{cmdUninstall, flagWriteModels}, "snry-mwp: uninstall takes no --write-models\n\n"},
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
		"install [target] [--prefix DIR] [--agent-dir DIR] [--force] [--dry-run] [--write-models]",
		"uninstall [target] [--prefix DIR] [--agent-dir DIR] [--dry-run]",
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
	code := run([]string{cmdInstall, flagPrefix, prefix, flagWriteModels}, bytes.NewReader(nil), &stdout, &stderr)
	if code != exitOK || stderr.Len() != 0 {
		t.Fatalf("install = %d, %q", code, stderr.String())
	}
	if target, err := os.Readlink(filepath.Join(agent, "extensions", "snry-mwp-pi")); err != nil || target != filepath.Join(prefix, "adapters", "pi") {
		t.Fatalf("link = %q, %v, want the adapter under %s", target, err, prefix)
	}
	if _, err := modelconfig.Load(agent, nil); err != nil {
		t.Errorf("the seeded models file must load: %v", err)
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
