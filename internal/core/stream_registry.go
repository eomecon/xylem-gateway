package core

import (
	"context"
	"errors"
	"time"
)

// StreamResult carries what the streaming path learned about the answer, so
// the caller can record it in the request ledger the same way the one-shot
// path does.
type StreamResult struct {
	// ID and Model identify the answer.
	ID    string
	Model string
	// Usage is the token count of the whole answer (nil when the upstream
	// reported none).
	Usage *Usage
	// Route is the provider/model that served the answer.
	Route *RouteDecision
	// FinishReason is why the answer ended ("stop", "length", "tool_calls").
	// It arrives with the last chunk, so it is only known at the end.
	FinishReason string
}

// StreamChat runs a streaming request against the selected provider and calls
// fn for every chunk.
//
// The failover mirrors HandleWithFallback: the same provider order, the same
// account failover, the same health bookkeeping. The difference is that a
// failure *after* the first chunk cannot be retried — the client already saw
// part of the answer, and replaying it would duplicate text. So the failover
// only applies until the first chunk is delivered.
func StreamChat(req *ChatRequest, fn func(Chunk) error) (*StreamResult, error) {
	reg := CurrentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	if req == nil || len(req.Messages) == 0 {
		return nil, &BadRequestError{Message: "messages is required"}
	}
	return reg.StreamWithFallback(req, fn)
}

