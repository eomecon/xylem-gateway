package core

import (
	"strings"
	"testing"
)

func newCtxRegistry() *ModelRegistry {
	r := &ModelRegistry{
		Providers: map[string]*ProviderConfig{
			"opencode": {
				Name:    "opencode",
				Enabled: boolPtr(true),
				Models: []ModelConfig{
					{Name: "deepseek-v4.1-flash", MaxContext: 128000, Quality: 0.5, Enabled: boolPtr(true)},
				},
			},
		},
	}
	return r
}

func TestEstimateContextLengthIsTokens(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: strings.Repeat("a", 40000)}}}
	if got := estimateContextLength(req); got < 9000 || got > 11000 {
		t.Fatalf("expected ~10k tokens for 40k chars, got %d", got)
	}
}

func TestSelectKeepsModelForLargeCharPrompt(t *testing.T) {
	r := newCtxRegistry()
	// 600k characters ≈ 150k tokens, above the model's 128k context: the
	// constrained pass finds nothing, the unconstrained fallback must still route.
	req := &ChatRequest{
		Model:    "xylem-v1",
		Messages: []Message{{Role: "user", Content: strings.Repeat("x", 600000)}},
	}
	got, err := r.Select(req, estimateContextLength(req))
	if err != nil {
		t.Fatalf("expected a route decision, got error: %v", err)
	}
	if len(got) == 0 || got[0].Model != "deepseek-v4.1-flash" {
		t.Fatalf("unexpected decision: %+v", got)
	}
}

func TestSelectUnknownModelStillRoutes(t *testing.T) {
	r := newCtxRegistry()
	req := &ChatRequest{Model: "xylem-v1", Messages: []Message{{Role: "user", Content: "hi"}}}
	got, err := r.Select(req, 4)
	if err != nil || len(got) == 0 {
		t.Fatalf("alias downgrade should route, err=%v decisions=%v", err, got)
	}
}
