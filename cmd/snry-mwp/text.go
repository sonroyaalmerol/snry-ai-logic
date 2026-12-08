package main

import (
	"fmt"

	"github.com/sonroyaalmerol/snry-ai-logic/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/worker"
)

var version = rpc.Version

const (
	cmdServe    = "serve"
	cmdScout    = "scout"
	cmdVersion  = "version"
	cmdDescribe = "describe"
	cmdRouter   = "router"

	flagAgentDir      = "--agent-dir"
	flagCsv           = "--csv"
	flagCategories    = "--categories"
	flagURL           = "--url"
	flagCategoriesURL = "--categories-url"
	flagRelease       = "--release"
	flagSite          = "--site"

	routerImport  = "import"
	routerRefresh = "refresh"

	scoutFiles  = "files"
	scoutSearch = "search"
	scoutRead   = "read"
)

const (
	UsageReasonFmt = "snry-mwp: %v\n\n"
	UsageFmt       = `Usage: snry-mwp <command> [args]

Commands:
  serve                  NDJSON JSON-RPC 2.0 on stdin/stdout until EOF.
  scout files <params>   %s
  scout search <params>  %s
  scout read <params>    %s
  version                Print the version reported by init.
  describe [--agent-dir DIR]
                         Print the tool and command descriptions as JSON for the models in DIR/mwp-models.json, or for the default models without --agent-dir. An invalid file exits 1.
  router import --agent-dir DIR --csv FILE [--categories FILE] [--release DATE]
                         Write the router's LiveBench snapshot DIR/mwp-livebench.json from a leaderboard CSV (per-task columns averaged through --categories, a category-to-tasks JSON) while keeping the prices already in the snapshot. Bad input exits 1 without writing.
  router refresh --agent-dir DIR [--site URL | --url URL [--categories-url URL]] [--release DATE]
                         Download the latest LiveBench release listed by the leaderboard page (default site: livebench.ai), or the table at --url, with its category map, then write the snapshot like import. A failed download exits 1 without writing.

Scout params is one JSON object with the tool arguments, evaluated in the current directory:
  files   {"query": "<path fragment>"}
  search  {"query": "<text>", "path": "<optional repository-relative scope>"}
  read    {"path": "<file>", "line": 1, "limit": 60}
Scout prints the tool text and one newline to stdout. On failure it prints the reason to stderr and exits 1.
`
	ErrMissingCommand    = "missing command"
	ErrUnknownCommandFmt = "unknown command %q"
	ErrUnexpectedArgsFmt = "%s takes no arguments"
	ErrDescribeArgs      = "usage: snry-mwp describe [--agent-dir DIR]"
	ErrScoutArgs         = "usage: snry-mwp scout files|search|read <params>"
	ErrUnknownScoutFmt   = "unknown scout tool %q"
	ErrScoutParamsFmt    = "invalid scout params: %v"
	ErrScoutMissingFmt   = "scout params must include %q"

	DefaultLiveBenchSite = "https://livebench.ai/"

	ErrRouterArgs           = "usage: snry-mwp router import|refresh [flags]"
	ErrUnknownRouterFmt     = "unknown router command %q"
	ErrRouterFlagFmt        = "unknown router flag %q"
	ErrRouterFlagValueFmt   = "router flag %s needs a value"
	ErrRouterImportNeeds    = "router import needs --agent-dir DIR and --csv FILE"
	ErrRouterImportURL      = "router import reads local files; use router refresh to download"
	ErrRouterRefreshNeeds   = "router refresh needs --agent-dir DIR"
	ErrRouterRefreshFiles   = "router refresh downloads the table; use router import for local files"
	ErrRouterCSVFmt         = "read the LiveBench csv %s: %v"
	ErrRouterCategoriesFmt  = "read the LiveBench categories: %v"
	ErrRouterDownloadFmt    = "download %s: %v"
	ErrRouterSiteAndURL     = "router refresh takes --site or --url, not both"
	ErrRouterCategoriesOnly = "router refresh --categories-url needs --url"
	ErrRouterSiteFmt        = "router refresh --site %q is not an absolute URL"
	ErrRouterDiscoverFmt    = "find the latest LiveBench release on %s: %v"
	ErrRouterHTTPFmt        = "download %s: %s"
	RouterWrittenFmt        = "wrote %s: %d models, release %s\n"
	RouterReleaseUnknown    = "unknown"
)

var usageText = fmt.Sprintf(UsageFmt, worker.ScoutFilesDesc, worker.ScoutSearchDesc, worker.ScoutReadDesc)
