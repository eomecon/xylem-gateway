package core

import (
	"errors"
	"sort"
	"strings"
)

type RouteDecision struct {
	Provider  string
	Model     string
	Display   string
	Quality   float64
	Cost      float64
	LatencyMs int
	// Score is the intent-weighted breakdown that placed this candidate; recorded with the request
	// so "why this model" is answerable from the ledger afterwards.
	Score ScoreBreakdown
}

// parseModelRef parses a model reference:
//   - "auto" or empty   -> smart selection (unconstrained)
//   - "provider:model"  -> provider + model (that provider only, no cross-provider fallback)
//   - "model"           -> model name only (matched across providers by priority)
func (r *ModelRegistry) parseModelRef(req *ChatRequest) (provider, model string) {
	m := req.Model
	if m == "" || m == "auto" {
		return "", ""
	}
	if i := strings.Index(m, ":"); i > 0 {
		pre := m[:i]
		if _, ok := r.Providers[pre]; ok {
			return pre, m[i+1:]
		}
	}
	return "", m
}

// providerPriority returns the configured provider order (the providers array order, mirrored into
// providerOrder at load/save). Unknown providers simply never match, so a stale entry is harmless.
func (r *ModelRegistry) providerPriority() []string {
	if len(r.providerOrder) > 0 {
		return r.providerOrder
	}
	names := make([]string, 0, len(r.Providers))
	for name := range r.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *ModelRegistry) Select(req *ChatRequest, ctxLen int) ([]RouteDecision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	providerFilter, modelFilter := r.parseModelRef(req)
	// Classify once per request and carry it on the request: the scorer reads it, the request
	// ledger records it, and the console shows what the router thought the turn was.
	if req != nil && req.Intent == "" {
		req.Intent = string(classifyIntent(req))
	}

	order := r.providerPriority()
	if providerFilter != "" {
		// explicit provider: choose only within it, no cross-provider fallback
		order = []string{providerFilter}
	}

	candidates := r.collectCandidates(req, ctxLen, order, modelFilter)
	if len(candidates) == 0 && providerFilter == "" && modelFilter != "" {
		// alias downgrade: agents often send model names the gateway does not know (e.g. custom
		// IDs like ANTHROPIC_MODEL=xylem-auto-1.1 in Claude Code); treat those as smart selection
		// instead of returning 400. An explicit provider:model stays strict.
		candidates = r.collectCandidates(req, ctxLen, order, "")
	}
	if len(candidates) == 0 {
		// The context filter can empty the list (long prompt, small max_context). Retry
		// unconstrained: let the upstream decide instead of failing the turn.
		candidates = r.collectCandidates(req, 0, order, modelFilter)
		if len(candidates) == 0 && providerFilter == "" {
			candidates = r.collectCandidates(req, 0, r.providerPriority(), modelFilter)
		}
	}
	if len(candidates) == 0 {
		if req.Model != "" && req.Model != "auto" {
			return nil, &BadRequestError{Message: "requested model is not available: " + req.Model}
		}
		return nil, errors.New("no available models configured")
	}
	// The estimated token allowance is the first constraint: a provider or model that has
	// already spent its configured pool is only picked when nothing else is left.
	// (collectCandidates already applied the health/cooldown ordering.)
	return r.preferWithinBudget(candidates), nil
}

// preferWithinBudget is applied on top of the health/cooldown ordering: candidates inside their
// configured (estimated) allowance keep their order, exhausted ones move behind them. It only
// reorders — never drops — so an exhausted pool still answers, it just stops being preferred.
func (r *ModelRegistry) preferWithinBudget(cands []RouteDecision) []RouteDecision {
	if len(cands) < 2 {
		return cands
	}
	within := make([]RouteDecision, 0, len(cands))
	over := make([]RouteDecision, 0, len(cands))
	for _, c := range cands {
		if r.candidateOverBudget(c) {
			over = append(over, c)
			continue
		}
		within = append(within, c)
	}
	if len(over) == 0 {
		return cands
	}
	return append(within, over...)
}

// candidateOverBudget resolves the candidate's model config and asks the estimator. The caller
// holds the read lock (Select).
func (r *ModelRegistry) candidateOverBudget(c RouteDecision) bool {
	p, ok := r.Providers[c.Provider]
	if !ok {
		return false
	}
	var m *ModelConfig
	for i := range p.Models {
		if p.Models[i].Name == c.Model {
			m = &p.Models[i]
			break
		}
	}
	return r.overBudget(p, m)
}

// collectCandidates gathers route candidates in provider priority order; inside each provider the
// models are ranked by the request's intent. A non-empty modelFilter keeps only that model name.
// The caller must hold the read lock.
func (r *ModelRegistry) collectCandidates(req *ChatRequest, ctxLen int, order []string, modelFilter string) []RouteDecision {
	intent := Intent("")
	if req != nil {
		intent = Intent(req.Intent)
	}
	candidates := []RouteDecision{}
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok || !isEnabled(p.Enabled) {
			continue
		}
		for _, m := range r.rankModels(p, ctxLen, intent) {
			if modelFilter != "" && m.Name != modelFilter {
				continue
			}
			candidates = append(candidates, RouteDecision{
				Provider:  p.Name,
				Model:     m.Name,
				Display:   m.Display,
				Quality:   m.Quality,
				Cost:      m.Cost,
				LatencyMs: m.LatencyMs,
				Score:     m.Breakdown,
			})
		}
	}
	// Health-aware ordering: within each provider, move models with a bad live error rate behind the
	// healthy ones. Stable per provider so provider priority still wins, and nothing is ever dropped
	// — a full outage must reach the upstream error, not a misleading "no available models".
	return r.preferHealthy(candidates)
}

