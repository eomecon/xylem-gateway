package core

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// statsOnceZero returns a fresh Once so tests can re-run initialization.
func statsOnceZero() sync.Once { return sync.Once{} }

// resetStatsForTest clears memory and truncates the stats file.
func resetStatsForTest() { resetStatsForTestWithTruncate(true) }

// resetStatsMemoryForTest clears memory but keeps the file (simulates a restart).
func resetStatsMemoryForTest() { resetStatsForTestWithTruncate(false) }

func resetStatsForTestWithTruncate(truncate bool) {
	statsMu.Lock()
	statsTotal, statsOK, statsErr = 0, 0, 0
	statsSource = map[string]int64{}
	statsClient = map[string]int64{}
	statsProv = map[string]int64{}
	statsModel = map[string]int64{}
	statsIntent = map[string]int64{}
	intentStats = map[string]*IntentStat{}
	statsRecent = nil
	fallbacks = newFallbackAgg()
	usageMu.Lock()
	usageCounts = newUsageBucket()
	usageMu.Unlock()
	statsMu.Unlock()
	statsFileMu.Lock()
	if statsOut != nil {
		_ = statsOut.Close()
		statsOut = nil
	}
	statsLines = 0
	statsFileMu.Unlock()
	if truncate {
		_ = os.WriteFile(StatsPath(), nil, 0o600)
	}
	statsOnce = statsOnceZero()
}

func TestStatsPersistAcrossReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	RecordRequest(&ChatRequest{Model: "xylem-auto-1.1", Source: "anthropic", Client: "Claude Code"},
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
	resetStatsMemoryForTest()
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
