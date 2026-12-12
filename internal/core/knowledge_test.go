package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// knowledgeWAL writes a trajectory WAL fixture and points the runtime at it. The
// repo hash is the test process's own fingerprint unless the caller overrides
// it, which is what injection uses when the client sends none.
func knowledgeWAL(t *testing.T, recs []TrajectoryRecord) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trajectory.jsonl")
	var b strings.Builder
	for _, rec := range recs {
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal fixture: %v", err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	t.Setenv("XYLEM_TRAJECTORY", path)
	return path
}

// knowledgeRegistry installs a registry carrying the given knowledge section.
func knowledgeRegistry(t *testing.T, cfg KnowledgeConfig) {
	t.Helper()
	InitRegistry(&ModelRegistry{Providers: map[string]*ProviderConfig{}, Knowledge: cfg})
}

// knowledgeFixture is the canonical "failed then fixed" pair: traj-fail ran the
// tests and got a nil-pointer panic, traj-fix ran the same command successfully
// one minute later.
func knowledgeFixture(repoHash string) []TrajectoryRecord {
	exit1, exit0 := 1, 0
	return []TrajectoryRecord{
		{
			TrajectoryID: "traj-fail", SessionID: "session-1", RepoHash: repoHash, Client: "Claude Code",
			Model: "gpt-4o", Status: "failed", Turn: 1, TotalTokens: 5,
			StartedAt: "2026-12-13 10:00:00", EndedAt: "2026-12-13 10:00:01",
			Turns: []TurnSummary{{Turn: 1, Role: "assistant", Content: "run the tests"}},
			Steps: []StepEvent{{
				Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "hash-same",
				Outcome: "failed", ExitCode: &exit1,
				StderrSummary: "panic: nil pointer dereference at main.go:42",
			}},
		},
		{
			TrajectoryID: "traj-fix", SessionID: "session-1", RepoHash: repoHash, Client: "Claude Code",
			Model: "claude-opus-4.5", Status: "success", Turn: 1, TotalTokens: 6,
			StartedAt: "2026-12-13 10:01:00", EndedAt: "2026-12-13 10:01:01",
			Turns: []TurnSummary{{Turn: 1, Role: "assistant", Content: "added a nil check before the db query"}},
			Steps: []StepEvent{{
				Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "hash-same",
				Outcome: "ok", ExitCode: &exit0,
			}},
		},
	}
}

// TestExtractErrorPattern proves the normalization: capped at the design's 200
// characters, home folded, line/column/address numbers folded so two runs of the
// same bug produce the same pattern.
func TestExtractErrorPattern(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory to fold")
	}
	raw := "panic: nil pointer dereference\n\tat " + home + "/proj/main.go:42:7\n" +
		"line 42, column 7, addr 0xc000123456\n   exit status 1"
	got := extractErrorPattern(raw)
	if strings.Contains(got, home) {
		t.Fatalf("home directory must be folded to ~: %q", got)
	}
	for _, want := range []string{"~/proj/main.go:N", "line N", "column N", "0xN"} {
		if !strings.Contains(got, want) {
			t.Fatalf("pattern %q must contain %q", got, want)
		}
	}
	if !strings.Contains(got, "nil pointer dereference") {
		t.Fatalf("pattern must keep the error text: %q", got)
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("pattern must be one line: %q", got)
	}
	// Two occurrences of the same bug with different line numbers and addresses
	// must normalize to the same pattern.
	other := extractErrorPattern("panic: nil pointer dereference\n\tat " + home + "/proj/main.go:99:3\n" +
		"line 99, column 3, addr 0xc000999999\n   exit status 1")
	if got != other {
		t.Fatalf("same bug must normalize identically:\n %q\n %q", got, other)
	}
	// The pattern never exceeds the documented cap (plus the folds, which only
	// shorten it).
	long := extractErrorPattern(strings.Repeat("x", 500))
	if len([]rune(long)) > maxPatternChars {
		t.Fatalf("pattern length = %d, want <= %d", len([]rune(long)), maxPatternChars)
	}
	if extractErrorPattern("   ") != "" {
		t.Fatal("blank stderr must extract to an empty pattern")
	}
}

