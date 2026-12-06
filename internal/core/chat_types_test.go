package core

import (
	"encoding/json"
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

func TestMessageContentNull(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "" || len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Name != "f" {
		t.Fatalf("unexpected message: %+v", m)
	}
}
