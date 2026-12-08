package install

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ErrConflict = errors.New("install conflict")

const (
	dirMode  fs.FileMode = 0o755
	fileMode fs.FileMode = 0o644
	binMode  fs.FileMode = 0o755
)

type OpKind int

const (
	OpFile OpKind = iota
	OpLink
	OpBinary
)

type Op struct {
	Kind   OpKind
	Path   string
	Target string
	Asset  string
	Data   []byte
	Keep   bool
}

type Env struct {
	Home     string
	AgentDir string
	Prefix   string
	Exe      string
	Version  string
	Getenv   func(string) string
	Assets   fs.FS
}

type Options struct {
	Force       bool
	DryRun      bool
	WriteModels bool
}

type Action string

const (
	ActionInstall   Action = "install"
	ActionKeep      Action = "kept"
	ActionLink      Action = "link"
	ActionRelink    Action = "relink"
	ActionUninstall Action = "uninstall"
	ActionUnlink    Action = "unlink"
	ActionPrune     Action = "prune"
)

type Line struct {
	Action Action
	Path   string
	Target string
}

type Result struct {
	Target string
	Lines  []Line
}

type linkState int

const (
	linkMissing linkState = iota
	linkCorrect
	linkForeign
	linkDir
)

func Install(t Target, env Env, opts Options) (Result, error) {
	env, rec, ops, err := prepare(t, env, opts)
	if err != nil {
		return Result{}, err
	}
	manifest, err := LoadManifest(env.Prefix)
	if err != nil {
		return Result{}, err
	}
	old := manifest.Targets[t.Name()]
	known := knownFiles(ops)
	for _, op := range ops {
		if op.Kind == OpLink {
			if err := checkLink(op, known, opts); err != nil {
				return Result{}, err
			}
		}
	}
	if !opts.DryRun {
		for _, op := range ops {
			if op.Kind == OpBinary {
				if _, err := os.Stat(env.Exe); err != nil {
					return Result{}, fmt.Errorf("copy %s: %w", env.Exe, err)
				}
			}
		}
	}
	rec = TargetRecord{AgentDir: rec.AgentDir}
	created := map[string]bool{}
	res := Result{Target: t.Name()}
	for _, op := range ops {
		line, mine, dirs, err := applyOp(op, env, known, opts)
		if err != nil {
			return Result{}, err
		}
		res.Lines = append(res.Lines, line)
		if mine {
			if op.Kind == OpLink {
				rec.Links = append(rec.Links, Link{Path: op.Path, Target: op.Target})
			} else {
				rec.Files = append(rec.Files, op.Path)
			}
		}
		for _, dir := range dirs {
			if recordable(dir, env.Prefix, rec.AgentDir) {
				created[dir] = true
			}
		}
	}
	staleLines, err := pruneStale(old, planPaths(ops), opts.DryRun)
	if err != nil {
		return Result{}, err
	}
	res.Lines = append(res.Lines, staleLines...)
	needed := planDirs(ops)
	var stale []string
	for _, dir := range old.Dirs {
		if needed[dir] {
			rec.Dirs = append(rec.Dirs, dir)
		} else {
			stale = append(stale, dir)
		}
	}
	res.Lines = append(res.Lines, pruneEmpty(stale, nil, opts.DryRun)...)
	for dir := range created {
		rec.Dirs = append(rec.Dirs, dir)
	}
	slices.Sort(rec.Dirs)
	rec.Dirs = slices.Compact(rec.Dirs)
	if opts.DryRun {
		return res, nil
	}
	manifest.Version = env.Version
	manifest.Targets[t.Name()] = rec
	if err := SaveManifest(env.Prefix, manifest); err != nil {
		return Result{}, err
	}
	return res, nil
}