// preferHealthy stably sorts candidates so unhealthy entries move behind healthy ones of the SAME
// provider, preserving the provider order the caller established.
// Within each health category, cooling-down models move behind ready ones.
func (r *ModelRegistry) preferHealthy(cands []RouteDecision) []RouteDecision {
	if len(cands) < 2 {
		return cands
	}
	out := make([]RouteDecision, 0, len(cands))
	seenProviders := []string{}
	byProvider := map[string][]RouteDecision{}
	for _, c := range cands {
		if _, ok := byProvider[c.Provider]; !ok {
			seenProviders = append(seenProviders, c.Provider)
		}
		byProvider[c.Provider] = append(byProvider[c.Provider], c)
	}
	for _, name := range seenProviders {
		group := byProvider[name]
		if len(group) < 2 {
			out = append(out, group...)
			continue
		}
		healthy := make([]RouteDecision, 0, len(group))
		degraded := make([]RouteDecision, 0, len(group))
		for _, c := range group {
			if r.isHealthy(c.Provider, c.Model) {
				healthy = append(healthy, c)
			} else {
				degraded = append(degraded, c)
			}
		}
		// Split by health, then by cooldown status. Cooldown outranks health:
		// a cooling model is known-unusable right now, while a degraded one can
		// still answer, so ready-but-degraded must be tried before cooling-but-healthy.
		healthyReady, healthyCooling := r.splitByCooldown(healthy)
		degradedReady, degradedCooling := r.splitByCooldown(degraded)
		out = append(out, healthyReady...)
		out = append(out, degradedReady...)
		out = append(out, healthyCooling...)
		out = append(out, degradedCooling...)
	}
	return out
}

// splitByCooldown splits candidates into ready (not cooling down) and cooling (cooling down).
func (r *ModelRegistry) splitByCooldown(cands []RouteDecision) (ready, cooling []RouteDecision) {
	ready = make([]RouteDecision, 0, len(cands))
	cooling = make([]RouteDecision, 0, len(cands))
	for _, c := range cands {
		if r.isCoolingDown(c.Provider, c.Model) {
			cooling = append(cooling, c)
		} else {
			ready = append(ready, c)
		}
	}
	return
}

// rankModels orders one provider's usable models for the request's intent (dropping disabled and
// over-context models). Scores are computed against this provider's own candidate set, so cost and
// latency are compared in the range that actually exists instead of against global constants.
//
// The sort is stable: models with equal scores keep their configured array order, which is the
// manual order the console's provider page edits. Manual order therefore acts as the tie-break.
func (r *ModelRegistry) rankModels(p *ProviderConfig, ctxLen int, intent Intent) []RankedModel {
	var models []RankedModel
	for _, m := range p.Models {
		if !isEnabled(m.Enabled) {
			continue
		}
		if m.MaxContext > 0 && m.MaxContext < ctxLen {
			continue
		}
		models = append(models, RankedModel{ModelConfig: m})
	}
	if len(models) == 0 {
		return models
	}
	if intent == "" {
		intent = IntentChat
	}
	bestQuality := 0.0
	rng := scoreRange{minCost: models[0].Cost, maxCost: models[0].Cost,
		minLatency: float64(models[0].LatencyMs), maxLatency: float64(models[0].LatencyMs)}
	for _, m := range models {
		if m.Quality > bestQuality {
			bestQuality = m.Quality
		}
		if m.Cost < rng.minCost {
			rng.minCost = m.Cost
		}
		if m.Cost > rng.maxCost {
			rng.maxCost = m.Cost
		}
		if lat := float64(m.LatencyMs); lat < rng.minLatency {
			rng.minLatency = lat
		} else if lat > rng.maxLatency {
			rng.maxLatency = lat
		}
	}
	for i := range models {
		models[i].Breakdown = r.scoreBreakdown(intent, models[i].ModelConfig, p.Name, bestQuality, rng)
	}
	if len(models) > 1 {
		sort.SliceStable(models, func(i, j int) bool {
			return models[i].Breakdown.Score > models[j].Breakdown.Score
		})
	}
	return models
}

// estimateContextLength converts prompt characters to a rough token count (~4 chars per token) so
// it is comparable with max_context, which is expressed in tokens. Comparing raw characters made
// 128k-token models reject prompts that were only ~30k tokens but 130k characters long.
func estimateContextLength(req *ChatRequest) int {
	total := 0
	for _, m := range req.Messages {
		total += len(m.Role) + len(m.Content)
	}
	return (total + 3) / 4
}
