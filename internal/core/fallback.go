package core

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Failure-aware rerouting.
//
// The gateway already walked the provider order on any error. What it could not tell apart was
// "this upstream is full" from "this request is wrong": a 400 spent every remaining provider's
// quota and then surfaced a generic error, and a healthy chain of three providers was tried even
// when the first one answered 401. The classification below is the single decision point — one
// function, one enum — so the two call sites (one-shot in gateway.go, streaming in
// stream_registry.go) cannot drift apart.

// FallbackReason says why an upstream attempt was abandoned. It is a typed enum rather than a
// bare string so a new case cannot be added in one place and forgotten in another.
type FallbackReason string

const (
	// ReasonNone means there was no failure.
	ReasonNone FallbackReason = ""
	// ReasonRateLimited is HTTP 429 (requests per minute spent).
	ReasonRateLimited FallbackReason = "rate_limited"
	// ReasonQuota is the account's credit/quota being exhausted (`insufficient_quota`, HTTP 402).
	ReasonQuota FallbackReason = "quota_exceeded"
	// ReasonCapacity is the model being at capacity (`overloaded`, 503, 529).
	ReasonCapacity FallbackReason = "capacity"
	// ReasonUpstream is any other upstream 5xx.
	ReasonUpstream FallbackReason = "upstream_5xx"
	// ReasonNetwork is a transport failure: dial error, reset, TLS, response timeout.
	ReasonNetwork FallbackReason = "network"
	// ReasonAuth is this provider's key being rejected (401/403 without a quota phrase).
	// Different providers carry different keys, so another one can still serve the request.
	ReasonAuth FallbackReason = "auth_failed"
	// ReasonClientError is the request's own problem (400/404/413/422). Another upstream
	// would reject it the same way, so the error goes straight back to the client.
	ReasonClientError FallbackReason = "client_error"
	// ReasonBudget is not an upstream failure: it is the configured (estimated) token allowance
	// being used up, which pushes a candidate behind the others during selection.
	ReasonBudget FallbackReason = "budget_exceeded"
)

// Retryable reports whether another upstream can plausibly serve the request.
func (r FallbackReason) Retryable() bool {
	switch r {
	case ReasonRateLimited, ReasonQuota, ReasonCapacity, ReasonUpstream, ReasonNetwork, ReasonAuth:
		return true
	}
	return false
}

// String keeps the reason printable in one place.
func (r FallbackReason) String() string { return string(r) }

// ClassifyFailure is the one place that decides whether an error is worth another upstream.
func ClassifyFailure(err error) FallbackReason {
	if err == nil {
		return ReasonNone
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return classifyUpstreamStatus(ue.StatusCode, ue.Message)
	}
	// A request the client abandoned is not an upstream problem: rerouting it would spend
	// another provider's quota on an answer nobody reads.
	if errors.Is(err, context.Canceled) {
		return ReasonClientError
	}
	// Everything else without an HTTP status is a transport or decode failure (dial, reset,
	// TLS, response-header timeout, a body we could not parse) — the upstream never answered.
	return ReasonNetwork
}

// classifyUpstreamStatus maps an upstream HTTP status (and the vendor text that comes with it)
// onto a reason. The body is checked first: several vendors report an exhausted account as a 400
// or 403 with `insufficient_quota`, and treating those as client errors would refuse to reroute
// exactly when the user needs it.
func classifyUpstreamStatus(code int, body string) FallbackReason {
	low := strings.ToLower(body)
	switch {
	case mentionsQuota(low):
		return ReasonQuota
	case code == http.StatusTooManyRequests:
		if mentionsCapacity(low) {
			return ReasonCapacity
		}
		return ReasonRateLimited
	case code == http.StatusPaymentRequired:
		return ReasonQuota
	case code == http.StatusServiceUnavailable || code == 529 || mentionsCapacity(low):
		return ReasonCapacity
	case code >= 500:
		return ReasonUpstream
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		// 401/403: this provider's key is the problem (expired, revoked, wrong scope).
		// Different providers carry different keys, so another one can still serve.
		return ReasonAuth
	default:
		// 400, 404, 413, 422 and the rest of 4xx: the request itself is wrong, every
		// upstream would reject it the same way.
		return ReasonClientError
	}
}

// quotaPhrases are the vendor wordings for "this account is out of money/quota". They are
// account-level, not request-level, so another provider can serve the same turn.
var quotaPhrases = []string{
	"insufficient_quota",
	"insufficient quota",
	"quota exceeded",
	"exceeded your current quota",
	"out of quota",
	"quota has been exhausted",
	"billing hard limit",
	"credit balance is too low",
	"insufficient balance",
}

// capacityPhrases are the vendor wordings for "this model is full right now" — the codex
// "Selected model is at capacity" case.
var capacityPhrases = []string{
	"at capacity",
	"overloaded",
	"over capacity",
	"capacity exceeded",
	"no capacity",
	"server is busy",
	"temporarily unavailable",
}