func Uninstall(t Target, env Env, opts Options) (Result, error) {
	env, _, ops, err := prepare(t, env, Options{})
	if err != nil {
		return Result{}, err
	}
	manifest, err := LoadManifest(env.Prefix)
	if err != nil {
		return Result{}, err
	}
	name := t.Name()
	saved, ok := manifest.Targets[name]
	var files []string
	var links []Link
	if ok {
		files, links = saved.Files, saved.Links
	} else {
		for _, op := range ops {
			switch {
			case op.Kind == OpLink:
				links = append(links, Link{Path: op.Path, Target: op.Target})
			case !op.Keep:
				files = append(files, op.Path)
			}
		}
	}
	others := len(manifest.Targets)
	if ok {
		others--
	}
	shared := map[string]bool{}
	for _, op := range ops {
		shared[op.Path] = op.Kind == OpBinary
	}
	dry := opts.DryRun
	res := Result{Target: name}
	slated := map[string]bool{}
	for _, link := range links {
		line, gone, err := removeLink(link, dry)
		if err != nil {
			return Result{}, err
		}
		if gone {
			res.Lines = append(res.Lines, line)
			slated[link.Path] = true
		} else if line.Action != "" {
			res.Lines = append(res.Lines, line)
		}
	}
	for _, path := range files {
		if shared[path] && others > 0 {
			continue
		}
		gone, err := removeFile(path, dry)
		if err != nil {
			return Result{}, err
		}
		if gone {
			res.Lines = append(res.Lines, Line{Action: ActionUninstall, Path: path})
			slated[path] = true
		}
	}
	delete(manifest.Targets, name)
	if !dry && len(manifest.Targets) > 0 {
		if err := SaveManifest(env.Prefix, manifest); err != nil {
			return Result{}, err
		}
	}
	if len(manifest.Targets) == 0 {
		path := ManifestPath(env.Prefix)
		gone, err := removeFile(path, dry)
		if err != nil {
			return Result{}, err
		}
		if gone {
			res.Lines = append(res.Lines, Line{Action: ActionUninstall, Path: path})
			slated[path] = true
		}
		res.Lines = append(res.Lines, pruneEmpty(prefixDirs(append(slices.Clone(files), path), env.Prefix), slated, dry)...)
	}
	res.Lines = append(res.Lines, pruneEmpty(saved.Dirs, slated, dry)...)
	return res, nil
}

func prepare(t Target, env Env, opts Options) (Env, TargetRecord, []Op, error) {
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.Prefix == "" {
		return env, TargetRecord{}, nil, errors.New("the install prefix is empty")
	}
	prefix, err := filepath.Abs(env.Prefix)
	if err != nil {
		return env, TargetRecord{}, nil, err
	}
	env.Prefix = prefix
	rec, err := t.Resolve(env)
	if err != nil {
		return env, TargetRecord{}, nil, err
	}
	rec.AgentDir, err = filepath.Abs(rec.AgentDir)
	if err != nil {
		return env, rec, nil, err
	}
	ops, err := t.Plan(env, opts, rec)
	return env, rec, ops, err
}

func applyOp(op Op, env Env, known map[string][]string, opts Options) (Line, bool, []string, error) {
	if op.Kind == OpLink {
		return applyLink(op, known, opts)
	}
	return applyFile(op, env, opts.DryRun)
}

