package main

import "testing"

// TestCarriesContent checks which frames count as "the first token".
//
// The distinction matters: the OpenAI role frame and the Anthropic
// message_start are preambles the gateway sends before it has heard
// anything from the upstream. Timing those would report a first-token
// latency of zero and hide the upstream's delay.
func TestCarriesContent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
	}{
		{
			name: "openai role preamble is not content",
			line: `data: {"choices":[{"delta":{"content":"","role":"assistant"},"finish_reason":null,"index":0}]}`,
			want: false,
		},
		{
			name: "openai text chunk is content",
			line: `data: {"choices":[{"delta":{"content":"hello"},"finish_reason":null,"index":0}]}`,
			want: true,
		},
		{
			name: "anthropic text delta is content",
			line: `data: {"delta":{"text":"hi","type":"text_delta"},"index":0,"type":"content_block_delta"}`,
			want: true,
		},
		{
			name: "anthropic message_start is not content",
			line: `data: {"message":{"id":"msg_1"},"type":"message_start"}`,
			want: false,
		},
		{
			name: "tool argument fragment is content",
			line: `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{"}}]}}]}`,
			want: true,
		},
		{
			name: "terminator is not content",
			line: "data: [DONE]",
			want: false,
		},
		{
			name: "empty frame is not content",
			line: "data: ",
			want: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := carriesContent(c.line); got != c.want {
				t.Fatalf("carriesContent(%q) = %v, want %v", c.line, got, c.want)
			}
		})
	}
}
