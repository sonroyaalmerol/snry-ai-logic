package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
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

func TestNewSessionDropsSetupWhenTheCallFails(t *testing.T) {
	coreIn, peerOut := io.Pipe()
	peerIn, coreOut := io.Pipe()
	core := NewConn(coreIn, coreOut)
	peer := NewConn(peerIn, peerOut)
	peer.SetHandler(func(context.Context, string, json.RawMessage) (any, error) {
		return nil, errors.New("adapter is gone")
	})
	go func() { _ = core.Serve(context.Background()) }()
	go func() { _ = peer.Serve(context.Background()) }()
	t.Cleanup(func() {
		core.Close()
		peer.Close()
		_ = coreIn.Close()
		_ = coreOut.Close()
		_ = peerIn.Close()
		_ = peerOut.Close()
	})
	host := newRemoteHost(core)
	ran := false
	_, err := host.Session().NewSession(context.Background(), ports.NewSessionSpec{Setup: func(string) error { ran = true; return nil }})
	if err == nil || err.Error() != "adapter is gone" || ran {
		t.Fatalf("newSession = %v (setup ran: %v)", err, ran)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.setups) != 0 {
		t.Fatalf("setups = %d, want the failed call's closure dropped", len(host.setups))
	}
}
