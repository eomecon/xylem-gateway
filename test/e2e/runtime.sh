#!/usr/bin/env bash
# Container runtime detection for the end-to-end tests.
#
# The tests need a container runtime. Podman is the default because it runs
# rootless and needs no daemon; Docker works too and is used when podman is
# not installed. Override with CONTAINER_RUNTIME=podman|docker.
#
# Sourced by the e2e scripts: it sets RUNTIME and the matching RUN/EXEC
# helper, or explains how to install podman and exits non-zero.

# Detect the runtime once. A caller that wants to check without dying can
# call detect_runtime_soft instead.
detect_runtime_soft() {
    if [ -n "${CONTAINER_RUNTIME:-}" ]; then
        case "$CONTAINER_RUNTIME" in
            podman|docker) echo "$CONTAINER_RUNTIME"; return 0 ;;
            *) echo "CONTAINER_RUNTIME must be podman or docker (got '$CONTAINER_RUNTIME')" >&2; return 1 ;;
        esac
    fi
    if command -v podman >/dev/null 2>&1; then
        echo podman
        return 0
    fi
    if command -v docker >/dev/null 2>&1; then
        echo docker
        return 0
    fi
    return 1
}

# install_hint prints what to do when no runtime is available.
install_hint() {
    cat >&2 <<'EOF'

No container runtime found.

The end-to-end tests need podman (preferred) or docker.

Install podman:
  Debian / Ubuntu / Deepin:
      sudo apt-get install -y podman
  Fedora / RHEL:
      sudo dnf install -y podman
  Arch:
      sudo pacman -S podman
  macOS:
      brew install podman && podman machine start

Podman runs rootless: no daemon, and no root needed for the containers
themselves. After installing, verify with:
      podman info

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
