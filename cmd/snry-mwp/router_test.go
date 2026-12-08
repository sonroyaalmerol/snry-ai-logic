package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/router"
)

const fixtureTable = `model,AMPS_Hard,code_completion,code_generation,connections,javascript,math_comp,paraphrase,python,spatial,summarize,tablejoin,tablereformat,typos,zebra_puzzle
alpha,80,70,90,60,50,84,66,54,72,78,40,44,58,62
beta,60,65,,80,,70,,,,,50,52,70,
gamma,-,abc,,,,1e3,,,,,,,,,,
`

const fixtureCategories = `{"Reasoning":["spatial","zebra_puzzle"],"Coding":["code_generation","code_completion"],"Agentic Coding":["javascript","python"],"Mathematics":["AMPS_Hard","math_comp"],"Data Analysis":["tablejoin","tablereformat"],"Language":["connections","typos"],"IF":["paraphrase","summarize"]}`

func TestRouterUsageErrors(t *testing.T) {
	bin := build(t)
	routerArgs := "snry-mwp: " + ErrRouterArgs + "\n\n"
	cases := []struct {
		args []string
		want string
	}{
		{[]string{cmdRouter}, routerArgs},
		{[]string{cmdRouter, "x"}, "snry-mwp: unknown router command \"x\"\n\n"},
		{[]string{cmdRouter, routerImport}, "snry-mwp: " + ErrRouterImportNeeds + "\n\n"},
		{[]string{cmdRouter, routerImport, flagAgentDir, "dir"}, "snry-mwp: " + ErrRouterImportNeeds + "\n\n"},
		{[]string{cmdRouter, routerImport, flagCsv, "f.csv"}, "snry-mwp: " + ErrRouterImportNeeds + "\n\n"},
		{[]string{cmdRouter, routerImport, flagAgentDir, "dir", flagCsv, "f.csv", flagURL, "u"}, "snry-mwp: " + ErrRouterImportURL + "\n\n"},
		{[]string{cmdRouter, routerRefresh}, "snry-mwp: " + ErrRouterRefreshNeeds + "\n\n"},
		{[]string{cmdRouter, routerRefresh, flagAgentDir, "dir", flagCsv, "f.csv"}, "snry-mwp: " + ErrRouterRefreshFiles + "\n\n"},
		{[]string{cmdRouter, routerRefresh, flagAgentDir, "dir", flagSite, "https://x/", flagURL, "u"}, "snry-mwp: " + ErrRouterSiteAndURL + "\n\n"},
		{[]string{cmdRouter, routerRefresh, flagAgentDir, "dir", flagCategoriesURL, "u"}, "snry-mwp: " + ErrRouterCategoriesOnly + "\n\n"},
		{[]string{cmdRouter, routerRefresh, flagAgentDir, "dir", flagSite, "not a url"}, "snry-mwp: router refresh --site \"not a url\" is not an absolute URL\n\n"},
		{[]string{cmdRouter, routerImport, flagAgentDir, "dir", flagCsv, "f.csv", flagSite, "u"}, "snry-mwp: " + ErrRouterImportURL + "\n\n"},
		{[]string{cmdRouter, routerImport, "x.csv"}, "snry-mwp: unknown router flag \"x.csv\"\n\n"},
		{[]string{cmdRouter, routerImport, flagCsv}, "snry-mwp: router flag --csv needs a value\n\n"},
		{[]string{cmdRouter, routerImport, flagCsv, "--", flagAgentDir, "dir"}, "snry-mwp: router flag --csv needs a value\n\n"},
		{[]string{cmdRouter, routerImport, flagAgentDir, "", flagCsv, "f.csv"}, "snry-mwp: router flag --agent-dir needs a value\n\n"},
	}
	for _, c := range cases {
		got := runBin(t, bin, "", c.args...)
		if got.Code != exitUsage || got.Stdout != "" || !strings.HasPrefix(got.Stderr, c.want) || !strings.HasSuffix(got.Stderr, usageText) {
			t.Errorf("snry-mwp %v = %+v, want exit %d, no stdout and stderr starting with %q and ending with the usage", c.args, got, exitUsage, c.want)
		}
	}
	if !strings.Contains(usageText, "router import --agent-dir DIR --csv FILE [--categories FILE] [--release DATE]") || !strings.Contains(usageText, "router refresh --agent-dir DIR [--site URL | --url URL [--categories-url URL]]") {
		t.Fatalf("usage must document the router commands: %s", usageText)
	}
}

func snapshotBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func writeFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	must(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestRouterImportAggregatesTheLiveBenchTable(t *testing.T) {
	bin := build(t)
	dir := t.TempDir()
	table := writeFixture(t, dir, "table_2026_01_08.csv", fixtureTable)
	categories := writeFixture(t, dir, "categories_2026_01_08.json", fixtureCategories)
	agentDir := t.TempDir()
	path := router.SnapshotPath(agentDir)

	got := runBin(t, bin, dir, cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, table, flagCategories, categories)
	want := fmt.Sprintf(RouterWrittenFmt, path, 3, "2026-01-08")
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("import = %+v, want exit %d and %q", got, exitOK, want)
	}
	snap, err := router.LoadSnapshot(path)
	must(t, err)
	if snap.Release != "2026-01-08" || time.Since(snap.Fetched) > time.Minute || snap.Fetched.Location() != time.UTC {
		t.Fatalf("release/fetched = %+v", snap)
	}
	if len(snap.Models) != 3 || len(snap.Models["alpha"]) != 7 || snap.Models["alpha"]["coding"] != 80 || snap.Models["alpha"]["agentic_coding"] != 52 || snap.Models["alpha"]["instruction_following"] != 72 {
		t.Fatalf("alpha = %v", snap.Models["alpha"])
	}
	for _, task := range []string{"typos", "code_generation", "model"} {
		if _, ok := snap.Models["alpha"][task]; ok {
			t.Errorf("task column %q leaked into the snapshot: %v", task, snap.Models["alpha"])
		}
	}
	if len(snap.P10) != 7 || len(snap.P90) != 7 || len(snap.Prices) != 0 {
		t.Fatalf("percentiles/prices = %v %v %v", snap.P10, snap.P90, snap.Prices)
	}
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestRouterImportKeepsPricesAndHonoursRelease(t *testing.T) {
	bin := build(t)
	dir := t.TempDir()
	table := writeFixture(t, dir, "scores.csv", "Model,Instruction Following,Math\nalpha,81.3,76.4\nbeta,69.9,68.1\n")
	agentDir := t.TempDir()
	path := router.SnapshotPath(agentDir)
	prices := map[string]router.Price{"prov/x": {In: 1, Out: 2}, "prov/y": {In: 0.5}}
	must(t, router.WriteSnapshot(path, router.Snapshot{Fetched: time.Now(), Models: map[string]map[string]float64{"old": {"coding": 1}}, Prices: prices}))

	got := runBin(t, bin, "", cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, table, flagRelease, "2027-01-01")
	want := fmt.Sprintf(RouterWrittenFmt, path, 2, "2027-01-01")
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("import = %+v, want %q", got, want)
	}
	snap, err := router.LoadSnapshot(path)
	must(t, err)
	if snap.Release != "2027-01-01" || len(snap.Prices) != 2 || snap.Prices["prov/y"] != (router.Price{In: 0.5}) {
		t.Fatalf("release/prices = %q %v", snap.Release, snap.Prices)
	}
	if _, stale := snap.Models["old"]; stale || len(snap.Models["alpha"]) != 2 || snap.Models["alpha"]["mathematics"] != 76.4 || snap.Models["alpha"]["instruction_following"] != 81.3 {
		t.Fatalf("models = %v", snap.Models)
	}

	got = runBin(t, bin, "", cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, table)
	if got.Code != exitOK || !strings.HasSuffix(got.Stdout, "release unknown\n") {
		t.Fatalf("a plain file name has no release: %+v", got)
	}
	snap, err = router.LoadSnapshot(path)
	must(t, err)
	if snap.Release != "" || len(snap.Prices) != 2 {
		t.Fatalf("release/prices = %q %v", snap.Release, snap.Prices)
	}
	must(t, os.WriteFile(path, []byte(`{"prices":{"prov/z":{"in":3}}}`), 0o600))
	got = runBin(t, bin, "", cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, table)
	if got.Code != exitOK {
		t.Fatalf("import over a model-less snapshot = %+v", got)
	}
	snap, err = router.LoadSnapshot(path)
	must(t, err)
	if len(snap.Prices) != 1 || snap.Prices["prov/z"] != (router.Price{In: 3}) {
		t.Fatalf("prices from a model-less snapshot = %v", snap.Prices)
	}
	must(t, os.WriteFile(path, []byte(`{`), 0o600))
	got = runBin(t, bin, "", cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, table)
	if got.Code != exitOK {
		t.Fatalf("import over an invalid snapshot = %+v", got)
	}
	snap, err = router.LoadSnapshot(path)
	must(t, err)
	if len(snap.Prices) != 0 {
		t.Fatalf("an invalid snapshot has no prices to keep: %v", snap.Prices)
	}
}

