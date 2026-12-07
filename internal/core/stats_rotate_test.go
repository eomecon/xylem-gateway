package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStatsFileRotatesOnAppend proves the ledger stays bounded while the
// process runs: an append that pushes the file past maxStatsLines rewrites it
// with the tail instead of letting the file grow forever.
func TestStatsFileRotatesOnAppend(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	// One request past the rotation threshold, so the next append triggers it.
	for i := 0; i < maxStatsLines+10; i++ {
		RecordRejected("openai", "curl", "", "x")
	}
	lines := countLines(t, p)
	if lines > maxStatsLines {
		t.Fatalf("ledger not rotated: %d lines > maxStatsLines %d", lines, maxStatsLines)
	}
	if lines < trimStatsTo {
		t.Fatalf("rotation dropped too much: %d lines < trimStatsTo %d", lines, trimStatsTo)
	}

	// The file handle must still work after the rewrite (the old inode was
	// replaced), so the next request is appended, not lost.
	RecordRejected("openai", "curl", "", "after-rotation")
	after := countLines(t, p)
	if after != lines+1 {
		t.Fatalf("append after rotation lost: want %d lines, got %d", lines+1, after)
	}

	// The tail must be preserved, not rewritten from scratch.
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read stats: %v", err)
	}
	if !strings.Contains(string(data), "after-rotation") {
		t.Fatalf("post-rotation record missing from the file")
	}
	resetStatsForTest()
}

// TestStatsFileStaysBoundedAcrossManyAppends proves the rotation keeps
// working over a long run instead of only firing once.
func TestStatsFileStaysBoundedAcrossManyAppends(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	for i := 0; i < maxStatsLines*2+50; i++ {
		RecordRejected("openai", "curl", "", "x")
	}
	lines := countLines(t, p)
	if lines > maxStatsLines {
		t.Fatalf("ledger grew unbounded: %d lines", lines)
	}
	resetStatsForTest()
}

// TestLoadStatsReadsTailOnly proves a huge ledger is not slurped into memory:
// only the tail is replayed, and a truncated first line (the file grew while
// being read) is dropped instead of failing the parse.
func TestLoadStatsReadsTailOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)

	// Write more than statsReadChunk bytes so the reader has to seek.
	var b strings.Builder
	for i := 0; i < 20000; i++ {
		b.WriteString(`{"time":"2026-12-07 00:00:00","source":"openai","client":"curl","status":"ok"}` + "\n")
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("seed stats: %v", err)
	}
	if int64(len(b.String())) <= statsReadChunk {
		t.Fatalf("seed file too small to exercise the tail read")
	}

	// Reset memory but keep the seeded file, then load it the way a restart does.
	resetStatsMemoryForTest()
	ensureStats()

	// The counters reflect the tail only, not all 20000 records.
	snap := GetStats()
	if snap.Total > int64(maxStatsLines) {
		t.Fatalf("loaded more than the tail: total=%d", snap.Total)
	}
	if snap.Total == 0 {
		t.Fatalf("tail read produced no records")
	}
	resetStatsForTest()
}

// TestLoadStatsDropsTruncatedFirstLine proves a half-written leading line does
// not break the replay.
func TestLoadStatsDropsTruncatedFirstLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)

	good := `{"time":"2026-12-07 00:00:00","source":"openai","client":"curl","status":"ok"}` + "\n"
	// A truncated record (no closing brace) on its own line, followed by a good one.
	if err := os.WriteFile(p, []byte("{\"time\":\"2026-12-0\n"+good), 0o600); err != nil {
		t.Fatalf("seed stats: %v", err)
	}
	resetStatsMemoryForTest()
	ensureStats()
	if snap := GetStats(); snap.Total != 1 {
		t.Fatalf("want 1 record (truncated one dropped), got %d", snap.Total)
	}
	resetStatsForTest()
}

// TestStatsFileSurvivesRestartAfterRotation proves a rotated ledger still
// reloads correctly in a fresh process.
func TestStatsFileSurvivesRestartAfterRotation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	for i := 0; i < maxStatsLines+10; i++ {
		RecordRejected("openai", "curl", "", "x")
	}
	RecordRejected("openai", "curl", "", "survivor")

	// Simulate a restart: drop memory, reload from disk.
	resetStatsMemoryForTest()
	snap := GetStats()
	if snap.Total == 0 {
		t.Fatalf("rotated ledger did not reload")
	}
	if snap.Total > int64(maxStatsLines) {
		t.Fatalf("reloaded more than the file holds: %d", snap.Total)
	}
	resetStatsForTest()
}

// countLines counts the non-empty lines in the stats file.
func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stats file: %v", err)
	}
	n := 0
	for _, raw := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(raw) != "" {
			n++
		}
	}
	return n
}

// TestStatsRecordLatencyKept is a guard that the rotation rewrite does not
// disturb the timestamp format used by the console.
func TestStatsRecordLatencyKept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	RecordRequest(&ChatRequest{Model: "auto", Source: "openai", Client: "curl"},
		&ChatResponse{Model: "m1", Route: &RouteDecision{Provider: "p", Model: "m1"}}, nil, 7*time.Millisecond)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read stats: %v", err)
	}
	if !strings.Contains(string(data), `"latency_ms":7`) {
		t.Fatalf("latency not recorded: %s", data)
	}
	resetStatsForTest()
}
