package rpc_test

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
)

func infoFrames(h *harness) int {
	return len(h.received(rpc.MethodModelsInfo))
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(0, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestRemoteModelsInfoExpiresAfterTTL(t *testing.T) {
	h := newHarness(t)
	h.init()
	want := ports.ModelInfo{CostIn: 1, CostOut: 2, ContextWindow: 1000, MaxTokens: 10}
	h.fake.InfoFn = func(_, _ string) (ports.ModelInfo, bool) { return want, true }
	clock := newFakeClock()
	h.server.Host().(*rpc.RemoteHost).SetInfoNow(clock.Now)
	informer := h.server.Host().Models().(ports.ModelInfoer)

	check := func(step string, frames int) {
		t.Helper()
		info, ok := informer.Info("p", "ttl")
		if !ok || info != want || infoFrames(h) != frames {
			t.Fatalf("%s: info p/ttl = %+v, %v, %d frames, want %+v, %v, %d frames", step, info, ok, infoFrames(h), want, true, frames)
		}
	}

	check("first call", 1)
	clock.Advance(rpc.InfoTTL - time.Nanosecond)
	check("one nanosecond before the ttl", 1)
	clock.Advance(time.Nanosecond)
	check("at the ttl", 2)
	check("right after the refresh", 2)
	clock.Advance(2 * rpc.InfoTTL)
	check("well past the ttl", 3)
	check("right after the second refresh", 3)
}

func TestRemoteModelsInfoCachesPerConnection(t *testing.T) {
	h := newHarness(t)
	h.init()
	known := map[string]ports.ModelInfo{
		"a": {CostIn: 1, CostOut: 2, CacheRead: 0.1, ContextWindow: 128000, MaxTokens: 8192},
		"b": {CostIn: 3, CostOut: 4, CacheRead: 0.2, ContextWindow: 200000, MaxTokens: 32768},
	}
	var calls atomic.Int32
	h.fake.InfoFn = func(_, id string) (ports.ModelInfo, bool) {
		calls.Add(1)
		info, ok := known[id]
		return info, ok
	}
	informer := h.server.Host().Models().(ports.ModelInfoer)

	for i := range 2 {
		info, ok := informer.Info("p", "a")
		if !ok || info != known["a"] {
			t.Fatalf("info p/a #%d = %+v, %v", i+1, info, ok)
		}
	}
	if infoFrames(h) != 1 || calls.Load() != 1 {
		t.Fatalf("repeated info for p/a = %d frames, %d adapter calls, want 1", infoFrames(h), calls.Load())
	}

	other := h.server.Host().Models().(ports.ModelInfoer)
	if info, ok := other.Info("p", "a"); !ok || info != known["a"] || infoFrames(h) != 1 {
		t.Fatalf("a second Models value must share the host cache: %+v, %v, %d frames", info, ok, infoFrames(h))
	}

	if info, ok := informer.Info("p", "b"); !ok || info != known["b"] || infoFrames(h) != 2 {
		t.Fatalf("info p/b = %+v, %v, %d frames, want 2", info, ok, infoFrames(h))
	}

	for i := range 2 {
		if info, ok := informer.Info("p", "missing"); ok || info != (ports.ModelInfo{}) {
			t.Fatalf("info p/missing #%d = %+v, %v", i+1, info, ok)
		}
	}
	if infoFrames(h) != 4 || calls.Load() != 4 {
		t.Fatalf("a missing model must be retried: %d frames, %d adapter calls, want 4", infoFrames(h), calls.Load())
	}
}

func TestRemoteModelsInfoRetriesAfterRPCError(t *testing.T) {
	h := newHarness(t)
	h.init()
	want := ports.ModelInfo{CostIn: 1, CostOut: 2, ContextWindow: 1000, MaxTokens: 10}
	h.fake.InfoFn = func(_, _ string) (ports.ModelInfo, bool) { return want, true }
	var failing atomic.Bool
	failing.Store(true)
	h.peer.SetHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method == rpc.MethodModelsInfo && failing.CompareAndSwap(true, false) {
			return nil, &rpc.Error{Code: rpc.CodeInternalError, Message: "adapter is gone"}
		}
		return h.adapter.Dispatch(ctx, method, params)
	})
	informer := h.server.Host().Models().(ports.ModelInfoer)

	if info, ok := informer.Info("p", "flaky"); ok || info != (ports.ModelInfo{}) {
		t.Fatalf("info must fail closed on an RPC error: %+v, %v", info, ok)
	}
	if infoFrames(h) != 0 {
		t.Fatalf("the failed call must not reach the adapter: %d frames", infoFrames(h))
	}
	if info, ok := informer.Info("p", "flaky"); !ok || info != want || infoFrames(h) != 1 {
		t.Fatalf("an RPC error must not be cached: %+v, %v, %d frames, want 1", info, ok, infoFrames(h))
	}
	if info, ok := informer.Info("p", "flaky"); !ok || info != want || infoFrames(h) != 1 {
		t.Fatalf("the recovered result must be cached: %+v, %v, %d frames, want 1", info, ok, infoFrames(h))
	}
}

func TestRemoteModelsInfoConcurrentMissesAgree(t *testing.T) {
	h := newHarness(t)
	h.init()
	want := ports.ModelInfo{CostIn: 1, CostOut: 2, ContextWindow: 1000, MaxTokens: 10}
	var calls atomic.Int32
	h.fake.InfoFn = func(_, _ string) (ports.ModelInfo, bool) {
		calls.Add(1)
		time.Sleep(5 * time.Millisecond)
		return want, true
	}
	informer := h.server.Host().Models().(ports.ModelInfoer)

	const goroutines = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	infos := make([]ports.ModelInfo, goroutines)
	oks := make([]bool, goroutines)
	for i := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			infos[i], oks[i] = informer.Info("p", "c")
		}()
	}
	close(start)
	wg.Wait()

	for i := range goroutines {
		if !oks[i] || infos[i] != want {
			t.Fatalf("goroutine %d = %+v, %v, want %+v", i, infos[i], oks[i], want)
		}
	}
	if frames, served := infoFrames(h), int(calls.Load()); frames < 1 || frames > goroutines || served != frames {
		t.Fatalf("concurrent misses = %d frames, %d adapter calls, want between 1 and %d", frames, served, goroutines)
	}
	settled := infoFrames(h)
	if info, ok := informer.Info("p", "c"); !ok || info != want || infoFrames(h) != settled {
		t.Fatalf("the settled result must be cached: %+v, %v, %d frames before, %d after", info, ok, settled, infoFrames(h))
	}
}
