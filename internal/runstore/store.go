package runstore

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/workflow"
)

const runIDChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

var recoveryNoteRe = regexp.MustCompile(`^recovery-\d+\.md$`)

type Store struct {
	AgentDir string
}

func New(agentDir string) Store {
	return Store{AgentDir: agentDir}
}

func (s Store) Workspace() string {
	return filepath.Join(s.AgentDir, "workflows", "mwp")
}

func (s Store) RunsDir() string {
	return filepath.Join(s.Workspace(), "runs")
}

func (s Store) RunDir(id string) string {
	return filepath.Join(s.RunsDir(), id)
}

func (s Store) ContractPath(stage int) string {
	return filepath.Join(s.Workspace(), "stages", workflow.Stages[stage].Folder, "CONTEXT.md")
}

func (s Store) StageOutput(id string, stage int) string {
	return filepath.Join(s.RunDir(id), workflow.Stages[stage].Folder, "output")
}

func (s Store) ArtifactPath(id string, stage int) string {
	return filepath.Join(s.StageOutput(id, stage), workflow.Stages[stage].Artifact)
}

type PriorRef struct {
	ID   string
	Path string
}

type CreateRunOpts struct {
	Cwd     string
	Task    string
	Context string
	Stage   int
	Prior   *PriorRef
}

func (s Store) CreateRun(opts CreateRunOpts) (string, string, error) {
	runs := s.RunsDir()
	if err := os.MkdirAll(runs, 0o700); err != nil {
		return "", "", err
	}
	id, root, err := createRunDir(runs)
	if err != nil {
		return "", "", err
	}
	if err := writeFileMode(filepath.Join(root, "cwd.txt"), []byte(opts.Cwd), 0o600); err != nil {
		return "", "", err
	}
	if opts.Task != "" {
		taskBody := opts.Task + "\n"
		if opts.Prior != nil {
			taskBody += fmt.Sprintf(FollowUpNoteFmt, opts.Prior.ID)
		}
		if err := writeFileMode(filepath.Join(root, "task.md"), []byte(taskBody), 0o600); err != nil {
			return "", "", err
		}
		if opts.Prior != nil {
			priorBytes, err := os.ReadFile(opts.Prior.Path)
			if err != nil {
				return "", "", err
			}
			if err := writeFileMode(filepath.Join(root, "prior.md"), priorBytes, 0o600); err != nil {
				return "", "", err
			}
		}
		if opts.Stage > 0 {
			if !workflow.ValidStage(opts.Stage) {
				return "", "", fmt.Errorf("invalid stage %d", opts.Stage)
			}
			seed := opts.Context
			if strings.TrimSpace(seed) == "" {
				seed = opts.Task
			}
			inputPath := s.ArtifactPath(id, opts.Stage-1)
			if err := os.MkdirAll(filepath.Dir(inputPath), 0o700); err != nil {
				return "", "", err
			}
			if err := writeFileMode(inputPath, []byte(strings.TrimSpace(seed)+"\n"), 0o600); err != nil {
				return "", "", err
			}
		}
	}
	return id, root, nil
}

func createRunDir(runs string) (string, string, error) {
	var raw [6]byte
	for range 256 {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", "", err
		}
		var b [6]byte
		for i, v := range raw {
			b[i] = runIDChars[int(v)%len(runIDChars)]
		}
		id := "run-" + string(b[:])
		dir := filepath.Join(runs, id)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			_ = os.Chmod(dir, 0o700)
			return id, dir, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", "", err
		}
	}
	return "", "", errors.New("could not allocate unique run directory")
}

type State struct {
	SessionID  string           `json:"sessionId"`
	Stage      int              `json:"stage"`
	Completed  bool             `json:"completed,omitempty"`
	Paused     bool             `json:"paused,omitempty"`
	Recoveries int              `json:"recoveries,omitempty"`
	Escalated  bool             `json:"escalated,omitempty"`
	Outcome    workflow.Outcome `json:"outcome,omitempty"`
	Jump       *int             `json:"jump,omitempty"`
	Cancelled  bool             `json:"cancelled,omitempty"`
}

func (s Store) ReadState(id string) (State, error) {
	data, err := os.ReadFile(filepath.Join(s.RunDir(id), "state.json"))
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

func (s Store) SaveState(id string, next State) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.RunDir(id), "state.json"), data, 0o600)
}

func (s Store) UpdateState(id string, patch func(*State)) (State, error) {
	cur, err := s.ReadState(id)
	if err != nil {
		return State{}, err
	}
	patch(&cur)
	if err := s.SaveState(id, cur); err != nil {
		return State{}, err
	}
	return cur, nil
}

func (s Store) AssertActive(marker ports.Marker, sessionID string) (State, error) {
	saved, err := s.ReadState(marker.ID)
	if err != nil {
		return State{}, err
	}
	if saved.Completed || saved.Stage != marker.Stage || saved.SessionID != sessionID {
		return State{}, errors.New(ErrStageSessionClosed)
	}
	return saved, nil
}

func (s Store) AcquireAdvanceLock(id string) (func() error, error) {
	lock := filepath.Join(s.RunDir(id), "advance.lock")
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0o600)
	if err := f.Close(); err != nil {
		_ = os.Remove(lock)
		return nil, err
	}
	return func() error {
		err := os.Remove(lock)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}, nil
}

func (s Store) WriteNote(id, name, content string) (string, error) {
	root := s.RunDir(id)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(root, name)
	if err := writeAtomic(target, []byte(content), 0o600); err != nil {
		return "", err
	}
	return target, nil
}

func (s Store) AppendNote(id, name, content string) (string, error) {
	root := s.RunDir(id)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(root, name)
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	_ = f.Chmod(0o600)
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return target, nil
}

func (s Store) CopyRecovery(id string, num int, srcPath string) (string, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return "", err
	}
	return s.WriteNote(id, fmt.Sprintf("recovery-%d.md", num), string(data))
}

func (s Store) RecoveryPaths(id string) ([]string, error) {
	notes, err := s.stageNotes(id)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range notes {
		if strings.HasPrefix(filepath.Base(p), "recovery-") {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s Store) stageNotes(id string) ([]string, error) {
	root := s.RunDir(id)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if recoveryNoteRe.MatchString(name) || name == "overrides.md" || name == "prior.md" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = filepath.Join(root, name)
	}
	return out, nil
}

func (s Store) SaveHandoff(id string, stage int, markdown string) (string, error) {
	trimmed := strings.TrimSpace(markdown)
	content := trimmed + "\n"
	if trimmed == "" || len(content) > workflow.HandoffBytes {
		return "", errors.New(ErrSaveHandoffInvalid)
	}
	outDir := s.StageOutput(id, stage)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", err
	}
	target := s.ArtifactPath(id, stage)
	if err := writeAtomic(target, []byte(content), 0o600); err != nil {
		return "", err
	}
	return target, nil
}

func (s Store) ReadHandoff(id string, stage int) (string, string, error) {
	target := s.ArtifactPath(id, stage)
	info, err := os.Lstat(target)
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > workflow.HandoffBytes {
		return "", "", errors.New(ErrReadHandoffInvalid)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", "", err
	}
	text := string(data)
	if strings.TrimSpace(text) == "" || len(data) > workflow.HandoffBytes {
		return "", "", errors.New(ErrReadHandoffInvalid)
	}
	return target, text, nil
}

func writeFileMode(path string, data []byte, perm os.FileMode) error {
	if err := os.WriteFile(path, data, perm); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

func writeAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	base := filepath.Base(target)
	f, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