func mentionsQuota(low string) bool {
	for _, p := range quotaPhrases {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func mentionsCapacity(low string) bool {
	for _, p := range capacityPhrases {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

// FallbackAttempt is one upstream that was tried and failed inside a single request.
type FallbackAttempt struct {
	Provider string         `json:"provider"`
	Model    string         `json:"model"`
	Reason   FallbackReason `json:"reason"`
	// Status is the upstream HTTP status when there was one; 0 for transport failures.
	Status int `json:"status,omitempty"`
}

// FallbackTrace is what one request learned about its reroutes. It rides on the request
// (ChatRequest.Fallback), lands in the stats ledger, and is what the console's fallback table
// renders — the "why did this request move" answer that a single routed model cannot give.
type FallbackTrace struct {
	Attempts []FallbackAttempt `json:"attempts"`
	// Served is the "provider/model" that finally answered; empty when every candidate failed.
	Served string `json:"served,omitempty"`
	// Reroutes counts how many times the request moved to another upstream.
	Reroutes int `json:"reroutes"`
}

// empty reports whether the trace has anything worth recording.
func (t *FallbackTrace) empty() bool {
	return t == nil || (len(t.Attempts) == 0 && t.Served == "")
}

// add records one failed attempt.
func (t *FallbackTrace) add(provider, model string, err error) {
	if t == nil || err == nil {
		return
	}
	status := 0
	var ue *UpstreamError
	if errors.As(err, &ue) {
		status = ue.StatusCode
	}
	t.Attempts = append(t.Attempts, FallbackAttempt{
		Provider: provider,
		Model:    model,
		Reason:   ClassifyFailure(err),
		Status:   status,
	})
}

// serve records the upstream that answered. Only a rerouted request carries a trace: a request
// that succeeded on its first attempt has nothing to explain, and writing
// `{"attempts":[],"served":...}` into every ledger line is noise.
func (t *FallbackTrace) serve(provider, model string) {
	if t == nil || len(t.Attempts) == 0 {
		return
	}
	t.Served = provider + "/" + model
}

// defaultMaxReroutes is how many times one request may move to another upstream. Two is enough
// to survive a rate-limited primary and a full secondary without turning one client request into
// a sweep of every provider the user configured.
const defaultMaxReroutes = 2

// FallbackConfig is the config-file shape of the reroute budget.
//
// MaxReroutes is a pointer so "omitted" (default 2) and "explicitly 0" (never reroute) stay
// distinguishable; a plain int would read a deliberate zero as an unset field.
type FallbackConfig struct {
	MaxReroutes *int `json:"max_reroutes,omitempty"`
}

// fallbackPolicy is the per-request reroute budget: it bounds the reroutes, remembers which
// upstreams were already tried (so a misconfigured order cannot loop), and accumulates the trace.
type fallbackPolicy struct {
	max    int
	used   int
	tried  map[string]bool
	trace  *FallbackTrace
	closed bool
}

func (r *ModelRegistry) newFallbackPolicy(req *ChatRequest) *fallbackPolicy {
	// Callers hold r.mu (read): use the locked variant, because a queued writer would turn a
	// second RLock here into a deadlock.
	p := &fallbackPolicy{max: r.maxReroutesLocked(), tried: map[string]bool{}}
	if req != nil {
		if req.Fallback == nil {
			req.Fallback = &FallbackTrace{}
		}
		p.trace = req.Fallback
	}
	return p
}

// maxReroutes resolves the configured limit, falling back to the default.
func (r *ModelRegistry) maxReroutes() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.maxReroutesLocked()
}

// maxReroutesLocked is maxReroutes for callers that already hold r.mu (read).
func (r *ModelRegistry) maxReroutesLocked() int {
	if r.Routing.Fallback == nil || r.Routing.Fallback.MaxReroutes == nil {
		return defaultMaxReroutes
	}
	n := *r.Routing.Fallback.MaxReroutes
	if n < 0 {
		return 0
	}
	if n > 10 {
		return 10
	}
	return n
}

// attempted reports whether this upstream was already tried in this request.
func (p *fallbackPolicy) attempted(provider, model string) bool {
	return p.tried[provider+"/"+model]
}

// noteTried marks an upstream as attempted before the call is made.
func (p *fallbackPolicy) noteTried(provider, model string) {
	p.tried[provider+"/"+model] = true
}

// reroute records a failed attempt and reports whether the request may try another upstream.
//
// false means stop: either the error would be reproduced everywhere (a client error), or the
// reroute budget is spent. Either way the caller returns this attempt's original error, never a
// synthesised one — the client sees the upstream's own status and body.
func (p *fallbackPolicy) reroute(provider, model string, err error) bool {
	if err == nil || errors.Is(err, ErrNotStreamable) {
		return false
	}
	p.trace.add(provider, model, err)
	reason := ClassifyFailure(err)
	if !reason.Retryable() {
		return false
	}
	if p.used >= p.max {
		return false
	}
	p.used++
	p.trace.Reroutes = p.used
	return true
}
