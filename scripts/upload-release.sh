#!/bin/bash
# Upload release artifacts to GitHub, Gitee, and GitCode
# Usage: ./scripts/upload-release.sh <version>
# Example: ./scripts/upload-release.sh 2.8.0

set -euo pipefail

if [ $# -lt 1 ]; then
    echo "Usage: $0 <version>"
    echo "Example: $0 2.8.0"
    exit 1
fi

VERSION="$1"
TAG="v$VERSION"
DIST_DIR="dist"
GITHUB_REPO="eomecon/xylem"
GITEE_REPO="eomecon/xylem"
GITCODE_REPO="eomecon/xylem"

# 制品由 GitHub release workflow 在 tag 上构建；本地没有 dist/ 就从 GitHub 下载。
mkdir -p "$DIST_DIR"
if [ ! -f "$DIST_DIR/checksums.txt" ] || ! ls "$DIST_DIR"/*.tar.gz >/dev/null 2>&1; then
    echo "dist/ 不全，从 GitHub Release $TAG 下载制品..."
    gh release download "$TAG" --repo "$GITHUB_REPO" --dir "$DIST_DIR" \
        --pattern "*.tar.gz" --pattern "checksums.txt" --clobber
fi
if [ ! -f "$DIST_DIR/checksums.txt" ]; then
    echo "Error: checksums.txt not found in $DIST_DIR"
    exit 1
fi

release_notes() {
    local notes
    notes=$(awk "/^## $VERSION/{flag=1;next}/^## /{flag=0}flag" CHANGELOG.md | sed '/^$/d')
    if [ -z "$notes" ]; then
        notes="Release $VERSION"
    fi
    printf '%s' "$notes"
}

echo "Uploading release $TAG..."
echo ""

# --- GitHub ---
echo "=== GitHub ==="
if gh release view "$TAG" --repo "$GITHUB_REPO" >/dev/null 2>&1; then
    echo "Release $TAG exists, uploading assets..."
    gh release upload "$TAG" "$DIST_DIR"/*.tar.gz "$DIST_DIR/checksums.txt" --repo "$GITHUB_REPO" --clobber
else
    echo "Release $TAG not found, creating..."
    gh release create "$TAG" \
        --repo "$GITHUB_REPO" \
        --title "xylem $VERSION" \
        --notes "$(release_notes)" \
        "$DIST_DIR"/*.tar.gz "$DIST_DIR/checksums.txt"
fi
echo "GitHub done."
echo ""

# --- Gitee ---
echo "=== Gitee ==="
GITEE_CRED_FILE="$HOME/.config/gitee/credentials.yml"
if [ ! -f "$GITEE_CRED_FILE" ]; then
    echo "Error: no Gitee credentials at $GITEE_CRED_FILE (run: gitee auth login)"
    exit 1
fi
GITEE_TOKEN=$(grep 'token:' "$GITEE_CRED_FILE" | sed 's/.*token: *//' | tr -d '"' | tr -d "'")
if [ -z "$GITEE_TOKEN" ]; then
    echo "Error: Gitee token is empty"
    exit 1
fi

if ! gitee release view "$TAG" -R "$GITEE_REPO" >/dev/null 2>&1; then
    echo "Release $TAG not found, creating..."
    gitee release create -R "$GITEE_REPO" --tag "$TAG" -n "xylem $VERSION" -b "$(release_notes)"
fi

RELEASE_ID=$(gitee release view "$TAG" -R "$GITEE_REPO" --json | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")
if [ -z "$RELEASE_ID" ] || [ "$RELEASE_ID" = "null" ]; then
    echo "Error: could not read Gitee release ID for $TAG"
    exit 1
fi
echo "Gitee release ID: $RELEASE_ID"

EXISTING=$(curl -s "https://gitee.com/api/v5/repos/$GITEE_REPO/releases/$RELEASE_ID/attach_files?access_token=$GITEE_TOKEN" \
    | python3 -c "import sys,json; data=json.load(sys.stdin); [print(a['name']) for a in data]" 2>/dev/null || true)

for f in "$DIST_DIR"/*.tar.gz "$DIST_DIR/checksums.txt"; do
    name=$(basename "$f")
    if echo "$EXISTING" | grep -qx "$name"; then
        echo "  $name (exists, skipped)"
        continue
    fi
    printf '  %s... ' "$name"
    result=$(curl -s -X POST "https://gitee.com/api/v5/repos/$GITEE_REPO/releases/$RELEASE_ID/attach_files?access_token=$GITEE_TOKEN" \
        -F "file=@$f")
    size=$(echo "$result" | python3 -c "import sys,json; print(json.load(sys.stdin).get('size',''))" 2>/dev/null || true)
    if [ -n "$size" ]; then
        echo "OK ($size bytes)"
    else
        echo "FAILED: $(echo "$result" | head -1)"
    fi
done

echo ""
echo "Done: https://gitee.com/$GITEE_REPO/releases/$TAG"
echo ""

# --- 官网（eomecon/website）---
# 官网 https://eomecon.com/xylem/install.sh 是脚本的拷贝，不是软链；每次发版把
# scripts/install.sh / install.ps1 同步进 website 仓的 public/xylem/，push 后
# EdgeOne Pages 自动部署。放在 GitCode 段之前，避免其“未登录即 exit 0”跳过同步。
echo "=== 官网 eomecon/website ==="
WEBSITE_REPO="eomecon/website"
WEBSITE_TMP=$(mktemp -d "${TMPDIR:-/tmp}/xylem-website.XXXXXX")
if gh repo clone "$WEBSITE_REPO" "$WEBSITE_TMP/website" -- --depth 1 >/dev/null 2>&1; then
    mkdir -p "$WEBSITE_TMP/website/public/xylem"
    cp scripts/install.sh scripts/install.ps1 "$WEBSITE_TMP/website/public/xylem/"
    chmod +x "$WEBSITE_TMP/website/public/xylem/install.sh"
    git -C "$WEBSITE_TMP/website" add public/xylem
    if git -C "$WEBSITE_TMP/website" status --porcelain -- public/xylem | grep -q .; then
        git -C "$WEBSITE_TMP/website" \
            -c user.name="eomecon" -c user.email="eomecon@users.noreply.github.com" \
            commit -q -m "chore(xylem): 同步安装脚本 $TAG"
        if git -C "$WEBSITE_TMP/website" push origin HEAD >/dev/null 2>&1; then
            echo "已同步并推送官网（EdgeOne 自动部署）"
        else
            echo "官网推送失败，请手动 push $WEBSITE_TMP/website"
        fi
    else
        echo "官网脚本已是最新，跳过"
    fi
else
    echo "官网仓克隆失败，跳过（可手动拷 scripts/install.* 到 website 的 public/xylem/）"
fi
rm -rf "$WEBSITE_TMP"
echo ""

# --- GitCode ---
echo "=== GitCode ==="
if ! command -v gitcode >/dev/null 2>&1; then
    echo "gitcode (GitCode CLI) not found; skipping. Install it and run 'gitcode auth login'."
    exit 0
fi
GC_STATUS=$(gitcode auth status 2>&1 || true)
if ! printf '%s' "$GC_STATUS" | grep -q 'Logged in'; then
    echo "gitcode is not logged in; run 'gitcode auth login' first. Skipping GitCode."
    printf '%s\n' "$GC_STATUS" | head -3
    exit 0
fi

if ! gitcode release view "$TAG" -R "$GITCODE_REPO" >/dev/null 2>&1; then
    echo "Release $TAG not found, creating..."
    gitcode release create "$TAG" -R "$GITCODE_REPO" --title "xylem $VERSION" --notes "$(release_notes)"
fi

# gitcode release upload is not idempotent: it fails on a name that already exists,
# so read the current asset list and upload only what is missing.
EXISTING_GC=$(gitcode release view "$TAG" -R "$GITCODE_REPO" --json 2>/dev/null \
    | python3 -c "import sys,json; d=json.load(sys.stdin); [print(a['name']) for a in d.get('assets',[])]" 2>/dev/null || true)

for f in "$DIST_DIR"/*.tar.gz "$DIST_DIR/checksums.txt"; do
    name=$(basename "$f")
    if echo "$EXISTING_GC" | grep -qx "$name"; then
        echo "  $name (exists, skipped)"
        continue
    fi
    printf '  %s... ' "$name"
    if gitcode release upload "$TAG" "$f" -R "$GITCODE_REPO" >/dev/null 2>&1; then
        echo "OK"
    else
        echo "FAILED"
    fi
done

echo ""
echo "Done: https://gitcode.com/$GITCODE_REPO/releases/$TAG"
