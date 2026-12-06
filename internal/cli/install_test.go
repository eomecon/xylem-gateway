package cli

import (
	"errors"
	"testing"
)

func TestExtractVersion(t *testing.T) {
	cases := map[string]string{
		"2.1.337 (Claude Code)": "2.1.337",
		"codex-cli 0.174.0":     "0.174.0",
		"opencode v2.4.2":       "2.4.2",
		"omp/19.3.0":            "19.3.0",
		"v19.4.5":               "19.4.5",
		"no version here":       "",
	}
	for in, want := range cases {
		if got := extractVersion(in); got != want {
			t.Fatalf("extractVersion(%q)=%q want %q", in, got, want)
		}
	}
}

func TestAgentStatusOutdated(t *testing.T) {
	a := Agent{
		Detect: func() (string, bool) { return "opencode v2.4.2", true },
		Latest: func() string { return "v2.4.5" },
	}
	st := a.Status()
	if !st.Installed || st.Version != "2.4.2" || st.Latest != "2.4.5" || !st.Outdated {
		t.Fatalf("unexpected status: %+v", st)
	}

	cur := Agent{
		Detect: func() (string, bool) { return "0.174.0", true },
		Latest: func() string { return "0.174.0" },
	}
	if s := cur.Status(); s.Outdated {
		t.Fatalf("same version must not be outdated: %+v", s)
	}

	missing := Agent{Detect: func() (string, bool) { return "", false }}
	if s := missing.Status(); s.Installed || s.Outdated {
		t.Fatalf("missing agent status: %+v", s)
	}
}

func TestTUIInstallDone(t *testing.T) {
	m := &tui{agents: Agents(), st: stInstalling}

	model, _ := m.Update(installDoneMsg{index: 0, err: errors.New("boom")})
	got := model.(*tui)
	if got.st != stAgent || got.installErr == nil {
		t.Fatalf("failed install should return to the agent list with an error, got st=%v err=%v", got.st, got.installErr)
	}

	model, cmd := m.Update(installDoneMsg{index: 0})
	got = model.(*tui)
	if got.st != stLoading || cmd == nil {
		t.Fatalf("successful install should reload, got st=%v cmd=%v", got.st, cmd)
	}
}
