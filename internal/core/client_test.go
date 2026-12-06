package core

import (
	"net/http/httptest"
	"testing"
)

func TestDetectClient(t *testing.T) {
	cases := map[string]string{
		"hermes-agent/0.23.4 (cli; macos)":                     "Hermes Agent",
		"Hermes-Agent/0.23.6":                                  "Hermes Agent",
		"opencode/2.4.5":                                       "OpenCode",
		"omp/19.4.5":                                           "omp",
		"claude-cli/2.1.337 (external, cli)":                   "Claude Code",
		"codex_cli_rs/0.174.0":                                 "Codex CLI",
		"OpenAI/Python 2.15.0":                                 "OpenAI SDK",
	}
	for ua, want := range cases {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("User-Agent", ua)
		if got, _ := DetectClient(r); got != want {
			t.Fatalf("DetectClient(%q)=%q want %q", ua, got, want)
		}
	}
}
