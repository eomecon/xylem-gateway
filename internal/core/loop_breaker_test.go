package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoundHash_SameCallsSameHash(t *testing.T) {
	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}
	h1 := roundHash(calls)
	h2 := roundHash(calls)
	if h1 != h2 {
		t.Errorf("same calls produced different hashes: %s vs %s", h1, h2)
	}
}

func TestRoundHash_DifferentArgsDifferentHash(t *testing.T) {
	c1 := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}
	c2 := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go test"}`}},
	}
	if roundHash(c1) == roundHash(c2) {
		t.Error("different arguments produced same hash")
	}
}

func TestRoundHash_KeyOrderInsensitive(t *testing.T) {
	c1 := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"a":"1","b":"2"}`}},
	}
	c2 := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"b":"2","a":"1"}`}},
	}
	if roundHash(c1) != roundHash(c2) {
		t.Errorf("key order difference should not change hash: %s vs %s", roundHash(c1), roundHash(c2))
	}
}

func TestRoundHash_CallOrderInsensitive(t *testing.T) {
	c1 := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"ls"}`}},
		{ID: "2", Type: "function", Function: ToolCallFunction{Name: "read", Arguments: `{"path":"main.go"}`}},
	}
	c2 := []ToolCall{
		{ID: "2", Type: "function", Function: ToolCallFunction{Name: "read", Arguments: `{"path":"main.go"}`}},
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"ls"}`}},
	}
	if roundHash(c1) != roundHash(c2) {
		t.Errorf("call order difference should not change hash: %s vs %s", roundHash(c1), roundHash(c2))
	}
}

func TestNormalizeJSON(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{`{"b":2,"a":1}`, `{"a":1,"b":2}`},
		{`{"a":{"z":1,"y":2}}`, `{"a":{"y":2,"z":1}}`},
		{`not json`, `not json`},
		{``, ``},
	}
	for _, tt := range tests {
		got := normalizeJSON(tt.in)
		if got != tt.want {
			t.Errorf("normalizeJSON(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestExtractToolCalls(t *testing.T) {
	msgs := []Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "", ToolCalls: []ToolCall{
			{ID: "1", Function: ToolCallFunction{Name: "bash", Arguments: "{}"}},
		}},
	}
	calls := extractToolCalls(msgs)
	if len(calls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(calls))
	}
	if calls[0].Function.Name != "bash" {
		t.Errorf("expected bash, got %s", calls[0].Function.Name)
	}
}

func TestExtractToolCalls_NoToolCalls(t *testing.T) {
	msgs := []Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi there"},
	}
	calls := extractToolCalls(msgs)
	if len(calls) != 0 {
		t.Errorf("expected 0 tool calls, got %d", len(calls))
	}
}

func TestSessionKey_ExplicitHeader(t *testing.T) {
	req := &ChatRequest{
		Headers:    map[string]string{"X-Opencode-Session": "sess-123"},
		Messages:   []Message{{Role: "user", Content: "hello"}},
	}
	key := sessionKey(req)
	if key != "h:sess-123" {
		t.Errorf("expected h:sess-123, got %s", key)
	}
}

func TestSessionKey_FeatureHash(t *testing.T) {
	req := &ChatRequest{
		Client:   "Claude Code",
		Tools:    json.RawMessage(`[{"type":"function","function":{"name":"bash"}}]`),
		Messages: []Message{{Role: "user", Content: "fix the bug in main.go"}},
	}
	key := sessionKey(req)
	if !strings.HasPrefix(key, "f:") {
		t.Errorf("expected feature hash key, got %s", key)
	}
	// Same inputs should produce same key.
	key2 := sessionKey(req)
	if key != key2 {
		t.Errorf("same inputs produced different keys: %s vs %s", key, key2)
	}
}

func TestSessionKey_EmptyWhenNoIdentity(t *testing.T) {
	req := &ChatRequest{
		Messages: []Message{{Role: "user", Content: "hello"}},
	}
	key := sessionKey(req)
	if key != "" {
		t.Errorf("expected empty key, got %s", key)
	}
}

func TestJudgeBreaker_FourSameToolCallsTripped(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}

	// Build 4 requests with the same tool call pattern.
	for i := 0; i < 3; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-1",
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: calls},
				{Role: "tool", Content: "error", ToolCallID: "1"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("request %d should not be tripped yet", i+1)
		}
		if synth != nil {
			t.Fatalf("request %d should not have synthetic response", i+1)
		}
	}

	// 4th request should trip.
	req := &ChatRequest{
		SessionKey: "test-session-1",
		Messages: []Message{
			{Role: "user", Content: "fix it"},
			{Role: "assistant", Content: "", ToolCalls: calls},
			{Role: "tool", Content: "error", ToolCallID: "1"},
		},
	}
	result, synth := JudgeBreaker(req)
	if !result.Tripped {
		t.Fatal("4th request should be tripped")
	}
	if result.Reason != "loop" {
		t.Errorf("expected reason 'loop', got %s", result.Reason)
	}
	if synth == nil {
		t.Fatal("expected synthetic response")
	}
	if len(synth.Choices) == 0 {
		t.Fatal("synthetic response has no choices")
	}
	if synth.Choices[0].Message.Content == "" {
		t.Fatal("synthetic response has empty content")
	}
	if !strings.Contains(synth.Choices[0].Message.Content, "XYLEM_LOOP_BREAKER") {
		t.Error("synthetic response missing breaker marker")
	}
	if synth.Choices[0].FinishReason != "stop" {
		t.Errorf("expected finish_reason=stop, got %s", synth.Choices[0].FinishReason)
	}
}

