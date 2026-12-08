// Command streamprobe measures when the first and the last SSE frame of a
// stream arrive.
//
// It exists because curl cannot answer the question the streaming tests ask:
// time_starttransfer measures the response *headers*, and an SSE server
// sends those immediately, long before the first token. The only way to know
// when the first frame really arrived is to read the stream and timestamp
// each line as it comes.
//
// Usage:
//
//	streamprobe <url> [curl-style headers and body...]
//
// It prints:
//
//	first_ms=<n> total_ms=<n> frames=<n>
//
// The headers and the body are passed the same way curl takes them, so the
// test can use the same request for the measurement and for the assertions.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: streamprobe <url> [-H header]... [-d body]")
		os.Exit(2)
	}
	url := os.Args[1]
	var headers []string
	body := ""
	for i := 2; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "-H":
			i++
			if i < len(os.Args) {
				headers = append(headers, os.Args[i])
			}
		case "-d":
			i++
			if i < len(os.Args) {
				body = os.Args[i]
			}
		default:
			// Unknown flags are ignored on purpose: the caller may pass
			// curl options this probe does not need.
		}
	}

	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, "streamprobe:", err)
		os.Exit(1)
	}
	for _, h := range headers {
		if k, v, ok := strings.Cut(h, ":"); ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	req.Header.Set("Accept", "text/event-stream")

	// The clock starts before the request goes out. An SSE server sends its
	// headers immediately, so measuring from after Do() would report a first
	// frame of zero and hide the upstream's delay entirely.
	start := time.Now()

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "streamprobe:", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	first := time.Duration(0)
	frames := 0
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		frames++
		// The first frame is often a preamble — the OpenAI role frame, for
		// instance — which the gateway sends before it has heard anything
		// from the upstream. What matters for the first-token latency is the
		// first frame that carries content, so that is what gets timed.
		if first == 0 && carriesContent(line) {
			first = time.Since(start)
		}
	}
	total := time.Since(start)

	fmt.Printf("first_ms=%d total_ms=%d frames=%d\n",
		first.Milliseconds(), total.Milliseconds(), frames)
	if frames == 0 {
		os.Exit(1)
	}
}

// carriesContent reports whether a data frame carries answer content.
//
// The OpenAI preamble is {"choices":[{"delta":{"content":"","role":"assistant"}}]}
// and the Anthropic preamble is message_start: neither is a token.
func carriesContent(line string) bool {
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == "[DONE]" {
		return false
	}
	// Parse rather than string-match: the shapes differ between the
	// protocols, and a tool call's arguments have their own key.
	var frame map[string]any
	if err := json.Unmarshal([]byte(payload), &frame); err != nil {
		return false
	}
	if choices, ok := frame["choices"].([]any); ok {
		for _, c := range choices {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			delta, ok := cm["delta"].(map[string]any)
			if !ok {
				continue
			}
			if s, ok := delta["content"].(string); ok && s != "" {
				return true
			}
			if s, ok := delta["reasoning_content"].(string); ok && s != "" {
				return true
			}
			if calls, ok := delta["tool_calls"].([]any); ok {
				for _, tc := range calls {
					tcm, ok := tc.(map[string]any)
					if !ok {
						continue
					}
					fn, ok := tcm["function"].(map[string]any)
					if !ok {
						continue
					}
					if s, ok := fn["arguments"].(string); ok && s != "" {
						return true
					}
				}
			}
		}
	}
	// Anthropic: content_block_delta carries text or partial_json.
	if s, ok := frame["text"].(string); ok && s != "" {
		return true
	}
	if s, ok := frame["partial_json"].(string); ok && s != "" {
		return true
	}
	if delta, ok := frame["delta"].(map[string]any); ok {
		if s, ok := delta["text"].(string); ok && s != "" {
			return true
		}
		if s, ok := delta["partial_json"].(string); ok && s != "" {
			return true
		}
	}
	return false
}
