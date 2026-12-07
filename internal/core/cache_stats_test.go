package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 三种上游口径都要能读出缓存命中：OpenAI prompt_tokens_details.cached_tokens、
// Anthropic cache_read_input_tokens、DeepSeek prompt_cache_hit_tokens。
func TestCachedTokensParsedPerUpstreamWire(t *testing.T) {
	cases := []struct {
		name       string
		want       int
		wantPrompt int // 0 = 不校验
		usage      string
		anthropic  bool
	}{
		{name: "openai prompt_tokens_details", want: 80, wantPrompt: 100,
			usage: `{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80}}`},
		{name: "deepseek prompt_cache_hit_tokens", want: 70, wantPrompt: 100,
			usage: `{"prompt_tokens":100,"completion_tokens":5,"prompt_cache_hit_tokens":70}`},
		// Anthropic 的 input_tokens 不含缓存：20 未命中 + 80 命中 + 20 写入 = 120 总量
		{name: "anthropic cache_read_input_tokens", want: 80, wantPrompt: 120, anthropic: true,
			usage: `{"input_tokens":20,"output_tokens":5,"cache_read_input_tokens":80,"cache_creation_input_tokens":20}`},
		{name: "no cache reported", want: 0, wantPrompt: 100,
			usage: `{"prompt_tokens":100,"completion_tokens":5}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.anthropic {
					io.WriteString(w, `{"id":"msg-1","model":"m","content":[{"type":"text","text":"hi"}],`+
						`"stop_reason":"end_turn","usage":`+tc.usage+`}`)
					return
				}
				io.WriteString(w, `{"id":"chatcmpl-1","model":"m","choices":[{"index":0,`+
					`"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
					`"usage":`+tc.usage+`}`)
			}))
			defer srv.Close()

			var c ProviderClient = NewOpenAIChatClient(srv.URL, 5000)
			if tc.anthropic {
				c = NewAnthropicChatClient(srv.URL, 5000)
			}
			req := &ChatRequest{Model: "m", MaxTokens: 8, Messages: []Message{{Role: "user", Content: "hi"}}}
			resp, err := chatVia(c, "m", req, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.Usage.CachedTokens; got != tc.want {
				t.Fatalf("cached tokens = %d, want %d (usage %s)", got, tc.want, tc.usage)
			}
			if tc.wantPrompt > 0 && resp.Usage.PromptTokens != tc.wantPrompt {
				t.Fatalf("prompt tokens = %d, want %d (usage %s)", resp.Usage.PromptTokens, tc.wantPrompt, tc.usage)
			}
			if resp.Usage.TotalTokens != resp.Usage.PromptTokens+resp.Usage.CompletionTokens {
				t.Fatalf("total tokens inconsistent: %+v", resp.Usage)
			}
		})
	}
}

// 缓存命中要落进请求留痕，控制台才有命中率可算。
func TestStatsRecordsCachedIn(t *testing.T) {
	resetStatsForTest()
	resp := &ChatResponse{
		Model: "m",
		Usage: Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110, CachedTokens: 90},
		Route: &RouteDecision{Provider: "p", Model: "m"},
	}
	RecordRequest(&ChatRequest{Model: "auto", Source: "openai"}, resp, nil, 12*time.Millisecond)
	s := GetStats()
	if len(s.Recent) == 0 {
		t.Fatal("no recent log recorded")
	}
	if got := s.Recent[0].CachedIn; got != 90 {
		t.Fatalf("cached_in = %d, want 90", got)
	}
}
