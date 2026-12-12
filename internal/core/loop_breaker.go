package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Loop breaker: detects when a coding agent is stuck in a loop of identical
// tool calls and intercepts with a synthetic response that tells the model
// to change approach.
//
// The breaker is stateless per request: it keeps an in-memory map of session
// states, keyed by session identity (header or feature hash). Each request
// computes a "round signature" from its tool calls; if the same signature
// appears `threshold` times in a row, the request is intercepted.

// breakerPrompt is the synthetic assistant message injected when the breaker
// trips. It is bilingual (model reads English more reliably; users may read
// either). The last line is essential: without it the model thinks it said
// this itself and may continue from it.
const breakerPrompt = `[XYLEM_LOOP_BREAKER] Repeated identical tool call detected (4 rounds in a row) / 检测到连续 4 轮相同的工具调用。

Stop repeating this action. Do this instead:
1. Say what you are trying to achieve and what is blocking you.
2. Choose a different approach, or ask the user to intervene.
3. Do not retry the same tool call with the same arguments.

This message was produced by the gateway, not by the model.`

// sessionState tracks one session's loop-breaker state.
type sessionState struct {
	mu        sync.Mutex
	lastHash  string    // previous round's tool-call signature
	sameCount int       // consecutive rounds with the same signature
	tripped   bool      // currently in breaker state
	trippedAt time.Time // when the breaker tripped
	lastSeen  time.Time // for idle cleanup
}

// breakerConfig holds the loop breaker configuration.
type breakerConfig struct {
	Enabled   bool          `json:"enabled"`
	Threshold int           `json:"threshold"`
	Cooldown  time.Duration `json:"cooldown"`
	Idle      time.Duration `json:"idle"`
}

// defaultBreakerConfig returns the default configuration.
func defaultBreakerConfig() breakerConfig {
	return breakerConfig{
		Enabled:   true,
		Threshold: 4,
		Cooldown:  90 * time.Second,
		Idle:      10 * time.Minute,
	}
}

// breaker is the package-level loop breaker instance.
var breaker = newLoopBreaker()

// loopBreaker holds the session state map and configuration.
type loopBreaker struct {
	mu       sync.Mutex
	sessions map[string]*sessionState
	cfg      breakerConfig
}

func newLoopBreaker() *loopBreaker {
	lb := &loopBreaker{
		sessions: make(map[string]*sessionState),
		cfg:      defaultBreakerConfig(),
	}
	go lb.cleanupLoop()
	return lb
}

// cleanupLoop periodically removes idle sessions.
func (lb *loopBreaker) cleanupLoop() {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		lb.cleanup()
	}
}

// cleanup removes sessions that have been idle longer than the configured threshold.
func (lb *loopBreaker) cleanup() {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	idle := lb.cfg.Idle
	if idle <= 0 {
		idle = 10 * time.Minute
	}
	cutoff := time.Now().Add(-idle)
	for k, s := range lb.sessions {
		s.mu.Lock()
		if s.lastSeen.Before(cutoff) {
			delete(lb.sessions, k)
		}
		s.mu.Unlock()
	}
}

// JudgeResult is the outcome of a breaker judgment.
type JudgeResult struct {
	// Tripped is true if the breaker intercepted this request.
	Tripped bool
	// Reason is the breaker rule that fired (e.g. "loop").
	Reason string
}

// Judge evaluates whether a request should be intercepted by the loop breaker.
// It extracts the session key, computes the round signature, and updates state.
// If the breaker is tripped, it returns a synthetic ChatResponse.
func (lb *loopBreaker) Judge(req *ChatRequest) (JudgeResult, *ChatResponse) {
	if !lb.cfg.Enabled {
		return JudgeResult{}, nil
	}
	if req.BreakerOff {
		return JudgeResult{}, nil
	}

	// Extract tool calls from the last assistant message.
	calls := extractToolCalls(req.Messages)
	if len(calls) == 0 {
		// No tool calls: this is a plain conversation turn. Reset the session
		// counter so that repeated identical questions are not intercepted.
		key := sessionKey(req)
		if key != "" {
			lb.resetSession(key)
		}
		return JudgeResult{}, nil
	}

	key := sessionKey(req)
	if key == "" {
		// Cannot identify the session: do not judge (design doc: "宁可不熔断，不能误杀").
		return JudgeResult{}, nil
	}

	hash := roundHash(calls)
	state := lb.getOrCreate(key)

	state.mu.Lock()
	defer state.mu.Unlock()
	state.lastSeen = time.Now()

	threshold := lb.cfg.Threshold
	if threshold <= 0 {
		threshold = 4
	}
	cooldown := lb.cfg.Cooldown
	if cooldown <= 0 {
		cooldown = 90 * time.Second
	}

	// Check if we are in cooldown (already tripped).
	if state.tripped {
		if time.Since(state.trippedAt) < cooldown {
			// Still in cooldown: intercept again.
			return JudgeResult{Tripped: true, Reason: "loop"}, syntheticResponse()
		}
		// Cooldown expired: allow one request through (reset tripped).
		state.tripped = false
	}

	if hash == state.lastHash {
		state.sameCount++
	} else {
		state.lastHash = hash
		state.sameCount = 1
	}

	if state.sameCount >= threshold {
		state.tripped = true
		state.trippedAt = time.Now()
		state.sameCount = 0 // reset so next round after cooldown starts fresh
		return JudgeResult{Tripped: true, Reason: "loop"}, syntheticResponse()
	}

	return JudgeResult{}, nil
}

