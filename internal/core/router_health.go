package core

import (
	"time"
)

// HealthStats tracks live health metrics for one provider/model pair. Used by the scorer to push a
// failing model behind healthy ones, and by the console to show what routing currently sees.
type HealthStats struct {
	RequestCount   int64
	ErrorCount     int64
	TotalLatencyMs int64
	// LatencyMs is a coarse estimate (mean × 2). It only feeds intra-band ordering; see isHealthy.
	LatencyMs   int64
	ErrorRate   float64
	LastUpdated time.Time
}

// healthMinSamples is how many observations a pair needs before its health can influence routing.
// Below this one early failure would relabel a healthy model.
const healthMinSamples = 5

// healthMaxErrorRate is the error share above which a model counts as degraded.
const healthMaxErrorRate = 0.15

// updateHealth records the outcome of one upstream attempt.
func (r *ModelRegistry) updateHealth(provider, model string, latencyMs int64, isError bool) {
	key := provider + "/" + model

	r.stateMu.Lock()
	defer r.stateMu.Unlock()

	if r.healthStats == nil {
		r.healthStats = make(map[string]*HealthStats)
	}
	stats := r.healthStats[key]
	if stats == nil {
		stats = &HealthStats{}
		r.healthStats[key] = stats
	}

	stats.RequestCount++
	stats.TotalLatencyMs += latencyMs
	if isError {
		stats.ErrorCount++
	}
	stats.ErrorRate = float64(stats.ErrorCount) / float64(stats.RequestCount)
	stats.LastUpdated = time.Now()
	// Mean ×2 as a coarse stand-in for P95. A histogram is the upgrade path; this figure is only
	// compared against the candidate set, never against an absolute ceiling.
	stats.LatencyMs = (stats.TotalLatencyMs / stats.RequestCount) * 2
}

// isHealthy reports whether the model is currently failing.
//
// It judges ONLY the error rate. Latency is deliberately not a health criterion: a slow request is
// usually a large prompt rather than a sick model, and agent turns run 20-30s in practice. Latency
// still shapes ordering inside an intent's quality band, compared against the candidate set.
//
// It only ever REORDERS candidates. A caller must not use it to drop the last option: dropping
// would turn an upstream outage into a misleading "no available models" error.
func (r *ModelRegistry) isHealthy(provider, model string) bool {
	key := provider + "/" + model

	r.stateMu.RLock()
	stats := r.healthStats[key]
	r.stateMu.RUnlock()

	if stats == nil || stats.RequestCount < healthMinSamples {
		return true // not enough evidence yet
	}
	return stats.ErrorRate <= healthMaxErrorRate
}

// getHealthStats returns a snapshot of all health metrics (for the console).
func (r *ModelRegistry) getHealthStats() map[string]HealthStats {
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()

	out := make(map[string]HealthStats, len(r.healthStats))
	for k, v := range r.healthStats {
		out[k] = *v
	}
	return out
}
