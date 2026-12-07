package core

import "testing"

func newHealthTestRegistry() *ModelRegistry {
	return NewEmptyRegistry("")
}

// 同厂商内：错误率超阈值的模型排到健康模型之后，但一个都不能少。
func TestPreferHealthyReordersWithoutDropping(t *testing.T) {
	reg := newHealthTestRegistry()
	for i := 0; i < healthMinSamples; i++ {
		reg.updateHealth("p", "bad", 1000, true)
	}
	reg.updateHealth("p", "good", 200, false)

	cands := []RouteDecision{
		{Provider: "p", Model: "bad"},
		{Provider: "p", Model: "good"},
		{Provider: "q", Model: "q1"},
	}
	got := reg.preferHealthy(cands)
	if len(got) != len(cands) {
		t.Fatalf("must never drop candidates: got %d want %d", len(got), len(cands))
	}
	if got[0].Model != "good" || got[1].Model != "bad" {
		t.Fatalf("degraded model should move behind healthy one: %+v", got)
	}
	// 跨厂商顺序不受影响
	if got[2].Provider != "q" {
		t.Fatalf("provider order changed: %+v", got)
	}
}

// 样本不足时不下结论：一次失败不能让健康模型被降级。
func TestHealthNeedsMinSamples(t *testing.T) {
	reg := newHealthTestRegistry()
	reg.updateHealth("p", "m", 100, true)
	if !reg.isHealthy("p", "m") {
		t.Fatal("a single failure must not mark a model unhealthy")
	}
	for i := 1; i < healthMinSamples; i++ {
		reg.updateHealth("p", "m", 100, true)
	}
	if reg.isHealthy("p", "m") {
		t.Fatal("error rate above threshold should mark the model unhealthy")
	}
}

// 延迟不参与健康判定：慢但成功的模型仍然健康。
func TestHealthIgnoresLatency(t *testing.T) {
	reg := newHealthTestRegistry()
	for i := 0; i < healthMinSamples*2; i++ {
		reg.updateHealth("p", "slow", 30000, false)
	}
	if !reg.isHealthy("p", "slow") {
		t.Fatal("slow but successful model must stay healthy")
	}
	if got := reg.getHealthStats()["p/slow"]; got.LatencyMs != 60000 {
		t.Fatalf("latency estimate = %d, want mean (30000) x2", got.LatencyMs)
	}
}

// /api/stats 快照要带上进程内健康度，控制台才能显示。
func TestStatsSnapshotIncludesHealth(t *testing.T) {
	prev := registry // 恢复全局绑定，避免影响其它用例
	defer InitRegistry(prev)

	reg := newHealthTestRegistry()
	InitRegistry(reg)
	resetStatsForTest()
	for i := 0; i < healthMinSamples; i++ {
		reg.updateHealth("p", "m", 100, i == 0)
	}

	s := GetStats()
	hv, ok := s.Health["p/m"]
	if !ok {
		t.Fatalf("health missing from snapshot: %+v", s.Health)
	}
	if hv.Requests != healthMinSamples || hv.Errors != 1 {
		t.Fatalf("unexpected health counters: %+v", hv)
	}
	// 1/5 = 20% 高于 15% 阈值：快照必须和控制台判定同口径。
	if hv.ErrorRate <= healthMaxErrorRate || hv.Healthy {
		t.Fatalf("error rate 1/%d exceeds the threshold, want degraded: %+v", healthMinSamples, hv)
	}
}
