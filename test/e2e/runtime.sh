#!/usr/bin/env bash
# Container runtime detection for the end-to-end tests.
#
# The tests need a container runtime. Both podman and docker work; the script
# picks whichever is usable and lets CONTAINER_RUNTIME force one.
#
# "Usable" is not the same as "installed": podman delegates DNS on its own
# networks to aardvark-dns, and a podman without it starts containers that
# cannot resolve each other by name. So the detection checks the capability
# the tests actually need rather than the presence of a binary.
#
# Sourced by the e2e scripts: it sets RUNTIME and the matching RUN/EXEC
# helper, or explains what to install and exits non-zero.

# runtime_usable reports whether a runtime can run the tests: it must be
# installed, its daemon must answer, and — for podman — it must have the DNS
# helper its networks depend on.
runtime_usable() {
    local rt="$1"
    case "$rt" in
        podman)
            command -v podman >/dev/null 2>&1 || return 1
            command -v aardvark-dns >/dev/null 2>&1 || return 1
            podman info >/dev/null 2>&1 || return 1
            ;;
        docker)
            command -v docker >/dev/null 2>&1 || return 1
            docker info >/dev/null 2>&1 || return 1
            ;;
        *)
            return 1
            ;;
    esac
    return 0
}

# Detect the runtime once. A caller that wants to check without dying can
# call detect_runtime_soft instead.
detect_runtime_soft() {
    if [ -n "${CONTAINER_RUNTIME:-}" ]; then
        case "$CONTAINER_RUNTIME" in
            podman|docker) echo "$CONTAINER_RUNTIME"; return 0 ;;
            *) echo "CONTAINER_RUNTIME must be podman or docker (got '$CONTAINER_RUNTIME')" >&2; return 1 ;;
        esac
    fi
    # Podman first: it runs rootless and needs no daemon. Docker second.
    local rt
    for rt in podman docker; do
        if runtime_usable "$rt"; then
            echo "$rt"
            return 0
        fi
    done
    return 1
}

# install_hint prints what to do when no runtime is available.
install_hint() {
    # Podman that is installed but missing aardvark-dns is a different
    # problem from podman not being installed at all, and the fix differs.
    if command -v podman >/dev/null 2>&1 && ! command -v aardvark-dns >/dev/null 2>&1; then
        cat >&2 <<'EOF'

Podman is installed but aardvark-dns is missing.

Podman delegates DNS on its own networks to aardvark-dns, a separate package.
Without it the containers start but cannot resolve each other by name, and
the test fails with a misleading "the gateway did not come up".

Install it:
  Debian / Ubuntu / Deepin:
      sudo apt-get install -y aardvark-dns
  Fedora / RHEL:
      sudo dnf install -y aardvark-dns

Some distributions do not package it at all. Debian's bookworm build works
with Debian's and Deepin's netavark:
      curl -O https://deb.debian.org/debian/pool/main/a/aardvark-dns/aardvark-dns_1.4.0-3_amd64.deb
      sudo dpkg -i aardvark-dns_1.4.0-3_amd64.deb

To use Docker instead for now:
      CONTAINER_RUNTIME=docker make e2e

EOF
        return
    fi

    cat >&2 <<'EOF'

No usable container runtime found.

The end-to-end tests need podman or docker.

Install podman (rootless, no daemon):
  Debian / Ubuntu / Deepin:
      sudo apt-get install -y podman
  Fedora / RHEL:
      sudo dnf install -y podman
  Arch:
      sudo pacman -S podman
  macOS:
      brew install podman && podman machine start

Podman also needs aardvark-dns for name resolution on its own networks; see
the note above if podman is already installed.

If you would rather use Docker, install it and the scripts will pick it up
automatically, or force it with:
      CONTAINER_RUNTIME=docker make e2e

EOF
}

# require_runtime sets RUNTIME and the RUN/EXEC helpers, or exits with the
# install hint.
require_runtime() {
    local rt
    if ! rt="$(detect_runtime_soft)"; then
        install_hint
        return 1
    fi
    RUNTIME="$rt"
    RUN="$RUNTIME run"
    EXEC="$RUNTIME exec"
    if [ "$RUNTIME" = "podman" ]; then
        RUN="$RUNTIME run --userns=keep-id"
    else
        RUN="$RUNTIME run"
    fi
    return 0
}

# check_podman_dns verifies that podman can resolve names on its own networks.
#
# Podman delegates that to aardvark-dns, a separate package. Some
# distributions ship podman without it (Deepin's does), and the failure is
# confusing: the containers start, but every name lookup fails, so the test
# reports "the gateway did not come up" while the real problem is a missing
# DNS server.
#
# The runtime detection already prefers a runtime that can do the job, so
# this only fires when podman was forced with CONTAINER_RUNTIME=podman.
check_podman_dns() {
    [ "$RUNTIME" = "podman" ] || return 0
    if command -v aardvark-dns >/dev/null 2>&1; then
        return 0
    fi
    cat >&2 <<'EOF'

Podman is installed but aardvark-dns is missing.

Podman delegates DNS on its own networks to aardvark-dns, a separate package.
Without it the containers start but cannot resolve each other by name, and
the test fails with a misleading "the gateway did not come up".

Install it:
  Debian / Ubuntu / Deepin:
      sudo apt-get install -y aardvark-dns
  Fedora / RHEL:
      sudo dnf install -y aardvark-dns

Some distributions do not package it at all. Debian's builds work with
Deepin's netavark:
      curl -O https://deb.debian.org/debian/pool/main/a/aardvark-dns/aardvark-dns_1.4.0-3_amd64.deb
      sudo dpkg -i aardvark-dns_1.4.0-3_amd64.deb

To use Docker instead for now:
      CONTAINER_RUNTIME=docker make e2e

EOF
    return 1
}
