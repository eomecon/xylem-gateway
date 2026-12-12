package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/eomecon/xylem/internal/core"
)

// TestKnowledgeMatchesFromRows covers the row -> match mapping: a fix is paired
// with its own edge confidence, a failure nobody fixed is dropped, and the
// output is ordered by confidence then recency.
func TestKnowledgeMatchesFromRows(t *testing.T) {
	cmd := "go test ./..."
	stderr := "nil pointer dereference at main.go:42"
	fixed := "added nil check before the db query"
	rows := []knowledgeRow{
		{
			StepID: "step_event:a", Command: &cmd, StderrSummary: &stderr, ArgsHash: "h1",
			Edges: []knowledgeEdge{{Fix: "trajectory:fix-a", Verified: true, Confidence: 0.6,
				ResolvedAt: time.Date(2026, 12, 8, 14, 31, 0, 0, time.UTC)}},
		},
		{
			StepID: "step_event:b", Command: &cmd, StderrSummary: &stderr, ArgsHash: "h1",
			Edges: []knowledgeEdge{{Fix: "trajectory:fix-b", Verified: true, Confidence: 1.0,
				ResolvedAt: time.Date(2026, 12, 10, 14, 31, 0, 0, time.UTC)}},
		},
		{
			// No solved_by edge: never fixed, so it must not become a match.
			StepID: "step_event:c", Command: &cmd, StderrSummary: &stderr, ArgsHash: "h2",
		},
		{
			// Edge points at a trajectory the batch fetch did not return.
			StepID: "step_event:d", Command: &cmd, StderrSummary: &stderr, ArgsHash: "h3",
			Edges: []knowledgeEdge{{Fix: "trajectory:missing", Confidence: 1.0}},
		},
	}
	fixes := map[string]core.TrajectoryRecord{
		"trajectory:fix-a": {TrajectoryID: "fix-a", SessionID: "s1", Model: "m-old", Turns: []core.TurnSummary{{Role: "assistant", Content: "retry"}}},
		"trajectory:fix-b": {TrajectoryID: "fix-b", SessionID: "s2", Model: "m-new", Turns: []core.TurnSummary{{Role: "assistant", Content: fixed}}},
	}

	matches := knowledgeMatches(rows, fixes)
	if len(matches) != 2 {
		t.Fatalf("want 2 matches (unfixed + missing fix dropped), got %d: %+v", len(matches), matches)
	}
	if matches[0].Confidence != 1.0 || matches[0].FixTrajectory.Model != "m-new" {
		t.Fatalf("highest-confidence match must come first: %+v", matches[0])
	}
	if matches[0].Command != cmd || matches[0].StderrSummary != stderr {
		t.Fatalf("command/stderr must come from the failed step: %+v", matches[0])
	}
	if got := matches[1].ResolvedAt.UTC().Format(time.RFC3339); got != "2026-12-08T14:31:00Z" {
		t.Fatalf("resolved_at = %s, want 2026-12-08T14:31:00Z", got)
	}
	if matches[1].Confidence != 0.6 {
		t.Fatalf("edge confidence must be preserved, got %.2f", matches[1].Confidence)
	}
}

// TestKnowledgeMatchesDefaultConfidence checks the schema DEFAULT 0.0 edge: a
// solved_by edge without an explicit confidence is the design's strong rule, so
// it is fully confident rather than silently filtered out.
func TestKnowledgeMatchesDefaultConfidence(t *testing.T) {
	cmd := "pnpm install"
	rows := []knowledgeRow{{
		StepID: "step_event:x", Command: &cmd,
		Edges: []knowledgeEdge{{Fix: "trajectory:fix-x"}},
	}}
	matches := knowledgeMatches(rows, map[string]core.TrajectoryRecord{"trajectory:fix-x": {TrajectoryID: "fix-x"}})
	if len(matches) != 1 {
		t.Fatalf("want 1 match, got %d", len(matches))
	}
	if matches[0].Confidence != 1.0 {
		t.Fatalf("zero edge confidence must resolve to 1.0, got %.2f", matches[0].Confidence)
	}
}

