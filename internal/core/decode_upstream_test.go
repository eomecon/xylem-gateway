package core

import (
	"strings"
	"testing"
)

func TestDecodeUpstreamDecodesResponse(t *testing.T) {
	body := `{"id":"chatcmpl-1","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":2,"total_tokens":13,"prompt_tokens_details":{"cached_tokens":5}}}`
	var up ChatResponseUpstream
	if err := decodeUpstream(strings.NewReader(body), &up); err != nil {
		t.Fatalf("decodeUpstream: %v", err)
	}
	if len(up.Choices) != 1 || up.Choices[0].Message.Content != "hi" {
		t.Fatalf("unexpected decode: %+v", up)
	}
	if got := up.Usage.PromptTokensDetails.CachedTokens; got != 5 {
		t.Fatalf("cached tokens = %d, want 5", got)
	}
}

func TestDecodeUpstreamRejectsOversizeBody(t *testing.T) {
	body := strings.Repeat("x", 64)
	err := decodeUpstreamLimit(strings.NewReader(body), &ChatResponseUpstream{}, 32)
	if err == nil || !strings.Contains(err.Error(), "exceeds 32 bytes") {
		t.Fatalf("err = %v, want an exceeds-limit error", err)
	}
}

func TestDecodeUpstreamRejectsTrailingGarbage(t *testing.T) {
	// json.Decoder used to stop after the first value and ignore the rest; an
	// upstream response that carries a second document is a bug worth failing on.
	err := decodeUpstream(strings.NewReader(`{"id":"a"}{"id":"b"}`), &ChatResponseUpstream{})
	if err == nil {
		t.Fatal("expected trailing data to be rejected")
	}
}

func TestDecodeUpstreamAcceptsTrailingWhitespace(t *testing.T) {
	var up ChatResponseUpstream
	if err := decodeUpstream(strings.NewReader("{\"id\":\"a\"}\n\n"), &up); err != nil {
		t.Fatalf("trailing whitespace must be accepted: %v", err)
	}
	if up.ID != "a" {
		t.Fatalf("id = %q", up.ID)
	}
}

func TestMaxUpstreamBodyIs64MiB(t *testing.T) {
	if maxUpstreamBody != 64<<20 {
		t.Fatalf("maxUpstreamBody = %d", maxUpstreamBody)
	}
}
