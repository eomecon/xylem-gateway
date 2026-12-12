package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The classification table is the whole decision: everything below (reroute budget, stats,
// console) trusts it, so each class is pinned by an example instead of being inferred.
func TestClassifyFailure(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want FallbackReason
	}{
		// Reroutable: the upstream (or this account) is the problem, another one can answer.
		{"429", &UpstreamError{StatusCode: 429, Message: "rate limit reached"}, ReasonRateLimited},
		{"429 with capacity text", &UpstreamError{StatusCode: 429, Message: "model is at capacity"}, ReasonCapacity},
		{"402", &UpstreamError{StatusCode: 402, Message: "payment required"}, ReasonQuota},
		{"insufficient_quota on 403", &UpstreamError{StatusCode: 403, Message: `{"error":{"code":"insufficient_quota"}}`}, ReasonQuota},
		{"429 insufficient_quota", &UpstreamError{StatusCode: 429, Message: `{"error":{"code":"insufficient_quota"}}`}, ReasonQuota},
		{"503", &UpstreamError{StatusCode: 503, Message: "unavailable"}, ReasonCapacity},
		{"529 overloaded", &UpstreamError{StatusCode: 529, Message: "overloaded_error"}, ReasonCapacity},
		{"500", &UpstreamError{StatusCode: 500, Message: "boom"}, ReasonUpstream},
		{"transport", errors.New("dial tcp: connection refused"), ReasonNetwork},
		{"timeout", context.DeadlineExceeded, ReasonNetwork},
		// Not reroutable: the request itself is wrong, every upstream answers the same.
		{"400", &UpstreamError{StatusCode: 400, Message: "invalid request"}, ReasonClientError},
		{"401", &UpstreamError{StatusCode: 401, Message: "invalid api key"}, ReasonAuth},
		{"403", &UpstreamError{StatusCode: 403, Message: "forbidden"}, ReasonAuth},
		{"404", &UpstreamError{StatusCode: 404, Message: "no such model"}, ReasonClientError},
		{"413", &UpstreamError{StatusCode: 413, Message: "payload too large"}, ReasonClientError},
		{"422", &UpstreamError{StatusCode: 422, Message: "unprocessable"}, ReasonClientError},
		{"cancelled by client", context.Canceled, ReasonClientError},
		{"no error", nil, ReasonNone},
	}
	for _, c := range cases {
		if got := ClassifyFailure(c.err); got != c.want {
			t.Fatalf("%s: ClassifyFailure = %q, want %q", c.name, got, c.want)
		}
	}
	// The retryable set is exactly the upstream-side classes; client errors and "no failure"
	// must never spend another provider's quota.
	for _, r := range []FallbackReason{ReasonRateLimited, ReasonQuota, ReasonCapacity, ReasonUpstream, ReasonNetwork, ReasonAuth} {
		if !r.Retryable() {
			t.Fatalf("%q must be retryable", r)
		}
	}
	for _, r := range []FallbackReason{ReasonNone, ReasonClientError, ReasonBudget} {
		if r.Retryable() {
			t.Fatalf("%q must not be retryable", r)
		}
	}
}

// fakeProvider serves one fixed answer per request and counts hits.
type fakeProvider struct {
	srv  *httptest.Server
	hits atomic.Int64
}

// newFakeProvider starts an upstream that answers every call with status/body.
// status 200 answers with a valid OpenAI chat completion whose text is text.
func newFakeProvider(t *testing.T, status int, body string) *fakeProvider {
	t.Helper()
	f := &fakeProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"m","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":` + fmt.Sprintf("%q", body) + `},` +
			`"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// providerBlock renders one provider entry for a test config.
func providerBlock(name, baseURL string, models ...string) string {
	ms := make([]string, 0, len(models))
	for _, m := range models {
		ms = append(ms, fmt.Sprintf(
			`{"name":%q,"display":%q,"quality":0.6,"cost":0.01,"latency_ms":100,"max_context":100000}`, m, m))
	}
	return fmt.Sprintf(`{"name":%q,"api_type":"openai","base_url":%q,"timeout_ms":2000,"models":[%s]}`,
		name, baseURL, strings.Join(ms, ","))
}

