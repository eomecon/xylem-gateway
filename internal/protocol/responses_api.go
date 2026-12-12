package protocol

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/eomecon/xylem/internal/core"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------- OpenAI Responses API (used by Codex CLI) -> core.Chat Completions bridge ----------

type ResponsesRequest struct {
	Model              string          `json:"model"`
	Instructions       string          `json:"instructions"`
	Input              json.RawMessage `json:"input"`
	Tools              []ResponseTool  `json:"tools"`
	ToolChoice         json.RawMessage `json:"tool_choice"`
	Stream             bool            `json:"stream"`
	MaxOutputTokens    int             `json:"max_output_tokens"`
	Temperature        float64         `json:"temperature"`
	Store              bool            `json:"store"`
	Text               json.RawMessage `json:"text"`
	Reasoning          json.RawMessage `json:"reasoning"`
	Include            []string        `json:"include"`
	ParallelToolCalls  *bool           `json:"parallel_tool_calls"`
	PreviousResponseID string          `json:"previous_response_id"`
	Metadata           map[string]any  `json:"metadata"`
}

type ResponseTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict"`
}

type responseInputItem struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Output    json.RawMessage `json:"output"`
	ID        string          `json:"id"`
	Summary   json.RawMessage `json:"summary"`
}

// textOf extracts Responses content: a string, or [{type:"input_text"/"output_text", text:"..."}].
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

