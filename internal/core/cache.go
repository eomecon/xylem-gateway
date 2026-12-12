package core

import "strings"

// Prompt-cache plumbing for Anthropic-protocol upstreams (P0 of
// docs/design/prompt-caching.md).
//
// The path has two halves: the entry protocol parses whatever cache_control the
// client sent into a CacheIntent (see protocol.ToChatRequest), and the upstream
// serializer turns that intent into the markers this upstream understands. The
// `cache.mode` config value decides how much of the second half happens:
//
//	auto (default)  mirror the client's markers; when the client sent none, send
//	                the single top-level cache_control Anthropic calls automatic
//	                caching (one field covering the prefix, moving with the turn)
//	passthrough     mirror the client's markers and nothing else
//	off             send no cache field at all (byte-identical to the old body)

const (
	CacheModeAuto        = "auto"
	CacheModePassthrough = "passthrough"
	CacheModeOff         = "off"
)

// NormalizeCacheMode folds a configured value onto one of the three modes.
// Empty and unknown values mean auto: it is the documented default, and it is
// the behaviour an install upgraded from an older config expects.
func NormalizeCacheMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case CacheModePassthrough:
		return CacheModePassthrough
	case CacheModeOff:
		return CacheModeOff
	default:
		return CacheModeAuto
	}
}

// anthropicCachePlan is what one request asks the Anthropic serializer to emit.
type anthropicCachePlan struct {
	System      bool  // system becomes a block array whose last block is marked
	Tools       bool  // the last tool definition is marked
	Breakpoints []int // message indices whose content array is marked at its last block
	TopLevel    bool  // send the request-level cache_control instead of block markers
	TTL         string
}

// empty reports whether the plan asks for nothing (the serializer then leaves
// the payload untouched).
func (p anthropicCachePlan) empty() bool {
	return !p.System && !p.Tools && len(p.Breakpoints) == 0 && !p.TopLevel
}

// anthropicCachePlanFor resolves the request's cache intent against the mode the
// gateway stamped on it.
func anthropicCachePlanFor(req *ChatRequest) anthropicCachePlan {
	if req == nil {
		return anthropicCachePlan{}
	}
	mode := NormalizeCacheMode(req.CacheMode)
	if mode == CacheModeOff {
		return anthropicCachePlan{}
	}
	// The client sent no marker of its own: auto fills in the request-level
	// field, passthrough leaves the request exactly as the client wrote it.
	if req.Cache.empty() {
		if mode == CacheModeAuto {
			return anthropicCachePlan{TopLevel: true, TTL: req.CacheTTL}
		}
		return anthropicCachePlan{}
	}
	plan := anthropicCachePlan{
		System:      req.Cache.System,
		Tools:       req.Cache.Tools,
		Breakpoints: req.Cache.Breakpoints,
		// A marker the client set keeps its own ttl; without one the configured
		// ttl applies, which is what makes the breakpoints match the rest.
		TTL: firstNonEmpty(req.Cache.TTL, req.CacheTTL),
	}
	return plan
}

// cacheControlValue builds the cache_control object Anthropic expects.
func cacheControlValue(ttl string) map[string]any {
	v := map[string]any{"type": "ephemeral"}
	if ttl != "" {
		v["ttl"] = ttl
	}
	return v
}

// applyAnthropicCache rewrites an outbound /messages payload so it carries this
// request's cache markers.
//
// srcLast maps every serialized turn (messages[] element) to the index of the
// last internal Message folded into it: breakpoints are expressed against the
// internal history, and consecutive turns of the same role are merged on the way
// out, so the mapping is what keeps "breakpoint at the end of message N" from
// silently landing on the wrong turn.
func applyAnthropicCache(payload map[string]any, req *ChatRequest, srcLast []int) {
	plan := anthropicCachePlanFor(req)
	if plan.empty() {
		return
	}
	if plan.TopLevel {
		payload["cache_control"] = cacheControlValue(plan.TTL)
		return
	}
	if plan.System {
		if sys, ok := payload["system"].(string); ok && sys != "" {
			payload["system"] = []map[string]any{{
				"type":          "text",
				"text":          sys,
				"cache_control": cacheControlValue(plan.TTL),
			}}
		}
	}
	if plan.Tools {
		if tools, ok := payload["tools"].([]map[string]any); ok && len(tools) > 0 {
			tools[len(tools)-1]["cache_control"] = cacheControlValue(plan.TTL)
		}
	}
	if len(plan.Breakpoints) == 0 {
		return
	}
	msgs, ok := payload["messages"].([]map[string]any)
	if !ok {
		return
	}
	breaks := make(map[int]bool, len(plan.Breakpoints))
	for _, i := range plan.Breakpoints {
		breaks[i] = true
	}
	for i := range msgs {
		if i >= len(srcLast) || !breaks[srcLast[i]] {
			continue
		}
		// Marking the last block is what "a breakpoint at the end of this turn"
		// means on the wire; the reordering that put tool_result blocks first
		// already happened, so the marker lands on the real last block.
		if blocks, ok := msgs[i]["content"].([]map[string]any); ok && len(blocks) > 0 {
			blocks[len(blocks)-1]["cache_control"] = cacheControlValue(plan.TTL)
		}
	}
}

// stampCachePolicy copies the resolved `cache` section onto the request, so every
// provider client sees the same policy without a registry lookup of its own. Called
// by both dispatch paths (one-shot and streamed), before any provider is tried.
func (r *ModelRegistry) stampCachePolicy(req *ChatRequest) {
	if req == nil || r == nil {
		return
	}
	if req.CacheMode == "" {
		req.CacheMode = NormalizeCacheMode(r.Cache.Mode)
	}
	if req.CacheTTL == "" {
		req.CacheTTL = r.Cache.TTL
	}
}

// firstNonEmpty returns the first non-empty string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
