#!/usr/bin/env bash
# Xylem install script (served by the gateway) — single binary: gateway + agent setup CLI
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
say "    xylem serve      # 启动网关（默认 :10178）"
say "    xylem tui        # 交互式界面：选择 Agent 与模型，写入配置"
say "    xylem status     # 查看网关状态、可用模型、各 Agent 当前配置"
say "    xylem setup --agent codex --model auto   # 非交互写入"
say ""
say "首次使用若提示找不到命令，先 source 一下 shell 配置，或用绝对路径：$BIN"
