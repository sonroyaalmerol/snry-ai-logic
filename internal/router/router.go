package router

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
)

const (
	summaryEntries  = 3
	defaultInTokens = 2000
	dateLayout      = "2006-01-02"
)

type Decision struct {
	Excluded []string
	Dist     map[string]float64
	Ranked   []Scored
	Source   string
	Notes    []string
}

type Deps struct {
	Cfg        modelconfig.Router
	Models     ports.Models
	AgentDir   string
	Now        func() time.Time
	Classifier *Classifier
	Quota      func(ctx context.Context, key string) (float64, bool)
}

type snapshotEntry struct {
	modTime time.Time
	size    int64
	snap    Snapshot
	err     error
}

var (
	snapshotMu  sync.Mutex
	snapshotMem = map[string]snapshotEntry{}
)

func Order(ctx context.Context, deps Deps, stage, prompt string, keys []string) Decision {
	cfg := deps.Cfg
	keys, excluded := cfg.FilterEligible(keys)
	var notes []string
	if len(excluded) > 0 {
		notes = append(notes, fmt.Sprintf("router: ineligible (%s): %s", modelconfig.IneligibleProprietary, strings.Join(excluded, ", ")))
	}
	path := cfg.DataPath
	if path == "" {
		path = SnapshotPath(deps.AgentDir)
	}
	snap, err := loadSnapshot(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Decision{Excluded: excluded, Notes: append(notes, fmt.Sprintf("router: LiveBench snapshot missing at %s; keeping the configured order", path))}
		}
		return Decision{Excluded: excluded, Notes: append(notes, fmt.Sprintf("router: LiveBench snapshot at %s is unusable: %v; keeping the configured order", path, err))}
	}
	if days := staleDays(cfg); snap.Stale(deps.now(), days) {
		if snap.Fetched.IsZero() {
			notes = append(notes, fmt.Sprintf("router: LiveBench snapshot has no fetched date; refresh it (stale after %d days)", days))
		} else {
			notes = append(notes, fmt.Sprintf("router: LiveBench snapshot from %s is older than %d days", snap.Fetched.Format(dateLayout), days))
		}
	}
	classifier := deps.Classifier
	if classifier == nil {
		classifier = defaultClassifier
	}
	dist, source := classifier.Distribution(ctx, deps.Models, cfg, stage, prompt, DeciderReady(deps.Models, cfg))
	est := Estimate{InTokens: len(prompt) / 4, OutTokens: cfg.OutTokensFor(stage)}
	if est.InTokens == 0 {
		est.InTokens = defaultInTokens
	}
	ranked, outcome := rankCapped(cfg, snap, stage, dist, candidates(ctx, deps, keys), est)
	notes = append(notes, summary(source, ranked))
	switch outcome {
	case ceilingApplied:
		notes = append(notes, fmt.Sprintf("router: tier ceiling %s for %s; above-ceiling models kept as fallbacks", cfg.MaxTierFor(stage), stage))
	case ceilingYielded:
		notes = append(notes, fmt.Sprintf("router: no candidate within tier %s meets the floor; allowing higher tiers", cfg.MaxTierFor(stage)))
	}
	if dominated := Dominated(ranked); len(dominated) > 0 {
		notes = append(notes, "router: Pareto-dominated: "+strings.Join(dominated, ", "))
	}
	return Decision{Excluded: excluded, Dist: dist, Ranked: ranked, Source: source, Notes: notes}
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func ApplyOrder(keys []string, d Decision, demote map[string]bool) []string {
	present := make(map[string]bool, len(keys))
	for _, key := range keys {
		present[key] = !slices.Contains(d.Excluded, key)
	}
	out := make([]string, 0, len(keys))
	added := make(map[string]bool, len(keys))
	add := func(key string) {
		if present[key] && !added[key] && !demote[key] {
			added[key] = true
			out = append(out, key)
		}
	}
	for _, s := range d.Ranked {
		add(s.Key)
	}
	for _, key := range keys {
		add(key)
	}
	for _, key := range keys {
		if present[key] && demote[key] && !added[key] {
			added[key] = true
			out = append(out, key)
		}
	}
	return out
}

func staleDays(cfg modelconfig.Router) int {
	if cfg.StaleDays > 0 {
		return cfg.StaleDays
	}
	return modelconfig.DefaultRouter().StaleDays
}

func DeciderReady(models ports.Models, cfg modelconfig.Router) bool {
	if models == nil {
		return false
	}
	provider, id, ok := strings.Cut(cfg.Decider, "/")
	if !ok {
		return false
	}
	if cfg.ClassifyMode() {
		_, ok := models.(ports.ModelClassifier)
		return ok
	}
	_, found := models.Find(provider, id)
	return found
}

func candidates(ctx context.Context, deps Deps, keys []string) []Candidate {
	var informer ports.ModelInfoer
	if deps.Models != nil {
		informer, _ = deps.Models.(ports.ModelInfoer)
	}
	out := make([]Candidate, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cand := Candidate{Key: key}
		provider, id, _ := strings.Cut(key, "/")
		if informer != nil {
			cand.Info, cand.HasInfo = informer.Info(provider, id)
		}
		if deps.Quota != nil && slices.Contains(deps.Cfg.QuotaProviders, provider) {
			cand.QuotaUtil, cand.HasQuota = deps.Quota(ctx, key)
		}
		out = append(out, cand)
	}
	return out
}

func summary(source string, ranked []Scored) string {
	if len(ranked) == 0 {
		return fmt.Sprintf("router[%s]: no candidates", source)
	}
	top := ranked[:min(len(ranked), summaryEntries)]
	parts := make([]string, 0, len(top))
	for _, s := range top {
		parts = append(parts, fmt.Sprintf("%s U=%.2f [%s]", s.Key, s.U, s.Tier))
	}
	return fmt.Sprintf("router[%s]: %s", source, strings.Join(parts, " | "))
}

func loadSnapshot(path string) (Snapshot, error) {
	info, statErr := os.Stat(path)
	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	if statErr == nil {
		if entry, ok := snapshotMem[path]; ok && entry.modTime.Equal(info.ModTime()) && entry.size == info.Size() {
			return entry.snap, entry.err
		}
	}
	snap, err := LoadSnapshot(path)
	entry := snapshotEntry{snap: snap, err: err}
	if statErr == nil {
		entry.modTime = info.ModTime()
		entry.size = info.Size()
	}
	snapshotMem[path] = entry
	return snap, err
}
