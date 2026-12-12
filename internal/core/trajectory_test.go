package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resetTrajectorySessions clears the in-memory session map so tests do not see
// each other's pending step events.
func resetTrajectorySessions() {
	trajSessions.Range(func(k, _ any) bool {
		trajSessions.Delete(k)
		return true
	})
}

// trajConfig returns a two-provider config pointed at baseURL with trajectory
// capture enabled.
func trajConfig(baseURL string, enable bool) string {
	return `{
  "providers": [
    {
      "name": "openai-gpt",
      "api_type": "openai",
      "base_url": "` + baseURL + `",
      "timeout_ms": 5000,
      "models": [
        {"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000},
        {"name":"gpt-4o-mini","display":"GPT-4o mini","quality":0.5,"cost":0.03,"latency_ms":450,"max_context":100000}
      ]
    },
    {
      "name": "anthropic-claude",
      "api_type": "anthropic",
      "base_url": "` + baseURL + `",
      "timeout_ms": 5000,
      "models": [
        {"name":"claude-sonnet","display":"Claude Sonnet","quality":0.8,"cost":0.01,"latency_ms":800,"max_context":200000}
      ]
    }
  ],
  "routing": {"preference_order": ["openai-gpt","anthropic-claude"]},
  "trajectory": {"enable": ` + boolJSON(enable) + `}
}`
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// toolCallServer answers with a single Bash tool call.
func toolCallServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-tool",
			"model": "gpt-4o",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": "",
					"tool_calls": []map[string]any{{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      "Bash",
							"arguments": `{"command":"go test ./..."}`,
						},
					}},
				},
				"finish_reason": "tool_calls",
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
}

// TestTrajectoryWritesAndBackfills proves the two-phase write: turn 1 records a
// pending step_event; turn 2 (carrying the role=tool result) backfills its
// outcome and exit_code.
func TestTrajectoryWritesAndBackfills(t *testing.T) {
	resetTrajectorySessions()
	trPath := filepath.Join(t.TempDir(), "trajectory.jsonl")
	t.Setenv("XYLEM_TRAJECTORY", trPath)

	srv := toolCallServer(t)
	defer srv.Close()
	reg, _ := LoadRegistry(writeConfig(t, trajConfig(srv.URL, true)))
	InitRegistry(reg)

	hdr := map[string]string{"X-Opencode-Session": "sess-backfill-1"}

	// Turn 1: the model decides to run a command. No tool result yet.
	if _, err := HandleChat(&ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "run the tests"}},
		Headers:  hdr,
	}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}

	// Turn 2: the client reports the result of call_1 as a failing command.
	if _, err := HandleChat(&ChatRequest{
		Model: "gpt-4o",
		Messages: []Message{
			{Role: "user", Content: "run the tests"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_1", Type: "function", Function: ToolCallFunction{Name: "Bash", Arguments: `{"command":"go test ./..."}`}}}},
			{Role: "tool", ToolCallID: "call_1", Content: "FAIL\nexit code 1\nsome stderr"},
		},
		Headers: hdr,
	}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}

	recs, err := ReadTrajectoryFile(trPath)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("want 2 trajectory lines, got %d", len(recs))
	}
	l1, l2 := recs[0], recs[1]
	if l1.TrajectoryID == "" || l1.TrajectoryID != l2.TrajectoryID {
		t.Fatalf("trajectory id should be stable across turns: %q vs %q", l1.TrajectoryID, l2.TrajectoryID)
	}
	if l1.Turn != 1 || l2.Turn != 2 {
		t.Fatalf("turns should increment: %d, %d", l1.Turn, l2.Turn)
	}
	if len(l1.Steps) != 1 || l1.Steps[0].Outcome != "pending" || l1.Steps[0].ToolName != "Bash" {
		t.Fatalf("turn 1 should have one pending Bash step: %+v", l1.Steps)
	}
	if l1.Steps[0].ArgsHash == "" {
		t.Fatal("step should carry an args_hash")
	}
	if len(l2.Backfills) != 1 {
		t.Fatalf("turn 2 should backfill one step, got %+v", l2.Backfills)
	}
	bf := l2.Backfills[0]
	if bf.Outcome != "failed" {
		t.Fatalf("backfill outcome = %q, want failed", bf.Outcome)
	}
	if bf.ExitCode == nil || *bf.ExitCode != 1 {
		t.Fatalf("backfill exit_code = %v, want 1", bf.ExitCode)
	}
	if bf.Turn != 1 || bf.Index != 0 {
		t.Fatalf("backfill should point at turn 1 index 0: turn=%d index=%d", bf.Turn, bf.Index)
	}
}

