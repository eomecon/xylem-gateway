package core

import "math"

// IntentPolicy is the quality/cost/latency trade-off for one intent, expressed as a quality band
// followed by cost/latency weighting inside that band.
//
// A purely additive score cannot express this: normalize cost and latency over two candidates at
// opposite ends of the price scale and the terms saturate at 1 and 0, so the cheap model wins EVERY
// intent — including code and reasoning, where capability is the entire point. Constrain first,
// optimize second.
type IntentPolicy struct {
	// QualityBand is how far below the best candidate's quality a model may sit, as a fraction of
	// that quality (0.10 = at most 10% worse). 1 disables the band.
	QualityBand float64
	// MinContext is the smallest window a candidate must have, in tokens (0 = no constraint).
	MinContext int
	// CostWeight / LatencyWeight weight the two "lower is better" terms INSIDE the band.
	CostWeight, LatencyWeight float64
}

// defaultIntentPolicy is the built-in trade-off per intent. Bands follow published router behaviour
// (chat tolerates a much weaker model, reasoning barely tolerates any drop); the weights keep cost
// ahead of latency because agent turns routinely run 20-30s, so a 300ms difference is noise.
func defaultIntentPolicy(intent Intent) IntentPolicy {
	switch intent {
	case IntentCode:
		// Correctness dominates; allow a small drop for something cheaper.
		return IntentPolicy{QualityBand: 0.15, CostWeight: 0.6, LatencyWeight: 0.4}
	case IntentReasoning:
		// Capability-sensitive: stay within 10% of the best answer.
		return IntentPolicy{QualityBand: 0.10, CostWeight: 0.7, LatencyWeight: 0.3}
	case IntentLong:
		// A window that cannot hold the prompt is useless regardless of quality.
		return IntentPolicy{QualityBand: 0.40, MinContext: intentLongMinContext, CostWeight: 0.7, LatencyWeight: 0.3}
	default: // IntentChat
		// Anything broadly capable will do, so price leads.
		return IntentPolicy{QualityBand: 0.55, CostWeight: 0.75, LatencyWeight: 0.25}
	}
}

// intentPolicy resolves the effective policy: built-in defaults with config overrides applied field
// by field (a zero field keeps the default, so a config only states what it wants to change).
func (r *ModelRegistry) intentPolicy(intent Intent) IntentPolicy {
	policy := defaultIntentPolicy(intent)
	ov, ok := r.Routing.Intent[string(intent)]
	if !ok {
		return policy
	}
	if ov.QualityBand > 0 {
		policy.QualityBand = ov.QualityBand
	}
	if ov.MinContext > 0 {
		policy.MinContext = ov.MinContext
	}
	if ov.CostWeight > 0 {
		policy.CostWeight = ov.CostWeight
	}
	if ov.LatencyWeight > 0 {
		policy.LatencyWeight = ov.LatencyWeight
	}
	return policy
}

// scoreRange is the candidate set's own cost/latency spread. Normalizing against the actual
// candidates keeps the weights meaningful when every configured model is cheap, or every one fast.
type scoreRange struct {
	minCost, maxCost       float64
	minLatency, maxLatency float64
}

// outOfBandBase keeps every below-band model strictly under every in-band model while still ordering
// them by quality among themselves. An additive term can never reach zero, so a cheap-but-weak model
// cannot outscore a fully price-penalized strong one.
const outOfBandBase = -10.0

// ScoreBreakdown explains one candidate's score: every term is kept so a decision can be audited
// after the fact instead of being re-derived from the config and the current candidate set (both of
// which have usually changed by the time anyone asks "why was this model picked?").
type ScoreBreakdown struct {
	Intent        string  `json:"intent,omitempty"`
	Score         float64 `json:"score"`
	InBand        bool    `json:"in_band"`
	Quality       float64 `json:"quality"`
	Cost          float64 `json:"cost"`
	LatencyMs     int64   `json:"latency_ms"`
	BandBase      float64 `json:"band_base"`      // 0 in band, -10+quality below it
	CostTerm      float64 `json:"cost_term"`      // wCost*(1-normCost)
	LatencyTerm   float64 `json:"latency_term"`   // wLat*(1-normLat)
	HealthPenalty float64 `json:"health_penalty"` // errorRate*2
}

// RankedModel is one candidate plus the breakdown that produced its position.
type RankedModel struct {
	ModelConfig
	Breakdown ScoreBreakdown
}

// scoreBreakdown ranks one candidate for an intent inside a candidate set.
//
//	score = bandBase + wCost*(1-normCost) + wLat*(1-normLat) - healthPenalty
//
// bandBase is 0 when the model clears the intent's quality band and outOfBandBase when it does not,
// so band membership dominates every cost difference. Below-band models stay in the list (routing
// must not turn a degraded pool into "no models available") and are ordered by quality.
func (r *ModelRegistry) scoreBreakdown(intent Intent, model ModelConfig, provider string, bestQuality float64, rng scoreRange) ScoreBreakdown {
	policy := r.intentPolicy(intent)

	inBand := meetsQualityBand(model.Quality, bestQuality, policy.QualityBand) &&
		(policy.MinContext == 0 || model.MaxContext >= policy.MinContext)
	bandBase := 0.0
	if !inBand {
		bandBase = outOfBandBase + model.Quality // out-of-band: rank by raw quality
	}

	// Live evidence overrides the hand-entered latency figure, and a failing model is pushed down
	// even when its configured profile looks good.
	r.stateMu.RLock()
	stats := r.healthStats[provider+"/"+model.Name]
	r.stateMu.RUnlock()

	latencyMs := float64(model.LatencyMs)
	if stats != nil && stats.LatencyMs > 0 {
		latencyMs = float64(stats.LatencyMs)
	}
	penalty := 0.0
	if stats != nil && stats.RequestCount >= healthMinSamples {
		penalty = stats.ErrorRate * 2
	}

	b := ScoreBreakdown{
		Intent:        string(intent),
		Quality:       model.Quality,
		Cost:          model.Cost,
		LatencyMs:     int64(latencyMs),
		InBand:        inBand,
		BandBase:      bandBase,
		HealthPenalty: penalty,
	}
	b.CostTerm = policy.CostWeight * (1 - normalize(model.Cost, rng.minCost, rng.maxCost))
	b.LatencyTerm = policy.LatencyWeight * (1 - normalize(latencyMs, rng.minLatency, rng.maxLatency))
	b.Score = b.BandBase + b.CostTerm + b.LatencyTerm - b.HealthPenalty
	return b
}

// meetsQualityBand reports whether quality is within band of the best candidate's quality. An
// unknown baseline (no candidate declares a quality) never excludes anyone: the config has no
// opinion, so neither should the router.
func meetsQualityBand(quality, best, band float64) bool {
	if best <= 0 || band >= 1 {
		return true
	}
	return quality >= best*(1-band)
}

// normalize maps v into [0,1] over [lo,hi]; equal bounds mean "no spread" → 0 so the term
// contributes nothing instead of penalizing every candidate equally.
func normalize(v, lo, hi float64) float64 {
	if hi <= lo {
		return 0
	}
	n := (v - lo) / (hi - lo)
	return math.Max(0, math.Min(1, n))
}
