package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/eomecon/xylem/internal/core"
	"github.com/eomecon/xylem/internal/protocol"
)

// The streaming entries.
//
// A streamed request runs in two phases: the upstream is asked for SSE and
// every chunk it produces is re-framed for the client and flushed right
// away. The one-shot path is still there as a fallback: an upstream that
// does not stream (or that answers a stream request with a plain body) is
// called the old way and the result is replayed as chunks.
//
// The stream object is created lazily, on the first chunk, and that is what
// makes the reroute rule expressible: SSE headers commit a 200 status, so a
// request that has written nothing yet can still be answered with the last
// upstream's real status and body instead of an empty 200 stream. Once a
// chunk has been handed over, no reroute may happen — the client already has
// part of the answer and replaying it would duplicate text.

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
	// Loop breaker: check before any streaming. If tripped, replay the
	// synthetic response via streamFallback so the client gets valid SSE.
	if result, synth := core.JudgeBreaker(req); result.Tripped {
		req.Breaker = result.Reason
		if _, ok := w.(http.Flusher); ok {
			stream, _ := protocol.NewChatStream(w, req.Model)
			if stream != nil {
				streamFallback(w, req, synth, stream.Write, func(f string) { stream.Finish(f) })
				core.RecordStreamRequest(req, &core.StreamResult{
					Model: synth.Model,
					Usage: &synth.Usage,
				}, nil, 0)
				return
			}
		}
		writeJSON(w, 200, synth)
		core.RecordStreamRequest(req, &core.StreamResult{
			Model: synth.Model,
			Usage: &synth.Usage,
		}, nil, 0)
		return
	}

	// Without a flusher there is no real stream to write: answer in one
	// shot instead of composing frames nobody can flush.
	if _, ok := w.(http.Flusher); !ok {
		resp, err := core.HandleChat(req)
		if err != nil {
			writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
			return
		}
		writeJSON(w, 200, resp)
		return
	}

	var stream *protocol.ChatStream
	ensure := func() *protocol.ChatStream {
		if stream == nil {
			stream, _ = protocol.NewChatStream(w, req.Model)
		}
		return stream
	}

	start := time.Now()
	res, err := core.StreamChat(req, func(c core.Chunk) error {
		return ensure().Write(c)
	})
	if err != nil {
		// The upstream cannot stream: fetch the whole answer and replay it.
		if errors.Is(err, core.ErrNotStreamable) {
			if stream != nil {
				// Chunks already reached the client. Replaying the whole
				// answer now would show up as "partial answer + the full
				// one" — two answers — so this branch may only close the
				// stream, never replay.
				stream.Finish("error")
				core.RecordStreamRequest(req, res, err, time.Since(start))
				return
			}
			// Nothing reached the client, so the one-shot answer is safe to
			// replay frame by frame. Note this is a re-route, not a replay
			// of the failed attempt: HandleChat selects again, which may
			// pick a different model than the stream attempt did.
			resp, herr := core.HandleChat(req)
			if herr != nil {
				writeJSON(w, core.ErrStatus(herr), core.ErrorResponse(herr))
				core.RecordStreamRequest(req, nil, herr, time.Since(start))
				return
			}
			streamFallback(w, req, resp, ensure().Write, func(f string) { ensure().Finish(f) })
			core.RecordStreamRequest(req, &core.StreamResult{
				Model: resp.Model,
				Usage: &resp.Usage,
			}, nil, time.Since(start))
			return
		}
		if stream == nil {
			// Nothing reached the client: hand it the last upstream's own
			// status and body. Every exhausted candidate already produced a
			// 429/5xx; an empty 200 stream would hide which one it was.
			writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
			core.RecordStreamRequest(req, res, err, time.Since(start))
			return
		}
		// A real failure mid-answer: end the stream cleanly so the client is
		// not left waiting, and record the error.
		stream.Finish("error")
		core.RecordStreamRequest(req, res, err, time.Since(start))
		return
	}
	core.RecordStreamRequest(req, res, nil, time.Since(start))
	ensure().Finish(streamFinish(res))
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
	// Loop breaker: check before any streaming. If tripped, replay the
	// synthetic response via streamFallback so the client gets valid SSE.
	if result, synth := core.JudgeBreaker(req); result.Tripped {
		req.Breaker = result.Reason
		if _, ok := w.(http.Flusher); ok {
			stream, _ := protocol.NewAnthropicStream(w, model)
			if stream != nil {
				streamFallback(w, req, synth, stream.Write, func(f string) { stream.Finish(f, &synth.Usage) })
				core.RecordStreamRequest(req, &core.StreamResult{
					Model: synth.Model,
					Usage: &synth.Usage,
				}, nil, 0)
				return
			}
		}
		writeJSON(w, 200, protocol.ToAnthropicResponse(synth))
		core.RecordStreamRequest(req, &core.StreamResult{
			Model: synth.Model,
			Usage: &synth.Usage,
		}, nil, 0)
		return
	}

	if _, ok := w.(http.Flusher); !ok {
		resp, err := core.HandleChat(req)
		if err != nil {
			writeJSON(w, core.ErrStatus(err), protocol.AnthropicError(err))
			return
		}
		writeJSON(w, 200, protocol.ToAnthropicResponse(resp))
		return
	}

	var stream *protocol.AnthropicStream
	ensure := func() *protocol.AnthropicStream {
		if stream == nil {
			stream, _ = protocol.NewAnthropicStream(w, model)
		}
		return stream
	}

	start := time.Now()
	res, err := core.StreamChat(req, func(c core.Chunk) error {
		return ensure().Write(c)
	})
	if err != nil {
		if errors.Is(err, core.ErrNotStreamable) {
			if stream != nil {
				// Chunks already reached the client: replaying the whole
				// answer would duplicate the text it already rendered, so
				// only close the stream here.
				stream.Finish("error", nil)
				core.RecordStreamRequest(req, res, err, time.Since(start))
				return
			}
			// Nothing reached the client, so the one-shot answer is safe to
			// replay frame by frame. This is a re-route, not a replay of the
			// failed attempt: HandleChat selects again, which may pick a
			// different model than the stream attempt did.
			resp, herr := core.HandleChat(req)
			if herr != nil {
				writeJSON(w, core.ErrStatus(herr), protocol.AnthropicError(herr))
				core.RecordStreamRequest(req, nil, herr, time.Since(start))
				return
			}
			streamFallback(w, req, resp, ensure().Write, func(f string) { ensure().Finish(f, &resp.Usage) })
			core.RecordStreamRequest(req, &core.StreamResult{
				Model: resp.Model,
				Usage: &resp.Usage,
			}, nil, time.Since(start))
			return
		}
		if stream == nil {
			writeJSON(w, core.ErrStatus(err), protocol.AnthropicError(err))
			core.RecordStreamRequest(req, res, err, time.Since(start))
			return
		}
		stream.Finish("error", nil)
		core.RecordStreamRequest(req, res, err, time.Since(start))
		return
	}
	core.RecordStreamRequest(req, res, nil, time.Since(start))
	ensure().Finish(protocol.AnthropicStopReason(streamFinish(res)), res.Usage)
}
