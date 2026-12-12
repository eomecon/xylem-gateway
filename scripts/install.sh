#!/bin/sh
# Xylem install script (GitHub Releases) — single binary: gateway + agent setup CLI
#
#   curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.sh | sh
#
# Pin a version or pick a directory (positional arg or env):
#   curl -fsSL .../install.sh | sh -s -- v2.7.0
#   curl -fsSL .../install.sh | XYLEM_INSTALL_DIR=$HOME/bin sh
#
# Environment variables:
#   XYLEM_VERSION      release to install, e.g. v2.7.0 (default: latest)
#   XYLEM_INSTALL_DIR  directory for the binary (default: /usr/local/bin when
#                      writable, otherwise ~/.local/bin)
#   XYLEM_BASE_URL     mirror root serving xylem_<os>_<arch>.tar.gz and
#                      checksums.txt; requires XYLEM_VERSION
#   XYLEM_REPO         owner/repo to download from (default: eomecon/xylem-gateway)
#
# The tarball is verified against checksums.txt before anything is written to the
# install directory. Windows uses install.ps1 instead.
set -eu

repo=${XYLEM_REPO:-eomecon/xylem-gateway}
version=${XYLEM_VERSION:-}
base=${XYLEM_BASE_URL:-}
install_dir=${XYLEM_INSTALL_DIR:-}

say() { printf '%s\n' "$*"; }
ok()  { printf '[ok] %s\n' "$*"; }
err() { printf '[!!] %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }

command -v curl >/dev/null 2>&1 || die "需要 curl"
if [ $# -gt 0 ]; then
  [ -n "$version" ] || version=$1
fi

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
MINGW* | MSYS* | CYGWIN*)
  die "Windows 请用 PowerShell 安装：irm https://raw.githubusercontent.com/$repo/main/scripts/install.ps1 | iex" ;;
*) die "不支持的系统: $(uname -s)（支持 macOS / Linux；Windows 用 install.ps1）" ;;
esac

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "不支持的架构: $(uname -m)（支持 amd64 / arm64）" ;;
esac

asset="xylem_${os}_${arch}.tar.gz"

if [ -n "$version" ]; then
  version=${version#v}
  [ -n "$version" ] || die "版本号为空"
  case $version in
  [0-9]*) ;;
  *) die "无效的版本号: $version" ;;
  esac
fi

if [ -n "$base" ]; then
  [ -n "$version" ] || die "XYLEM_BASE_URL 需要同时给 XYLEM_VERSION"
elif [ -n "$version" ]; then
  base="https://github.com/${repo}/releases/download/v${version}"
else
  # /releases/latest 重定向带 tag，取最新版本不耗 API、不会撞限流。
  base="https://github.com/${repo}/releases/latest/download"
  version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${repo}/releases/latest" | sed -n 's#.*/tag/v\{0,1\}##p')
  [ -n "$version" ] || version=latest
fi

say "==> 安装 xylem（${os}/${arch}, ${version}）—— 网关 + CLI"
say "    ${base}/${asset}"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/xylem-install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

curl -fsSL --retry 3 -o "$tmp/$asset" "$base/$asset" || die "下载失败（检查版本号或网络）"
curl -fsSL --retry 3 -o "$tmp/checksums.txt" "$base/checksums.txt" || die "下载校验和失败（检查版本号或网络）"

if command -v sha256sum >/dev/null 2>&1; then
  line=$(grep " $asset\$" "$tmp/checksums.txt" || true)
  [ -n "$line" ] || die "checksums.txt 里没有 $asset，已中止安装"
  (cd "$tmp" && printf '%s\n' "$line" | sha256sum -c - >/dev/null) || die "校验和不匹配：下载的包与 release 不一致，已中止安装"
elif command -v shasum >/dev/null 2>&1; then
  expected=$(grep " $asset\$" "$tmp/checksums.txt" | awk '{print $1}')
  [ -n "$expected" ] || die "checksums.txt 里没有 $asset，已中止安装"
  got=$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')
  [ "$expected" = "$got" ] || die "校验和不匹配：下载的包与 release 不一致，已中止安装"
else
  die "没有 sha256sum / shasum，无法校验下载的包，已中止安装"
fi
ok "校验和通过"

tar -xzf "$tmp/$asset" -C "$tmp" || die "解压失败: $asset"
[ -f "$tmp/xylem" ] || die "压缩包内没有 xylem"

if [ -z "$install_dir" ]; then
  if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
    install_dir=/usr/local/bin
  else
    install_dir=$HOME/.local/bin
  fi
fi
mkdir -p "$install_dir" || die "无法创建 $install_dir"

if command -v install >/dev/null 2>&1; then
  install -m 0755 "$tmp/xylem" "$install_dir/xylem" || die "无法写入 $install_dir/xylem"
else
  cp "$tmp/xylem" "$install_dir/xylem" || die "无法写入 $install_dir/xylem"
  chmod 0755 "$install_dir/xylem" || die "无法 chmod $install_dir/xylem"
fi
ok "已安装: $install_dir/xylem"
"$install_dir/xylem" version >/dev/null 2>&1 && ok "版本: $("$install_dir/xylem" version)"

case :$PATH: in
*:$install_dir:*) ;;
*)
  say ""
  say "[!] $install_dir 不在 PATH 中，把下面一行加到 ~/.zshrc 或 ~/.bashrc："
  # 这行是要被复制的，$PATH 必须保持字面量。
  # shellcheck disable=SC2016
  say "    export PATH=\"$install_dir:\$PATH\""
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
