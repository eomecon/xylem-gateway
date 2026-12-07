package protocol

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

func TestToChatRequestFromAnthropic(t *testing.T) {
	req := &AnthropicIncomingRequest{
		Model:       "gpt-4o",
		MaxTokens:   512,
		Temperature: 0.3,
		System:      json.RawMessage(`"be concise"`),
		Messages: []AnthropicIncomingMessage{
			{Role: "user", Content: json.RawMessage(`"hi there"`)},
			{Role: "assistant", Content: json.RawMessage(`[{"type":"text","text":"hello"}]`)},
		},
	}
	chat, err := ToChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Model != "gpt-4o" || chat.MaxTokens != 512 || chat.Temperature != 0.3 {
		t.Fatalf("bad passthrough: %+v", chat)
	}
	if len(chat.Messages) != 3 || chat.Messages[0].Role != "system" || chat.Messages[0].Content != "be concise" {
		t.Fatalf("system not folded first: %+v", chat.Messages)
	}
	if chat.Messages[2].Content != "hello" {
		t.Fatalf("block content not flattened: %+v", chat.Messages[2])
	}
	// role 校验与必填校验
	bad := &AnthropicIncomingRequest{Messages: []AnthropicIncomingMessage{{Role: "tool", Content: json.RawMessage(`"x"`)}}}
	if _, err := ToChatRequest(bad); err == nil {
		t.Fatal("want error for invalid role")
	}
	// messages 里出现 system（claude code 行为）→ 折叠进顶层 system，不报错
	withSys := &AnthropicIncomingRequest{
		Messages: []AnthropicIncomingMessage{
			{Role: "system", Content: json.RawMessage(`"sys-in-messages"`)},
			{Role: "user", Content: json.RawMessage(`"hi"`)},
		},
	}
	chat2, err := ToChatRequest(withSys)
	if err != nil {
		t.Fatalf("system role in messages should be folded, got %v", err)
	}
	if chat2.Messages[0].Role != "system" || chat2.Messages[0].Content != "sys-in-messages" {
		t.Fatalf("system should fold to leading system message, got %+v", chat2.Messages)
	}
	if len(chat2.Messages) != 2 {
		t.Fatalf("want 2 messages after folding, got %+v", chat2.Messages)
	}
	if _, err := ToChatRequest(&AnthropicIncomingRequest{}); err == nil {
		t.Fatal("want error for missing messages")
	} else if _, ok := err.(*core.BadRequestError); !ok {
		t.Fatalf("want core.BadRequestError, got %T", err)
	}
}

