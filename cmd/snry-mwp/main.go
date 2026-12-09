package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/router"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
)

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2

	routerHTTPTimeout = 30 * time.Second
	routerMaxDownload = 32 << 20
)

var releaseRe = regexp.MustCompile(`^table_(\d{4})_(\d{2})_(\d{2})\.csv$`)

func main() {
	if sock := os.Getenv(worker.AskpassEnv); sock != "" {
		prompt := ""
		if len(os.Args) > 1 {
			prompt = os.Args[1]
		}
		os.Exit(worker.AskpassClient(sock, prompt, os.Stdout))
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usage(stderr, errors.New(ErrMissingCommand))
	}
	command, rest := args[0], args[1:]
	switch command {
	case cmdServe:
		if len(rest) > 0 {
			return usage(stderr, fmt.Errorf(ErrUnexpectedArgsFmt, cmdServe))
		}
		return serve(stdin, stdout, stderr)
	case cmdScout:
		return scout(rest, stdout, stderr)
	case cmdVersion:
		if len(rest) > 0 {
			return usage(stderr, fmt.Errorf(ErrUnexpectedArgsFmt, cmdVersion))
		}
		fmt.Fprintln(stdout, version)
		return exitOK
	case cmdDescribe:
		dir, err := describeDir(rest)
		if err != nil {
			return usage(stderr, err)
		}
		return describe(dir, stdout, stderr)
	case cmdRouter:
		return routerCommand(rest, stdout, stderr)
	case cmdMCP:
		if len(rest) > 0 {
			return usage(stderr, fmt.Errorf(ErrUnexpectedArgsFmt, cmdMCP))
		}
		return mcpCommand(stdin, stdout, stderr)
	case cmdHook:
		if len(rest) != 1 || rest[0] == "" {
			return usage(stderr, errors.New(ErrHookArgs))
		}
		return hookCommand(rest[0], stdin, stdout, stderr)
	case cmdInstall:
		return installCommand(rest, false, stdout, stderr)
	case cmdUninstall:
		return installCommand(rest, true, stdout, stderr)
	}
	return usage(stderr, fmt.Errorf(ErrUnknownCommandFmt, command))
}

type routerOpts struct {
	agentDir      string
	csv           string
	categories    string
	url           string
	categoriesURL string
	release       string
	site          string
}

func routerCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usage(stderr, errors.New(ErrRouterArgs))
	}
	command := args[0]
	if command != routerImport && command != routerRefresh {
		return usage(stderr, fmt.Errorf(ErrUnknownRouterFmt, command))
	}
	opts, err := routerFlags(args[1:])
	if err != nil {
		return usage(stderr, err)
	}
	if command == routerImport {
		if opts.agentDir == "" || opts.csv == "" {
			return usage(stderr, errors.New(ErrRouterImportNeeds))
		}
		if opts.url != "" || opts.categoriesURL != "" || opts.site != "" {
			return usage(stderr, errors.New(ErrRouterImportURL))
		}
		return importSnapshot(opts, stdout, stderr)
	}
	if opts.agentDir == "" {
		return usage(stderr, errors.New(ErrRouterRefreshNeeds))
	}
	if opts.csv != "" || opts.categories != "" {
		return usage(stderr, errors.New(ErrRouterRefreshFiles))
	}
	if opts.site != "" && (opts.url != "" || opts.categoriesURL != "") {
		return usage(stderr, errors.New(ErrRouterSiteAndURL))
	}
	return refreshSnapshot(opts, stdout, stderr)
}

func routerFlags(args []string) (routerOpts, error) {
	var opts routerOpts
	flags := map[string]*string{
		flagAgentDir:      &opts.agentDir,
		flagCsv:           &opts.csv,
		flagCategories:    &opts.categories,
		flagURL:           &opts.url,
		flagCategoriesURL: &opts.categoriesURL,
		flagRelease:       &opts.release,
		flagSite:          &opts.site,
	}
	for len(args) > 0 {
		target := flags[args[0]]
		if target == nil {
			return opts, fmt.Errorf(ErrRouterFlagFmt, args[0])
		}
		if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
			return opts, fmt.Errorf(ErrRouterFlagValueFmt, args[0])
		}
		*target = args[1]
		args = args[2:]
	}
	return opts, nil
}

func importSnapshot(opts routerOpts, stdout, stderr io.Writer) int {
	table, err := os.Open(opts.csv)
	if err != nil {
		return fail(stderr, fmt.Errorf(ErrRouterCSVFmt, opts.csv, err))
	}
	defer table.Close()
	var categories io.ReadCloser
	if opts.categories != "" {
		if categories, err = os.Open(opts.categories); err != nil {
			return fail(stderr, fmt.Errorf(ErrRouterCategoriesFmt, err))
		}
		defer categories.Close()
	}
	return loadRouterSnapshot(opts.release, filepath.Base(opts.csv), table, categories, opts.agentDir, stdout, stderr)
}

