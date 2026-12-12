package core

import (
	"context"
	"sync"
	"time"
)

// StatsSink is the SurrealDB side of the stats pipeline. The core package
// defines the interface so it does not import the store (which already imports
// core). The concrete implementation lives in internal/store/stats.go.
type StatsSink interface {
	// RecordStat writes one request log to SurrealDB.
	RecordStat(ctx context.Context, log RequestLog) error
	// RecentStats returns the last N request logs, newest first.
	RecentStats(ctx context.Context, limit int) ([]RequestLog, error)
	// QueryRaw executes a raw SurrealQL query and returns the result rows.
	QueryRaw(ctx context.Context, sql string) ([]map[string]any, error)
}

var (
	statsSinkMu sync.RWMutex
	statsSink   StatsSink
)

// AttachStatsSink wires the SurrealDB stats sink. Called once at startup from
// app/serve.go after the store is opened. A nil sink means "no SurrealDB,
// keep using the file ledger" — the existing stats.jsonl path.
func AttachStatsSink(s StatsSink) {
	statsSinkMu.Lock()
	defer statsSinkMu.Unlock()
	statsSink = s
}

// StatsPersistence returns the current sink (nil when degraded).
func StatsPersistence() StatsSink {
	statsSinkMu.RLock()
	defer statsSinkMu.RUnlock()
	return statsSink
}

// recordStatToSurreal writes one log to SurrealDB with a bounded timeout.
// Returns true if the write succeeded (caller should skip the jsonl fallback).
func recordStatToSurreal(l RequestLog) bool {
	s := StatsPersistence()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.RecordStat(ctx, l) == nil
}

// recentFromSurreal fetches the last N records from SurrealDB. Returns nil if
// the sink is unavailable or the query fails.
func recentFromSurreal(limit int) []RequestLog {
	s := StatsPersistence()
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	logs, err := s.RecentStats(ctx, limit)
	if err != nil || len(logs) == 0 {
		return nil
	}
	return logs
}

// QueryStatsRaw executes a raw SurrealQL query against the stats database.
// Returns nil, error if the sink is unavailable.
func QueryStatsRaw(sql string) ([]map[string]any, error) {
	s := StatsPersistence()
	if s == nil {
		return nil, errNoStatsSink
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.QueryRaw(ctx, sql)
}

type noStatsSinkError struct{}

func (noStatsSinkError) Error() string     { return "surrealdb stats not available" }
func (noStatsSinkError) Unavailable() bool { return true }

var errNoStatsSink error = noStatsSinkError{}

// StatsUnavailable reports whether the error is a "no sink" error (as opposed
// to a query error). The HTTP layer uses this to return 503 instead of 500.
func StatsUnavailable(err error) bool {
	_, ok := err.(noStatsSinkError)
	return ok
}
