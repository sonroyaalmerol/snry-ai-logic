package main

import (
	"fmt"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/install"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/worker"
)

var version = rpc.Version

const (
	cmdServe     = "serve"
	cmdScout     = "scout"
	cmdVersion   = "version"
	cmdDescribe  = "describe"
	cmdRouter    = "router"
	cmdMCP       = "mcp"
	cmdHook      = "hook"
	cmdInstall   = "install"
	cmdUninstall = "uninstall"

	flagAgentDir      = "--agent-dir"
	flagCsv           = "--csv"
	flagCategories    = "--categories"
	flagURL           = "--url"
	flagCategoriesURL = "--categories-url"
	flagRelease       = "--release"
	flagSite          = "--site"
	flagHost          = "--host"
	flagPrefix        = "--prefix"
	flagForce         = "--force"
	flagDryRun        = "--dry-run"

	defaultTarget = "pi"

	routerImport  = "import"
	routerRefresh = "refresh"

	scoutFiles  = "files"
	scoutSearch = "search"
	scoutRead   = "read"
	scoutSkill  = "skill"
	scoutRemote = "remote"
	scoutKube   = "kube"

	hookEvents = "pre-tool-use|session-start|stop"
)

const (
	UsageReasonFmt = "snry-mwp: %v\n\n"
	UsageFmt       = `Usage: snry-mwp <command> [args]

Commands:
  serve                  NDJSON JSON-RPC 2.0 on stdin/stdout until EOF.
  scout files <params>   %s
  scout search <params>  %s
  scout read <params>    %s
  scout skill <params>   %s
  scout remote <params>  %s
  scout kube <params>    %s
  version                Print the version reported by init.
  describe [--agent-dir DIR]
                         Print the tool and command descriptions as JSON for the model preferences in DIR/mwp-models.json, or without preferences when the file is absent. An invalid file exits 1.
  router import --agent-dir DIR --csv FILE [--categories FILE] [--release DATE]
                         Write the router's LiveBench snapshot DIR/mwp-livebench.json from a leaderboard CSV (per-task columns averaged through --categories, a category-to-tasks JSON) while keeping the prices already in the snapshot. Bad input exits 1 without writing.
  router refresh --agent-dir DIR [--site URL | --url URL [--categories-url URL]] [--release DATE]
                         Download the latest LiveBench release listed by the leaderboard page (default site: livebench.ai), or the table at --url, with its category map, then write the snapshot like import. A failed download exits 1 without writing.
  mcp                    Serve the MWP tools to the agy CLI over MCP stdio (newline-delimited JSON-RPC 2.0 on stdin/stdout): initialize, ping, tools/list and tools/call. The workspace comes from the client's roots or SNRY_MWP_AGY_WORKSPACE; state lives in SNRY_MWP_AGY_DIR, else XDG_CONFIG_HOME/snry-mwp/agy, else ~/.config/snry-mwp/agy. Logs go to stderr only.
  hook <event>           Run one agy hook (%s) on the JSON payload read from stdin. pre-tool-use prints {"decision":"deny","reason":...} when the active MWP stage forbids the tool, session-start injects the active stage as a system message ({"injectSteps":[{"systemMessage":{"systemMessage":...}}]}) and stop asks for a continuation ({"decision":"continue","reason":...}) while a stage has no handoff. Always exits 0; failures are logged to stderr and the call is allowed.
  install [target] [--host HOST] [--prefix DIR] [--agent-dir DIR] [--force] [--dry-run]
                         Copy the running binary into DIR (default: ~/.local/share/snry-mwp) and set up the host target: pi (the default) links the adapter into the agent directory as the snry-mwp-pi extension and copies the workflow contracts there; agy writes the plugin into DIR/adapters/agy (plugin.json, mcp_config.json and hooks.json pointing at DIR/bin/snry-mwp, plus the rules), links it into agy's config directory (--agent-dir, default ~/.gemini/config) as plugins/snry-mwp, copies the contracts into the state directory (SNRY_MWP_AGY_DIR, else XDG_CONFIG_HOME/snry-mwp/agy, else ~/.config/snry-mwp/agy) and prints notes about missing prerequisites. --host selects the target like the positional argument. --force replaces a link that points elsewhere, --dry-run prints the actions without writing. Models come from what Pi and the agy CLI list; the optional mwp-models.json only sets role preferences. A conflicting link exits 1.
  uninstall [target] [--host HOST] [--prefix DIR] [--agent-dir DIR] [--dry-run]
                         Remove what install recorded for target: the link, the contracts, the binary and the prefix, keeping runs/ and mwp-models.json. %s

Scout params is one JSON object with the tool arguments, evaluated in the current directory:
  files   {"query": "<path fragment>"}
  search  {"query": "<text>", "path": "<optional repository-relative scope>"}
  read    {"path": "<file>", "line": 1, "limit": 60}
  skill   {"name": "<installed skill>", "path": "SKILL.md", "line": 1, "limit": 60}
  remote  {"op": "targets"} or {"op": "read|list|find|search|stat|probe", "target": "<name>", ...}
  kube    {"target": "<name>", "verb": "get|describe|logs|top|events|api-resources|explain|version|auth-can-i", ...}
Scout prints the tool text and one newline to stdout. On failure it prints the reason to stderr and exits 1.
`
	ErrMissingCommand    = "missing command"
	ErrUnknownCommandFmt = "unknown command %q"
	ErrUnexpectedArgsFmt = "%s takes no arguments"
	ErrDescribeArgs      = "usage: snry-mwp describe [--agent-dir DIR]"
	ErrScoutArgs         = "usage: snry-mwp scout files|search|read|skill|remote|kube <params>"
	ErrUnknownScoutFmt   = "unknown scout tool %q"
	ErrScoutParamsFmt    = "invalid scout params: %v"
	ErrScoutMissingFmt   = "scout params must include %q"
	ErrHookArgs          = "usage: snry-mwp hook <event> with event one of " + hookEvents
	ErrHomeFmt           = "find the home directory: %v"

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

	ErrInstallFlagFmt         = "unknown %s flag %q"
	ErrInstallFlagValueFmt    = "%s flag %s needs a value"
	ErrInstallTargetsFmt      = "%s takes at most one target"
	ErrInstallHostConflictFmt = "%s takes %s or a positional target, not both: %q and %q differ"
	ErrUninstallFlagFmt       = "uninstall takes no %s"
	ErrInstallExeFmt          = "locate the snry-mwp binary: %v"
	InstallLineFmt            = "%s %s\n"
	InstallLinkFmt            = "%s %s -> %s\n"
	InstallHintFmt            = "note: %s\n"
	InstallDoneFmt            = "installed snry-mwp %s for %s\n"
	UninstallDoneFmt          = "uninstalled snry-mwp for %s\n"
	InstallDryRunFmt          = "would install snry-mwp %s for %s\n"
	UninstallDryRunFmt        = "would uninstall snry-mwp for %s\n"
	InstallTargetsFmt         = "Targets: %s; the default target is %s."
)

var usageText = fmt.Sprintf(UsageFmt, worker.ScoutFilesDesc, worker.ScoutSearchDesc, worker.ScoutReadDesc, worker.ScoutSkillDesc, worker.ScoutRemoteDesc, worker.ScoutKubeDesc, hookEvents, fmt.Sprintf(InstallTargetsFmt, strings.Join(install.Names(), ", "), defaultTarget))
