package core

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// countingClient is a ProviderClient that records how often each provider was
// actually attempted. The counting is the point: a test that only checks the
// returned text cannot tell "the cooling provider was skipped" from "it was
// tried, failed, and the next provider answered".
type countingClient struct {
	name  string
	err   error
	mu    sync.Mutex
	calls int
}

func (c *countingClient) record() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.calls
}

func (c *countingClient) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *countingClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error) {
	c.record()
	if c.err != nil {
		return nil, c.err
	}
	return &ChatResponse{
		ID:    c.name + "-resp",
		Model: model,
		Choices: []ChatChoice{{
			Index:   0,
			Message: Message{Role: "assistant", Content: "ok from " + c.name},
		}},
	}, nil
}

// Stream makes the same fake a StreamClient, so the streaming failover can be
// asserted with the same counters.
func (c *countingClient) Stream(ctx context.Context, req *ChatRequest, apiKey string, fn func(Chunk) error) error {
	c.record()
	if c.err != nil {
		return c.err
	}
	return fn(Chunk{Content: "ok from " + c.name, Model: req.Model})
}

// twoProviderCooldownRegistry builds a registry whose provider order is a, b and
// whose clients are the given fakes. Callers set cooldowns themselves.
func twoProviderCooldownRegistry(t *testing.T, a, b ProviderClient) *ModelRegistry {
	t.Helper()
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	cfg := `{"providers":[
	  {"name":"a","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,
	   "models":[{"name":"a1","display":"A1","quality":0.9,"cost":0.01,"latency_ms":100,"max_context":8000}]},
	  {"name":"b","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,
	   "models":[{"name":"b1","display":"B1","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]}
	]}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	reg.Clients["a"] = a
	reg.Clients["b"] = b
	return reg
}

// setCooldown installs a cooldown entry the way the state machine would.
func setCooldown(reg *ModelRegistry, key string, until time.Time) {
	reg.stateMu.Lock()
	defer reg.stateMu.Unlock()
	reg.modelCooldowns[key] = &modelCooldown{Until: until, Level: 7, HardReason: "rate limited"}
}

// 冷却优先于健康度：健康但冷却中的模型，必须排在「不健康但可用」之后。
func TestPreferHealthyPutsCoolingBehindDegraded(t *testing.T) {
	reg := &ModelRegistry{
		healthStats:    make(map[string]*HealthStats),
		modelCooldowns: make(map[string]*modelCooldown),
	}
	// 一个健康模型、一个错误率超阈值的模型
	reg.healthStats["p/cooling"] = &HealthStats{RequestCount: 10, ErrorRate: 0}
	for i := 0; i < healthMinSamples; i++ {
		reg.updateHealth("p", "degraded", 100, true)
	}
	if reg.isHealthy("p", "degraded") {
		t.Fatal("precondition: degraded model should be unhealthy")
	}
	// 健康模型在冷却中
	reg.modelCooldowns["p/cooling"] = &modelCooldown{Until: time.Now().Add(time.Minute), Level: 1}

	cands := []RouteDecision{
		{Provider: "p", Model: "cooling"},
		{Provider: "p", Model: "degraded"},
	}
	got := reg.preferHealthy(cands)
	if len(got) != 2 {
		t.Fatalf("must never drop candidates: got %+v", got)
	}
	if got[0].Model != "degraded" || got[1].Model != "cooling" {
		t.Fatalf("degraded-but-ready must be tried before healthy-but-cooling: %+v", got)
	}
}

// 厂商级排序：全模型冷却的厂商后移，其余保序；无模型厂商不算冷却。
func TestCooldownAwareProviderOrder(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := NewEmptyRegistry("")
	reg.Providers["empty"] = &ProviderConfig{Name: "empty"}
	reg.Providers["a"] = &ProviderConfig{Name: "a", Models: []ModelConfig{{Name: "a1"}, {Name: "a2"}}}
	reg.Providers["b"] = &ProviderConfig{Name: "b", Models: []ModelConfig{{Name: "b1"}, {Name: "b2"}}}
	reg.Providers["c"] = &ProviderConfig{Name: "c", Models: []ModelConfig{{Name: "c1"}}}

	// a 全部冷却、b 只冷却一半、c 全就绪、empty 没有模型
	setCooldown(reg, "a/a1", time.Now().Add(time.Minute))
	setCooldown(reg, "a/a2", time.Now().Add(time.Minute))
	setCooldown(reg, "b/b1", time.Now().Add(time.Minute))

	got := reg.cooldownAwareProviderOrder([]string{"empty", "a", "b", "c"})
	want := []string{"empty", "b", "c", "a"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}

	// 全部冷却：返回原顺序，绝不剔除
	setCooldown(reg, "b/b2", time.Now().Add(time.Minute))
	setCooldown(reg, "c/c1", time.Now().Add(time.Minute))
	got = reg.cooldownAwareProviderOrder([]string{"a", "b", "c"})
	if strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("all cooling must keep the configured order, got %v", got)
	}
}

// 冷却到期后，厂商排序恢复原样。
func TestCooldownAwareProviderOrderRestoresAfterExpiry(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	reg := NewEmptyRegistry("")
	reg.Providers["a"] = &ProviderConfig{Name: "a", Models: []ModelConfig{{Name: "a1"}}}
	reg.Providers["b"] = &ProviderConfig{Name: "b", Models: []ModelConfig{{Name: "b1"}}}

	setCooldown(reg, "a/a1", time.Now().Add(time.Minute))
	if got := reg.cooldownAwareProviderOrder([]string{"a", "b"}); strings.Join(got, ",") != "b,a" {
		t.Fatalf("cooling provider should move back, got %v", got)
	}

	// 到期
	setCooldown(reg, "a/a1", time.Now().Add(-time.Second))
	if got := reg.cooldownAwareProviderOrder([]string{"a", "b"}); strings.Join(got, ",") != "a,b" {
		t.Fatalf("expired cooldown must restore the configured order, got %v", got)
	}
}

// A 的唯一模型在冷却，B 就绪：请求只打 B，A 的客户端一次都不该被调用。
func TestHandleWithFallbackSkipsCoolingProvider(t *testing.T) {
	a := &countingClient{name: "a"}
	b := &countingClient{name: "b"}
	reg := twoProviderCooldownRegistry(t, a, b)
	prev := registry
	defer InitRegistry(prev)
	InitRegistry(reg)
	setCooldown(reg, "a/a1", time.Now().Add(time.Hour))

	resp, err := reg.HandleWithFallback(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("fallback should have answered from b: %v", err)
	}
	if resp.Model != "b1" {
		t.Fatalf("want model b1, got %s", resp.Model)
	}
	if a.count() != 0 {
		t.Fatalf("cooling provider was attempted %d times, want 0", a.count())
	}
	if b.count() != 1 {
		t.Fatalf("ready provider attempts = %d, want 1", b.count())
	}
}

// 流式路径用同一套厂商排序：A 冷却时只打 B。
func TestStreamWithFallbackSkipsCoolingProvider(t *testing.T) {
	a := &countingClient{name: "a"}
	b := &countingClient{name: "b"}
	reg := twoProviderCooldownRegistry(t, a, b)
	setCooldown(reg, "a/a1", time.Now().Add(time.Hour))

	var text strings.Builder
	res, err := reg.StreamWithFallback(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, func(c Chunk) error {
		text.WriteString(c.Content)
		return nil
	})
	if err != nil {
		t.Fatalf("stream should have answered from b: %v", err)
	}
	if res.Model != "b1" {
		t.Fatalf("want model b1, got %s", res.Model)
	}
	if a.count() != 0 || b.count() != 1 {
		t.Fatalf("attempts a=%d b=%d, want a=0 b=1", a.count(), b.count())
	}
}

// 全部厂商都在冷却：仍按优先级试第一个，把它真实的上游错误交回去。
func TestHandleWithFallbackAllCoolingReturnsRealError(t *testing.T) {
	a := &countingClient{name: "a", err: errors.New("upstream exploded at a")}
	b := &countingClient{name: "b", err: errors.New("upstream exploded at b")}
	reg := twoProviderCooldownRegistry(t, a, b)
	prev := registry
	defer InitRegistry(prev)
	InitRegistry(reg)
	setCooldown(reg, "a/a1", time.Now().Add(time.Hour))
	setCooldown(reg, "b/b1", time.Now().Add(time.Hour))

	resp, err := reg.HandleWithFallback(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatalf("want error when every provider is failing, got response %+v", resp)
	}
	if strings.Contains(err.Error(), "no available models") {
		t.Fatalf("all-cooling must not turn into 'no available models': %v", err)
	}
	// 顺序仍是 a → b；b 也失败，所以最终错误是 b 的，但 a 确实被优先尝试过
	if a.count() != 1 {
		t.Fatalf("first provider must still be attempted when everything is cooling, attempts=%d", a.count())
	}
	if !strings.Contains(err.Error(), "b") {
		t.Fatalf("want the last provider's real error, got %v", err)
	}
}

// 冷却到期后按原优先级回到第一个厂商。
func TestHandleWithFallbackRestoresPriorityAfterCooldownExpires(t *testing.T) {
	a := &countingClient{name: "a"}
	b := &countingClient{name: "b"}
	reg := twoProviderCooldownRegistry(t, a, b)
	prev := registry
	defer InitRegistry(prev)
	InitRegistry(reg)
	setCooldown(reg, "a/a1", time.Now().Add(-time.Second))

	resp, err := reg.HandleWithFallback(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Model != "a1" {
		t.Fatalf("expired cooldown must restore provider a, got %s", resp.Model)
	}
	if a.count() != 1 || b.count() != 0 {
		t.Fatalf("attempts a=%d b=%d, want a=1 b=0", a.count(), b.count())
	}
}
