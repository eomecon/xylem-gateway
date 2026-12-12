package core

import (
	"context"
	"sync"
	"time"
)

// CooldownRecord is the SurrealDB-side shape of one model's cooldown state.
// Mirrors modelCooldown but uses time.Time (SurrealDB datetime) for Until.
type CooldownRecord struct {
	Model      string    `json:"model"`
	Until      time.Time `json:"until"`
	Level      int       `json:"level"`
	Streak     int       `json:"streak"`
	HardReason string    `json:"hard_reason,omitempty"`
}

// HealthSnapshot is the on-database shape of one model's health stats. It is
// written in the same transaction as the cooldown state so a reader never sees
// a cooldown that outran its health counters (or the reverse).
type HealthSnapshot struct {
	RequestCount   int64
	ErrorCount     int64
	TotalLatencyMs int64
	LatencyMs      int64
	ErrorRate      float64
	LastUpdated    time.Time
}

// CooldownSink is the SurrealDB side of the cooldown pipeline. The core
// package defines the interface so it does not import the store (which already
// imports core). The concrete implementation lives in internal/store/cooldown.go.
type CooldownSink interface {
	// UpdateCooldownTx writes one model's cooldown state and its health stats
	// in a single transaction. A nil health writes only the cooldown row.
	UpdateCooldownTx(ctx context.Context, model string, rec CooldownRecord, health *HealthSnapshot) error
	// DeleteCooldown removes a model's cooldown state.
	DeleteCooldown(ctx context.Context, model string) error
	// ListCooldowns returns all active cooldowns (until > now).
	ListCooldowns(ctx context.Context) ([]CooldownRecord, error)
	// GetCooldown returns one model's cooldown state, or nil if not found/expired.
	GetCooldown(ctx context.Context, model string) (*CooldownRecord, error)
}

var (
	cooldownSinkMu sync.RWMutex
	cooldownSink   CooldownSink
)

// AttachCooldownSink wires the SurrealDB cooldown sink. Called once at startup
// from app/serve.go after the store is opened. A nil sink means "no SurrealDB,
// keep using cooldown.json".
func AttachCooldownSink(s CooldownSink) {
	cooldownSinkMu.Lock()
	defer cooldownSinkMu.Unlock()
	cooldownSink = s
}

// CooldownPersistence returns the current sink (nil when degraded).
func CooldownPersistence() CooldownSink {
	cooldownSinkMu.RLock()
	defer cooldownSinkMu.RUnlock()
	return cooldownSink
}

// writeCooldownTxToSurreal writes one cooldown record (and its health stats) to
// SurrealDB in a single transaction with a bounded timeout. Returns true if the
// write succeeded; the caller then skips the cooldown.json fallback.
func writeCooldownTxToSurreal(model string, rec CooldownRecord, health *HealthSnapshot) bool {
	s := CooldownPersistence()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.UpdateCooldownTx(ctx, model, rec, health) == nil
}

// deleteCooldownFromSurreal removes a cooldown record from SurrealDB. Returns
// true if the delete succeeded.
func deleteCooldownFromSurreal(model string) bool {
	s := CooldownPersistence()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.DeleteCooldown(ctx, model) == nil
}

// listCooldownsFromSurreal fetches all active cooldowns from SurrealDB. The
// bool reports whether the sink was available and answered: false means "no
// database, use the in-memory map", true with an empty slice means "reachable
// and genuinely empty", which the caller must not confuse with degraded mode.
func listCooldownsFromSurreal() ([]CooldownRecord, bool) {
	s := CooldownPersistence()
	if s == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	recs, err := s.ListCooldowns(ctx)
	if err != nil {
		return nil, false
	}
	return recs, true
}
