package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/protocol"
)

// The streaming entries.
//
// A streamed request runs in two phases: the upstream is asked for SSE and
// every chunk it produces is re-framed for the client and flushed right
// away. The one-shot path is still there as a fallback: an upstream that
// does not stream (or that answers a stream request with a plain body) is
// called the old way and the result is replayed as chunks.

// streamFallback replays a completed answer as a stream.
//
// It is the path for an upstream without streaming support, and for a
// provider that ignores stream=true and answers with a normal body. The
// client sees a well-formed stream either way — only the latency is the old
// one.
func streamFallback(w http.ResponseWriter, req *core.ChatRequest, resp *core.ChatResponse, write func(core.Chunk) error, finish func(string)) {
	if resp == nil {
		writeJSON(w, 500, core.ErrorResponse(errors.New("upstream returned no answer")))
		return
	}
	for _, ch := range resp.Choices {
		c := core.Chunk{Content: ch.Message.Content, FinishReason: ch.FinishReason}
		if err := write(c); err != nil {
			return
		}
	}
	finish(respFinishReason(resp))
}

// respFinishReason reports the finish reason of a completed answer.
func respFinishReason(resp *core.ChatResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return "stop"
	}
	if fr := resp.Choices[0].FinishReason; fr != "" {
		return fr
	}
	return "stop"
}

// StreamChatCompletions serves POST /v1/chat/completions with stream=true.
//
// The upstream is asked for SSE; each chunk becomes a chat.completion.chunk
// frame. When the upstream cannot stream, the answer is fetched in one shot
// and replayed, so the client always gets a valid stream.
func StreamChatCompletions(w http.ResponseWriter, req *core.ChatRequest) {
	// The SSE headers have to be written before the first chunk. If the
	// writer cannot flush, fall back to a plain JSON answer instead of
	// writing frames nobody can flush.
	stream, ok := protocol.NewChatStream(w, req.Model)
	if !ok {
		resp, err := core.HandleChat(req)
		if err != nil {
			writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
			return
		}
		writeJSON(w, 200, resp)
		return
	}

	start := time.Now()
	res, err := core.StreamChat(req, func(c core.Chunk) error {
		return stream.Write(c)
	})
	if err != nil {
		// The upstream cannot stream: fetch the whole answer and replay it.
		if errors.Is(err, core.ErrNotStreamable) {
			resp, herr := core.HandleChat(req)
			if herr != nil {
				stream.Finish("stop")
				core.RecordStreamRequest(req, nil, herr, time.Since(start))
				return
			}
			streamFallback(w, req, resp, stream.Write, func(f string) { stream.Finish(f) })
			core.RecordStreamRequest(req, &core.StreamResult{
				Model: resp.Model,
				Usage: &resp.Usage,
			}, nil, time.Since(start))
			return
		}
		// A real failure: end the stream cleanly so the client is not left
		// waiting, and record the error.
		stream.Finish("error")
		core.RecordStreamRequest(req, res, err, time.Since(start))
		return
	}
	core.RecordStreamRequest(req, res, nil, time.Since(start))
	stream.Finish(streamFinish(res))
}

// streamFinish reports the finish reason of a streamed answer.
func streamFinish(res *core.StreamResult) string {
	if res == nil || res.FinishReason == "" {
		return "stop"
	}
	return res.FinishReason
}

// StreamMessages serves POST /v1/messages with stream=true.
//
// Claude Code asks for a stream; answering with one body is accepted by it
// but wastes the whole point of streaming: the client would show nothing
// until the answer is complete.
func StreamMessages(w http.ResponseWriter, req *core.ChatRequest, model string) {
	stream, ok := protocol.NewAnthropicStream(w, model)
	if !ok {
		resp, err := core.HandleChat(req)
		if err != nil {
			writeJSON(w, core.ErrStatus(err), protocol.AnthropicError(err))
			return
		}
		writeJSON(w, 200, protocol.ToAnthropicResponse(resp))
		return
	}

	start := time.Now()
	res, err := core.StreamChat(req, func(c core.Chunk) error {
		return stream.Write(c)
	})
	if err != nil {
		if errors.Is(err, core.ErrNotStreamable) {
			resp, herr := core.HandleChat(req)
			if herr != nil {
				stream.Finish("error", nil)
				core.RecordStreamRequest(req, nil, herr, time.Since(start))
				return
			}
			streamFallback(w, req, resp, stream.Write, func(f string) { stream.Finish(f, &resp.Usage) })
			core.RecordStreamRequest(req, &core.StreamResult{
				Model: resp.Model,
				Usage: &resp.Usage,
			}, nil, time.Since(start))
			return
		}
		stream.Finish("error", nil)
		core.RecordStreamRequest(req, res, err, time.Since(start))
		return
	}
	core.RecordStreamRequest(req, res, nil, time.Since(start))
	stream.Finish(protocol.AnthropicStopReason(streamFinish(res)), res.Usage)
}