func TestAnthropicResponseConversion(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-1",
		Model: "gpt-4o",
		Choices: []core.ChatChoice{
			{Index: 0, Message: core.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
		},
		Usage: core.Usage{PromptTokens: 3, CompletionTokens: 2},
	}
	out := ToAnthropicResponse(resp)
	if out["model"] != "gpt-4o" || out["stop_reason"] != "end_turn" {
		t.Fatalf("bad mapping: %+v", out)
	}
	content := out["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "text" || content[0]["text"] != "ok" {
		t.Fatalf("bad content: %+v", content)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 3 || usage["output_tokens"] != 2 {
		t.Fatalf("bad usage: %+v", usage)
	}
	if got := ToAnthropicResponse(&core.ChatResponse{Choices: []core.ChatChoice{{FinishReason: "length"}}})["stop_reason"]; got != "max_tokens" {
		t.Fatal("length should map to max_tokens")
	}
}

// Anthropic 客户端自己把 input_tokens + cache_read_input_tokens 当总量：网关必须把缓存部分从
// input_tokens 里扣掉单独报，否则 Claude Code 会把同一批 token 记两遍。
func TestAnthropicUsageSeparatesCachedTokens(t *testing.T) {
	resp := &core.ChatResponse{
		Choices: []core.ChatChoice{{Index: 0, Message: core.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		Usage:   core.Usage{PromptTokens: 100, CompletionTokens: 5, TotalTokens: 105, CachedTokens: 80},
	}
	usage := ToAnthropicResponse(resp)["usage"].(map[string]any)
	if usage["input_tokens"] != 20 {
		t.Fatalf("input_tokens should exclude cache reads: %+v", usage)
	}
	if usage["cache_read_input_tokens"] != 80 || usage["cache_creation_input_tokens"] != 0 {
		t.Fatalf("cache fields wrong: %+v", usage)
	}
	if usage["input_tokens"].(int)+usage["cache_read_input_tokens"].(int) != 100 {
		t.Fatalf("input + cache_read must equal the prompt total: %+v", usage)
	}

	// 上游报的缓存数大于 prompt 总量时不能出现负数
	weird := ToAnthropicResponse(&core.ChatResponse{Usage: core.Usage{PromptTokens: 10, CachedTokens: 80}})["usage"].(map[string]any)
	if weird["input_tokens"] != 0 {
		t.Fatalf("negative input_tokens not clamped: %+v", weird)
	}
}

func TestV1MessagesEndToEndViaOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("want /chat/completions, got %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["system"] != nil {
			t.Fatalf("openai client should pass system as message, got top-level: %v", body["system"])
		}
		msgs := body["messages"].([]any)
		if msgs[0].(map[string]any)["role"] != "system" {
			t.Fatalf("system must be first message for openai: %v", msgs)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-9", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "pong"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 4, "completion_tokens": 3, "total_tokens": 7},
		})
	}))
	defer srv.Close()

	reg, err := core.LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)

	chat, err := ToChatRequest(&AnthropicIncomingRequest{
		Model:     "gpt-4o",
		MaxTokens: 100,
		System:    json.RawMessage(`"you are helpful"`),
		Messages:  []AnthropicIncomingMessage{{Role: "user", Content: json.RawMessage(`"ping"`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := core.HandleChat(chat)
	if err != nil {
		t.Fatal(err)
	}
	out := ToAnthropicResponse(resp)
	if out["id"] != "chatcmpl-9" || out["stop_reason"] != "end_turn" {
		t.Fatalf("bad response: %+v", out)
	}
	content := out["content"].([]map[string]any)
	if content[0]["text"] != "pong" {
		t.Fatalf("bad content: %+v", content)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 4 || usage["output_tokens"] != 3 {
		t.Fatalf("bad usage: %+v", usage)
	}
}

func TestAnthropicToolsAndToolResults(t *testing.T) {
	req := &AnthropicIncomingRequest{
		Model:     "gpt-4o",
		MaxTokens: 100,
		Messages: []AnthropicIncomingMessage{
			{Role: "user", Content: json.RawMessage(`"列出当前目录"`)},
			{Role: "assistant", Content: json.RawMessage(`[
				{"type":"text","text":"我来看看"},
				{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]`)},
			{Role: "user", Content: json.RawMessage(`[
				{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"a.txt"}]},
				{"type":"text","text":"继续"}]`)},
		},
		Tools:      []AnthropicTool{{Name: "Bash", Description: "run a command", InputSchema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"}}}`)}},
		ToolChoice: json.RawMessage(`{"type":"any"}`),
	}
	chat, err := ToChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	// messages: user, assistant(text+tool_calls), tool(result), user(text)
	if len(chat.Messages) != 4 {
		t.Fatalf("want 4 messages, got %d: %+v", len(chat.Messages), chat.Messages)
	}
	asst := chat.Messages[1]
	if asst.Role != "assistant" || asst.Content != "我来看看" || len(asst.ToolCalls) != 1 {
		t.Fatalf("assistant turn not converted: %+v", asst)
	}
	tc := asst.ToolCalls[0]
	if tc.ID != "toolu_1" || tc.Function.Name != "Bash" || tc.Function.Arguments != `{"command":"ls"}` {
		t.Fatalf("tool_use not converted: %+v", tc)
	}
	res := chat.Messages[2]
	if res.Role != "tool" || res.ToolCallID != "toolu_1" || res.Content != "a.txt" {
		t.Fatalf("tool_result not converted: %+v", res)
	}
	// tool results must precede the text of the same turn, otherwise upstream sees text before output
	if chat.Messages[3].Role != "user" || chat.Messages[3].Content != "继续" {
		t.Fatalf("trailing user text lost: %+v", chat.Messages[3])
	}
	// tools translated to the OpenAI function shape
	var tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name       string          `json:"name"`
			Parameters json.RawMessage `json:"parameters"`
		} `json:"function"`
	}
	if err := json.Unmarshal(chat.Tools, &tools); err != nil {
		t.Fatalf("tools not valid JSON: %v (%s)", err, chat.Tools)
	}
	if len(tools) != 1 || tools[0].Type != "function" || tools[0].Function.Name != "Bash" {
		t.Fatalf("bad tools mapping: %s", chat.Tools)
	}
	if !strings.Contains(string(tools[0].Function.Parameters), `"command"`) {
		t.Fatalf("input_schema not mapped to parameters: %s", tools[0].Function.Parameters)
	}
	if string(chat.ToolChoice) != `"required"` {
		t.Fatalf(`tool_choice "any" must become "required", got %s`, chat.ToolChoice)
	}
	// forced tool choice
	if got := anthropicToolChoice(json.RawMessage(`{"type":"tool","name":"Bash"}`)); !strings.Contains(string(got), `"Bash"`) {
		t.Fatalf("forced tool_choice not mapped: %s", got)
	}
	// server-side tools (no name/schema) are skipped, and an empty list yields no tools
	if tl, _ := anthropicTools([]AnthropicTool{{Name: ""}}); tl != nil {
		t.Fatalf("server-side tool should be skipped, got %s", tl)
	}
}

func TestAnthropicResponseCarriesToolUse(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-2",
		Model: "gpt-4o",
		Choices: []core.ChatChoice{{
			Message: core.Message{Role: "assistant", ToolCalls: []core.ToolCall{
				{ID: "call_1", Type: "function", Function: core.ToolCallFunction{Name: "Bash", Arguments: `{"command":"ls"}`}},
			}},
			FinishReason: "tool_calls",
		}},
	}
	out := ToAnthropicResponse(resp)
	if out["stop_reason"] != "tool_use" {
		t.Fatalf("finish_reason tool_calls must map to tool_use, got %v", out["stop_reason"])
	}
	content := out["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "tool_use" || content[0]["name"] != "Bash" {
		t.Fatalf("tool_use block missing: %+v", content)
	}
	if got := content[0]["input"].(json.RawMessage); string(got) != `{"command":"ls"}` {
		t.Fatalf("tool input must be the parsed arguments, got %s", got)
	}
	// providers that say "stop" while returning tool_calls still end in tool_use
	resp.Choices[0].FinishReason = "stop"
	if got := ToAnthropicResponse(resp)["stop_reason"]; got != "tool_use" {
		t.Fatalf("tool_calls with finish_reason stop must still be tool_use, got %v", got)
	}
	// unparsable arguments must not produce invalid JSON for the client
	resp.Choices[0].Message.ToolCalls[0].Function.Arguments = "not-json"
	c := ToAnthropicResponse(resp)["content"].([]map[string]any)
	if got := c[0]["input"].(json.RawMessage); string(got) != `{}` {
		t.Fatalf("invalid arguments should degrade to {}, got %s", got)
	}
}

// The whole point of the bridge: a request carrying tools must reach the OpenAI upstream with the
// tools, and the upstream's tool_calls must come back as Anthropic tool_use blocks.
func TestV1MessagesForwardsToolsUpstream(t *testing.T) {
	var seenTools string
	var seenToolChoice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(body["tools"])
		seenTools = string(b)
		c, _ := json.Marshal(body["tool_choice"])
		seenToolChoice = string(c)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-tools", "model": "gpt-4o",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role": "assistant", "content": "",
					"tool_calls": []map[string]any{{
						"id": "call_9", "type": "function",
						"function": map[string]any{"name": "Bash", "arguments": `{"command":"pwd"}`},
					}},
				},
				"finish_reason": "tool_calls",
			}},
			"usage": map[string]any{"prompt_tokens": 9, "completion_tokens": 4, "total_tokens": 13},
		})
	}))
	defer srv.Close()

	reg, err := core.LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)

	chat, err := ToChatRequest(&AnthropicIncomingRequest{
		Model:     "gpt-4o",
		MaxTokens: 64,
		Messages:  []AnthropicIncomingMessage{{Role: "user", Content: json.RawMessage(`"当前目录?"`)}},
		Tools:     []AnthropicTool{{Name: "Bash", InputSchema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"}}}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := core.HandleChat(chat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seenTools, `"Bash"`) || !strings.Contains(seenTools, `"parameters"`) {
		t.Fatalf("tools did not reach the upstream: %s", seenTools)
	}
	if seenToolChoice != "null" {
		t.Fatalf("no tool_choice should be sent when the client omits it, got %s", seenToolChoice)
	}
	out := ToAnthropicResponse(resp)
	if out["stop_reason"] != "tool_use" {
		t.Fatalf("want tool_use stop_reason, got %v", out["stop_reason"])
	}
	content := out["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "tool_use" || content[0]["id"] != "call_9" {
		t.Fatalf("upstream tool_calls lost: %+v", content)
	}
}

// A reasoning model can spend the whole max_tokens budget thinking and return content:"" plus
// reasoning_content. Returning content:[] makes the client show an empty answer; the thinking is the
// only output there is, so surface it as text (with stop_reason=max_tokens to say it was cut short).
func TestAnthropicReasoningSurfacesWhenBudgetSpentThinking(t *testing.T) {
	resp := &core.ChatResponse{
		ID: "chatcmpl-3", Model: "m",
		Choices: []core.ChatChoice{{
			Message:      core.Message{Role: "assistant", Content: "", ReasoningContent: "先确认一下目录结构"},
			FinishReason: "length",
		}},
	}
	out := ToAnthropicResponse(resp)
	if out["stop_reason"] != "max_tokens" {
		t.Fatalf("want max_tokens, got %v", out["stop_reason"])
	}
	content := out["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "text" || content[0]["text"] != "先确认一下目录结构" {
		t.Fatalf("empty content with reasoning must not yield an empty message: %+v", content)
	}
}

// With a real answer present the thinking stays out of the visible content.
func TestAnthropicReasoningHiddenWhenAnswerPresent(t *testing.T) {
	resp := &core.ChatResponse{
		ID: "chatcmpl-4", Model: "m",
		Choices: []core.ChatChoice{{
			Message:      core.Message{Role: "assistant", Content: "答案", ReasoningContent: "想一下"},
			FinishReason: "stop",
		}},
	}
	content := ToAnthropicResponse(resp)["content"].([]map[string]any)
	if len(content) != 1 || content[0]["text"] != "答案" {
		t.Fatalf("reasoning must not leak into visible content: %+v", content)
	}
	// a tool_use pause is also not a reason to dump the thinking
	resp.Choices[0].Message.Content = ""
	resp.Choices[0].Message.ToolCalls = []core.ToolCall{{ID: "c1", Type: "function", Function: core.ToolCallFunction{Name: "f", Arguments: `{}`}}}
	content = ToAnthropicResponse(resp)["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "tool_use" {
		t.Fatalf("thinking surfaced on a tool turn: %+v", content)
	}
}

// When the client echoes thinking blocks back (extended thinking), the chain goes to the provider as
// reasoning_content instead of being dropped.
func TestAnthropicIncomingThinkingEchoedToUpstream(t *testing.T) {
	req := &AnthropicIncomingRequest{
		Model: "m",
		Messages: []AnthropicIncomingMessage{
			{Role: "user", Content: json.RawMessage(`"继续"`)},
			{Role: "assistant", Content: json.RawMessage(`[
				{"type":"thinking","thinking":"想一下","signature":"sig"},
				{"type":"text","text":"开始"}]`)},
		},
	}
	chat, err := ToChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	asst := chat.Messages[1]
	if asst.Content != "开始" || asst.ReasoningContent != "想一下" {
		t.Fatalf("thinking echo lost: %+v", asst)
	}
	// without the signature an Anthropic upstream rejects the block, so it has to survive the hop
	if asst.ReasoningSignature != "sig" {
		t.Fatalf("thinking signature lost: %+v", asst)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func buildConfig(baseURL string) string {
	return `{"providers":[
	  {"name":"openai-gpt","api_type":"openai","base_url":"` + baseURL + `","timeout_ms":5000,
	   "models":[{"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000}]}
	],"routing":{"preference_order":["openai-gpt"],"fallback_chain":["openai-gpt"]}}`
}
