package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/xylem/internal/core"
)

// knowledgeWALFixture writes a trajectory WAL holding one failed command and the
// turn that fixed it, and points the process at it.
func knowledgeWALFixture(t *testing.T) {
	t.Helper()
	exit1, exit0 := 1, 0
	recs := []core.TrajectoryRecord{
		{
			TrajectoryID: "traj-fail", SessionID: "sess-1", RepoHash: "r-test", Client: "Claude Code",
			Model: "gpt-4o", Status: "failed", Turn: 1,
			StartedAt: "2026-12-13 10:00:00", EndedAt: "2026-12-13 10:00:01",
			Steps: []core.StepEvent{{
				Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "hash-same",
				Outcome: "failed", ExitCode: &exit1,
				StderrSummary: "panic: nil pointer dereference at main.go:42",
			}},
		},
		{
			TrajectoryID: "traj-fix", SessionID: "sess-1", RepoHash: "r-test", Client: "Claude Code",
			Model: "claude-opus-4.5", Status: "success", Turn: 1,
			StartedAt: "2026-12-13 10:01:00", EndedAt: "2026-12-13 10:01:01",
			Turns: []core.TurnSummary{{Turn: 1, Role: "assistant", Content: "added a nil check before the db query"}},
			Steps: []core.StepEvent{{
				Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "hash-same",
				Outcome: "ok", ExitCode: &exit0,
			}},
		},
	}
	path := filepath.Join(t.TempDir(), "trajectory.jsonl")
	var b strings.Builder
	for _, rec := range recs {
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal fixture: %v", err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	t.Setenv("XYLEM_TRAJECTORY", path)
}

// knowledgeRequest builds a request that looks like a local client, which is
// what Authorize trusts by default (see handlers_test.go's do helper).
func knowledgeRequest(body *strings.Reader) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/knowledge/query", body)
	r.RemoteAddr = "127.0.0.1:54321"
	return r
}

// TestKnowledgeQueryEndpoint proves POST /api/knowledge/query returns the
// design's {"matches": [...]} shape, with the fix trajectory attached.
func TestKnowledgeQueryEndpoint(t *testing.T) {
	knowledgeWALFixture(t)

	body := strings.NewReader(`{"query":"nil pointer","repo_hash":"r-test"}`)
	rec := httptest.NewRecorder()
	KnowledgeQuery(rec, knowledgeRequest(body))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Matches []struct {
			Command       string  `json:"command"`
			StderrSummary string  `json:"stderr_summary"`
			Confidence    float64 `json:"confidence"`
			ResolvedAt    string  `json:"resolved_at"`
			FixTrajectory *struct {
				SessionID string `json:"session_id"`
				Model     string `json:"model"`
				Turns     []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"turns"`
			} `json:"fix_trajectory"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (body %s)", err, rec.Body.String())
	}
	if len(resp.Matches) != 1 {
		t.Fatalf("want 1 match, got %d: %s", len(resp.Matches), rec.Body.String())
	}
	m := resp.Matches[0]
	if m.Command != "go test ./..." || !strings.Contains(m.StderrSummary, "nil pointer") {
		t.Fatalf("unexpected match: %+v", m)
	}
	if m.Confidence <= 0 || m.ResolvedAt == "" {
		t.Fatalf("match must carry confidence and resolved_at: %+v", m)
	}
	if m.FixTrajectory == nil || m.FixTrajectory.SessionID != "sess-1" || m.FixTrajectory.Model != "claude-opus-4.5" {
		t.Fatalf("fix_trajectory missing: %+v", m.FixTrajectory)
	}
	if len(m.FixTrajectory.Turns) == 0 || !strings.Contains(m.FixTrajectory.Turns[0].Content, "nil check") {
		t.Fatalf("fix_trajectory turns missing: %+v", m.FixTrajectory.Turns)
	}
}

// TestKnowledgeQueryEndpointAcceptsDesignFields proves the design's field name
// (error_pattern) works too, so an external tool can use either shape.
func TestKnowledgeQueryEndpointAcceptsDesignFields(t *testing.T) {
	knowledgeWALFixture(t)

	body := strings.NewReader(`{"error_pattern":"nil pointer","repo_hash":"r-test","tool_name":"Bash","limit":1}`)
	rec := httptest.NewRecorder()
	KnowledgeQuery(rec, knowledgeRequest(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Matches []map[string]any `json:"matches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Matches) != 1 {
		t.Fatalf("want 1 match, got %d", len(resp.Matches))
	}
}

// TestKnowledgeQueryEndpointEmptyResult proves an empty answer is a JSON array,
// never null: clients that index into matches must not trip over null.
func TestKnowledgeQueryEndpointEmptyResult(t *testing.T) {
	knowledgeWALFixture(t)

	body := strings.NewReader(`{"query":"no such file or directory","repo_hash":"r-test"}`)
	rec := httptest.NewRecorder()
	KnowledgeQuery(rec, knowledgeRequest(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); !strings.Contains(got, `"matches":[]`) {
		t.Fatalf("empty result must serialize as [], got %s", got)
	}
}

// TestKnowledgeQueryEndpointRequiresQuery proves an empty body is rejected
// instead of silently listing every failure ever recorded.
func TestKnowledgeQueryEndpointRequiresQuery(t *testing.T) {
	rec := httptest.NewRecorder()
	KnowledgeQuery(rec, knowledgeRequest(strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "bad_request") {
		t.Fatalf("error body must be the gateway's bad_request shape: %s", rec.Body.String())
	}
}

// TestKnowledgeQueryEndpointAuth rejects a non-trusted caller without a token.
func TestKnowledgeQueryEndpointAuth(t *testing.T) {
	t.Setenv("XYLEM_AUTH_REQUIRE_LOCAL", "1")
	rec := httptest.NewRecorder()
	KnowledgeQuery(rec, httptest.NewRequest(http.MethodPost, "/api/knowledge/query", strings.NewReader(`{"query":"x"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
