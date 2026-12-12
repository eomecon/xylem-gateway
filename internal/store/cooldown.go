package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"
	"github.com/surrealdb/surrealdb.go/v2/pkg/models"

	"github.com/eomecon/xylem/internal/core"
)

// ensureCooldownTable defines the cooldown table (schema as documented in the
// design's F2) and the health table that shares its update transaction. The
// cooldown table is SCHEMAFULL with the five documented fields; health is
// SCHEMALESS because it is an internal companion row, not part of the API
// contract. Best effort: a non-root user cannot DEFINE.
func ensureCooldownTable(ctx context.Context, db *surrealdb.DB) {
	stmt := `DEFINE TABLE IF NOT EXISTS cooldown SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS model ON cooldown TYPE string;
DEFINE FIELD IF NOT EXISTS until ON cooldown TYPE datetime;
DEFINE FIELD IF NOT EXISTS level ON cooldown TYPE int;
DEFINE FIELD IF NOT EXISTS streak ON cooldown TYPE int;
DEFINE FIELD IF NOT EXISTS hard_reason ON cooldown TYPE option<string>;
DEFINE INDEX IF NOT EXISTS idx_cooldown_model ON cooldown FIELDS model UNIQUE;
DEFINE TABLE IF NOT EXISTS health SCHEMALESS;
DEFINE INDEX IF NOT EXISTS idx_health_model ON health FIELDS model UNIQUE;`
	_, _ = surrealdb.Query[any](ctx, db, stmt, nil)
}

// UpdateCooldownTx writes one model's cooldown state and its health stats in a
// single transaction: either both rows land or neither does, so a concurrent
// reader never sees "cooldown updated but health stale" (or the reverse). A nil
// health writes only the cooldown row.
func (s *surrealSink) UpdateCooldownTx(ctx context.Context, model string, rec core.CooldownRecord, health *core.HealthSnapshot) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Commit marks the tx closed, so the deferred Cancel is a no-op on success
	// and the rollback on any error path.
	defer tx.Cancel(ctx)

	if _, err := surrealdb.Upsert[any](ctx, tx, cooldownRecordID(model), cooldownToMap(rec)); err != nil {
		return fmt.Errorf("upsert cooldown: %w", err)
	}
	if health != nil {
		if _, err := surrealdb.Upsert[any](ctx, tx, healthRecordID(model), healthToMap(model, health)); err != nil {
			return fmt.Errorf("upsert health: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// DeleteCooldown removes a model's cooldown state (cooldown fully recovered or
// was cleared).
func (s *surrealSink) DeleteCooldown(ctx context.Context, model string) error {
	_, err := surrealdb.Delete[any](ctx, s.db, cooldownRecordID(model))
	return err
}

// cooldownRow is the deserialized shape of a cooldown record read back from SurrealDB.
type cooldownRow struct {
	Model      string    `json:"model"`
	Until      time.Time `json:"until"`
	Level      int       `json:"level"`
	Streak     int       `json:"streak"`
	HardReason string    `json:"hard_reason,omitempty"`
}

// ListCooldowns returns all active cooldowns (until > now).
func (s *surrealSink) ListCooldowns(ctx context.Context) ([]core.CooldownRecord, error) {
	res, err := surrealdb.Query[[]cooldownRow](ctx, s.db,
		"SELECT model, until, level, streak, hard_reason FROM cooldown WHERE until > $now",
		map[string]any{"now": time.Now()})
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 {
		return nil, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, fmt.Errorf("list cooldowns: %w", first.Error)
	}
	out := make([]core.CooldownRecord, 0, len(first.Result))
	for _, row := range first.Result {
		out = append(out, core.CooldownRecord{
			Model:      row.Model,
			Until:      row.Until,
			Level:      row.Level,
			Streak:     row.Streak,
			HardReason: row.HardReason,
		})
	}
	return out, nil
}

// GetCooldown returns one model's cooldown state, or nil if not found/expired.
func (s *surrealSink) GetCooldown(ctx context.Context, model string) (*core.CooldownRecord, error) {
	res, err := surrealdb.Select[cooldownRow](ctx, s.db, cooldownRecordID(model))
	if err != nil {
		return nil, err
	}
	if res == nil || time.Now().After(res.Until) {
		return nil, nil
	}
	return &core.CooldownRecord{
		Model:      res.Model,
		Until:      res.Until,
		Level:      res.Level,
		Streak:     res.Streak,
		HardReason: res.HardReason,
	}, nil
}

// cooldownToMap maps the runtime record to the row shape written to SurrealDB.
// Only the SCHEMAFULL fields are written; hard_reason is omitted (NONE) when
// empty so the option<string> column reads NONE instead of "".
func cooldownToMap(rec core.CooldownRecord) map[string]any {
	m := map[string]any{
		"model":  rec.Model,
		"until":  rec.Until,
		"level":  rec.Level,
		"streak": rec.Streak,
	}
	if rec.HardReason != "" {
		m["hard_reason"] = rec.HardReason
	}
	return m
}

// healthToMap maps a health snapshot to the (schemaless) health row shape.
func healthToMap(model string, h *core.HealthSnapshot) map[string]any {
	return map[string]any{
		"model":            model,
		"request_count":    h.RequestCount,
		"error_count":      h.ErrorCount,
		"total_latency_ms": h.TotalLatencyMs,
		"latency_ms":       h.LatencyMs,
		"error_rate":       h.ErrorRate,
		"updated_at":       h.LastUpdated,
	}
}

// cooldownRecordID derives a stable SurrealDB record id from the model key.
// The id part is a hash of the model, so it always parses and two distinct
// model keys can never collide the way a "/"→"_" sanitise could.
func cooldownRecordID(model string) models.RecordID {
	return models.NewRecordID("cooldown", keyHash(model))
}

// healthRecordID derives a stable record id for the health row of one model.
func healthRecordID(model string) models.RecordID {
	return models.NewRecordID("health", keyHash(model))
}

// keyHash is a stable, record-id-safe hash of a model key.
func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}
