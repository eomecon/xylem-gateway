package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// AgentStatus is what the TUI and `xylem agents` show per agent: what is
// installed, what upstream ships, and whether an update is due.
type AgentStatus struct {
	Version   string
	Installed bool
	Latest    string
	Outdated  bool
}

// Status pairs Detect with the upstream latest version. Network failure just
// leaves Latest empty (no badge), it never blocks the list.
func (a Agent) Status() AgentStatus {
	raw, installed := a.Detect()
	st := AgentStatus{Version: extractVersion(raw), Installed: installed}
	if a.Latest != nil {
		st.Latest = extractVersion(a.Latest())
	}
	if st.Installed && st.Version != "" && st.Latest != "" {
		st.Outdated = compareVersions(st.Latest, st.Version) > 0
	}
	return st
}

// InstallCommand returns the command that installs or upgrades the agent, or a
// hint string when the platform has no CLI installer (opencode desktop on Windows).
func (a Agent) InstallCommand() (*exec.Cmd, string) {
	if a.Install != nil {
		return a.Install()
	}
	return nil, ""
}

// extractVersion pulls the first dotted numeric token: "codex-cli 0.174.0" → "0.174.0",
// "2.1.337 (Claude Code)" → "2.1.337", "omp/19.3.0" → "19.3.0".
func extractVersion(s string) string {
	start := -1
	seenDot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isDot := c == '.'
		if start < 0 {
			if isDigit {
				start = i
			}
			continue
		}
		if isDigit {
			continue
		}
		if isDot && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
			seenDot = true
			continue
		}
		if seenDot {
			return strings.TrimSuffix(s[start:i], ".")
		}
		start = -1
		seenDot = false
	}
	if start >= 0 && seenDot {
		return strings.TrimSuffix(s[start:], ".")
	}
	return ""
}

// ---------- latest version sources ----------

func fetchLatest(url string) string {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "xylem-cli/"+Version())
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var payload struct {
		Version string `json:"version"`
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return ""
	}
	if payload.Version != "" {
		return payload.Version
	}
	return payload.TagName
}

func latestFromNPM(pkg string) func() string {
	return func() string { return fetchLatest("https://registry.npmjs.org/" + pkg + "/latest") }
}

func latestFromGitHub(repo string) func() string {
	return func() string { return fetchLatest("https://api.github.com/repos/" + repo + "/releases/latest") }
}

// ---------- install commands ----------

func shellInstall(url, shell string) func() (*exec.Cmd, string) {
	return func() (*exec.Cmd, string) {
		if runtime.GOOS == "windows" {
			return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "ByPass", "-Command", "irm "+url+" | iex"), ""
		}
		return exec.Command("sh", "-c", "curl -fsSL "+url+" | "+shell), ""
	}
}

func opencodeInstall() (*exec.Cmd, string) {
	if runtime.GOOS == "windows" {
		return nil, i18n.T("install.opencode_windows")
	}
	return exec.Command("sh", "-c", "curl -fsSL https://opencode.ai/v2/install | bash"), ""
}

func hermesInstall() (*exec.Cmd, string) {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "ByPass", "-Command",
			"iex (irm https://hermes-agent.nousresearch.com/install.ps1)"), ""
	}
	return exec.Command("sh", "-c", "curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash"), ""
}

func codexInstall() (*exec.Cmd, string) {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "ByPass", "-Command",
			"irm https://chatgpt.com/codex/install.ps1 | iex"), ""
	}
	return exec.Command("sh", "-c", "curl -fsSL https://chatgpt.com/codex/install.sh | sh"), ""
}

// RunAgentInstall installs or upgrades one agent headlessly.
func RunAgentInstall(id string, dryRun bool) int {
	a, ok := FindAgent(id)
	if !ok {
		os.Stderr.WriteString(i18n.Tf("install.unknown_agent", id) + "\n")
		return 1
	}
	cmd, hint := a.InstallCommand()
	if cmd == nil {
		if hint == "" {
			os.Stderr.WriteString(i18n.Tf("install.no_command", a.Name) + "\n")
			return 1
		}
		fmt.Println(hint)
		return 0
	}
	if dryRun {
		fmt.Println(strings.Join(cmd.Args, " "))
		return 0
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Stderr.WriteString(i18n.Tf("install.failed", a.Name, err) + "\n")
		return 1
	}
	fmt.Println(i18n.Tf("install.done", a.Name))
	return 0
}