func refreshSnapshot(opts routerOpts, stdout, stderr io.Writer) int {
	if opts.url == "" && opts.categoriesURL == "" {
		return refreshLatest(opts, stdout, stderr)
	}
	url := opts.url
	if url == "" {
		return usage(stderr, errors.New(ErrRouterCategoriesOnly))
	}
	table, err := download(url)
	if err != nil {
		return fail(stderr, err)
	}
	var categories []byte
	if opts.categoriesURL != "" {
		if categories, err = download(opts.categoriesURL); err != nil {
			return fail(stderr, err)
		}
	} else if derived := categoriesURLFor(url); derived != "" {
		if categories, err = download(derived); err != nil {
			return fail(stderr, err)
		}
	}
	var groups io.Reader
	if categories != nil {
		groups = bytes.NewReader(categories)
	}
	return loadRouterSnapshot(opts.release, filepath.Base(url), bytes.NewReader(table), groups, opts.agentDir, stdout, stderr)
}

func refreshLatest(opts routerOpts, stdout, stderr io.Writer) int {
	site := opts.site
	if site == "" {
		site = DefaultLiveBenchSite
	}
	base, err := neturl.Parse(site)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return usage(stderr, fmt.Errorf(ErrRouterSiteFmt, site))
	}
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
	}
	page, err := download(base.String())
	if err != nil {
		return fail(stderr, err)
	}
	script, err := router.SiteScript(page)
	if err != nil {
		return fail(stderr, fmt.Errorf(ErrRouterDiscoverFmt, base, err))
	}
	scriptURL, err := base.Parse(script)
	if err != nil {
		return fail(stderr, fmt.Errorf(ErrRouterDiscoverFmt, base, err))
	}
	code, err := download(scriptURL.String())
	if err != nil {
		return fail(stderr, err)
	}
	releases, version, err := router.SiteReleases(code)
	if err != nil {
		return fail(stderr, fmt.Errorf(ErrRouterDiscoverFmt, scriptURL, err))
	}
	query := ""
	if version != "" {
		query = "?v=" + version
	}
	var failures []string
	for _, release := range releases {
		dir := base.JoinPath("data", release)
		table, err := download(dir.JoinPath("table.csv").String() + query)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		categories, err := download(dir.JoinPath("categories.json").String() + query)
		if err != nil {
			return fail(stderr, err)
		}
		label := opts.release
		if label == "" {
			label = router.ReleaseDate(release)
		}
		return loadRouterSnapshot(label, release+"/table.csv", bytes.NewReader(table), bytes.NewReader(categories), opts.agentDir, stdout, stderr)
	}
	return fail(stderr, errors.New(strings.Join(failures, "; ")))
}

func loadRouterSnapshot(release, name string, table io.Reader, groups io.Reader, agentDir string, stdout, stderr io.Writer) int {
	models, err := router.ParseCSV(table)
	if err != nil {
		return fail(stderr, fmt.Errorf(ErrRouterCSVFmt, name, err))
	}
	if groups != nil {
		categories, err := router.ParseCategories(groups)
		if err != nil {
			return fail(stderr, fmt.Errorf(ErrRouterCategoriesFmt, err))
		}
		if models, err = router.Aggregate(models, categories); err != nil {
			return fail(stderr, err)
		}
	} else {
		models = router.RenameCategories(models)
	}
	if release == "" {
		release = releaseFromName(name)
	}
	p10, p90 := router.Percentiles(models)
	path := router.SnapshotPath(agentDir)
	snap := router.Snapshot{Release: release, Fetched: time.Now().UTC(), P10: p10, P90: p90, Models: models}
	if previous, err := router.LoadSnapshot(path); err == nil || errors.Is(err, router.ErrNoModels) {
		snap.Prices = previous.Prices
	}
	if err := router.WriteSnapshot(path, snap); err != nil {
		return fail(stderr, err)
	}
	label := snap.Release
	if label == "" {
		label = RouterReleaseUnknown
	}
	fmt.Fprintf(stdout, RouterWrittenFmt, path, len(snap.Models), label)
	return exitOK
}