// TestTrajectoryDisabledWritesNothing proves the regression contract: with the
// feature off, HandleChat behaves exactly as before and no file appears.
func TestTrajectoryDisabledWritesNothing(t *testing.T) {
	resetTrajectorySessions()
	trPath := filepath.Join(t.TempDir(), "trajectory.jsonl")
	t.Setenv("XYLEM_TRAJECTORY", trPath)

	srv := toolCallServer(t)
	defer srv.Close()
	reg, _ := LoadRegistry(writeConfig(t, trajConfig(srv.URL, false)))
	InitRegistry(reg)

	if _, err := HandleChat(&ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("HandleChat: %v", err)
	}
	if _, err := os.Stat(trPath); !os.IsNotExist(err) {
		t.Fatalf("disabled trajectory must not write a file, stat err = %v", err)
	}
}

// TestArgsHashNormalizesOrdering proves the shared args_hash treats key order
// and call ordering as irrelevant.
func TestArgsHashNormalizesOrdering(t *testing.T) {
	a := argsHash("Bash", `{"b":1,"a":2}`)
	b := argsHash("Bash", `{"a":2,"b":1}`)
	if a != b {
		t.Fatalf("key order must not change args_hash: %s vs %s", a, b)
	}
	if argsHash("Bash", `{"a":2}`) != argsHash("Bash", `{ "a": 2 }`) {
		t.Fatal("whitespace must not change args_hash")
	}
	if argsHash("Bash", `{"a":2}`) == argsHash("Read", `{"a":2}`) {
		t.Fatal("different tool names should hash differently")
	}
}

// TestClassifyToolResult covers the exit-code and error heuristics.
func TestClassifyToolResult(t *testing.T) {
	cases := []struct {
		in      string
		outcome string
		exit    *int
	}{
		{"ok", "ok", nil},
		{"FAIL\nexit code 1", "failed", intPtr(1)},
		{"exit status 0", "ok", intPtr(0)},
		{"[tool error] boom", "failed", nil},
		{"panic: nil pointer", "failed", nil},
	}
	for _, c := range cases {
		got, code := classifyToolResult(c.in)
		if got != c.outcome {
			t.Errorf("classify(%q) outcome=%q want %q", c.in, got, c.outcome)
		}
		if (code == nil) != (c.exit == nil) || (code != nil && *code != *c.exit) {
			t.Errorf("classify(%q) exit=%v want %v", c.in, code, c.exit)
		}
	}
}

// TestSanitizeStderr proves paths are folded and tokens redacted.
func TestSanitizeStderr(t *testing.T) {
	home, _ := os.UserHomeDir()
	if home == "" || home == "/" {
		t.Skip("no home dir to fold")
	}
	got := sanitizeStderr(home + "/work sk-abcdef123456 plain")
	if strings.Contains(got, home) {
		t.Errorf("home path not folded: %q", got)
	}
	if strings.Contains(got, "sk-abcdef123456") {
		t.Errorf("token not redacted: %q", got)
	}
	if !strings.Contains(got, "sk-***") {
		t.Errorf("redaction marker missing: %q", got)
	}
}

func intPtr(i int) *int { return &i }
