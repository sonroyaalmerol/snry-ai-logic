package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/atomicfile"
)

const manifestName = "manifest.json"

type Manifest struct {
	Version string                  `json:"version,omitempty"`
	Targets map[string]TargetRecord `json:"targets,omitempty"`
}

type TargetRecord struct {
	AgentDir string   `json:"agentDir"`
	StateDir string   `json:"stateDir,omitempty"`
	Files    []string `json:"files,omitempty"`
	Links    []Link   `json:"links,omitempty"`
	Dirs     []string `json:"dirs,omitempty"`
}

type Link struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}

func ManifestPath(prefix string) string {
	return filepath.Join(prefix, manifestName)
}

func LoadManifest(prefix string) (Manifest, error) {
	m := Manifest{Targets: map[string]TargetRecord{}}
	path := ManifestPath(prefix)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}
	if m.Targets == nil {
		m.Targets = map[string]TargetRecord{}
	}
	return m, nil
}

func SaveManifest(prefix string, m Manifest) error {
	if err := os.MkdirAll(prefix, dirMode); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "\t")
	if err != nil {
		return err
	}
	return atomicfile.Write(ManifestPath(prefix), append(data, '\n'), fileMode)
}
