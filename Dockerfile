# Build stage
FROM golang:1.27-alpine AS builder

WORKDIR /build

# Install git for version stamping
RUN apk add --no-cache git

# Configure Go proxy for China mainland
ENV GOPROXY=https://goproxy.cn,direct

# Copy dependency files first for better caching
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

# Build binary with version stamping
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w -X github.com/eomecon/xylem-gateway/internal/cli.version=${VERSION}" \
    -o /xylem ./app

# Runtime stage
FROM alpine:3.20

# git: toolkit sync 要 git clone；curl: /ready 等待与 HEALTHCHECK
RUN apk add --no-cache ca-certificates curl git su-exec

# Create non-root user
RUN adduser -D -u 1000 xylem
USER xylem

WORKDIR /home/xylem

# Copy binary from builder
COPY --from=builder /xylem /usr/local/bin/xylem

# Config directory (mount or copy config.json here)
RUN mkdir -p /home/xylem/.xylem && chown xylem:xylem /home/xylem/.xylem

# Expose gateway port
EXPOSE 10178

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD curl -f http://localhost:10178/health || exit 1

# Default command
ENTRYPOINT ["xylem"]
CMD ["serve", "--addr", ":10178"]
