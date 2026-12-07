package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/sonroyaalmerol/snry-ai-logic/engine"
	"github.com/sonroyaalmerol/snry-ai-logic/rpc"
	"github.com/sonroyaalmerol/snry-ai-logic/worker"
)

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

func main() {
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
		if len(rest) > 0 {
			return usage(stderr, fmt.Errorf(ErrUnexpectedArgsFmt, cmdDescribe))
		}
		return describe(stdout, stderr)
	}
	return usage(stderr, fmt.Errorf(ErrUnknownCommandFmt, command))
}

func describe(stdout, stderr io.Writer) int {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(engine.Describe()); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

func serve(stdin io.Reader, stdout, stderr io.Writer) int {
	conn := rpc.NewConn(stdin, stdout)
	rpc.NewServer(conn, rpc.WithVersion(version))
	if err := conn.Serve(context.Background()); err != nil {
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
