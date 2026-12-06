package core

import "testing"

// newIntentRegistry models the two-model pool this feature exists for: a capable-but-expensive model
// and a cheap-but-weaker one, both large enough for any prompt in these tests.
func newIntentRegistry() *ModelRegistry {
	return &ModelRegistry{
		Providers: map[string]*ProviderConfig{
			"p": {
				Name:    "p",
				Enabled: boolPtr(true),
				Models: []ModelConfig{
					{Name: "strong", Quality: 0.95, Cost: 8, LatencyMs: 900, MaxContext: 200000, Enabled: boolPtr(true)},
					{Name: "cheap", Quality: 0.45, Cost: 0.1, LatencyMs: 300, MaxContext: 200000, Enabled: boolPtr(true)},
				},
			},
		},
		Routing: RoutingConfig{Preference: prefIntent},
	}
}

// Reasoning must not fall far below the best available answer: a 0.45-quality model is outside the
// 10% band of a 0.95 one, so price cannot win.
func TestIntentScoringPrefersCapabilityForReasoning(t *testing.T) {
	r := newIntentRegistry()
	req := &ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "compare and analyze the tradeoff in depth"}}}
	cands, err := r.Select(req, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("reasoning should prefer the capable model, got %s", cands[0].Model)
	}
	if req.Intent != string(IntentReasoning) {
		t.Fatalf("intent should be recorded on the request, got %q", req.Intent)
	}
}

// Code is the other capability-sensitive class.
func TestIntentScoringPrefersCapabilityForCode(t *testing.T) {
	r := newIntentRegistry()
	req := &ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "fix this func, it panics"}}}
	cands, err := r.Select(req, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("code should prefer the capable model, got %s", cands[0].Model)
	}
}

// Chat tolerates a much weaker model, so price leads.
func TestIntentScoringPrefersCostForChat(t *testing.T) {
	r := newIntentRegistry()
	req := &ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "hi there"}}}
	cands, err := r.Select(req, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "cheap" {
		t.Fatalf("chat should prefer the cheap model, got %s", cands[0].Model)
	}
	if req.Intent != string(IntentChat) {
		t.Fatalf("intent should be chat, got %q", req.Intent)
	}
}

// Between two models that both clear the band, the cheaper one wins — that is the whole point of the
// constrain-then-optimize shape.
func TestIntentScoringPicksCheapestInsideBand(t *testing.T) {
	r := &ModelRegistry{
		Providers: map[string]*ProviderConfig{
			"p": {
				Name:    "p",
				Enabled: boolPtr(true),
				Models: []ModelConfig{
					{Name: "prime", Quality: 0.95, Cost: 8, LatencyMs: 900, MaxContext: 200000, Enabled: boolPtr(true)},
					{Name: "near", Quality: 0.90, Cost: 1, LatencyMs: 400, MaxContext: 200000, Enabled: boolPtr(true)},
				},
			},
		},
		Routing: RoutingConfig{Preference: prefIntent},
	}
	cands, err := r.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "analyze this carefully"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "near" {
		t.Fatalf("a model inside the reasoning band must win on price, got %s", cands[0].Model)
	}
}

// A degraded model moves behind a healthy one, but is never dropped: dropping the last candidate
// turns an upstream outage into a misleading config error.
func TestHealthReordersButKeepsCandidates(t *testing.T) {
	r := newIntentRegistry()
	r.Routing.Preference = prefQuality
	for i := 0; i < healthMinSamples+1; i++ {
		r.updateHealth("p", "strong", 1000, true)
	}
	cands, err := r.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 {
		t.Fatalf("expected both candidates retained, got %d", len(cands))
	}
	if cands[0].Model != "cheap" {
		t.Fatalf("degraded model should move behind the healthy one, got %s", cands[0].Model)
	}
}

func TestHealthNeedsMinimumSamples(t *testing.T) {
	r := newIntentRegistry()
	r.Routing.Preference = prefQuality
	r.updateHealth("p", "strong", 1000, true)
	cands, err := r.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("one failure must not reorder candidates, got %s", cands[0].Model)
	}
}

// Latency must not decide health: a slow model is usually a big prompt, and agent turns run 20-30s.
func TestHealthIgnoresLatency(t *testing.T) {
	r := newIntentRegistry()
	for i := 0; i < healthMinSamples+1; i++ {
		r.updateHealth("p", "strong", 60000, false) // 60s, zero errors
	}
	if !r.isHealthy("p", "strong") {
		t.Fatal("a slow but reliable model must stay healthy")
	}
}

func TestPinnedModelSkipsReranking(t *testing.T) {
	r := newIntentRegistry()
	cands, err := r.Select(&ChatRequest{Model: "p:cheap", Messages: []Message{{Role: "user", Content: "analyze this deeply"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Model != "cheap" {
		t.Fatalf("pinned model must not be re-ranked, got %+v", cands)
	}
}

func TestPreferHealthyKeepsProviderOrder(t *testing.T) {
	r := &ModelRegistry{
		Providers: map[string]*ProviderConfig{
			"a": {Name: "a", Models: []ModelConfig{{Name: "a1"}, {Name: "a2"}}},
			"b": {Name: "b", Models: []ModelConfig{{Name: "b1"}}},
		},
	}
	for i := 0; i < healthMinSamples+1; i++ {
		r.updateHealth("a", "a1", 1000, true)
	}
	in := []RouteDecision{
		{Provider: "a", Model: "a1"},
		{Provider: "a", Model: "a2"},
		{Provider: "b", Model: "b1"},
	}
	out := r.preferHealthy(in)
	if len(out) != 3 {
		t.Fatalf("no candidate may be dropped, got %d", len(out))
	}
	if out[0].Model != "a2" || out[1].Model != "a1" {
		t.Fatalf("degraded a1 should follow a2, got %+v", out[:2])
	}
	if out[2].Provider != "b" {
		t.Fatalf("provider order must be preserved, got %+v", out[2])
	}
}