// resetSession clears the counter for a session (called on non-tool turns).
func (lb *loopBreaker) resetSession(key string) {
	state := lb.getOrCreate(key)
	state.mu.Lock()
	state.lastHash = ""
	state.sameCount = 0
	state.tripped = false
	state.lastSeen = time.Now()
	state.mu.Unlock()
}

// getOrCreate returns the session state for a key, creating it if needed.
func (lb *loopBreaker) getOrCreate(key string) *sessionState {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	s, ok := lb.sessions[key]
	if !ok {
		s = &sessionState{lastSeen: time.Now()}
		lb.sessions[key] = s
	}
	return s
}

// sessionKey derives a session identity from the request using the three-level
// fallback described in the design doc:
// 1. Explicit session header (X-Session-ID / x-opencode-session / X-Conversation-ID)
// 2. Feature hash: client + tools hash + first user message prefix hash
// 3. Empty (cannot identify → do not judge)
func sessionKey(req *ChatRequest) string {
	// Level 1: explicit session headers.
	for _, h := range []string{"X-Session-Id", "X-Opencode-Session", "X-Conversation-Id",
		"X-Session-ID", "X-Claude-Code-Session-Id", "X-Claude-Session-Id"} {
		if v := req.Headers[h]; v != "" {
			return "h:" + v
		}
	}
	// Also check the SessionKey field if set directly.
	if req.SessionKey != "" {
		return "s:" + req.SessionKey
	}

	// Level 2: feature hash.
	client := req.Client
	if client == "" {
		return "" // no client info → cannot build feature hash
	}
	toolsHash := ""
	if len(req.Tools) > 0 {
		sum := sha256.Sum256(req.Tools)
		toolsHash = fmt.Sprintf("%x", sum[:8])
	}
	firstUser := firstUserPrefix(req.Messages, 200)
	if firstUser == "" {
		return "" // no user message → cannot build feature hash
	}
	userSum := sha256.Sum256([]byte(firstUser))
	userHash := fmt.Sprintf("%x", userSum[:8])
	return fmt.Sprintf("f:%s:%s:%s", client, toolsHash, userHash)
}

// firstUserPrefix returns the first N characters of the first user message.
func firstUserPrefix(msgs []Message, n int) string {
	for _, m := range msgs {
		if m.Role == "user" && m.Content != "" {
			if len(m.Content) > n {
				return m.Content[:n]
			}
			return m.Content
		}
	}
	return ""
}

// extractToolCalls returns the tool calls from the last assistant message.
func extractToolCalls(msgs []Message) []ToolCall {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && len(msgs[i].ToolCalls) > 0 {
			return msgs[i].ToolCalls
		}
	}
	return nil
}

// roundHash computes a normalized signature for a set of tool calls.
// The same batch of calls with different argument key ordering or different
// call ordering produces the same hash.
func roundHash(calls []ToolCall) string {
	parts := make([]string, 0, len(calls))
	for _, c := range calls {
		parts = append(parts, c.Function.Name+"|"+normalizeJSON(c.Function.Arguments))
	}
	sort.Strings(parts)
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:16]
}

// normalizeJSON sorts object keys recursively and re-serializes, so that
// {"b":1,"a":2} and {"a":2,"b":1} produce the same string.
func normalizeJSON(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		// Not valid JSON: return as-is (the raw string is still a stable signature).
		return s
	}
	b, err := json.Marshal(sortKeys(v))
	if err != nil {
		return s
	}
	return string(b)
}

// sortKeys recursively sorts map keys.
func sortKeys(v any) any {
	switch val := v.(type) {
	case map[string]any:
		sorted := make(map[string]any, len(val))
		for k, v2 := range val {
			sorted[k] = sortKeys(v2)
		}
		return sorted
	case []any:
		out := make([]any, len(val))
		for i, v2 := range val {
			out[i] = sortKeys(v2)
		}
		return out
	default:
		return v
	}
}

// syntheticResponse builds the HTTP 200 response the breaker returns.
func syntheticResponse() *ChatResponse {
	return &ChatResponse{
		ID:    "breaker-loop",
		Model: "xylem-breaker",
		Choices: []ChatChoice{{
			Index: 0,
			Message: Message{
				Role:    "assistant",
				Content: breakerPrompt,
			},
			FinishReason: "stop",
		}},
		Usage: Usage{},
	}
}

// BreakerTripped returns a synthetic ChatResponse for a tripped breaker.
// Exported for use by the streaming path.
func BreakerTripped() *ChatResponse {
	return syntheticResponse()
}

// JudgeBreaker is the package-level entry point for the breaker judgment.
func JudgeBreaker(req *ChatRequest) (JudgeResult, *ChatResponse) {
	return breaker.Judge(req)
}

// ResetBreaker clears all session state (for testing).
func ResetBreaker() {
	breaker.mu.Lock()
	breaker.sessions = make(map[string]*sessionState)
	breaker.mu.Unlock()
}

// SetBreakerConfig updates the breaker configuration (for testing or future config integration).
func SetBreakerConfig(cfg breakerConfig) {
	breaker.mu.Lock()
	breaker.cfg = cfg
	breaker.mu.Unlock()
}
