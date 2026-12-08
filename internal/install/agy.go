package install

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
)

const (
	agyAdapterDir  = "adapters/agy"
	agyConfigDir   = ".gemini/config"
	agyPluginsDir  = "plugins"
	agyPluginName  = "snry-mwp"
	agyServerName  = "mwp"
	agyDisplayName = "snry MWP"
	agyDescription = "Runs the snry-mwp MWP workflow (Research, Design, Plan, Execute) in agy through its MCP tools and stage-gating hooks."

	agyManifestName = "plugin.json"
	agyMCPName      = "mcp_config.json"
	agyHooksName    = "hooks.json"

	agyServerTimeout = 3000
	agyHookTimeout   = 30

	scoutExtension = "extensions/agy-worker/scout.ts"

	HintNoAgy       = "the agy CLI was not found on PATH; install it and sign in before using the plugin"
	HintNoPi        = "pi was not found on PATH; the discover worker (agy_worker in Research) and implement_worker for non-Antigravity models run through pi, so install pi and sign in"
	HintValidateFmt = "check the plugin with: agy plugin validate %s"
	HintNoScoutFmt  = "the pi scout extension %s is missing; the discover worker loads it with pi --extension"
)

var (
	pluginFiles = []string{agyManifestName, agyMCPName, agyHooksName}
	shellSafe   = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
)

type pluginManifest struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

type mcpServer struct {
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Env            map[string]string `json:"env"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
}

type mcpConfig struct {
	MCPServers map[string]mcpServer `json:"mcpServers"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookMatchers struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookCommand `json:"hooks"`
}

type pluginHooks struct {
	PreToolUse   []hookMatchers `json:"PreToolUse"`
	SessionStart []hookCommand  `json:"SessionStart"`
	Stop         []hookCommand  `json:"Stop"`
}

type Agy struct{}

func (Agy) Name() string {
	return "agy"
}

func (Agy) Resolve(env Env) (TargetRecord, error) {
	dir := env.AgentDir
	if dir == "" {
		if env.Home == "" {
			return TargetRecord{}, ErrNoAgentDir
		}
		dir = filepath.Join(env.Home, filepath.FromSlash(agyConfigDir))
	}
	return TargetRecord{AgentDir: dir, StateDir: agyhost.StateDir(env.Getenv, env.Home)}, nil
}

func (Agy) Plan(env Env, opts Options, rec TargetRecord) ([]Op, error) {
	if rec.StateDir == "" {
		return nil, agyhost.ErrNoStateDir
	}
	bin := filepath.Join(env.Prefix, "bin", "snry-mwp")
	adapter := filepath.Join(env.Prefix, filepath.FromSlash(agyAdapterDir))
	ops := []Op{{Kind: OpBinary, Path: bin}}
	err := fs.WalkDir(env.Assets, agyAdapterDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(path, agyAdapterDir+"/")
		ops = append(ops, Op{Kind: OpFile, Path: filepath.Join(adapter, filepath.FromSlash(rel)), Asset: path})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, name := range pluginFiles {
		data, err := pluginFile(name, bin, rec.StateDir, env.Version)
		if err != nil {
			return nil, err
		}
		ops = append(ops, Op{Kind: OpFile, Path: filepath.Join(adapter, name), Data: data})
	}
	ops = append(ops, Op{Kind: OpLink, Path: PluginLink(rec.AgentDir), Target: adapter})
	ops, err = appendContracts(ops, env, rec.StateDir)
	if err != nil {
		return nil, err
	}
	if opts.WriteModels {
		op, err := modelsFile(rec.StateDir)
		if err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

func (Agy) Hints(env Env, rec TargetRecord) []string {
	look := env.LookPath
	if look == nil {
		look = exec.LookPath
	}
	var hints []string
	if _, err := look("agy"); err != nil {
		hints = append(hints, HintNoAgy)
	} else {
		hints = append(hints, fmt.Sprintf(HintValidateFmt, filepath.Join(env.Prefix, filepath.FromSlash(agyAdapterDir))))
	}
	if _, err := look("pi"); err != nil {
		hints = append(hints, HintNoPi)
	} else if dir := agyhost.PiAgentDir(env.Getenv, env.Home); dir != "" {
		if path := filepath.Join(dir, filepath.FromSlash(scoutExtension)); !isRegularFile(path) {
			hints = append(hints, fmt.Sprintf(HintNoScoutFmt, path))
		}
	}
	return hints
}

func PluginLink(agentDir string) string {
	return filepath.Join(agentDir, agyPluginsDir, agyPluginName)
}

func pluginFile(name, bin, stateDir, version string) ([]byte, error) {
	hook := func(event string) hookCommand {
		return hookCommand{Type: "command", Command: hookCommandLine(bin, stateDir, event), Timeout: agyHookTimeout}
	}
	var value any
	switch name {
	case agyManifestName:
		value = pluginManifest{Name: agyPluginName, DisplayName: agyDisplayName, Version: version, Description: agyDescription}
	case agyMCPName:
		value = mcpConfig{MCPServers: map[string]mcpServer{
			agyServerName: {Command: bin, Args: []string{"mcp"}, Env: map[string]string{agyhost.StateDirEnv: stateDir}, TimeoutSeconds: agyServerTimeout},
		}}
	case agyHooksName:
		value = map[string]pluginHooks{agyPluginName: {
			PreToolUse:   []hookMatchers{{Matcher: ".*", Hooks: []hookCommand{hook(agyhost.EventPreToolUse)}}},
			SessionStart: []hookCommand{hook(agyhost.EventSessionStart)},
			Stop:         []hookCommand{hook(agyhost.EventStop)},
		}}
	default:
		return nil, fmt.Errorf("unknown plugin file %q", name)
	}
	data, err := json.MarshalIndent(value, "", "\t")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func hookCommandLine(bin, stateDir, event string) string {
	return strings.Join([]string{"env", shellQuote(agyhost.StateDirEnv + "=" + stateDir), shellQuote(bin), "hook", event}, " ")
}

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