// StreamWithFallback is the registry-level streaming entry point.
func (r *ModelRegistry) StreamWithFallback(req *ChatRequest, fn func(Chunk) error) (*StreamResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	r.stampCachePolicy(req)
	candidates, err := r.Select(req, estimateContextLength(req))
	if err != nil {
		return nil, err
	}
	providerFilter, _ := r.parseModelRef(req)
	order := []string{providerFilter}
	if providerFilter == "" {
		// Same provider-level cooldown ordering as the one-shot path.
		order = r.cooldownAwareProviderOrder(r.providerPriority())
	}
	// Same reroute budget as the one-shot path. The extra rule here is the delivery boundary:
	// once a chunk reached the client, no reroute may happen (see streamVia).
	policy := r.newFallbackPolicy(req)
	var lastErr error
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok {
			continue
		}
		cand, cerr := r.modelFor(req, name, candidates)
		if cerr != nil {
			if lastErr == nil {
				lastErr = cerr
			}
			continue
		}
		if policy.attempted(cand.Provider, cand.Model) {
			continue
		}
		policy.noteTried(cand.Provider, cand.Model)
		client := r.Clients[name]
		if _, ok := client.(StreamClient); !ok {
			// The provider has no streaming client: the caller falls back to the one-shot path.
			if lastErr == nil {
				lastErr = ErrNotStreamable
			}
			continue
		}
		accounts := r.accountOrder(p)
		if len(accounts) == 0 {
			res, delivered, err := r.streamVia(client, cand, req, "", fn)
			r.updateHealth(name, cand.Model, 0, err != nil)
			r.updateCooldown(name, cand.Model, err)
			if err == nil {
				policy.trace.serve(cand.Provider, cand.Model)
				return res, nil
			}
			lastErr = err
			if delivered || !policy.reroute(cand.Provider, cand.Model, err) {
				return res, lastErr
			}
			continue
		}
		for _, acc := range accounts {
			res, delivered, err := r.streamVia(client, cand, req, acc.APIKey, fn)
			r.updateHealth(name, cand.Model, 0, err != nil)
			r.updateCooldown(name, cand.Model, err)
			if err == nil {
				r.markAccountSuccess(name, acc)
				policy.trace.serve(cand.Provider, cand.Model)
				return res, nil
			}
			r.markAccountFailure(name, acc)
			lastErr = err
			if delivered || !policy.reroute(cand.Provider, cand.Model, err) {
				return res, lastErr
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("all providers failed")
	}
	return nil, lastErr
}

// streamVia runs one streaming attempt and reports what it learned.
//
// The failover boundary is the first delivered chunk: once the client has seen a chunk, a failure
// is reported as-is (delivered=true) instead of being retried on the next provider — replaying the
// answer would duplicate the text the client already rendered.
func (r *ModelRegistry) streamVia(client ProviderClient, cand RouteDecision, req *ChatRequest, apiKey string, fn func(Chunk) error) (*StreamResult, bool, error) {
	sc, ok := client.(StreamClient)
	if !ok {
		return nil, false, ErrNotStreamable
	}
	// The upstream must be called with the routed model, not the requested
	// one: "auto" is a gateway-side name the upstream knows nothing about.
	streamReq := *req
	streamReq.Model = cand.Model

	res := &StreamResult{Model: cand.Model}
	delivered := false
	err := sc.Stream(context.Background(), &streamReq, apiKey, func(c Chunk) error {
		if c.ID != "" {
			res.ID = c.ID
		}
		if c.Model != "" {
			res.Model = c.Model
		}
		if c.Usage != nil {
			res.Usage = mergeUsage(res.Usage, c.Usage)
		}
		if c.FinishReason != "" {
			res.FinishReason = c.FinishReason
		}
		if err := fn(c); err != nil {
			return err
		}
		delivered = true
		return nil
	})
	if err != nil {
		if delivered {
			// The client already has part of the answer. Failing over now
			// would duplicate it, so report the error and let the caller end
			// the stream.
			return res, true, err
		}
		return nil, false, err
	}
	c := cand
	res.Route = &c
	return res, true, nil
}

// mergeUsage folds one chunk's usage into the running total.
//
// Both dialects report cumulative counts, but they split them across events: Anthropic puts
// input + cache_read + cache_creation on message_start and output_tokens on message_delta, while
// OpenAI sends one final chunk. Letting the last event win therefore drops the cache hit the
// upstream reported at the start of the stream — the one number this whole path exists for — so
// each field keeps its maximum.
func mergeUsage(into, from *Usage) *Usage {
	if from == nil {
		return into
	}
	if into == nil {
		cp := *from
		return &cp
	}
	if from.PromptTokens > into.PromptTokens {
		into.PromptTokens = from.PromptTokens
	}
	if from.CompletionTokens > into.CompletionTokens {
		into.CompletionTokens = from.CompletionTokens
	}
	if from.CachedTokens > into.CachedTokens {
		into.CachedTokens = from.CachedTokens
	}
	if from.CacheWriteTokens > into.CacheWriteTokens {
		into.CacheWriteTokens = from.CacheWriteTokens
	}
	into.TotalTokens = into.PromptTokens + into.CompletionTokens
	return into
}

// RecordStreamRequest records a streamed request in the ledger. The one-shot
// path records the full response; a streamed one records the model, the
// latency and the usage it saw.
func RecordStreamRequest(req *ChatRequest, res *StreamResult, err error, d time.Duration) {
	l := RequestLog{
		Time:      time.Now().Format("2006-01-02 15:04:05"),
		LatencyMs: d.Milliseconds(),
		Status:    "ok",
	}
	if req != nil {
		l.Source = req.Source
		l.Client = req.Client
		l.Requested = req.Model
		if l.Requested == "" {
			l.Requested = "auto"
		}
		l.Intent = req.Intent
	}
	if res != nil {
		if res.Route != nil {
			l.Provider = res.Route.Provider
			l.Model = res.Route.Model
			score := res.Route.Score
			l.Score = &score
		}
		if l.Model == "" {
			l.Model = res.Model
		}
		if res.Usage != nil {
			l.TokensIn = res.Usage.PromptTokens
			l.TokensOut = res.Usage.CompletionTokens
			l.CachedIn = res.Usage.CachedTokens
			l.CacheWrite = res.Usage.CacheWriteTokens
		}
	}
	if err != nil {
		l.Status = "error"
		l.Error = err.Error()
	}
	if req != nil && req.Fallback != nil && !req.Fallback.empty() {
		l.Fallback = req.Fallback
	}
	recordStat(l)
}
