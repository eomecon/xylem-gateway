#!/bin/sh
# Install the xylem CLI (gateway + agent setup) from GitHub, Gitee, or GitCode releases.
#
#   curl -fsSL https://eomecon.com/xylem/install.sh | sh
#   curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- v2.8.0
#   curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- --repo gitee
#   curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- --repo gitcode
#
# Arguments:
#   --repo <name>     download source: github (default), gitee, or gitcode
#   <version>         release to install, e.g. v2.8.0 (default: the latest release)
#
# Environment variables:
#   XYLEM_VERSION      release to install (overrides positional argument)
#   XYLEM_INSTALL_DIR  directory for the binary (default: /usr/local/bin when
#                      writable, otherwise ~/.local/bin)
#   XYLEM_BASE_URL     mirror root that serves xylem_<os>_<arch>.tar.gz and
#                      checksums.txt; requires XYLEM_VERSION
#   XYLEM_REPO         owner/repo to download from (default: eomecon/xylem)
#
# The tarball is verified against the release's checksums.txt before anything is
# written to the install directory. Windows uses install.ps1 instead.
set -eu

repo_name=""
version=""
while [ $# -gt 0 ]; do
    case "$1" in
        --repo)
            [ $# -ge 2 ] || { echo "error: --repo 需要一个参数" >&2; exit 1; }
            repo_name="$2"
            shift 2
            ;;
        --repo=*)
            repo_name="${1#--repo=}"
            shift
            ;;
        -*)
            echo "error: 未知选项: $1" >&2
            exit 1
            ;;
        *)
            version="$1"
            shift
            ;;
    esac
done

version=${XYLEM_VERSION:-$version}
base=${XYLEM_BASE_URL:-}
install_dir=${XYLEM_INSTALL_DIR:-}
owner_repo=${XYLEM_REPO:-eomecon/xylem}

say() { printf '%s\n' "$*"; }
ok()  { printf '[ok] %s\n' "$*"; }
err() { printf 'xylem: %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }

command -v curl >/dev/null 2>&1 || die "需要 curl"

# 未指定源时按地区自动选：中国大陆用 Gitee 镜像，其余用 GitHub。
if [ -z "$repo_name" ]; then
    say "Detecting location..."
    country=$(curl -s --max-time 3 https://ipinfo.io/country 2>/dev/null || echo "")
    if [ "$country" = "CN" ]; then
        repo_name="gitee"
        say "Location: China, using Gitee mirror"
    else
        repo_name="github"
        say "Location: ${country:-unknown}, using GitHub"
    fi
fi

case "$repo_name" in
    github|gitee|gitcode) ;;
    *) die "unknown repo: $repo_name（可选 github、gitee、gitcode）" ;;
esac

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
MINGW* | MSYS* | CYGWIN*)
  die "Windows 请用 PowerShell 安装：irm https://eomecon.com/xylem/install.ps1 | iex" ;;
*) die "不支持的系统: $(uname -s)（支持 macOS / Linux；Windows 用 install.ps1）" ;;
esac

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "不支持的架构: $(uname -m)（支持 amd64 / arm64）" ;;
esac

if [ -z "$version" ]; then
    [ -z "$base" ] || die "XYLEM_BASE_URL 需要同时给 XYLEM_VERSION"
    case "$repo_name" in
        github)
            # /releases/latest 重定向带 tag，取最新版本不耗 API、不撞限流。
            version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$owner_repo/releases/latest" | sed -n 's#.*/tag/##p')
            ;;
        gitee)
            version=$(curl -fsSL "https://gitee.com/api/v5/repos/$owner_repo/releases/latest" | sed -n 's/.*"tag_name":"\([^"]*\)".*/\1/p')
            ;;
        gitcode)
            version=$(curl -fsSL "https://gitcode.com/api/v5/repos/$owner_repo/releases/latest" | sed -n 's/.*"tag_name":"\([^"]*\)".*/\1/p')
            ;;
    esac
    [ -n "$version" ] || die "没有找到 $owner_repo 的 release；请显式给版本，例如 sh -s -- v2.8.0"
fi

version=${version#v}
[ -n "$version" ] || die "版本号为空"
case $version in
[0-9]*) ;;
*) die "无效的版本号: $version" ;;
esac

if [ -z "$base" ]; then
    case "$repo_name" in
        github)  base="https://github.com/$owner_repo/releases/download/v$version" ;;
        gitee)   base="https://gitee.com/$owner_repo/releases/download/v$version" ;;
        gitcode) base="https://gitcode.com/$owner_repo/releases/download/v$version" ;;
    esac
fi

asset="xylem_${os}_${arch}.tar.gz"

say "==> 安装 xylem（${os}/${arch}, v${version}）—— 网关 + CLI"
say "    ${base}/${asset}"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/xylem-install.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

curl -fsSL --retry 3 -o "$tmp/$asset" "$base/$asset" || die "下载失败: $base/$asset（来源 $repo_name）"
curl -fsSL --retry 3 -o "$tmp/checksums.txt" "$base/checksums.txt" || die "下载校验和失败: $base/checksums.txt"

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
