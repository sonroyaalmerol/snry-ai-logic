package rpc

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestRemoteCallsAreBoundedWhenThePeerStaysSilent(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	t.Cleanup(func() {
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	go func() { _, _ = io.Copy(io.Discard, peerIn) }()
	core := NewConn(coreIn, coreOut)
	t.Cleanup(core.Close)
	go func() { _ = core.Serve(context.Background()) }()
	previous := remoteCallTimeout
	remoteCallTimeout = 50 * time.Millisecond
	t.Cleanup(func() { remoteCallTimeout = previous })
	host := NewServer(core).Host()

	checks := []struct {
		name string
		call func() bool
	}{
		{"isIdle", func() bool { return host.Session().IsIdle() }},
		{"hasUI", func() bool { return host.UI().HasUI() }},
		{"current", func() bool { return host.Models().Current() != nil }},
		{"all", func() bool { return len(host.Tools().All()) != 0 }},
		{"agentDir", func() bool { return host.Env().AgentDir() != "" }},
	}
	for _, check := range checks {
		start := time.Now()
		if check.call() {
			t.Fatalf("%s must fail closed when the peer never replies", check.name)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("%s took %v", check.name, elapsed)
		}
	}
}
