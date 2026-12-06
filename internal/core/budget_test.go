package core

import (
	"encoding/json"
	"strings"
	"net/http"
	"net/http/httptest"
	"testing"
)

// captureUpstream records the JSON body a client sends upstream.
func captureUpstream(t *testing.T, srv **httptest.Server, got *map[string]any) {
	t.Helper()
	*srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(got)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{}}`))
	}))
}

// An agent that omits max_tokens means "let the model decide". Forging a small constant here
// truncates long generations: a compression summary comes back cut mid-sentence with
// finish_reason=length, the agent rejects it, and compaction aborts. That is the exact failure
// this guards against.
func TestOpenAIChatOmitsMaxTokensWhenUnset(t *testing.T) {
	var srv *httptest.Server
	var got map[string]any
	captureUpstream(t, &srv, &got)
	defer srv.Close()

	client := NewOpenAIChatClient(srv.URL, 5000)
	if _, err := client.Chat(t.Context(), "m", []Message{{Role: "user", Content: "hi"}}, 0, 0, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, present := got["max_tokens"]; present {
		t.Fatalf("max_tokens must be absent when the caller set none, got %v", got["max_tokens"])
	}
}

// A caller-provided cap must reach upstream untouched; the client does not second-guess it.
func TestOpenAIChatForwardsMaxTokens(t *testing.T) {
	var srv *httptest.Server
	var got map[string]any
	captureUpstream(t, &srv, &got)
	defer srv.Close()

	client := NewOpenAIChatClient(srv.URL, 5000)
	if _, err := client.Chat(t.Context(), "m", []Message{{Role: "user", Content: "hi"}}, 32000, 0, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got["max_tokens"] != float64(32000) {
		t.Fatalf("want max_tokens 32000 forwarded, got %v", got["max_tokens"])
	}
}

// The tools path is the one every real agent request takes, so it must follow the same rule.
func TestOpenAIChatWithToolsOmitsMaxTokensWhenUnset(t *testing.T) {
	var srv *httptest.Server
	var got map[string]any
	captureUpstream(t, &srv, &got)
	defer srv.Close()

	client := NewOpenAIChatClient(srv.URL, 5000)
	req := &ChatRequest{Model: "m", Messages: []Message{{Role: "user", Content: "hi"}}}
	if _, err := client.ChatWithTools(t.Context(), "m", req, ""); err != nil {
		t.Fatal(err)
	}
	if _, present := got["max_tokens"]; present {
		t.Fatalf("max_tokens must be absent when the caller set none, got %v", got["max_tokens"])
	}
}

// resolveMaxTokens caps a request at the routed model's own limit, never raises it, and leaves an
// UNSET value unset. Substituting a default for "unset" is what broke compression: LiteLLM,
// OpenRouter and one-api all forward "let the model decide" untouched.
func TestResolveMaxTokens(t *testing.T) {
	cases := []struct{ requested, cap, want, clampedFrom int }{
		{0, 0, 0, 0},          // nothing known and nothing asked: stay unset
		{0, 32000, 0, 0},      // unset stays unset even when the model cap is known
		{64000, 32000, 32000, 64000},
		{1000, 32000, 1000, 0},
		{32000, 32000, 32000, 0},
		{64000, 0, 64000, 0}, // unknown cap: pass through
	}
	for _, c := range cases {
		got, from := resolveMaxTokens(c.requested, c.cap)
		if got != c.want || from != c.clampedFrom {
			t.Fatalf("resolveMaxTokens(%d,%d) = (%d,%d), want (%d,%d)",
				c.requested, c.cap, got, from, c.want, c.clampedFrom)
		}
	}
}

// A clamp must be visible to the caller; a silent one looks like the model simply chose to stop.
func TestWriteClampHeader(t *testing.T) {
	h := http.Header{}
	WriteClampHeader(h, &ChatResponse{Route: &RouteDecision{MaxOutputTokens: 32000}})
	if h.Get(ClampHeader) != "" {
		t.Fatalf("no clamp must produce no header, got %q", h.Get(ClampHeader))
	}
	WriteClampHeader(h, &ChatResponse{ClampedFrom: 64000, Route: &RouteDecision{MaxOutputTokens: 32000}})
	if h.Get(ClampHeader) == "" {
		t.Fatal("a clamp must be reported in the response headers")
	}
}

// The guard compares the prompt against the INPUT budget (window minus reply reservation), not
// the whole window: prompt and reply share one window, so guarding the prompt against all of it
// lets prompt+output overflow upstream.
func TestGuardContextUsesInputBudget(t *testing.T) {
	pct := 80
	r := &ModelRegistry{Routing: RoutingConfig{ContextGuardPercent: &pct}}
	// 100k window, 20k reserved for the reply -> 80k prompt budget, guard fires at 64k.
	cand := []RouteDecision{{MaxContext: 100000, MaxOutputTokens: 20000}}

	// 60k tokens = 240k chars: under 64k, must pass.
	small := &ChatRequest{Messages: []Message{{Role: "user", Content: string(make([]byte, 240000))}}}
	if err := r.guardContext(small, cand); err != nil {
		t.Fatalf("60k prompt must pass the 64k budget, got %v", err)
	}
	// 70k tokens = 280k chars: over the 64k budget but still under the raw 100k window.
	big := &ChatRequest{Messages: []Message{{Role: "user", Content: string(make([]byte, 280000))}}}
	err := r.guardContext(big, cand)
	if err == nil {
		t.Fatal("70k prompt must trip the input-budget guard on a 100k window with 20k reserved")
	}
	ce, ok := err.(*ContextOverflowError)
	if !ok || ce.Limit != 80000 {
		t.Fatalf("want ContextOverflowError with Limit=80000, got %#v", err)
	}
	// The message must state the count that was actually exceeded, never a figure larger than
	// the request ("800001 tokens > 934464 maximum" reads as no overflow).
	if ce.Trigger() != 64000 {
		t.Fatalf("want trigger 64000 (80%% of the 80000 budget), got %d", ce.Trigger())
	}
	if msg := err.Error(); strings.Contains(msg, "> 80000") {
		t.Fatalf("error message must not advertise the budget as the limit: %q", msg)
	}
}