func applyFile(op Op, env Env, dry bool) (Line, bool, []string, error) {
	src, err := sourceOf(op, env)
	if err != nil {
		return Line{}, false, nil, err
	}
	line := Line{Path: op.Path}
	mine := !op.Keep
	info, err := os.Lstat(op.Path)
	switch {
	case err == nil && info.IsDir():
		return Line{}, false, nil, fmt.Errorf("%s is a directory", op.Path)
	case err == nil && op.Keep:
		line.Action = ActionKeep
		return line, false, nil, nil
	case err == nil:
		same := src.matches(op.Path, info)
		if same {
			if info.Mode().Perm() != src.mode {
				if !dry {
					if err := os.Chmod(op.Path, src.mode); err != nil {
						return Line{}, false, nil, err
					}
				}
				line.Action = ActionInstall
				return line, mine, nil, nil
			}
			line.Action = ActionKeep
			return line, mine, nil, nil
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return Line{}, false, nil, err
	}
	dirs, err := ensureDir(filepath.Dir(op.Path), dry)
	if err != nil {
		return Line{}, false, nil, err
	}
	if !dry {
		data, err := src.bytes()
		if err != nil {
			return Line{}, false, nil, err
		}
		if err := writeAtomic(op.Path, data, src.mode); err != nil {
			return Line{}, false, nil, err
		}
	}
	line.Action = ActionInstall
	return line, mine, dirs, nil
}

type source struct {
	data []byte
	path string
	mode fs.FileMode
}

func sourceOf(op Op, env Env) (source, error) {
	switch op.Kind {
	case OpBinary:
		return source{path: env.Exe, mode: binMode}, nil
	case OpFile:
		if op.Asset == "" {
			return source{data: op.Data, mode: fileMode}, nil
		}
		data, err := fs.ReadFile(env.Assets, op.Asset)
		if err != nil {
			return source{}, fmt.Errorf("read the embedded %s: %w", op.Asset, err)
		}
		return source{data: data, mode: fileMode}, nil
	}
	return source{}, fmt.Errorf("unsupported install op kind %d", op.Kind)
}

func (s source) bytes() ([]byte, error) {
	if s.path == "" {
		return s.data, nil
	}
	return os.ReadFile(s.path)
}

func (s source) matches(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	if s.path != "" {
		if src, err := os.Stat(s.path); err == nil && os.SameFile(src, info) {
			return true
		}
	}
	data, err := s.bytes()
	if err != nil {
		return false
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return bytes.Equal(current, data)
}

func checkLink(op Op, known map[string][]string, opts Options) error {
	state, current, foreign, err := inspectLink(op, known)
	if err != nil {
		return err
	}
	return linkConflict(op, state, current, foreign, opts)
}

func applyLink(op Op, known map[string][]string, opts Options) (Line, bool, []string, error) {
	state, current, foreign, err := inspectLink(op, known)
	if err != nil {
		return Line{}, false, nil, err
	}
	if err := linkConflict(op, state, current, foreign, opts); err != nil {
		return Line{}, false, nil, err
	}
	line := Line{Path: op.Path, Target: op.Target}
	if state == linkCorrect {
		line.Action = ActionKeep
		return line, true, nil, nil
	}
	dirs, err := ensureDir(filepath.Dir(op.Path), opts.DryRun)
	if err != nil {
		return Line{}, false, nil, err
	}
	if !opts.DryRun {
		if state == linkDir {
			for _, name := range known[op.Target] {
				if err := os.Remove(filepath.Join(op.Path, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return Line{}, false, nil, err
				}
			}
		}
		if err := os.Remove(op.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Line{}, false, nil, err
		}
		if err := os.Symlink(op.Target, op.Path); err != nil {
			return Line{}, false, nil, err
		}
	}
	if state == linkMissing {
		line.Action = ActionLink
	} else {
		line.Action = ActionRelink
	}
	return line, true, dirs, nil
}

func inspectLink(op Op, known map[string][]string) (linkState, string, []string, error) {
	info, err := os.Lstat(op.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return linkMissing, "", nil, nil
	}
	if err != nil {
		return linkMissing, "", nil, err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		current, err := os.Readlink(op.Path)
		if err != nil {
			return linkMissing, "", nil, err
		}
		if current == op.Target {
			return linkCorrect, current, nil, nil
		}
		return linkForeign, current, nil, nil
	case info.IsDir():
		foreign, err := foreignEntries(op.Path, known[op.Target])
		if err != nil {
			return linkMissing, "", nil, err
		}
		return linkDir, "", foreign, nil
	}
	return linkForeign, "", nil, nil
}

func linkConflict(op Op, state linkState, current string, foreign []string, opts Options) error {
	switch state {
	case linkForeign:
		if opts.Force {
			return nil
		}
		if current != "" {
			return fmt.Errorf("%w: %s is a symlink to %s; pass --force to replace it", ErrConflict, op.Path, current)
		}
		return fmt.Errorf("%w: %s is a file; pass --force to replace it", ErrConflict, op.Path)
	case linkDir:
		if len(foreign) > 0 {
			return fmt.Errorf("%w: %s is a directory holding %s; remove them first", ErrConflict, op.Path, strings.Join(foreign, ", "))
		}
		if opts.Force {
			return nil
		}
		return fmt.Errorf("%w: %s is a directory; pass --force to replace it", ErrConflict, op.Path)
	}
	return nil
}

func foreignEntries(dir string, known []string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var foreign []string
	for _, entry := range entries {
		if entry.IsDir() || !slices.Contains(known, entry.Name()) {
			foreign = append(foreign, entry.Name())
		}
	}
	return foreign, nil
}

func pruneStale(old TargetRecord, planned map[string]bool, dry bool) ([]Line, error) {
	var lines []Line
	for _, path := range old.Files {
		if planned[path] {
			continue
		}
		gone, err := removeFile(path, dry)
		if err != nil {
			return lines, err
		}
		if gone {
			lines = append(lines, Line{Action: ActionPrune, Path: path})
		}
	}
	for _, link := range old.Links {
		if planned[link.Path] {
			continue
		}
		line, gone, err := removeLink(link, dry)
		if err != nil {
			return lines, err
		}
		if gone {
			lines = append(lines, Line{Action: ActionPrune, Path: line.Path, Target: link.Target})
		}
	}
	return lines, nil
}

func removeFile(path string, dry bool) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || info.IsDir() {
		return false, err
	}
	if !dry {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

func removeLink(link Link, dry bool) (Line, bool, error) {
	line := Line{Action: ActionKeep, Path: link.Path, Target: link.Target}
	info, err := os.Lstat(link.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Line{}, false, nil
	}
	if err != nil {
		return Line{}, false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return line, false, nil
	}
	if current, err := os.Readlink(link.Path); err != nil || current != link.Target {
		return line, false, nil
	}
	if !dry {
		if err := os.Remove(link.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Line{}, false, err
		}
	}
	line.Action = ActionUnlink
	return line, true, nil
}

func pruneEmpty(dirs []string, slated map[string]bool, dry bool) []Line {
	var lines []Line
	for _, dir := range descending(dirs) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !slated[filepath.Join(dir, e.Name())] }) {
			continue
		}
		if !dry {
			if err := os.Remove(dir); err != nil {
				continue
			}
		}
		if slated != nil {
			slated[dir] = true
		}
		lines = append(lines, Line{Action: ActionPrune, Path: dir})
	}
	return lines
}

func prefixDirs(paths []string, prefix string) []string {
	var dirs []string
	for _, path := range paths {
		if !within(path, prefix) {
			continue
		}
		for dir := filepath.Dir(path); within(dir, prefix); dir = filepath.Dir(dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func planPaths(ops []Op) map[string]bool {
	paths := make(map[string]bool, len(ops))
	for _, op := range ops {
		paths[op.Path] = true
	}
	return paths
}

func planDirs(ops []Op) map[string]bool {
	dirs := map[string]bool{}
	for path := range planPaths(ops) {
		for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
			dirs[dir] = true
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return dirs
}

func knownFiles(ops []Op) map[string][]string {
	known := map[string][]string{}
	for _, op := range ops {
		if op.Kind == OpFile {
			known[filepath.Dir(op.Path)] = append(known[filepath.Dir(op.Path)], filepath.Base(op.Path))
		}
	}
	return known
}

func recordable(dir, prefix, agentDir string) bool {
	return within(dir, prefix) || (within(dir, agentDir) && dir != agentDir)
}

func within(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func descending(dirs []string) []string {
	sorted := slices.Clone(dirs)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	slices.Reverse(sorted)
	return sorted
}

func ensureDir(dir string, dry bool) ([]string, error) {
	missing, err := missingDirs(dir)
	if err != nil || dry || len(missing) == 0 {
		return missing, err
	}
	return missing, os.MkdirAll(dir, dirMode)
}

func missingDirs(dir string) ([]string, error) {
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		_, err := os.Stat(d)
		if err == nil {
			return missing, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, d)
		if filepath.Dir(d) == d {
			return missing, nil
		}
	}
}

func writeAtomic(path string, data []byte, mode fs.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
