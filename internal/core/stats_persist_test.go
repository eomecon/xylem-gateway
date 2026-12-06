package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resetStatsForTest clears in-memory state and the append handle so each test
// starts from a clean slate.
func resetStatsForTest() {
	statsMu.Lock()
	statsTotal, statsOK, statsErr = 0, 0, 0
	statsSource = map[string]int64{}
	statsClient = map[string]int64{}
	statsProv = map[string]int64{}
	statsModel = map[string]int64{}
	statsRecent = nil
	statsMu.Unlock()
	statsFileMu.Lock()
	if statsOut != nil {
		_ = statsOut.Close()
		statsOut = nil
	}
	statsFileMu.Unlock()
	statsOnce = statsOnceZero()
}

func TestStatsPersistAcrossReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	RecordRequest(&ChatRequest{Model: "xylem-v1", Source: "anthropic", Client: "Claude Code"},
		&ChatResponse{Model: "m1", Route: &RouteDecision{Provider: "p", Model: "m1"}}, nil, 120*time.Millisecond)
	RecordRejected("openai", "curl", "auto", "missing key")

	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("stats file not written: %v", err)
	}
	if n := strings.Count(string(data), "\n"); n != 2 {
		t.Fatalf("want 2 records, got %d:\n%s", n, data)
	}

	// Simulate a restart: drop memory, reload from disk.
	resetStatsForTest()
	snap := GetStats()
	if snap.Total != 2 || snap.OK != 1 || snap.Err != 1 {
		t.Fatalf("counters not restored: %+v", snap)
	}
	if snap.ByClient["Claude Code"] != 1 || snap.ByClient["curl"] != 1 {
		t.Fatalf("by_client not restored: %+v", snap.ByClient)
	}
	if len(snap.Recent) != 2 || snap.Recent[0].Status != "rejected" {
		t.Fatalf("recent not restored newest-first: %+v", snap.Recent)
	}
}

func TestResetStatsTruncatesFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	RecordRejected("openai", "curl", "auto", "boom")
	if st, err := os.Stat(p); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty stats file: %v", err)
	}
	ResetStats()
	if st, err := os.Stat(p); err != nil || st.Size() != 0 {
		t.Fatalf("stats file should be truncated, size=%d err=%v", st.Size(), err)
	}
	if snap := GetStats(); snap.Total != 0 {
		t.Fatalf("counters should be zero after reset: %+v", snap)
	}
}
