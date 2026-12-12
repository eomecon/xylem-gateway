package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/eomecon/xylem/internal/core"
)

// cooldownSink is a CooldownSink test double for the /api/cooldown handler.
type cooldownSink struct {
	list []core.CooldownRecord
	err  error
}

func (s *cooldownSink) UpdateCooldownTx(context.Context, string, core.CooldownRecord, *core.HealthSnapshot) error {
	return nil
}
func (s *cooldownSink) DeleteCooldown(context.Context, string) error { return nil }
func (s *cooldownSink) ListCooldowns(context.Context) ([]core.CooldownRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.list, nil
}
func (s *cooldownSink) GetCooldown(context.Context, string) (*core.CooldownRecord, error) {
	return nil, nil
}

func TestCooldownHandlerReturnsDatabaseList(t *testing.T) {
	until := time.Now().Add(10 * time.Minute)
	orig := core.CooldownPersistence()
	core.AttachCooldownSink(&cooldownSink{list: []core.CooldownRecord{
		{Model: "openai/gpt-4o", Until: until, Level: 2, Streak: 0, HardReason: "rate limited"},
	}})
	t.Cleanup(func() { core.AttachCooldownSink(orig) })

	req := httptest.NewRequest(http.MethodGet, "/api/cooldown", nil)
	rr := httptest.NewRecorder()
	Cooldown(rr, req)

	if rr.Code != 200 {
		t.Fatalf("status: got %d, want 200", rr.Code)
	}
	var body struct {
		Cooldown map[string]core.CooldownView `json:"cooldown"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rr.Body.String())
	}
	entry, ok := body.Cooldown["openai/gpt-4o"]
	if !ok {
		t.Fatalf("expected openai/gpt-4o, got %s", rr.Body.String())
	}
	if entry.Level != 2 || entry.HardReason != "rate limited" {
		t.Errorf("entry mismatch: %+v", entry)
	}
}

func TestCooldownHandlerEmptyIsObject(t *testing.T) {
	orig := core.CooldownPersistence()
	core.AttachCooldownSink(&cooldownSink{})
	t.Cleanup(func() { core.AttachCooldownSink(orig) })

	req := httptest.NewRequest(http.MethodGet, "/api/cooldown", nil)
	rr := httptest.NewRecorder()
	Cooldown(rr, req)

	if rr.Code != 200 {
		t.Fatalf("status: got %d, want 200", rr.Code)
	}
	// The cooldown field must serialize as an object {}, not null.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(raw["cooldown"]) != "{}" {
		t.Errorf("empty cooldown should be {}, got %s", raw["cooldown"])
	}
}
