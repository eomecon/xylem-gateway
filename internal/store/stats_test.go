package store

import (
	"context"
	"testing"
	"time"

	"github.com/eomecon/xylem/internal/core"
)

// fakeStatsSink is a minimal StatsSink for testing the core integration
// without a real SurrealDB. It records calls and can simulate failures.
type fakeStatsSink struct {
	recordErr   error
	recentLogs  []core.RequestLog
	recentErr   error
	queryRows   []map[string]any
	queryErr    error
	recordCalls int
}

func (f *fakeStatsSink) RecordStat(ctx context.Context, log core.RequestLog) error {
	f.recordCalls++
	return f.recordErr
}

func (f *fakeStatsSink) RecentStats(ctx context.Context, limit int) ([]core.RequestLog, error) {
	if f.recentErr != nil {
		return nil, f.recentErr
	}
	return f.recentLogs, nil
}

func (f *fakeStatsSink) QueryRaw(ctx context.Context, sql string) ([]map[string]any, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	return f.queryRows, nil
}

// TestSurrealSinkImplementsStatsSink verifies at compile time that surrealSink
// satisfies the core.StatsSink interface.
func TestSurrealSinkImplementsStatsSink(t *testing.T) {
	var _ core.StatsSink = (*surrealSink)(nil)
}

func TestRowToLogConvertsTime(t *testing.T) {
	score := 0.85
	tm := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	row := statsRow{
		Time:      tm,
		Source:    "openai",
		Client:    "claude-code",
		Requested: "gpt-4o",
		Provider:  "openai",
		Model:     "gpt-4o",
		Status:    "ok",
		LatencyMs: 150,
		TokensIn:  100,
		TokensOut: 200,
		CachedIn:  50,
		Intent:    "chat",
		Score:     &score,
	}
	log := rowToLog(row)
	if log.Source != "openai" {
		t.Errorf("source: got %q, want %q", log.Source, "openai")
	}
	if log.Model != "gpt-4o" {
		t.Errorf("model: got %q, want %q", log.Model, "gpt-4o")
	}
	if log.LatencyMs != 150 {
		t.Errorf("latency_ms: got %d, want %d", log.LatencyMs, 150)
	}
	if log.CachedIn != 50 {
		t.Errorf("cached_in: got %d, want %d", log.CachedIn, 50)
	}
	if log.Score == nil || log.Score.Score != 0.85 {
		t.Errorf("score: got %v, want 0.85", log.Score)
	}
	// Time should be converted to local format.
	if log.Time == "" {
		t.Error("time should not be empty")
	}
	if _, err := time.Parse("2006-01-02 15:04:05", log.Time); err != nil {
		t.Errorf("time format: %v (got %q)", err, log.Time)
	}
}

func TestRowToLogHandlesZeroTime(t *testing.T) {
	row := statsRow{Time: time.Time{}, Source: "openai"}
	log := rowToLog(row)
	// Zero time is formatted, not dropped.
	if log.Time == "" {
		t.Error("zero time should still produce a formatted string")
	}
}

func TestFakeStatsSinkRecordsCalls(t *testing.T) {
	f := &fakeStatsSink{}
	log := core.RequestLog{
		Time:      "2026-12-13 10:00:00",
		Source:    "openai",
		Client:    "curl",
		Requested: "auto",
		Provider:  "openai",
		Model:     "gpt-4o",
		Status:    "ok",
		LatencyMs: 100,
	}
	if err := f.RecordStat(context.Background(), log); err != nil {
		t.Fatalf("record: %v", err)
	}
	if f.recordCalls != 1 {
		t.Errorf("record calls: got %d, want 1", f.recordCalls)
	}
}