func TestRouterImportRejectsBadInputWithoutWriting(t *testing.T) {
	bin := build(t)
	dir := t.TempDir()
	agentDir := t.TempDir()
	path := router.SnapshotPath(agentDir)
	prices := map[string]router.Price{"prov/x": {In: 1}}
	must(t, router.WriteSnapshot(path, router.Snapshot{Fetched: time.Now(), Models: map[string]map[string]float64{"old": {"coding": 1}}, Prices: prices}))
	before := snapshotBytes(t, path)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing csv", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, filepath.Join(dir, "none.csv")}, "read the LiveBench csv " + filepath.Join(dir, "none.csv") + ": open " + filepath.Join(dir, "none.csv") + ": no such file or directory\n"},
		{"no scores", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, writeFixture(t, dir, "empty.csv", "Model,Overall\n")}, "read the LiveBench csv empty.csv: csv has no numeric scores\n"},
		{"malformed", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, writeFixture(t, dir, "bad.csv", "Model,Overall\n\"unterminated,2\n")}, "read the LiveBench csv bad.csv: "},
		{"missing categories", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, writeFixture(t, dir, "ok.csv", fixtureTable), flagCategories, filepath.Join(dir, "none.json")}, "read the LiveBench categories: open " + filepath.Join(dir, "none.json") + ": no such file or directory\n"},
		{"bad categories", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, writeFixture(t, dir, "ok.csv", fixtureTable), flagCategories, writeFixture(t, dir, "bad.json", "{")}, "read the LiveBench categories: invalid categories JSON: "},
		{"no overlap", []string{cmdRouter, routerImport, flagAgentDir, agentDir, flagCsv, writeFixture(t, dir, "ok.csv", fixtureTable), flagCategories, writeFixture(t, dir, "other.json", `{"Coding":["nope"]}`)}, "no csv column matches a category task\n"},
	}
	for _, c := range cases {
		got := runBin(t, bin, "", c.args...)
		if got.Code != exitFail || got.Stdout != "" || !strings.HasPrefix(got.Stderr, c.want) || !strings.HasSuffix(got.Stderr, "\n") || strings.HasSuffix(got.Stderr, "\n\n") {
			t.Errorf("%s: import = %+v, want exit %d and one stderr line starting with %q", c.name, got, exitFail, c.want)
		}
		if after := snapshotBytes(t, path); after != before {
			t.Errorf("%s: the existing snapshot must stay untouched", c.name)
		}
	}
	fresh := t.TempDir()
	got := runBin(t, bin, "", cmdRouter, routerImport, flagAgentDir, fresh, flagCsv, writeFixture(t, dir, "none.csv", "Model,Overall\n"))
	if got.Code != exitFail {
		t.Fatalf("import = %+v", got)
	}
	if _, err := os.Stat(router.SnapshotPath(fresh)); !os.IsNotExist(err) {
		t.Fatalf("no snapshot may be written on failure: %v", err)
	}
}

