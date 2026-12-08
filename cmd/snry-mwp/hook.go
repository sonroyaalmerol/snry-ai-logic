package main

import (
	"context"
	"io"
	"os"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/agyhost"
)

func hookCommand(event string, stdin io.Reader, stdout, stderr io.Writer) int {
	home, _ := os.UserHomeDir()
	return agyhost.RunHook(context.Background(), event, stdin, stdout, stderr, agyhost.HookDeps{Getenv: os.Getenv, Home: home})
}
