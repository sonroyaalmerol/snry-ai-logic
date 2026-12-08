package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/mcp"
)

const serverName = "snry-mwp"

func mcpCommand(stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home, err := os.UserHomeDir()
	stateDir := agyhost.StateDir(os.Getenv, home)
	switch {
	case stateDir == "" && err != nil:
		return fail(stderr, fmt.Errorf(ErrHomeFmt, err))
	case stateDir == "":
		return fail(stderr, agyhost.ErrNoStateDir)
	}
	handler := agyhost.NewLazyHandler(agyhost.Options{StateDir: stateDir, Log: stderr}, nil)
	if err := mcp.Serve(ctx, stdin, stdout, handler, mcp.ServerInfo{Name: serverName, Version: version}); err != nil && ctx.Err() == nil {
		return fail(stderr, err)
	}
	return exitOK
}