// responsesToChatRequest converts a Responses request into an internal core.Chat request (keeping tools / tool-call history).
func responsesToChatRequest(req *ResponsesRequest) (*core.ChatRequest, error) {
	out := &core.ChatRequest{
		Model:       req.Model,
		MaxTokens:   req.MaxOutputTokens,
		Temperature: req.Temperature,
		Source:      "responses",
	}
	if strings.TrimSpace(req.Instructions) != "" {
		out.Messages = append(out.Messages, core.Message{Role: "system", Content: req.Instructions})
	}

	raw := strings.TrimSpace(string(req.Input))
	if raw == "" {
		return nil, &core.BadRequestError{Message: "input is required"}
	}
	if strings.HasPrefix(raw, "\"") { // input is a plain string
		var s string
		if err := json.Unmarshal(req.Input, &s); err != nil {
			return nil, &core.BadRequestError{Message: "invalid input: " + err.Error()}
		}
		out.Messages = append(out.Messages, core.Message{Role: "user", Content: s})
	} else {
		var items []responseInputItem
		if err := json.Unmarshal(req.Input, &items); err != nil {
			return nil, &core.BadRequestError{Message: "invalid input: " + err.Error()}
		}
		for _, it := range items {
			switch it.Type {
			case "message", "":
				role := it.Role
				if role == "" {
					role = "user"
				}
				// the Responses developer role maps to system in core.Chat
				if role == "developer" {
					role = "system"
				}
				out.Messages = append(out.Messages, core.Message{Role: role, Content: textOf(it.Content)})
			case "function_call":
				tc := core.ToolCall{
					ID:   it.CallID,
					Type: "function",
					Function: core.ToolCallFunction{
						Name:      it.Name,
						Arguments: it.Arguments,
					},
				}
				if tc.ID == "" {
					tc.ID = "call_" + randHex(8)
				}
				// merge consecutive tool calls into the same assistant message
				if n := len(out.Messages); n > 0 && out.Messages[n-1].Role == "assistant" {
					out.Messages[n-1].ToolCalls = append(out.Messages[n-1].ToolCalls, tc)
				} else {
					out.Messages = append(out.Messages, core.Message{Role: "assistant", ToolCalls: []core.ToolCall{tc}})
				}
			case "function_call_output":
				out.Messages = append(out.Messages, core.Message{
					Role:       "tool",
					ToolCallID: it.CallID,
					Content:    textOf(it.Output),
				})
			default:
				// reasoning / item_reference etc.: ignore
			}
		}
	}
	if len(out.Messages) == 0 {
		return nil, &core.BadRequestError{Message: "input has no messages"}
	}

	if len(req.Tools) > 0 {
		chatTools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			if t.Type != "" && t.Type != "function" {
				continue // built-in tools such as web_search / file_search are not supported yet
			}
			fn := map[string]any{"name": t.Name}
			if t.Description != "" {
				fn["description"] = t.Description
			}
			if len(t.Parameters) > 0 {
				fn["parameters"] = json.RawMessage(t.Parameters)
			} else {
				fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			if t.Strict != nil {
				fn["strict"] = *t.Strict
			}
			chatTools = append(chatTools, map[string]any{"type": "function", "function": fn})
		}
		if len(chatTools) > 0 {
			b, err := json.Marshal(chatTools)
			if err != nil {
				return nil, err
			}
			out.Tools = b
		}
	}
	if len(req.ToolChoice) > 0 && string(req.ToolChoice) != "null" {
		out.ToolChoice = req.ToolChoice
	}
	return out, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprint(time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// buildResponseObject builds the Responses API response object.
func buildResponseObject(resp *core.ChatResponse, model string, status string) map[string]any {
	id := resp.ID
	if id == "" {
		id = "resp_" + randHex(10)
	} else if !strings.HasPrefix(id, "resp_") {
		id = "resp_" + id
	}
	output := []map[string]any{}
	var text string
	var toolCalls []core.ToolCall
	if len(resp.Choices) > 0 {
		text = resp.Choices[0].Message.Content
		toolCalls = resp.Choices[0].Message.ToolCalls
	}
	if text != "" {
		output = append(output, map[string]any{
			"type":   "message",
			"id":     "msg_" + randHex(10),
			"status": "completed",
			"role":   "assistant",
			"content": []map[string]any{
				{"type": "output_text", "text": text, "annotations": []any{}},
			},
		})
	}
	for _, tc := range toolCalls {
		callID := tc.ID
		if callID == "" {
			callID = "call_" + randHex(8)
		}
		output = append(output, map[string]any{
			"type":      "function_call",
			"id":        "fc_" + randHex(10),
			"call_id":   callID,
			"name":      tc.Function.Name,
			"arguments": tc.Function.Arguments,
			"status":    "completed",
		})
	}
	mdl := resp.Model
	if mdl == "" {
		mdl = model
	}
	return map[string]any{
		"id":         id,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     status,
		"model":      mdl,
		"output":     output,
		"usage": map[string]any{
			"input_tokens":  resp.Usage.PromptTokens,
			"output_tokens": resp.Usage.CompletionTokens,
			"total_tokens":  resp.Usage.PromptTokens + resp.Usage.CompletionTokens,
			"input_tokens_details": map[string]any{
				"cached_tokens": resp.Usage.CachedTokens,
			},
		},
		"parallel_tool_calls": true,
		"tool_choice":         "auto",
		"tools":               []any{},
	}
}

func chunkString(s string, n int) []string {
	if s == "" {
		return nil
	}
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	return append(out, s)
}

// HandleResponses is the POST /v1/responses entry point (Codex CLI uses the Responses API).
func HandleResponses(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"message":"read body failed"}}`))
		return
	}
	req := &ResponsesRequest{}
	if err := json.Unmarshal(body, req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		b, _ := json.Marshal(core.ErrorBody("bad_request", "invalid json: "+err.Error()))
		w.Write(b)
		return
	}
	chatReq, err := responsesToChatRequest(req)
	if err != nil {
		code := core.ErrStatus(err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		b, _ := json.Marshal(core.ErrorBody("bad_request", err.Error()))
		w.Write(b)
		return
	}
	chatReq.Headers = core.ExtractAuthHeaders(r)
	client, _ := core.DetectClient(r)
	chatReq.Client = client

	if req.Stream {
		handleResponsesStream(w, chatReq, req.Model)
		return
	}

	start := time.Now()
	resp, err := core.HandleChatInner(chatReq)
	core.RecordRequest(chatReq, resp, err, time.Since(start))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(core.ErrStatus(err))
		b, _ := json.Marshal(core.ErrorBody("gateway_error", err.Error()))
		w.Write(b)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	b, _ := json.Marshal(buildResponseObject(resp, req.Model, "completed"))
	w.Write(b)
}

// handleResponsesStream answers a streaming Responses request.
//
// The upstream is asked for SSE and every chunk becomes the matching
// Responses event. An upstream that cannot stream is fetched in one shot and
// the answer is replayed as events, so Codex always gets a well-formed
// stream.
func handleResponsesStream(w http.ResponseWriter, chatReq *core.ChatRequest, model string) {
	if _, ok := w.(http.Flusher); !ok {
		resp, err := core.HandleChatInner(chatReq)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(core.ErrStatus(err))
			b, _ := json.Marshal(core.ErrorBody("gateway_error", err.Error()))
			w.Write(b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		b, _ := json.Marshal(buildResponseObject(resp, model, "completed"))
		w.Write(b)
		return
	}

	start := time.Now()
	// The stream is created on the first chunk, not here: SSE headers commit a 200, and a request
	// that has written nothing yet must still be able to answer with the last upstream's real
	// status when every candidate failed (see the one-shot entries).
	var stream *ResponsesStream
	ensure := func() *ResponsesStream {
		if stream == nil {
			stream, _ = NewResponsesStream(w, model)
		}
		return stream
	}
	res, err := core.StreamChat(chatReq, func(c core.Chunk) error {
		return ensure().Write(c)
	})
	if err != nil {
		if errors.Is(err, core.ErrNotStreamable) {
			if stream != nil {
				// Events already reached the client: replaying the whole
				// answer would render as a second answer, so only close the
				// response here.
				stream.Finish("failed", nil)
				core.RecordStreamRequest(chatReq, res, err, time.Since(start))
				return
			}
			// Nothing reached the client, so the one-shot answer is safe to
			// replay event by event. This is a re-route, not a replay of the
			// failed attempt: HandleChatInner selects again, which may pick a
			// different model than the stream attempt did.
			resp, herr := core.HandleChatInner(chatReq)
			if herr != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(core.ErrStatus(herr))
				b, _ := json.Marshal(core.ErrorBody("gateway_error", herr.Error()))
				w.Write(b)
				core.RecordStreamRequest(chatReq, nil, herr, time.Since(start))
				return
			}
			usage := resp.Usage
			for _, ch := range resp.Choices {
				if err := ensure().Write(core.Chunk{Content: ch.Message.Content}); err != nil {
					return
				}
			}
			ensure().Finish(respFinishReason(resp), &usage)
			core.RecordStreamRequest(chatReq, &core.StreamResult{
				Model: resp.Model,
				Usage: &usage,
			}, nil, time.Since(start))
			return
		}
		if stream == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(core.ErrStatus(err))
			b, _ := json.Marshal(core.ErrorBody("gateway_error", err.Error()))
			w.Write(b)
			core.RecordStreamRequest(chatReq, res, err, time.Since(start))
			return
		}
		stream.Finish("failed", nil)
		core.RecordStreamRequest(chatReq, res, err, time.Since(start))
		return
	}
	core.RecordStreamRequest(chatReq, res, nil, time.Since(start))
	ensure().Finish(resFinishReason(res), res.Usage)
}

// resFinishReason reports the finish reason of a streamed answer.
func resFinishReason(res *core.StreamResult) string {
	if res == nil || res.FinishReason == "" {
		return "completed"
	}
	return res.FinishReason
}

// respFinishReason reports the finish reason of a completed answer.
func respFinishReason(resp *core.ChatResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return "completed"
	}
	if fr := resp.Choices[0].FinishReason; fr != "" {
		return fr
	}
	return "completed"
}
