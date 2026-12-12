package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// testCooldownSink is a CooldownSink test double. It records what the core
// pipeline asks it to persist so a test can assert the write happened, and can
// simulate a failing database for the degradation path.
type testCooldownSink struct {
	mu        sync.Mutex
	updates   []cooldownUpdateCall
	deletes   []string
	list      []CooldownRecord
	listErr   error
	updateErr error
	deleteErr error
}

type cooldownUpdateCall struct {
	model  string
	rec    CooldownRecord
	health *HealthSnapshot
}

func (s *testCooldownSink) UpdateCooldownTx(_ context.Context, model string, rec CooldownRecord, health *HealthSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updateErr != nil {
		return s.updateErr
	}
	s.updates = append(s.updates, cooldownUpdateCall{model: model, rec: rec, health: health})
	return nil
}

func (s *testCooldownSink) DeleteCooldown(_ context.Context, model string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deletes = append(s.deletes, model)
	return nil
}

func (s *testCooldownSink) ListCooldowns(_ context.Context) ([]CooldownRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.list, nil
}

func (s *testCooldownSink) GetCooldown(_ context.Context, model string) (*CooldownRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.list {
		if r.Model == model {
			cp := r
			return &cp, nil
		}
	}
	return nil, nil
}

// useCooldownSink installs s as the global cooldown sink for the test and
// restores the previous one on cleanup.
func useCooldownSink(t *testing.T, s CooldownSink) {
	t.Helper()
	orig := CooldownPersistence()
	AttachCooldownSink(s)
	t.Cleanup(func() { AttachCooldownSink(orig) })
}

// newTestRegistry builds a registry with the maps updateCooldown touches.
func newCooldownTestRegistry() *ModelRegistry {
	return &ModelRegistry{
		modelCooldowns: map[string]*modelCooldown{},
		healthStats:    map[string]*HealthStats{},
	}
}

func TestAttachCooldownSinkRoundTrip(t *testing.T) {
	orig := CooldownPersistence()
	defer AttachCooldownSink(orig)

	sink := &testCooldownSink{}
	AttachCooldownSink(sink)
	if got := CooldownPersistence(); got != sink {
		t.Fatal("AttachCooldownSink did not stick")
	}
	AttachCooldownSink(nil)
	if got := CooldownPersistence(); got != nil {
		t.Fatal("nil sink did not clear")
	}
}

// TestUpdateCooldownWritesToSurreal proves a cooldown change goes to the sink
// with the record (level/until/hard_reason) and health counters, and that no
// cooldown.json is written while the database is available.
func TestUpdateCooldownWritesToSurreal(t *testing.T) {
	sink := &testCooldownSink{}
	useCooldownSink(t, sink)

	file := filepath.Join(t.TempDir(), "cooldown.json")
	t.Setenv("XYLEM_COOLDOWN", file)

	reg := newCooldownTestRegistry()
	// Prime health so the transaction carries a real health snapshot.
	reg.updateHealth("test", "model", 120, true)

	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.updates) == 0 {
		t.Fatal("expected UpdateCooldownTx to be called")
	}
	last := sink.updates[len(sink.updates)-1]
	if last.model != "test/model" {
		t.Errorf("model: got %q, want %q", last.model, "test/model")
	}
	if last.rec.Level != 1 {
		t.Errorf("level: got %d, want 1", last.rec.Level)
	}
	if !last.rec.Until.After(time.Now()) {
		t.Errorf("until should be in the future, got %v", last.rec.Until)
	}
	if last.rec.HardReason == "" {
		t.Error("hard_reason should be set on a failure")
	}
	if last.health == nil {
		t.Fatal("health snapshot should accompany the cooldown write")
	}
	if last.health.RequestCount != 1 || last.health.ErrorCount != 1 {
		t.Errorf("health: got request=%d error=%d, want 1/1", last.health.RequestCount, last.health.ErrorCount)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("cooldown.json must not be written while the database succeeds")
	}
}