func TestRouterRefreshDownloadsTheTableAndItsCategories(t *testing.T) {
	bin := build(t)
	var tableRequests, categoryRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/data/") && strings.HasSuffix(r.URL.Path, ".csv") && r.URL.Path != "/data/missing.csv":
			tableRequests.Add(1)
			_, _ = w.Write([]byte(fixtureTable))
		case strings.HasPrefix(r.URL.Path, "/data/") && strings.HasSuffix(r.URL.Path, ".json") && r.URL.Path != "/data/missing.json":
			categoryRequests.Add(1)
			_, _ = w.Write([]byte(fixtureCategories))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	agentDir := t.TempDir()
	path := router.SnapshotPath(agentDir)
	prices := map[string]router.Price{"prov/x": {In: 1, Out: 2}}
	must(t, router.WriteSnapshot(path, router.Snapshot{Fetched: time.Now(), Models: map[string]map[string]float64{"old": {"coding": 1}}, Prices: prices}))

	got := runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagURL, srv.URL+"/data/table_2026_01_08.csv")
	want := fmt.Sprintf(RouterWrittenFmt, path, 3, "2026-01-08")
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("refresh = %+v, want %q", got, want)
	}
	if tableRequests.Load() != 1 || categoryRequests.Load() != 1 {
		t.Fatalf("requests = %d table, %d categories; want the category map derived from the table URL", tableRequests.Load(), categoryRequests.Load())
	}
	snap, err := router.LoadSnapshot(path)
	must(t, err)
	if snap.Release != "2026-01-08" || len(snap.Prices) != 1 || len(snap.Models) != 3 || snap.Models["beta"]["mathematics"] != 65 {
		t.Fatalf("snapshot = release %q prices %v models %v", snap.Release, snap.Prices, snap.Models["beta"])
	}

	got = runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagURL, srv.URL+"/data/custom.csv", flagCategoriesURL, srv.URL+"/data/categories_explicit.json", flagRelease, "2027-02-03")
	want = fmt.Sprintf(RouterWrittenFmt, path, 3, "2027-02-03")
	if got.Code != exitOK || got.Stdout != want {
		t.Fatalf("refresh with explicit urls = %+v, want %q", got, want)
	}
	if categoryRequests.Load() != 2 {
		t.Fatalf("an explicit --categories-url must be the only category fetch: %d", categoryRequests.Load())
	}

	before := snapshotBytes(t, path)
	got = runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagURL, srv.URL+"/data/table_2026_01_08.csv", flagCategoriesURL, srv.URL+"/data/missing.json")
	if got.Code != exitFail || got.Stdout != "" || got.Stderr != fmt.Sprintf(ErrRouterHTTPFmt, srv.URL+"/data/missing.json", "404 Not Found")+"\n" || snapshotBytes(t, path) != before {
		t.Fatalf("a failed category download must not touch the snapshot: %+v", got)
	}
	got = runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagURL, srv.URL+"/data/missing.csv")
	if got.Code != exitFail || !strings.HasPrefix(got.Stderr, fmt.Sprintf(ErrRouterHTTPFmt, srv.URL+"/data/missing.csv", "404 Not Found")) || snapshotBytes(t, path) != before {
		t.Fatalf("a failed table download must not touch the snapshot: %+v", got)
	}
	got = runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagURL, "http://127.0.0.1:1/table.csv")
	if got.Code != exitFail || !strings.HasPrefix(got.Stderr, "download http://127.0.0.1:1/table.csv: ") {
		t.Fatalf("an unreachable host must fail: %+v", got)
	}
}

