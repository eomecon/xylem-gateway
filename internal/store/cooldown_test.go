package store

import (
	"testing"
	"time"

	"github.com/eomecon/xylem/internal/core"
)

// TestSurrealSinkImplementsCooldownSink verifies at compile time that surrealSink
// satisfies the core.CooldownSink interface.
func TestSurrealSinkImplementsCooldownSink(t *testing.T) {
	var _ core.CooldownSink = (*surrealSink)(nil)
}

func TestKeyHashDeterministicAndSafe(t *testing.T) {
	a := keyHash("openai/gpt-4o")
	b := keyHash("openai/gpt-4o")
	c := keyHash("anthropic/claude-3")
	if a != b {
		t.Fatalf("keyHash must be deterministic: %q vs %q", a, b)
	}
	if a == c {
		t.Fatal("distinct keys must hash to distinct ids")
	}
	// A hash is hex: no "/" or ":" that a record id cannot carry.
	for _, r := range a {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			t.Fatalf("keyHash produced a non-hex character %q", r)
		}
	}
}

func TestCooldownToMapOmitsEmptyHardReason(t *testing.T) {
	until := time.Now().Add(time.Minute)
	rec := core.CooldownRecord{Model: "p/m", Until: until, Level: 1, Streak: 0}
	m := cooldownToMap(rec)
	if _, ok := m["hard_reason"]; ok {
		t.Error("empty hard_reason must be omitted (NONE), not written as \"\"")
	}
	if m["model"] != "p/m" || m["level"] != 1 {
		t.Errorf("map mismatch: %+v", m)
	}

	rec.HardReason = "rate limited"
	m = cooldownToMap(rec)
	if m["hard_reason"] != "rate limited" {
		t.Errorf("hard_reason: got %v", m["hard_reason"])
	}
}

func TestHealthToMapCarriesCounters(t *testing.T) {
	now := time.Now()
	m := healthToMap("p/m", &core.HealthSnapshot{
		RequestCount:   10,
		ErrorCount:     4,
		TotalLatencyMs: 500,
		LatencyMs:      100,
		ErrorRate:      0.4,
		LastUpdated:    now,
	})
	if m["model"] != "p/m" || m["request_count"] != int64(10) || m["error_count"] != int64(4) {
		t.Errorf("health map mismatch: %+v", m)
	}
	if m["error_rate"] != 0.4 {
		t.Errorf("error_rate: got %v", m["error_rate"])
	}
}