// TestUpdateCooldownDegradesToFile proves that when the sink write fails the
// state falls back to cooldown.json (existing file persistence).
func TestUpdateCooldownDegradesToFile(t *testing.T) {
	sink := &testCooldownSink{updateErr: errors.New("connection refused")}
	useCooldownSink(t, sink)

	file := filepath.Join(t.TempDir(), "cooldown.json")
	t.Setenv("XYLEM_COOLDOWN", file)

	reg := newCooldownTestRegistry()
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("cooldown.json should exist after degradation: %v", err)
	}
	var f cooldownFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("cooldown.json invalid: %v", err)
	}
	if _, ok := f.Cooldown["test/model"]; !ok {
		t.Fatalf("cooldown.json missing test/model: %+v", f.Cooldown)
	}
	if f.Cooldown["test/model"].Level != 1 {
		t.Errorf("persisted level: got %d, want 1", f.Cooldown["test/model"].Level)
	}
}

// TestUpdateCooldownDeleteOnFullRecovery proves a fully recovered model is
// removed from the database, not left behind.
func TestUpdateCooldownDeleteOnFullRecovery(t *testing.T) {
	sink := &testCooldownSink{}
	useCooldownSink(t, sink)
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))

	reg := newCooldownTestRegistry()
	// Escalate to level 1.
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}
	// StreakDown default is 3 consecutive successes to drop one level.
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", nil)
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.deletes) == 0 {
		t.Fatal("expected DeleteCooldown once the model fully recovered")
	}
	if sink.deletes[len(sink.deletes)-1] != "test/model" {
		t.Errorf("deleted model: got %q, want test/model", sink.deletes[len(sink.deletes)-1])
	}
	if len(reg.modelCooldowns) != 0 {
		t.Errorf("in-memory map should be empty after recovery, got %d", len(reg.modelCooldowns))
	}
}

// TestGetActiveCooldownsFromSurreal proves the endpoint source reads the
// database's active set when available.
func TestGetActiveCooldownsFromSurreal(t *testing.T) {
	until := time.Now().Add(5 * time.Minute)
	sink := &testCooldownSink{list: []CooldownRecord{
		{Model: "openai/gpt-4o", Until: until, Level: 2, Streak: 0, HardReason: "rate limited"},
	}}
	useCooldownSink(t, sink)

	got := GetActiveCooldowns()
	entry, ok := got["openai/gpt-4o"]
	if !ok {
		t.Fatalf("expected openai/gpt-4o in result, got %+v", got)
	}
	if entry.Level != 2 || entry.HardReason != "rate limited" {
		t.Errorf("entry mismatch: %+v", entry)
	}
}

// TestGetActiveCooldownsFallsBackToMemory proves the endpoint keeps working in
// degraded mode by reading the in-memory cooldown map.
func TestGetActiveCooldownsFallsBackToMemory(t *testing.T) {
	useCooldownSink(t, nil) // no database
	orig := loadRegistry()
	defer InitRegistry(orig)

	reg := newCooldownTestRegistry()
	reg.modelCooldowns["anthropic/claude"] = &modelCooldown{
		Until:      time.Now().Add(time.Minute),
		Level:      1,
		HardReason: "auth failed",
	}
	// An expired entry must be filtered out.
	reg.modelCooldowns["anthropic/stale"] = &modelCooldown{Until: time.Now().Add(-time.Minute)}
	InitRegistry(reg)

	got := GetActiveCooldowns()
	if _, ok := got["anthropic/claude"]; !ok {
		t.Fatalf("expected anthropic/claude from memory fallback, got %+v", got)
	}
	if _, ok := got["anthropic/stale"]; ok {
		t.Error("expired cooldown must be filtered from the result")
	}
}

// TestUpdateCooldownNoSinkWritesFile proves that with no database configured at
// all (default install) the behaviour is exactly the old file persistence.
func TestUpdateCooldownNoSinkWritesFile(t *testing.T) {
	useCooldownSink(t, nil)
	file := filepath.Join(t.TempDir(), "cooldown.json")
	t.Setenv("XYLEM_COOLDOWN", file)

	reg := newCooldownTestRegistry()
	for i := 0; i < 3; i++ {
		reg.updateCooldown("test", "model", errors.New("network error"))
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("cooldown.json should be written with no sink: %v", err)
	}
}
