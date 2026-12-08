package install

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
)

const (
	piAgentDirEnv = "PI_CODING_AGENT_DIR"
	piExtension   = "snry-mwp-pi"
	piAdapterDir  = "adapters/pi"
	contractsDir  = "workflows/mwp"
)

var (
	adapterFiles  = []string{"index.ts", "scout.ts", "bin.ts", "package.json"}
	ErrNoAgentDir = errors.New("cannot determine the agent directory; pass --agent-dir")
)

type Pi struct{}

func (Pi) Name() string {
	return "pi"
}

func (Pi) Resolve(env Env) (TargetRecord, error) {
	dir := env.AgentDir
	if dir == "" {
		dir = env.Getenv(piAgentDirEnv)
	}
	if dir == "" {
		if env.Home == "" {
			return TargetRecord{}, ErrNoAgentDir
		}
		dir = filepath.Join(env.Home, ".pi", "agent")
	}
	return TargetRecord{AgentDir: dir}, nil
}

func (Pi) Plan(env Env, opts Options, rec TargetRecord) ([]Op, error) {
	adapter := filepath.Join(env.Prefix, filepath.FromSlash(piAdapterDir))
	ops := []Op{{Kind: OpBinary, Path: filepath.Join(env.Prefix, "bin", "snry-mwp")}}
	for _, name := range adapterFiles {
		ops = append(ops, Op{Kind: OpFile, Path: filepath.Join(adapter, name), Asset: piAdapterDir + "/" + name})
	}
	ops = append(ops, Op{Kind: OpLink, Path: filepath.Join(rec.AgentDir, "extensions", piExtension), Target: adapter})
	ops, err := appendContracts(ops, env, rec.AgentDir)
	if err != nil {
		return nil, err
	}
	if opts.WriteModels {
		op, err := modelsFile(rec.AgentDir)
		if err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

func appendContracts(ops []Op, env Env, root string) ([]Op, error) {
	err := fs.WalkDir(env.Assets, contractsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(path, contractsDir+"/")
		ops = append(ops, Op{Kind: OpFile, Path: filepath.Join(root, filepath.FromSlash(contractsDir), filepath.FromSlash(rel)), Asset: path})
		return nil
	})
	return ops, err
}

func modelsFile(root string) (Op, error) {
	data, err := json.MarshalIndent(modelconfig.Default(), "", "\t")
	if err != nil {
		return Op{}, err
	}
	return Op{Kind: OpFile, Keep: true, Path: filepath.Join(root, modelconfig.FileName), Data: append(data, '\n')}, nil
}