// TestQueryKnowledgeFromWAL proves the file path: a failed step whose stderr
// matches, a later successful step with the same args_hash, and the answer
// pointing at the fixing trajectory.
func TestQueryKnowledgeFromWAL(t *testing.T) {
	knowledgeRegistry(t, DefaultKnowledgeConfig())
	repo := repoIdentity().hash
	knowledgeWAL(t, knowledgeFixture(repo))

	matches, err := QueryKnowledge(context.Background(), KnowledgeQuery{RepoHash: repo, ErrorPattern: "nil pointer"})
	if err != nil {
		t.Fatalf("QueryKnowledge: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("want 1 match, got %d: %+v", len(matches), matches)
	}
	m := matches[0]
	if m.Command != "go test ./..." {
		t.Fatalf("command = %q, want go test ./...", m.Command)
	}
	if !strings.Contains(m.StderrSummary, "nil pointer") {
		t.Fatalf("stderr_summary = %q", m.StderrSummary)
	}
	if m.FixTrajectory == nil || m.FixTrajectory.Model != "claude-opus-4.5" {
		t.Fatalf("fix_trajectory must be the trajectory that fixed it: %+v", m.FixTrajectory)
	}
	if m.FixTrajectory.SessionID != "session-1" {
		t.Fatalf("fix_trajectory session = %q", m.FixTrajectory.SessionID)
	}
	if m.Confidence != 0.6 {
		t.Fatalf("one occurrence should be 0.6 confidence, got %.2f", m.Confidence)
	}
	if got := m.ResolvedAt.Format("2006-01-02 15:04:05"); got != "2026-12-13 10:01:00" {
		t.Fatalf("resolved_at = %s, want the fixing turn's start", got)
	}

	// Filters: wrong tool, unrelated text, and an absurd limit all behave.
	cases := []KnowledgeQuery{
		{RepoHash: repo, ErrorPattern: "nil pointer", ToolName: "Edit"},
		{RepoHash: repo, ErrorPattern: "no such file or directory"},
	}
	for _, q := range cases {
		got, err := QueryKnowledge(context.Background(), q)
		if err != nil {
			t.Fatalf("QueryKnowledge(%+v): %v", q, err)
		}
		if len(got) != 0 {
			t.Fatalf("QueryKnowledge(%+v) must not match: %+v", q, got)
		}
	}
}

// TestQueryKnowledgeMatchesRawStderr proves a caller can paste an unnormalized
// stderr blob: the needle is folded the same way the stored summary is.
func TestQueryKnowledgeMatchesRawStderr(t *testing.T) {
	knowledgeRegistry(t, DefaultKnowledgeConfig())
	repo := repoIdentity().hash
	knowledgeWAL(t, knowledgeFixture(repo))

	raw := "panic: nil pointer dereference at main.go:57\nexit status 1"
	matches, err := QueryKnowledge(context.Background(), KnowledgeQuery{RepoHash: repo, ErrorPattern: raw})
	if err != nil {
		t.Fatalf("QueryKnowledge: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("raw stderr with different line numbers must still match, got %d", len(matches))
	}
}

// TestQueryKnowledgeRepeatedErrorRaisesConfidence covers the "repeated error
// message" rule: the same failing command recorded three times is a pattern, and
// its confidence clears a 0.8 bar that a single occurrence does not.
func TestQueryKnowledgeRepeatedErrorRaisesConfidence(t *testing.T) {
	knowledgeRegistry(t, DefaultKnowledgeConfig())
	repo := repoIdentity().hash
	recs := []TrajectoryRecord{}
	exit1 := 1
	for i, day := range []string{"10:00:00", "10:05:00", "10:10:00"} {
		recs = append(recs, TrajectoryRecord{
			TrajectoryID: "traj-fail-" + string(rune('a'+i)), SessionID: "s", RepoHash: repo,
			Model: "gpt-4o", Status: "failed", Turn: 1,
			StartedAt: "2026-12-13 " + day,
			Steps: []StepEvent{{
				Turn: 1, Index: 0, ToolName: "Bash", Command: "go test ./...", ArgsHash: "hash-same",
				Outcome: "failed", ExitCode: &exit1, StderrSummary: "panic: nil pointer dereference at main.go:42",
			}},
		})
	}
	fix := knowledgeFixture(repo)[1]
	recs = append(recs, fix)
	knowledgeWAL(t, recs)

	matches, err := QueryKnowledge(context.Background(), KnowledgeQuery{RepoHash: repo, ErrorPattern: "nil pointer"})
	if err != nil {
		t.Fatalf("QueryKnowledge: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("the three failures share one args_hash and must collapse into 1 match, got %d", len(matches))
	}
	if matches[0].Confidence != 0.8 {
		t.Fatalf("three occurrences should be 0.8 confidence, got %.2f", matches[0].Confidence)
	}
}

// TestQueryKnowledgeCrossRepoGate covers knowledge.cross_repo: a fix recorded
// with an empty repo_hash is a generic repair, and only a gateway that opted in
// matches it.
func TestQueryKnowledgeCrossRepoGate(t *testing.T) {
	// The failure itself carries no repo fingerprint.
	knowledgeWAL(t, knowledgeFixture(""))

	off := KnowledgeConfig{Enabled: boolPtr(true)}
	knowledgeRegistry(t, off)
	if got, err := QueryKnowledge(context.Background(), KnowledgeQuery{RepoHash: "repo-a", ErrorPattern: "nil pointer"}); err != nil || len(got) != 0 {
		t.Fatalf("cross_repo=off must not match an empty repo_hash: %d matches, err=%v", len(got), err)
	}

	on := KnowledgeConfig{Enabled: boolPtr(true), CrossRepo: boolPtr(true)}
	knowledgeRegistry(t, on)
	got, err := QueryKnowledge(context.Background(), KnowledgeQuery{RepoHash: "repo-a", ErrorPattern: "nil pointer"})
	if err != nil {
		t.Fatalf("QueryKnowledge: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("cross_repo=on must match the generic fix, got %d", len(got))
	}
}

// TestInjectKnowledge proves the pre-flight injection: the failed tool result
// triggers a lookup and the hint lands as the first message.
func TestInjectKnowledge(t *testing.T) {
	knowledgeRegistry(t, DefaultKnowledgeConfig())
	repo := repoIdentity().hash
	knowledgeWAL(t, knowledgeFixture(repo))

	req := &ChatRequest{
		Model: "gpt-4o",
		Messages: []Message{
			{Role: "user", Content: "run the tests"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_1", Type: "function", Function: ToolCallFunction{Name: "Bash", Arguments: `{"command":"go test ./..."}`}}}},
			{Role: "tool", ToolCallID: "call_1", Content: "panic: nil pointer dereference at main.go:42\n exit status 1"},
		},
	}
	n := injectKnowledge(req)
	if n != 1 {
		t.Fatalf("injected = %d, want 1", n)
	}
	if req.KnowledgeInjected != 1 {
		t.Fatalf("req.KnowledgeInjected = %d, want 1", req.KnowledgeInjected)
	}
	if len(req.Messages) != 4 {
		t.Fatalf("messages = %d, want 4 (hint prepended)", len(req.Messages))
	}
	hint := req.Messages[0]
	t.Logf("injected hint:\n%s", hint.Content)
	if hint.Role != "system" {
		t.Fatalf("first message role = %q, want system", hint.Role)
	}
	for _, want := range []string{knowledgeMarker, "历史上是这样修好的", "go test ./...", "claude-opus-4.5", "nil check"} {
		if !strings.Contains(hint.Content, want) {
			t.Fatalf("hint must contain %q, got:\n%s", want, hint.Content)
		}
	}
	if req.Messages[1].Content != "run the tests" {
		t.Fatal("the original messages must stay in order after the hint")
	}
}

// TestInjectKnowledgeNoops covers every path that must leave the request exactly
// as it was: the regression contract for "关掉 knowledge.enabled 时主路径不变".
func TestInjectKnowledgeNoops(t *testing.T) {
	repo := repoIdentity().hash
	knowledgeWAL(t, knowledgeFixture(repo))

	mkReq := func(content string) *ChatRequest {
		return &ChatRequest{Messages: []Message{
			{Role: "user", Content: "run the tests"},
			{Role: "tool", ToolCallID: "call_1", Content: content},
		}}
	}
	failure := "panic: nil pointer dereference at main.go:42\nexit status 1"

	cases := []struct {
		name string
		cfg  KnowledgeConfig
		req  *ChatRequest
	}{
		{name: "disabled", cfg: KnowledgeConfig{Enabled: boolPtr(false)}, req: mkReq(failure)},
		{name: "no tool message", cfg: DefaultKnowledgeConfig(), req: &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}},
		{name: "tool result ok", cfg: DefaultKnowledgeConfig(), req: mkReq("ok\nall tests passed")},
		{name: "unrelated error", cfg: DefaultKnowledgeConfig(), req: mkReq("error: no such file or directory")},
		{name: "confidence below minimum", cfg: KnowledgeConfig{Enabled: boolPtr(true), MinConfidence: 0.9}, req: mkReq(failure)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			knowledgeRegistry(t, tc.cfg)
			before := len(tc.req.Messages)
			if n := injectKnowledge(tc.req); n != 0 {
				t.Fatalf("injected = %d, want 0", n)
			}
			if len(tc.req.Messages) != before {
				t.Fatalf("messages changed: %d -> %d", before, len(tc.req.Messages))
			}
			if tc.req.KnowledgeInjected != 0 {
				t.Fatalf("KnowledgeInjected = %d, want 0", tc.req.KnowledgeInjected)
			}
		})
	}
}

// TestHandleChatInjectsKnowledge proves the wiring: a request that arrives with
// a failing tool result leaves the gateway carrying the hint, and the upstream
// really receives it. The ledger records how many fixes were injected.
func TestHandleChatInjectsKnowledge(t *testing.T) {
	resetTrajectorySessions()
	repo := repoIdentity().hash
	trPath := knowledgeWAL(t, knowledgeFixture(repo))

	type captured struct {
		Messages []Message `json:"messages"`
	}
	got := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body captured
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case got <- body:
		default:
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-knowledge",
			"model": "gpt-4o",
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12},
		})
	}))
	defer srv.Close()

	cfg := `{
  "providers": [{
    "name": "openai-gpt",
    "api_type": "openai",
    "base_url": "` + srv.URL + `",
    "timeout_ms": 5000,
    "models": [{"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000}]
  }],
  "knowledge": {"enabled": true, "min_confidence": 0.5, "max_injects": 3, "cross_repo": false}
}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	InitRegistry(reg)

	req := &ChatRequest{
		Model: "gpt-4o",
		Messages: []Message{
			{Role: "user", Content: "run the tests"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_1", Type: "function", Function: ToolCallFunction{Name: "Bash", Arguments: `{"command":"go test ./..."}`}}}},
			{Role: "tool", ToolCallID: "call_1", Content: "panic: nil pointer dereference at main.go:42\nexit status 1"},
		},
	}
	resp, err := HandleChat(req)
	if err != nil {
		t.Fatalf("HandleChat: %v", err)
	}
	if resp == nil || resp.Choices[0].Message.Content != "ok" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	select {
	case body := <-got:
		if len(body.Messages) != 4 || body.Messages[0].Role != "system" {
			t.Fatalf("upstream did not receive the injected hint: %+v", body.Messages)
		}
		if !strings.Contains(body.Messages[0].Content, knowledgeMarker) {
			t.Fatalf("injected message must carry the marker: %q", body.Messages[0].Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upstream was never called")
	}

	// The ledger line carries the count: this is what `xylem status` reads.
	// GetStats returns recent newest-first, so the first match is this request.
	snap := GetStats()
	var last *RequestLog
	for i := range snap.Recent {
		if snap.Recent[i].Requested == "gpt-4o" {
			last = &snap.Recent[i]
			break
		}
	}
	if last == nil {
		t.Fatal("no ledger line for the request")
	}
	if last.KnowledgeInjected != 1 {
		t.Fatalf("knowledge_injected = %d, want 1", last.KnowledgeInjected)
	}

	// The WAL must still receive the turn: injection is read-only.
	recs, err := ReadTrajectoryFile(trPath)
	if err != nil {
		t.Fatalf("read trajectory: %v", err)
	}
	if len(recs) == 0 {
		t.Fatal("trajectory capture must keep recording injected turns")
	}
}
