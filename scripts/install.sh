#!/usr/bin/env bash
# Xylem install script (GitHub Releases) — single binary: gateway + agent setup CLI
#   curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.sh | bash
#
# Optional environment variables:
#   XYLEM_VERSION      pin a version, e.g. v0.1.0 (default latest)
#   XYLEM_INSTALL_DIR  install directory (default ~/.local/bin)
set -euo pipefail

REPO="eomecon/xylem-gateway"
VERSION="${XYLEM_VERSION:-latest}"
DEST="${XYLEM_INSTALL_DIR:-$HOME/.local/bin}"
BIN="$DEST/xylem"

say() { printf '%s\n' "$*"; }
ok()  { printf '[ok] %s\n' "$*"; }
err() { printf '[!!] %s\n' "$*" >&2; }

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) err "不支持的架构: $ARCH（支持 amd64 / arm64）"; exit 1 ;;
esac
case "$OS" in
  darwin|linux) ;;
  mingw*|msys*|cygwin*) err "Windows 请用 PowerShell 安装：irm https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.ps1 | iex"; exit 1 ;;
  *) err "不支持的系统: $OS（支持 macOS / Linux；Windows 用 install.ps1）"; exit 1 ;;
esac

ASSET="xylem_${OS}_${ARCH}.tar.gz"
if [ "$VERSION" = "latest" ]; then
  URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
  SUMS_URL="https://github.com/${REPO}/releases/latest/download/checksums.txt"
else
  URL="https://github.com/${REPO}/releases/download/${VERSION}/${ASSET}"
  SUMS_URL="https://github.com/${REPO}/releases/download/${VERSION}/checksums.txt"
fi

say "==> 安装 xylem（${OS}/${ARCH}, ${VERSION}）—— 网关 + CLI"
say "    $URL"

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT

fetch() {
  # fetch <url> <outfile>
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    err "需要 curl 或 wget"
    exit 1
  fi
}

fetch "$URL" "$tmpdir/$ASSET" || { err "下载失败（检查版本号或网络）"; exit 1; }

# 校验下载的包：release 同时发布 checksums.txt，必须逐字节对上才解包。
# 不校验等于把「下载被劫持 / 文件损坏」直接变成「装一个坏二进制」。
fetch "$SUMS_URL" "$tmpdir/checksums.txt" || { err "下载校验和失败（检查版本号或网络）"; exit 1; }

# 校验文件里的名字必须与 assets 里的名字一致，所以下载时用 release 里的原名。
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$tmpdir" && grep -F " $ASSET" checksums.txt | sha256sum -c -) \
    || { err "校验和不匹配：下载的包与 release 不一致，已中止安装"; exit 1; }
elif command -v shasum >/dev/null 2>&1; then
  EXPECTED="$(grep -F " $ASSET" "$tmpdir/checksums.txt" | awk '{print $1}')"
  [ -n "$EXPECTED" ] || { err "checksums.txt 里没有 $ASSET，已中止安装"; exit 1; }
  GOT="$(shasum -a 256 "$tmpdir/$ASSET" | awk '{print $1}')"
  [ "$EXPECTED" = "$GOT" ] || { err "校验和不匹配：下载的包与 release 不一致，已中止安装"; exit 1; }
else
  err "没有 sha256sum / shasum，无法校验下载的包，已中止安装"
  exit 1
fi
ok "校验和通过"

tar -xzf "$tmpdir/$ASSET" -C "$tmpdir"
[ -f "$tmpdir/xylem" ] || { err "压缩包内没有 xylem"; exit 1; }

mkdir -p "$DEST"
install -m 755 "$tmpdir/xylem" "$BIN"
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
say "网关地址默认 http://127.0.0.1:10178，可用 XYLEM_GATEWAY_URL 覆盖。"