func TestRouterURLHelpers(t *testing.T) {
	if got := categoriesURLFor("https://livebench.github.io/table_2026_01_08.csv"); got != "https://livebench.github.io/categories_2026_01_08.json" {
		t.Fatalf("categoriesURLFor = %q", got)
	}
	if categoriesURLFor("https://example.org/models.csv") != "" || categoriesURLFor("https://example.org/table.csv") != "" || categoriesURLFor("table_2026_01_08.csv") != "categories_2026_01_08.json" {
		t.Fatal("categoriesURLFor must follow the LiveBench file names only")
	}
	if releaseFromName("table_2026_01_08.csv") != "2026-01-08" || releaseFromName("scores.csv") != "" || releaseFromName("xtable_2026_01_08.csv") != "" {
		t.Fatal("releaseFromName mismatch")
	}
	if DefaultLiveBenchSite != "https://livebench.ai/" || routerHTTPTimeout != 30*time.Second {
		t.Fatal("default LiveBench site mismatch")
	}
}

const fixtureSiteTable = `model,long_agentic,reasoning,coding,browser,data_analysis,research,design
alpha,74.2,91.7,89.7,89.8,80.3,88.5,81.6
beta,47.9,82.4,77.6,69.5,53.1,84.3,79.3
`

const fixtureSiteCategories = `{"Long Agentic":["long_agentic"],"Reasoning":["reasoning"],"Coding":["coding"],"Browser":["browser"],"Data Analysis":["data_analysis"],"Research":["research"],"Design":["design"],"_overall_weights":{"Long Agentic":2.0}}`

func TestRouterRefreshFindsTheLatestSiteRelease(t *testing.T) {
	bin := build(t)
	var requests []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.RequestURI())
		mu.Unlock()
		switch r.URL.Path {
		case "/lb/":
			_, _ = w.Write([]byte(`<html><script defer="defer" src="./static/js/main.abc.js"></script></html>`))
		case "/lb/static/js/main.abc.js":
			_, _ = w.Write([]byte(`const a="?v=42";Yt=["20261014","20261025","20261106"],en=["2024-06-24"];x=["20261201"]`))
		case "/lb/data/20261106/table.csv":
			_, _ = w.Write([]byte(fixtureSiteTable))
		case "/lb/data/20261106/categories.json":
			_, _ = w.Write([]byte(fixtureSiteCategories))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	agentDir := t.TempDir()
	path := router.SnapshotPath(agentDir)

	got := runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagSite, srv.URL+"/lb")
	want := fmt.Sprintf(RouterWrittenFmt, path, 2, "2026-11-06")
	if got.Code != exitOK || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("refresh = %+v, want %q", got, want)
	}
	mu.Lock()
	seen := strings.Join(requests, " ")
	mu.Unlock()
	if !strings.Contains(seen, "/lb/data/20261201/table.csv?v=42") || !strings.Contains(seen, "/lb/data/20261106/table.csv?v=42") || !strings.Contains(seen, "/lb/data/20261106/categories.json?v=42") {
		t.Fatalf("requests = %s; want the newest release first, falling back, with the cache buster", seen)
	}
	snap, err := router.LoadSnapshot(path)
	must(t, err)
	if snap.Release != "2026-11-06" || snap.Models["alpha"]["long_agentic"] != 74.2 || snap.Models["beta"]["design"] != 79.3 || len(snap.Models["alpha"]) != 7 {
		t.Fatalf("snapshot = %q %v", snap.Release, snap.Models)
	}

	before := snapshotBytes(t, path)
	got = runBin(t, bin, "", cmdRouter, routerRefresh, flagAgentDir, agentDir, flagSite, srv.URL+"/missing/")
	if got.Code != exitFail || snapshotBytes(t, path) != before {
		t.Fatalf("a missing site must fail without writing: %+v", got)
	}
}
