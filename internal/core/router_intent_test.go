package core

import (
	"strings"
	"testing"
)

func TestClassifyIntentCodeTools(t *testing.T) {
	req := &ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []byte(`[{"type":"function"}]`),
	}
	if got := classifyIntent(req); got != IntentCode {
		t.Fatalf("tools should classify as code, got %q", got)
	}
}

func TestClassifyIntentCodeKeyword(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "why does this func panic?"}}}
	if got := classifyIntent(req); got != IntentCode {
		t.Fatalf("code keyword should classify as code, got %q", got)
	}
}

func TestClassifyIntentReasoning(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "compare these approaches and analyze the tradeoff"}}}
	if got := classifyIntent(req); got != IntentReasoning {
		t.Fatalf("analysis keywords should classify as reasoning, got %q", got)
	}
}

func TestClassifyIntentLong(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: strings.Repeat("a", longIntentMinChars+1)}}}
	if got := classifyIntent(req); got != IntentLong {
		t.Fatalf("large prompt should classify as long, got %q", got)
	}
}

func TestClassifyIntentChat(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "hello, what is the weather"}}}
	if got := classifyIntent(req); got != IntentChat {
		t.Fatalf("plain question should classify as chat, got %q", got)
	}
}

// Agent system prompts carry code vocabulary on every turn; classification must read the last USER
// message, or every request in a coding session becomes "code".
func TestClassifyIntentIgnoresSystemPromptCode(t *testing.T) {
	req := &ChatRequest{Messages: []Message{
		{Role: "system", Content: "You are a coding agent. Use func, class, import, debug, refactor."},
		{Role: "user", Content: "thanks"},
	}}
	if got := classifyIntent(req); got != IntentChat {
		t.Fatalf("system-prompt vocabulary must not drive intent, got %q", got)
	}
}

func TestClassifyIntentNoUserMessage(t *testing.T) {
	req := &ChatRequest{Messages: []Message{{Role: "assistant", Content: "```code```"}}}
	if got := classifyIntent(req); got != IntentChat {
		t.Fatalf("no user message should default to chat, got %q", got)
	}
}
