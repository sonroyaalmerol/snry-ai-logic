package portstest

import (
	"context"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/ports"
)

func TestFakeImplementsHost(t *testing.T) {
	var host ports.Host = New(t.TempDir(), t.TempDir())
	host.UI().Notify(ports.LevelInfo, "ready")
	host.UI().SetStatus("mwp", "MWP run-abc123: Research")
	host.UI().SetWidget("mwp-workers", []string{"line 1"})
	host.UI().SetWidget("mwp-workers", nil)
	host.Session().AppendEntry("mwp-worker-receipt", map[string]string{"runId": "run-abc123"})
	host.Session().SendUserMessage("hello", ports.SendOpts{ExpandTemplates: true})
	host.Tools().SetActive([]string{"read", "mwp_handoff"})

	f := host.(*Fake)
	f.SelectFn = func(_ context.Context, _ string, options []string) (string, bool) {
		return options[0], true
	}
	got, ok := host.UI().Select(context.Background(), "pick", []string{"a", "b"})
	if !ok || got != "a" {
		t.Fatalf("unexpected select result: %q, %v", got, ok)
	}
	if len(f.Notifies) != 1 || f.Notifies[0].Message != "ready" {
		t.Fatalf("unexpected notifies: %+v", f.Notifies)
	}
	if len(f.Widgets) != 2 || f.Widgets[1].Lines != nil {
		t.Fatalf("unexpected widgets: %+v", f.Widgets)
	}
	if entries := host.Session().CustomEntries("mwp-worker-receipt"); len(entries) != 1 {
		t.Fatalf("expected 1 receipt entry, got %d", len(entries))
	}
	if !host.Models().SetModel(ports.ModelRef{Provider: "zai", ID: "glm-5.4"}) {
		t.Fatal("expected SetModel to succeed")
	}
	if cur := host.Models().Current(); cur == nil || cur.Key() != "zai/glm-5.4" {
		t.Fatalf("unexpected current model: %+v", cur)
	}
}
