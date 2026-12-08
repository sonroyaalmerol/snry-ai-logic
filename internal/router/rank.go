package router

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/modelconfig"
	"github.com/sonroyaalmerol/snry-ai-logic/internal/ports"
)

const (
	quotaFloor        = 0.0005
	retryAllowance    = 1.05
	unknownQuotaUtil  = 0.5
	unknownQuality    = 0.5
	fallbackReference = 1
	minCost           = 1e-9
	scoreScale        = 100
)

type Candidate struct {
	Key       string
	Info      ports.ModelInfo
	HasInfo   bool
	QuotaUtil float64
	HasQuota  bool
}

type Estimate struct {
	InTokens  int
	OutTokens int
}

type Scored struct {
	Key   string
	Q     float64
	C     float64
	U     float64
	Known bool
}

type ranking struct {
	scored Scored
	priced bool
	window int
}

func ProviderOf(key string) string {
	provider, _, _ := strings.Cut(key, "/")
	return provider
}

func ModelName(cfg modelconfig.Router, key string) string {
	if name, ok := cfg.Aliases[key]; ok && name != "" {
		return name
	}
	if _, id, ok := strings.Cut(key, "/"); ok {
		return id
	}
	return key
}

func Rank(cfg modelconfig.Router, snap Snapshot, stage string, dist map[string]float64, cands []Candidate, est Estimate) []Scored {
	items := make([]ranking, len(cands))
	var priced []float64
	for i, cand := range cands {
		q, known := quality(cfg, snap, cand.Key, dist)
		c, ok := cost(cfg, snap, cand, est)
		items[i] = ranking{scored: Scored{Key: cand.Key, Q: q, C: c, Known: known}, priced: ok, window: cand.Info.ContextWindow}
		if ok {
			priced = append(priced, c)
		}
	}
	reference := median(priced)
	if reference <= 0 {
		reference = fallbackReference
	}
	lambda := cfg.LambdaFor(stage)
	for i := range items {
		if !items[i].priced {
			items[i].scored.C = reference
		}
		items[i].scored.U = items[i].scored.Q - lambda*math.Log10(math.Max(items[i].scored.C, minCost)/reference)
	}

	kept := items
	if floor := cfg.FloorFor(stage); floor > 0 && len(items) > 0 {
		if passed := slices.DeleteFunc(slices.Clone(items), func(it ranking) bool { return it.scored.Q < floor }); len(passed) > 0 {
			kept = passed
		} else {
			kept = []ranking{bestQuality(items)}
		}
	}
	if need := max(est.InTokens, 0) + max(est.OutTokens, 0); need > 0 {
		if fitted := slices.DeleteFunc(slices.Clone(kept), func(it ranking) bool { return it.window > 0 && it.window < need }); len(fitted) > 0 {
			kept = fitted
		}
	}
	slices.SortStableFunc(kept, func(a, b ranking) int { return cmp.Compare(b.scored.U, a.scored.U) })
	out := make([]Scored, len(kept))
	for i, it := range kept {
		out[i] = it.scored
	}
	return out
}

func Dominated(scored []Scored) []string {
	var out []string
	for i, a := range scored {
		for j, b := range scored {
			if i == j {
				continue
			}
			if b.Q >= a.Q && b.C <= a.C && (b.Q > a.Q || b.C < a.C) {
				out = append(out, a.Key)
				break
			}
		}
	}
	return out
}

func bestQuality(items []ranking) ranking {
	best := 0
	for i := range items {
		if items[i].scored.Q > items[best].scored.Q {
			best = i
		}
	}
	return items[best]
}

func quality(cfg modelconfig.Router, snap Snapshot, key string, dist map[string]float64) (float64, bool) {
	name := ModelName(cfg, key)
	total, mass := 0.0, 0.0
	known := false
	for _, label := range slices.Sorted(maps.Keys(dist)) {
		weight := dist[label]
		if weight <= 0 {
			continue
		}
		mass += weight
		score, ok := labelScore(cfg, snap, key, name, label)
		if !ok {
			total += weight * (unknownQuality - cfg.Penalty())
			continue
		}
		known = true
		total += weight * normalized(snap, cfg.Categories[label], score)
	}
	if mass == 0 {
		return unknownQuality - cfg.Penalty(), false
	}
	return total / mass, known
}

func labelScore(cfg modelconfig.Router, snap Snapshot, key, name, label string) (float64, bool) {
	if override, ok := cfg.ScoreOverrides[key][label]; ok {
		return override, true
	}
	categories := cfg.Categories[label]
	if len(categories) == 0 {
		return 0, false
	}
	total, mass := 0.0, 0.0
	for _, category := range slices.Sorted(maps.Keys(categories)) {
		weight := categories[category]
		if weight <= 0 {
			continue
		}
		score, ok := snap.Models[name][category]
		if !ok {
			continue
		}
		total += weight * score
		mass += weight
	}
	if mass == 0 {
		return 0, false
	}
	return total / mass, true
}

func normalized(snap Snapshot, categories map[string]float64, score float64) float64 {
	low := weightedPercentile(snap.P10, categories)
	high := weightedPercentile(snap.P90, categories)
	if math.IsNaN(low) || math.IsNaN(high) || high <= low {
		return clamp01(score / scoreScale)
	}
	return clamp01((score - low) / (high - low))
}

func weightedPercentile(values map[string]float64, categories map[string]float64) float64 {
	total, mass := 0.0, 0.0
	for category, weight := range categories {
		if weight <= 0 {
			continue
		}
		value, ok := values[category]
		if !ok {
			continue
		}
		total += weight * value
		mass += weight
	}
	if mass == 0 {
		return math.NaN()
	}
	return total / mass
}

func cost(cfg modelconfig.Router, snap Snapshot, cand Candidate, est Estimate) (float64, bool) {
	if slices.Contains(cfg.QuotaProviders, ProviderOf(cand.Key)) {
		util := unknownQuotaUtil
		if cand.HasQuota {
			util = clamp01(cand.QuotaUtil)
		}
		return quotaFloor + cfg.ShadowPrice()*util, true
	}
	info, hasInfo := cand.Info, cand.HasInfo && (cand.Info.CostIn > 0 || cand.Info.CostOut > 0)
	if !hasInfo {
		if price, ok := snap.Prices[cand.Key]; ok && (price.In > 0 || price.Out > 0) {
			info, hasInfo = ports.ModelInfo{CostIn: price.In, CostOut: price.Out}, true
		}
	}
	if !hasInfo {
		return 0, false
	}
	tokens := float64(max(est.InTokens, 0))*info.CostIn + float64(max(est.OutTokens, 0))*info.CostOut
	return tokens / 1e6 * retryAllowance, true
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return fallbackReference
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

func clamp01(v float64) float64 {
	return math.Max(0, math.Min(1, v))
}
