package core

import (
	"context"
	"errors"
	"testing"
)

// testStatsSink is a StatsSink test double for the core integration tests.
type testStatsSink struct {
	recordErr   error
	recordCalls int
	recentLogs  []RequestLog
	recentErr   error
	queryRows   []map[string]any
	queryErr    error
}

func (s *testStatsSink) RecordStat(ctx context.Context, log RequestLog) error {
	s.recordCalls++
	return s.recordErr
}

func (s *testStatsSink) RecentStats(ctx context.Context, limit int) ([]RequestLog, error) {
	if s.recentErr != nil {
		return nil, s.recentErr
	}
	return s.recentLogs, nil
}

func (s *testStatsSink) QueryRaw(ctx context.Context, sql string) ([]map[string]any, error) {
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	return s.queryRows, nil
}

func TestAttachStatsSinkRoundTrip(t *testing.T) {
	// Save and restore the global sink so tests don't leak.
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	sink := &testStatsSink{}
	AttachStatsSink(sink)
	if got := StatsPersistence(); got != sink {
		t.Fatal("AttachStatsSink did not stick")
	}
	AttachStatsSink(nil)
	if got := StatsPersistence(); got != nil {
		t.Fatal("nil sink did not clear")
	}
}

func TestRecordStatToSurrealSuccess(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	sink := &testStatsSink{}
	AttachStatsSink(sink)

	log := RequestLog{
		Time:   "2026-12-13 10:00:00",
		Source: "openai",
		Status: "ok",
	}
	ok := recordStatToSurreal(log)
	if !ok {
		t.Fatal("expected success")
	}
	if sink.recordCalls != 1 {
		t.Fatalf("record calls: got %d, want 1", sink.recordCalls)
	}
}

func TestRecordStatToSurrealFailureReturnsFalse(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	sink := &testStatsSink{recordErr: errors.New("connection refused")}
	AttachStatsSink(sink)

	log := RequestLog{Time: "2026-12-13 10:00:00", Status: "ok"}
	ok := recordStatToSurreal(log)
	if ok {
		t.Fatal("expected failure to return false")
	}
}

func TestRecordStatToSurrealNilSinkReturnsFalse(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	AttachStatsSink(nil)
	log := RequestLog{Time: "2026-12-13 10:00:00", Status: "ok"}
	ok := recordStatToSurreal(log)
	if ok {
		t.Fatal("nil sink should return false")
	}
}

func TestRecentFromSurrealReturnsNilOnFailure(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	sink := &testStatsSink{recentErr: errors.New("timeout")}
	AttachStatsSink(sink)

	got := recentFromSurreal(200)
	if got != nil {
		t.Fatalf("expected nil on error, got %v", got)
	}
}

func TestRecentFromSurrealReturnsLogs(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	logs := []RequestLog{
		{Time: "2026-12-13 10:00:00", Source: "openai", Status: "ok"},
		{Time: "2026-12-13 10:00:01", Source: "anthropic", Status: "ok"},
	}
	sink := &testStatsSink{recentLogs: logs}
	AttachStatsSink(sink)

	got := recentFromSurreal(200)
	if len(got) != 2 {
		t.Fatalf("got %d logs, want 2", len(got))
	}
}

func TestQueryStatsRawNoSink(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	AttachStatsSink(nil)
	_, err := QueryStatsRaw("SELECT * FROM stats")
	if err == nil {
		t.Fatal("expected error with nil sink")
	}
	if !StatsUnavailable(err) {
		t.Fatalf("expected StatsUnavailable, got: %v", err)
	}
}

func TestQueryStatsRawSuccess(t *testing.T) {
	orig := StatsPersistence()
	defer AttachStatsSink(orig)

	rows := []map[string]any{
		{"model": "gpt-4o", "count": 42},
	}
	sink := &testStatsSink{queryRows: rows}
	AttachStatsSink(sink)

	got, err := QueryStatsRaw("SELECT model, count() FROM stats GROUP BY model")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rows, want 1", len(got))
	}
}
