package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// cliBinaryPath 定位随网关一起分发的 xylem CLI 二进制。
// 优先级：XYLEM_CLI_PATH > 网关可执行文件同目录 > 当前工作目录。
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

// HandleInstallScript 输出一键安装脚本：
// curl -fsSL <gateway>/install | bash
// 把 CLI 安装到 ~/.local/bin/xylem，并提示如何打开。
func HandleInstallScript(w http.ResponseWriter, r *http.Request) {
	base := gatewayOrigin(r)
	script := strings.ReplaceAll(installTemplate, "{{GATEWAY}}", base)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, script)
}

// gatewayOrigin 取客户端访问网关用的地址（scheme 由 X-Forwarded-Proto 推断）。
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

// HandleDownloadCLI 输出 xylem 二进制。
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

const installTemplate = `#!/usr/bin/env bash
# Xylem CLI 安装脚本（由网关生成）
set -euo pipefail

GATEWAY="${XYLEM_GATEWAY_URL:-{{GATEWAY}}}"
DEST="${XYLEM_INSTALL_DIR:-$HOME/.local/bin}"
BIN="$DEST/xylem"

say() { printf '%s\n' "$*"; }
ok()  { printf '[ok] %s\n' "$*"; }
err() { printf '[!!] %s\n' "$*" >&2; }

say "==> 网关: $GATEWAY"
say "==> 安装目录: $DEST"

mkdir -p "$DEST"

tmp="$(mktemp -t xylem.XXXXXX)"
trap 'rm -f "$tmp"' EXIT

if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$GATEWAY/download/xylem" -o "$tmp"
elif command -v wget >/dev/null 2>&1; then
  wget -qO "$tmp" "$GATEWAY/download/xylem"
else
  err "需要 curl 或 wget"
  exit 1
fi

if [ ! -s "$tmp" ]; then
  err "下载失败（网关可能未构建 xylem 二进制）"
  exit 1
fi

chmod +x "$tmp"
mv -f "$tmp" "$BIN"
ok "已安装: $BIN"
"$BIN" version >/dev/null 2>&1 && ok "版本: $("$BIN" version)"

case ":$PATH:" in
  *":$DEST:"*) ;;
  *)
    say ""
    say "[!] $DEST 不在 PATH 中，把下面一行加到 ~/.zshrc 或 ~/.bashrc："
    say "    export PATH=\"$DEST:\$PATH\""
    ;;
esac

say ""
say "安装完成，这样打开："
say ""
say "    xylem            # 交互式界面：选择 Agent 与模型，写入配置"
say "    xylem status     # 查看网关状态、可用模型、各 Agent 当前配置"
say "    xylem setup --agent codex --model auto   # 非交互写入"
say ""
say "首次使用若提示找不到命令，先 source 一下 shell 配置，或用绝对路径：$BIN"
`
