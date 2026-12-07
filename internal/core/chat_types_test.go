package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMessageContentString(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":"hi"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "hi" || m.Role != "user" {
		t.Fatalf("unexpected message: %+v", m)
	}
}

func TestMessageContentParts(t *testing.T) {
	body := `{"role":"user","content":[{"type":"text","text":"hello "},{"type":"text","text":"world"},{"type":"image_url","image_url":{"url":"x"}}]}`
	var m Message
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "hello world" {
		t.Fatalf("parts should be flattened to text, got %q", m.Content)
	}
}

func TestMessageReasoningContent(t *testing.T) {
	// DeepSeek and friends return the thinking on the assistant message; it must be parsed and kept,
	// because it has to be echoed back on the next turn and it is the only output when the budget is
	// spent thinking.
	var m Message
	body := `{"role":"assistant","content":"","reasoning_content":"先想一下"}`
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	if m.ReasoningContent != "先想一下" || m.Content != "" {
		t.Fatalf("reasoning_content not parsed: %+v", m)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"reasoning_content":"先想一下"`) {
		t.Fatalf("reasoning_content lost on re-marshal: %s", out)
	}
}

func TestMessageContentNull(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "" || len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Name != "f" {
		t.Fatalf("unexpected message: %+v", m)
	}
}
