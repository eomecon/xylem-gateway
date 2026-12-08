# Containerfile for the agent under test.
#
# The agent runs inside the container on purpose: it is the piece that
# cannot be isolated by the gateway's own sandbox. Its HOME is a directory
# inside the image, so the settings it writes never reach the host's
# ~/.claude.
#
# Two agents, one image: the base is Node (both of them are Node programs),
# and the one that is installed is chosen with a build argument.

FROM docker.io/library/node:22-alpine

ARG AGENT=claude

# The agent runs as the user that invoked the test, not as root. Two reasons:
# the files it writes are then owned by that user on the host, and the test
# does not need sudo to clean up after itself. The default is 1000; the test
# script passes the caller's own id.
ARG UID=1000
ARG GID=1000

WORKDIR /opt/agent

# The agent is installed globally so it is on PATH. The version is pinned
# by the build argument so a test run is reproducible.
ARG CLAUDE_VERSION=2.1.339
ARG CODEX_VERSION=latest

RUN if [ "$AGENT" = "claude" ]; then \
        npm install -g "@anthropic-ai/claude-code@${CLAUDE_VERSION}"; \
    else \
        npm install -g "@openai/codex@${CODEX_VERSION}"; \
    fi

# The agent's home lives in the image, not on a mounted volume: whatever it
# writes stays here. /data is the writable place for the shared pieces.
ENV HOME=/opt/home \
    CLAUDE_SETTINGS=/opt/home/.claude/settings.json \
    XDG_CONFIG_HOME=/opt/home/.config \
    NPM_CONFIG_CACHE=/opt/npm-cache

RUN mkdir -p /opt/home/.claude /opt/home/.config /data && \
    chown -R ${UID}:${GID} /opt/home /data && \
    addgroup -g ${GID} -S e2e 2>/dev/null || true && \
    adduser -u ${UID} -G e2e -S -h /opt/home e2e 2>/dev/null || true

WORKDIR /data

ENTRYPOINT ["sh", "-c"]
CMD ["claude --version"]
