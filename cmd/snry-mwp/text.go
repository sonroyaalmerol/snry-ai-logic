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
  describe               Print the tool and command descriptions as JSON, without an agent directory.

Scout params is one JSON object with the tool arguments, evaluated in the current directory:
  files   {"query": "<path fragment>"}
  search  {"query": "<text>", "path": "<optional repository-relative scope>"}
  read    {"path": "<file>", "line": 1, "limit": 60}
Scout prints the tool text and one newline to stdout. On failure it prints the reason to stderr and exits 1.
`
	ErrMissingCommand    = "missing command"
	ErrUnknownCommandFmt = "unknown command %q"
	ErrUnexpectedArgsFmt = "%s takes no arguments"
	ErrScoutArgs         = "usage: snry-mwp scout files|search|read <params>"
	ErrUnknownScoutFmt   = "unknown scout tool %q"
	ErrScoutParamsFmt    = "invalid scout params: %v"
	ErrScoutMissingFmt   = "scout params must include %q"
)

var usageText = fmt.Sprintf(UsageFmt, worker.ScoutFilesDesc, worker.ScoutSearchDesc, worker.ScoutReadDesc)