func TestJudgeBreaker_DifferentArgsNotTripped(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	// 4 requests with different arguments each time.
	for i := 0; i < 4; i++ {
		calls := []ToolCall{
			{ID: "1", Type: "function", Function: ToolCallFunction{
				Name:      "bash",
				Arguments: `{"command":"echo ` + string(rune('0'+i)) + `"}`,
			}},
		}
		req := &ChatRequest{
			SessionKey: "test-session-2",
			Messages: []Message{
				{Role: "user", Content: "do something"},
				{Role: "assistant", Content: "", ToolCalls: calls},
				{Role: "tool", Content: "ok", ToolCallID: "1"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("request %d should not be tripped (different args)", i+1)
		}
		if synth != nil {
			t.Fatalf("request %d should not have synthetic response", i+1)
		}
	}
}

func TestJudgeBreaker_NoToolCallsNeverTripped(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	// 10 plain conversation requests should never trip.
	for i := 0; i < 10; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-3",
			Messages: []Message{
				{Role: "user", Content: "hello"},
				{Role: "assistant", Content: "hi"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("plain conversation request %d should not be tripped", i+1)
		}
		if synth != nil {
			t.Fatalf("plain conversation request %d should not have synthetic response", i+1)
		}
	}
}

func TestJudgeBreaker_BreakerOffSkips(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}

	// 4 requests with BreakerOff=true should never trip.
	for i := 0; i < 5; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-4",
			BreakerOff: true,
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: calls},
				{Role: "tool", Content: "error", ToolCallID: "1"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("request %d with BreakerOff should not be tripped", i+1)
		}
		if synth != nil {
			t.Fatalf("request %d with BreakerOff should not have synthetic response", i+1)
		}
	}
}

func TestJudgeBreaker_NoSessionKeyNotJudged(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}

	// Without session key, should never trip.
	for i := 0; i < 5; i++ {
		req := &ChatRequest{
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: calls},
				{Role: "tool", Content: "error", ToolCallID: "1"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("request without session key %d should not be tripped", i+1)
		}
		if synth != nil {
			t.Fatalf("request without session key %d should not have synthetic response", i+1)
		}
	}
}

func TestJudgeBreaker_SignatureChangeResetsCount(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()

	// 3 same, then 1 different, then 3 same again → should not trip.
	sameCalls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}
	diffCalls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go test"}`}},
	}

	for i := 0; i < 3; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-5",
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: sameCalls},
			},
		}
		JudgeBreaker(req)
	}

	// Different call resets count.
	req := &ChatRequest{
		SessionKey: "test-session-5",
		Messages: []Message{
			{Role: "user", Content: "fix it"},
			{Role: "assistant", Content: "", ToolCalls: diffCalls},
		},
	}
	result, _ := JudgeBreaker(req)
	if result.Tripped {
		t.Fatal("different call should reset count, not trip")
	}

	// 3 more same calls (after the reset) should not trip.
	for i := 0; i < 3; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-5",
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: sameCalls},
			},
		}
		result, _ := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("after reset, request %d should not trip yet", i+1)
		}
	}
}

func TestJudgeBreaker_DisabledConfig(t *testing.T) {
	ResetBreaker()
	defer func() {
		SetBreakerConfig(defaultBreakerConfig())
		ResetBreaker()
	}()

	SetBreakerConfig(breakerConfig{Enabled: false, Threshold: 4})

	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}

	for i := 0; i < 5; i++ {
		req := &ChatRequest{
			SessionKey: "test-session-6",
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: calls},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			t.Fatalf("disabled breaker should not trip, request %d", i+1)
		}
		if synth != nil {
			t.Fatalf("disabled breaker should not return synthetic response, request %d", i+1)
		}
	}
}

func TestSyntheticResponse_Format(t *testing.T) {
	resp := syntheticResponse()
	if resp.ID != "breaker-loop" {
		t.Errorf("expected ID 'breaker-loop', got %s", resp.ID)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("expected 1 choice, got %d", len(resp.Choices))
	}
	if resp.Choices[0].Message.Role != "assistant" {
		t.Errorf("expected role 'assistant', got %s", resp.Choices[0].Message.Role)
	}
	if resp.Choices[0].FinishReason != "stop" {
		t.Errorf("expected finish_reason 'stop', got %s", resp.Choices[0].FinishReason)
	}
	if !strings.Contains(resp.Choices[0].Message.Content, "not by the model") {
		t.Error("synthetic response must state it was produced by the gateway")
	}
}

func TestBreakerStatsRecording(t *testing.T) {
	ResetBreaker()
	defer ResetBreaker()
	resetStatsForTest()
	defer resetStatsForTest()

	calls := []ToolCall{
		{ID: "1", Type: "function", Function: ToolCallFunction{Name: "bash", Arguments: `{"command":"go build"}`}},
	}

	// Send 4 requests to trip the breaker.
	for i := 0; i < 4; i++ {
		req := &ChatRequest{
			SessionKey: "stats-test-session",
			Source:     "openai",
			Client:     "Claude Code",
			Messages: []Message{
				{Role: "user", Content: "fix it"},
				{Role: "assistant", Content: "", ToolCalls: calls},
				{Role: "tool", Content: "error", ToolCallID: "1"},
			},
		}
		result, synth := JudgeBreaker(req)
		if result.Tripped {
			req.Breaker = result.Reason
			RecordRequest(req, synth, nil, 0)
		}
	}

	// Check that the last recorded request has breaker field set.
	s := GetStats()
	found := false
	for _, r := range s.Recent {
		if r.Breaker == "loop" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected at least one recent request with breaker='loop'")
	}
}