func download(url string) ([]byte, error) {
	res, err := (&http.Client{Timeout: routerHTTPTimeout}).Get(url)
	if err != nil {
		return nil, fmt.Errorf(ErrRouterDownloadFmt, url, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(ErrRouterHTTPFmt, url, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, routerMaxDownload))
	if err != nil {
		return nil, fmt.Errorf(ErrRouterDownloadFmt, url, err)
	}
	return data, nil
}

func categoriesURLFor(url string) string {
	i := strings.LastIndex(url, "/")
	name := url[i+1:]
	if !strings.HasPrefix(name, "table_") || !strings.HasSuffix(name, ".csv") {
		return ""
	}
	return url[:i+1] + "categories_" + strings.TrimSuffix(strings.TrimPrefix(name, "table_"), ".csv") + ".json"
}

func releaseFromName(name string) string {
	m := releaseRe.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1] + "-" + m[2] + "-" + m[3]
}

func describeDir(args []string) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	if len(args) == 2 && args[0] == flagAgentDir && args[1] != "" {
		return args[1], nil
	}
	return "", errors.New(ErrDescribeArgs)
}

func describe(agentDir string, stdout, stderr io.Writer) int {
	models, err := modelconfig.Load(agentDir, nil)
	if err != nil {
		return fail(stderr, err)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(engine.Describe(models)); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

func serve(stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	conn := rpc.NewConn(stdin, stdout)
	rpc.NewServer(conn, rpc.WithVersion(version))
	if err := conn.Serve(ctx); err != nil && ctx.Err() == nil {
		return fail(stderr, err)
	}
	return exitOK
}

type filesParams struct {
	Query string `json:"query"`
}

type searchParams struct {
	Query string `json:"query"`
	Path  string `json:"path,omitempty"`
}

type readParams struct {
	Path  string `json:"path"`
	Line  int    `json:"line,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type skillParams struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Line  int    `json:"line,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

func scout(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		return usage(stderr, errors.New(ErrScoutArgs))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cwd, err := os.Getwd()
	if err != nil {
		return fail(stderr, err)
	}
	runner := worker.ExecRunner{}
	var text string
	switch args[0] {
	case scoutFiles:
		var p filesParams
		if err := decodeParams(args[1], &p, "query"); err != nil {
			return usage(stderr, err)
		}
		text, err = worker.ScoutFiles(ctx, runner, cwd, p.Query)
	case scoutSearch:
		var p searchParams
		if err := decodeParams(args[1], &p, "query"); err != nil {
			return usage(stderr, err)
		}
		text, err = worker.ScoutSearch(ctx, runner, cwd, p.Query, p.Path)
	case scoutRead:
		var p readParams
		if err := decodeParams(args[1], &p, "path"); err != nil {
			return usage(stderr, err)
		}
		text, err = worker.ScoutRead(ctx, runner, cwd, p.Path, p.Line, p.Limit)
	case scoutSkill:
		var p skillParams
		if err := decodeParams(args[1], &p, "name"); err != nil {
			return usage(stderr, err)
		}
		text, err = worker.ScoutSkill(p.Name, p.Path, p.Line, p.Limit)
	case scoutRemote:
		var p worker.RemoteParams
		if err := decodeParams(args[1], &p, "op"); err != nil {
			return usage(stderr, err)
		}
		if p.Op != "targets" && p.Target == "" {
			return usage(stderr, fmt.Errorf(ErrScoutMissingFmt, "target"))
		}
		targets, loadErr := worker.LoadTargets(worker.TargetsPath())
		if loadErr != nil {
			return fail(stderr, loadErr)
		}
		deps := worker.RemoteDeps{Targets: targets}
		if exe, exeErr := os.Executable(); exeErr == nil {
			deps.Exe = exe
		}
		text, err = worker.ScoutRemote(ctx, runner, p, deps)
	case scoutKube:
		var p worker.KubeParams
		if err := decodeParams(args[1], &p, "target"); err != nil {
			return usage(stderr, err)
		}
		targets, loadErr := worker.LoadTargets(worker.TargetsPath())
		if loadErr != nil {
			return fail(stderr, loadErr)
		}
		text, err = worker.ScoutKube(ctx, runner, p, worker.KubeDeps{Targets: targets})
	default:
		return usage(stderr, fmt.Errorf(ErrUnknownScoutFmt, args[0]))
	}
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, text)
	return exitOK
}

func decodeParams(raw string, target any, required ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return fmt.Errorf(ErrScoutParamsFmt, err)
	}
	for _, name := range required {
		value, ok := fields[name]
		if !ok || string(value) == "null" {
			return fmt.Errorf(ErrScoutMissingFmt, name)
		}
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf(ErrScoutParamsFmt, err)
	}
	return nil
}

func usage(out io.Writer, reason error) int {
	fmt.Fprintf(out, UsageReasonFmt, reason)
	_, _ = io.WriteString(out, usageText)
	return exitUsage
}

func fail(out io.Writer, err error) int {
	fmt.Fprintln(out, err)
	return exitFail
}