// knowledgeTestDB returns the database the live test may write to. A fixed name
// (XYLEM_KQ_DB) makes a failed run inspectable; the default is unique per run so
// parallel or repeated runs cannot see each other's rows.
func knowledgeTestDB() string {
	if db := os.Getenv("XYLEM_KQ_DB"); db != "" {
		return db
	}
	return "p0_" + key16(time.Now().String())
}

// TestQueryKnowledgeLive runs the real SurrealQL against the database named by
// XYLEM_SURREAL_TEST_ENDPOINT (XYLEM_SURREAL_USER / XYLEM_SURREAL_PASS). It
// skips when unset, so CI stays hermetic; the acceptance run sets it.
func TestQueryKnowledgeLive(t *testing.T) {
	endpoint := os.Getenv("XYLEM_SURREAL_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("set XYLEM_SURREAL_TEST_ENDPOINT to run the live knowledge query test")
	}
	ctx := context.Background()
	cfg := Config{
		Enable:    true,
		Endpoint:  endpoint,
		Namespace: "xylem_kq_test",
		Database:  knowledgeTestDB(),
	}
	sink, err := Open(ctx, cfg, t.Logf)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if sink == nil {
		t.Skip("surrealdb unreachable")
	}
	defer sink.Close(ctx)
	ts, ok := sink.(TrajectorySink)
	if !ok {
		t.Fatal("sink does not implement TrajectorySink")
	}
	ks, ok := sink.(core.KnowledgeSource)
	if !ok {
		t.Fatal("sink does not implement core.KnowledgeSource")
	}

	exit1, exit0 := 1, 0
	records := []core.TrajectoryRecord{
		{
			TrajectoryID: "traj-fail", SessionID: "s1", RepoHash: "repo1", Client: "Claude Code",
			Model: "m-fail", Status: "failed", Turn: 1, TotalTokens: 5,
			StartedAt: "2026-12-13 10:00:00", EndedAt: "2026-12-13 10:00:01",
			Turns: []core.TurnSummary{{Turn: 1, Role: "assistant", Content: "run tests"}},
			Steps: []core.StepEvent{{Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "samehash",
				Outcome: "failed", ExitCode: &exit1, StderrSummary: "panic: nil pointer dereference"}},
		},
		{
			TrajectoryID: "traj-fix", SessionID: "s1", RepoHash: "repo1", Client: "Claude Code",
			Model: "m-fix", Status: "success", Turn: 1, TotalTokens: 6,
			StartedAt: "2026-12-13 10:01:00", EndedAt: "2026-12-13 10:01:01",
			Turns: []core.TurnSummary{{Turn: 1, Role: "assistant", Content: "added nil check in main.go:42"}},
			Steps: []core.StepEvent{{Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "samehash",
				Outcome: "ok", ExitCode: &exit0}},
		},
	}
	if err := ts.UpsertTrajectory(ctx, records); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	matches, err := ks.QueryKnowledge(ctx, core.KnowledgeQuery{RepoHash: "repo1", ErrorPattern: "nil pointer"})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("want 1 match, got %d: %+v", len(matches), matches)
	}
	if matches[0].FixTrajectory == nil || matches[0].FixTrajectory.Model != "m-fix" {
		t.Fatalf("match must point at the fixing trajectory: %+v", matches[0])
	}
	if matches[0].ResolvedAt.IsZero() {
		t.Fatal("resolved_at must come from the solved_by edge")
	}

	// Unrelated text must not match; another repo must not either.
	for _, q := range []core.KnowledgeQuery{
		{RepoHash: "repo1", ErrorPattern: "no such file or directory"},
		{RepoHash: "repo2", ErrorPattern: "nil pointer"},
	} {
		got, err := ks.QueryKnowledge(ctx, q)
		if err != nil {
			t.Fatalf("query %+v: %v", q, err)
		}
		if len(got) != 0 {
			t.Fatalf("query %+v must return no matches, got %+v", q, got)
		}
	}
}
