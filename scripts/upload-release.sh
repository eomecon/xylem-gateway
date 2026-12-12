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

if [ ! -d "$DIST_DIR" ]; then
    echo "Error: dist/ directory not found. Run build-release.sh first."
    exit 1
fi
if [ ! -f "$DIST_DIR/checksums.txt" ]; then
    echo "Error: checksums.txt not found in dist/"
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
    | python3 -c "import sys,json; d=json.load(sys.stdin); [print(a['name']) for a in d.get('assets',[]) if a.get('type')=='attach']" 2>/dev/null || true)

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