// registryFor builds and installs a registry over the given provider blocks, in that order.
//
// Each call gets its own cooldown file: cooldown state persists across LoadRegistry, so a test
// that rate-limits "primary" would otherwise reorder the next test's providers and turn a 400
// into a served answer.
func registryFor(t *testing.T, routing string, providers ...string) *ModelRegistry {
	t.Helper()
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	cfg := `{"providers":[` + strings.Join(providers, ",") + `]`
	if routing != "" {
		cfg += `,"routing":` + routing
	}
	cfg += `}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	return reg
}

// A rate-limited primary must not fail the turn: the next provider answers, and the ledger says
// why the request moved.
func TestFallbackServesNextProviderAfterRateLimit(t *testing.T) {
	resetStatsForTest()
	limited := newFakeProvider(t, 429, `{"error":{"code":"rate_limit_exceeded"}}`)
	healthy := newFakeProvider(t, 200, "served-by-secondary")
	registryFor(t,
		`{"preference_order":["primary","secondary"]}`,
		providerBlock("primary", limited.srv.URL, "m1"),
		providerBlock("secondary", healthy.srv.URL, "m2"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}, Source: "openai"}
	resp, err := HandleChat(req)
	if err != nil {
		t.Fatalf("want the secondary to serve, got %v", err)
	}
	if got := resp.Choices[0].Message.Content; got != "served-by-secondary" {
		t.Fatalf("served by %q, want the secondary's answer", got)
	}
	if limited.hits.Load() != 1 || healthy.hits.Load() != 1 {
		t.Fatalf("hits primary=%d secondary=%d, want 1/1", limited.hits.Load(), healthy.hits.Load())
	}

	trace := req.Fallback
	if trace == nil || len(trace.Attempts) != 1 {
		t.Fatalf("want one failed attempt in the trace, got %+v", trace)
	}
	if trace.Attempts[0].Provider != "primary" || trace.Attempts[0].Reason != ReasonRateLimited {
		t.Fatalf("unexpected attempt: %+v", trace.Attempts[0])
	}
	if trace.Served != "secondary/m2" || trace.Reroutes != 1 {
		t.Fatalf("unexpected trace outcome: %+v", trace)
	}

	// The same story has to reach the console: the aggregate and the per-request line.
	report := GetFallbackReport(10)
	if report.Requests != 1 || report.Served != 1 || report.ByReason[string(ReasonRateLimited)] != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Recent) != 1 || report.Recent[0].Fallback == nil {
		t.Fatalf("the ledger line should carry the fallback trace: %+v", report.Recent)
	}
	line, err := json.Marshal(report.Recent[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), `"fallback"`) || !strings.Contains(string(line), "rate_limited") {
		t.Fatalf("ledger line lost the fallback info: %s", line)
	}
}

// A wrong request is not a capacity problem: the first 400 goes back to the client and the
// second provider is never touched.
func TestFallbackDoesNotRerouteClientError(t *testing.T) {
	resetStatsForTest()
	bad := newFakeProvider(t, 400, `{"error":{"message":"messages: field required"}}`)
	healthy := newFakeProvider(t, 200, "should-not-be-reached")
	registryFor(t,
		`{"preference_order":["primary","secondary"]}`,
		providerBlock("primary", bad.srv.URL, "m1"),
		providerBlock("secondary", healthy.srv.URL, "m2"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	_, err := HandleChat(req)
	if err == nil {
		t.Fatal("want the 400 back, got a served answer")
	}
	if got := ErrStatus(err); got != http.StatusBadRequest {
		t.Fatalf("client status = %d, want 400 (the client must see its own mistake)", got)
	}
	if healthy.hits.Load() != 0 {
		t.Fatalf("secondary was tried %d times for a client error", healthy.hits.Load())
	}
}

// A 401 from the primary (expired key) must not fail the turn: the secondary has its own key
// and should serve the request.
func TestFallbackAuthError(t *testing.T) {
	resetStatsForTest()
	unauthorized := newFakeProvider(t, 401, `{"error":{"message":"invalid api key"}}`)
	healthy := newFakeProvider(t, 200, "served-by-secondary")
	registryFor(t,
		`{"preference_order":["primary","secondary"]}`,
		providerBlock("primary", unauthorized.srv.URL, "m1"),
		providerBlock("secondary", healthy.srv.URL, "m2"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}, Source: "openai"}
	resp, err := HandleChat(req)
	if err != nil {
		t.Fatalf("want the secondary to serve after a 401, got %v", err)
	}
	if got := resp.Choices[0].Message.Content; got != "served-by-secondary" {
		t.Fatalf("served by %q, want the secondary's answer", got)
	}
	if unauthorized.hits.Load() != 1 || healthy.hits.Load() != 1 {
		t.Fatalf("hits primary=%d secondary=%d, want 1/1", unauthorized.hits.Load(), healthy.hits.Load())
	}

	trace := req.Fallback
	if trace == nil || len(trace.Attempts) != 1 {
		t.Fatalf("want one failed attempt in the trace, got %+v", trace)
	}
	if trace.Attempts[0].Provider != "primary" || trace.Attempts[0].Reason != ReasonAuth {
		t.Fatalf("unexpected attempt: %+v", trace.Attempts[0])
	}
	if trace.Attempts[0].Status != 401 {
		t.Fatalf("attempt status = %d, want 401", trace.Attempts[0].Status)
	}
	if trace.Served != "secondary/m2" || trace.Reroutes != 1 {
		t.Fatalf("unexpected trace outcome: %+v", trace)
	}
}

// The reroute budget bounds one request: with max_reroutes=1 a third provider is never tried.
func TestFallbackStopsAtMaxReroutes(t *testing.T) {
	resetStatsForTest()
	a := newFakeProvider(t, 429, "a-limited")
	b := newFakeProvider(t, 429, "b-limited")
	c := newFakeProvider(t, 429, "c-limited")
	registryFor(t,
		`{"preference_order":["a","b","c"],"fallback":{"max_reroutes":1}}`,
		providerBlock("a", a.srv.URL, "m1"),
		providerBlock("b", b.srv.URL, "m2"),
		providerBlock("c", c.srv.URL, "m3"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	_, err := HandleChat(req)
	if err == nil {
		t.Fatal("want an error when every candidate is limited")
	}
	if a.hits.Load() != 1 || b.hits.Load() != 1 {
		t.Fatalf("want a and b tried once each, got a=%d b=%d", a.hits.Load(), b.hits.Load())
	}
	if c.hits.Load() != 0 {
		t.Fatalf("max_reroutes=1 allows two upstreams, c was tried %d times", c.hits.Load())
	}
	if req.Fallback == nil || req.Fallback.Reroutes != 1 || len(req.Fallback.Attempts) != 2 {
		t.Fatalf("unexpected trace: %+v", req.Fallback)
	}
	if req.Fallback.Served != "" {
		t.Fatalf("no upstream served this request, got %q", req.Fallback.Served)
	}
}

// When everything fails the client gets the LAST upstream's own status and body, not a generic
// gateway error: "capacity" has to survive the hop or the agent cannot react to it.
func TestFallbackReturnsLastUpstreamError(t *testing.T) {
	resetStatsForTest()
	a := newFakeProvider(t, 500, "first-upstream-boom")
	b := newFakeProvider(t, 503, "last-upstream-busy")
	registryFor(t,
		`{"preference_order":["a","b"]}`,
		providerBlock("a", a.srv.URL, "m1"),
		providerBlock("b", b.srv.URL, "m2"),
	)

	_, err := HandleChat(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("want an error")
	}
	if got := ErrStatus(err); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want the last upstream's 503", got)
	}
	if !strings.Contains(err.Error(), "last-upstream-busy") {
		t.Fatalf("error lost the upstream body: %v", err)
	}
	body := ErrorResponse(err)
	obj := body["error"].(GatewayError)
	if obj.Code != "upstream_error" || !strings.Contains(obj.Message, "last-upstream-busy") {
		t.Fatalf("unexpected error body: %+v", obj)
	}
}

// streamingUpstream answers with SSE and can fail in three ways: before any frame, after one
// frame, or not at all.
type streamingMode int

const (
	streamOK streamingMode = iota
	streamFailBeforeFirstChunk
	streamFailAfterFirstChunk
)

func newStreamUpstream(t *testing.T, mode streamingMode, text string) *fakeProvider {
	t.Helper()
	f := &fakeProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if mode == streamFailBeforeFirstChunk {
			w.WriteHeader(429)
			_, _ = w.Write([]byte("limited-before-stream"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		frame, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-1", "model": "m",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}}},
		})
		_, _ = w.Write([]byte("data: " + string(frame) + "\n\n"))
		flusher.Flush()
		if mode == streamFailAfterFirstChunk {
			// Drop the connection in the middle of the next frame: the client parses the first
			// chunk and then hits a frame it cannot decode, which is what a mid-answer upstream
			// failure looks like on the wire.
			_, _ = w.Write([]byte(`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"conte`))
			flusher.Flush()
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// Before the first chunk, a streamed request reroutes like any other.
func TestStreamFallbackBeforeFirstChunk(t *testing.T) {
	resetStatsForTest()
	limited := newStreamUpstream(t, streamFailBeforeFirstChunk, "")
	healthy := newStreamUpstream(t, streamOK, "streamed-by-secondary")
	registryFor(t,
		`{"preference_order":["primary","secondary"]}`,
		providerBlock("primary", limited.srv.URL, "m1"),
		providerBlock("secondary", healthy.srv.URL, "m2"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	var got []string
	res, err := StreamChat(req, func(c Chunk) error {
		if c.Content != "" {
			got = append(got, c.Content)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("want the secondary to stream, got %v", err)
	}
	if strings.Join(got, "") != "streamed-by-secondary" {
		t.Fatalf("client saw %q", strings.Join(got, ""))
	}
	if res == nil || res.Route == nil || res.Route.Provider != "secondary" {
		t.Fatalf("want the stream attributed to the secondary, got %+v", res)
	}
	if req.Fallback == nil || req.Fallback.Served != "secondary/m2" {
		t.Fatalf("trace missing the reroute: %+v", req.Fallback)
	}
}

// After the first chunk the answer is already on the client's screen: a failure is reported, and
// the next provider must not replay the text.
func TestStreamFallbackStopsAfterFirstChunk(t *testing.T) {
	resetStatsForTest()
	flaky := newStreamUpstream(t, streamFailAfterFirstChunk, "partial")
	secondary := newStreamUpstream(t, streamOK, "duplicated")
	registryFor(t,
		`{"preference_order":["primary","secondary"]}`,
		providerBlock("primary", flaky.srv.URL, "m1"),
		providerBlock("secondary", secondary.srv.URL, "m2"),
	)

	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	var got []string
	_, err := StreamChat(req, func(c Chunk) error {
		if c.Content != "" {
			got = append(got, c.Content)
		}
		return nil
	})
	if err == nil {
		t.Fatal("want the mid-stream failure reported")
	}
	if strings.Join(got, "") != "partial" {
		t.Fatalf("client saw %q, want exactly the delivered prefix", strings.Join(got, ""))
	}
	if secondary.hits.Load() != 0 {
		t.Fatalf("the secondary answered %d times after delivery; the answer was replayed", secondary.hits.Load())
	}
}

// The estimated allowance is the first ordering constraint: an exhausted provider moves behind
// one that still has room, and nothing is dropped from the candidate list.
func TestBudgetOrdersExhaustedProviderLast(t *testing.T) {
	resetStatsForTest()
	spent := newFakeProvider(t, 200, "spent")
	fresh := newFakeProvider(t, 200, "fresh")
	reg := registryFor(t,
		`{"preference_order":["spent","fresh"]}`,
		`{"name":"spent","api_type":"openai","base_url":"`+spent.srv.URL+`","timeout_ms":2000,"daily_token_limit":100,
		  "models":[{"name":"m1","display":"m1","quality":0.9,"cost":0.01,"latency_ms":100,"max_context":100000}]}`,
		providerBlock("fresh", fresh.srv.URL, "m2"),
	)
	_ = reg

	// Nothing used yet: the configured order wins.
	cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Provider != "spent" {
		t.Fatalf("want the configured order first, got %+v", cands[0])
	}

	// Mark the allowance as used up (the ledger does this on every recorded request).
	budgetAdd(RequestLog{Time: time.Now().Format("2006-01-02 15:04:05"), Provider: "spent", Model: "m1", TokensIn: 60, TokensOut: 60})
	cands, err = reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 {
		t.Fatalf("a spent allowance must not drop candidates, got %d", len(cands))
	}
	if cands[0].Provider != "fresh" {
		t.Fatalf("want the provider with room first, got %+v", cands[0])
	}
	if report := GetFallbackReport(0); len(report.Budget) != 1 || !report.Budget[0].OverBudget {
		t.Fatalf("budget view should report the exhausted provider: %+v", report.Budget)
	}
}
