package install

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// cliBinaryPath locates the xylem CLI binary distributed alongside the gateway.
// Precedence: XYLEM_CLI_PATH > directory of the gateway executable > current working directory.
func cliBinaryPath() string {
	if p := strings.TrimSpace(os.Getenv("XYLEM_CLI_PATH")); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "xylem")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "xylem"
}

// HandleInstallScript serves the one-line install script:
// curl -fsSL <gateway>/install | bash
// installs the CLI to ~/.local/bin/xylem and prints how to launch it.
func HandleInstallScript(w http.ResponseWriter, r *http.Request) {
	base := gatewayOrigin(r)
	script := strings.ReplaceAll(embeddedInstallScript, "{{GATEWAY}}", base)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, script)
}

// gatewayOrigin returns the address the client uses for the gateway (scheme inferred from X-Forwarded-Proto).
func gatewayOrigin(r *http.Request) string {
	scheme := "http"
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1:10178"
	}
	return scheme + "://" + host
}

// HandleDownloadCLI serves the xylem binary.
func HandleDownloadCLI(w http.ResponseWriter, r *http.Request) {
	path := cliBinaryPath()
	f, err := os.Open(path)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "xylem CLI 未构建：在网关目录执行 go build -o xylem ./cmd/xylem 后重试\n")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "stat failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="xylem"`)
	http.ServeContent(w, r, "xylem", st.ModTime(), f)
}
