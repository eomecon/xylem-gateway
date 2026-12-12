package store

import (
	"context"
	"fmt"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem/internal/core"
)

// StatsRecorder writes individual request logs to SurrealDB.
type StatsRecorder interface {
	RecordStat(ctx context.Context, log core.RequestLog) error
}

// StatsQuerier executes raw SurrealQL against the stats database.
type StatsQuerier interface {
	QueryRaw(ctx context.Context, sql string) ([]map[string]any, error)
}

// StatsReader fetches recent request logs from SurrealDB.
type StatsReader interface {
	RecentStats(ctx context.Context, limit int) ([]core.RequestLog, error)
}

// statsRecord is the row shape stored in the stats table. Time is a datetime
// (SurrealDB indexes it); the other fields mirror core.RequestLog.
type statsRecord struct {
	Time       time.Time  `json:"time"`
	Source     string     `json:"source"`
	Client     string     `json:"client"`
	Requested  string     `json:"requested"`
	Provider   string     `json:"provider"`
	Model      string     `json:"model"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	LatencyMs  int64      `json:"latency_ms"`
	TokensIn   int        `json:"tokens_in"`
	TokensOut  int        `json:"tokens_out"`
	CachedIn   int        `json:"cached_in,omitempty"`
	Intent     string     `json:"intent,omitempty"`
	Score      *float64   `json:"score,omitempty"`
}

// ensureStatsTable defines the stats table and its indexes. Called from
// ensureTables during connect. Best effort: a non-root user cannot DEFINE.
func ensureStatsTable(ctx context.Context, db *surrealdb.DB) {
	stmt := `DEFINE TABLE IF NOT EXISTS stats SCHEMALESS;
DEFINE INDEX IF NOT EXISTS idx_stats_time ON stats FIELDS time;
DEFINE INDEX IF NOT EXISTS idx_stats_model ON stats FIELDS model;
DEFINE INDEX IF NOT EXISTS idx_stats_status ON stats FIELDS status;`
	_, _ = surrealdb.Query[any](ctx, db, stmt, nil)
}

// RecordStat writes one request log to the stats table. The record id is
// content-derived (see recordID), so re-writing the same log is idempotent.
func (s *surrealSink) RecordStat(ctx context.Context, l core.RequestLog) error {
	rec, err := toRecord(l)
	if err != nil {
		return err
	}
	_, err = surrealdb.Upsert[any](ctx, s.db, recordID(l), rec)
	return err
}

// rawResult is one row returned by a raw SurrealQL query. SurrealDB returns
// arbitrary shapes, so we decode into map[string]any.
type rawResult = map[string]any

// QueryRaw executes an arbitrary SurrealQL statement and returns every result
// row from the first statement. The caller is responsible for ensuring the
// query is safe (the HTTP layer gates this behind AllowRawSQL).
func (s *surrealSink) QueryRaw(ctx context.Context, sql string) ([]map[string]any, error) {
	res, err := surrealdb.Query[[]rawResult](ctx, s.db, sql, nil)
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 {
		return nil, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, fmt.Errorf("stats query: %w", first.Error)
	}
	out := make([]map[string]any, 0, len(first.Result))
	for _, row := range first.Result {
		if row != nil {
			out = append(out, row)
		}
	}
	return out, nil
}

// statsRow is the deserialized shape of a stats record read back from
// SurrealDB. Time comes back as a time.Time from the SDK (datetime type).
type statsRow struct {
	Time       time.Time `json:"time"`
	Source     string    `json:"source"`
	Client     string    `json:"client"`
	Requested  string    `json:"requested"`
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	LatencyMs  int64     `json:"latency_ms"`
	TokensIn   int       `json:"tokens_in"`
	TokensOut  int       `json:"tokens_out"`
	CachedIn   int       `json:"cached_in,omitempty"`
	Intent     string    `json:"intent,omitempty"`
	Score      *float64  `json:"score,omitempty"`
}

// RecentStats returns the last `limit` request logs, newest first.
func (s *surrealSink) RecentStats(ctx context.Context, limit int) ([]core.RequestLog, error) {
	if limit <= 0 {
		limit = 200
	}
	res, err := surrealdb.Query[[]statsRow](ctx, s.db,
		"SELECT * FROM stats ORDER BY time DESC LIMIT $limit",
		map[string]any{"limit": limit})
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 {
		return nil, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, fmt.Errorf("recent stats: %w", first.Error)
	}
	out := make([]core.RequestLog, 0, len(first.Result))
	for _, row := range first.Result {
		out = append(out, rowToLog(row))
	}
	return out, nil
}

// rowToLog converts a SurrealDB row back into a core.RequestLog. The time
// field is converted from time.Time back to the ledger's local-time string.
func rowToLog(r statsRow) core.RequestLog {
	l := core.RequestLog{
		Time:      r.Time.Local().Format("2006-01-02 15:04:05"),
		Source:    r.Source,
		Client:    r.Client,
		Requested: r.Requested,
		Provider:  r.Provider,
		Model:     r.Model,
		Status:    r.Status,
		Error:     r.Error,
		LatencyMs: r.LatencyMs,
		TokensIn:  r.TokensIn,
		TokensOut: r.TokensOut,
		CachedIn:  r.CachedIn,
		Intent:    r.Intent,
	}
	if r.Score != nil {
		l.Score = &core.ScoreBreakdown{Score: *r.Score}
	}
	return l
}
