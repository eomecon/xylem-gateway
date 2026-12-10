# Xylem Gateway — local shortcuts.
# Recipes clear GOROOT: gvm exports a stale one and Go then reports a version
# mismatch (see AGENTS.md "Known pitfalls").

unexport GOROOT

SHELL   := /bin/bash
BIN     := xylem
PORT    ?= 10178
ADDR    ?= :$(PORT)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed -e 's/^v//' -e 's/-g[0-9a-f]*$$//')
LDVERSION := github.com/eomecon/xylem-gateway/internal/cli.version
LDFLAGS := -X $(LDVERSION)=$(VERSION)


.DEFAULT_GOAL := build
.PHONY: help build run serve tui status gen fmt vet test vuln e2e check dev \
        snapshot clean install-deps docker-build \
        logs shell restart docker-logs \
        verify verify-up verify-down logs-verify shell-verify

## help: list targets
help:
	@echo "Xylem Gateway  (VERSION=$(VERSION))"
	@echo
	@grep -E '^## ' $(MAKEFILE_LIST) | sed -E 's/^## //' \
	  | awk -F': ' '{printf "  make %-13s %s\n", $$1, $$2}'

## build: compile ./app into ./xylem, version stamped from git
build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./app
	@./$(BIN) version

## run: build, then serve on :10178 (override with PORT=8080)
run: build
	./$(BIN) serve --addr $(ADDR)

## serve: start the existing binary without rebuilding
serve:
	./$(BIN) serve --addr $(ADDR)

## tui: build and open the agent → model → config TUI
tui: build
	./$(BIN) tui

## status: build and print gateway status, models, agent config
status: build
	./$(BIN) status

## gen: regenerate app/routes_gen.go from routes/routes.json
gen:
	go run ./tools/genroutes

## fmt: gofmt the tree (commit first — this rewrites files)
fmt:
	gofmt -w $$(find . -name '*.go' -not -path './.git/*')

## vet: go vet across the module
vet:
	go vet ./...

## test: unit tests across the module
test:
	go test ./...

## vuln: scan the module for known vulnerabilities (govulncheck)
#
# Runs locally, not in CI: govulncheck pulls its toolchain from the
# network on every run, so it fails for reasons that have nothing to do with
# the change under test.
#
# The GOTOOLCHAIN pinning matters. With the default "auto", go downloads
# the oldest toolchain that can build govulncheck (1.26.x) and then
# analyses the project with that older one, which fails with "package
# requires newer Go version go1.27". Pinning to the toolchain the project
# is actually built with keeps the analysis on the right Go.
vuln:
	@GOTOOLCHAIN="go$$(go env GOVERSION | sed 's/^go//')" \
		go run golang.org/x/vuln/cmd/govulncheck@latest ./...

## e2e: containerised end-to-end tests (mock upstream, no quota, no network)
#
# Needs podman or docker. The script picks whichever is actually usable —
# podman without aardvark-dns cannot resolve container names, so it falls
# back to docker. CONTAINER_RUNTIME forces one. Against a real upstream:
#
#   E2E_MODE=real E2E_UPSTREAM_URL=... E2E_UPSTREAM_KEY=... \
#   E2E_UPSTREAM_MODEL=... make e2e
e2e:
	@./scripts/e2e.sh

## check: pre-commit gate, same failures as CI
check:
	go run ./tools/genroutes --check
	go build ./...
	go vet ./...
	go test ./...

## dev: rebuild ./xylem whenever a .go file changes (Ctrl-C to stop)
dev:
	@echo "watching *.go — Ctrl-C to stop"
	@snap() { find . -name '*.go' -not -path './.git/*' -print0 | xargs -0 -r stat -c '%Y %s %n' | sort; }; \
	last=$$(snap); $(MAKE) --no-print-directory build; \
	while true; do sleep 1; now=$$(snap); \
	  if [ "$$now" != "$$last" ]; then last=$$now; \
	    if $(MAKE) --no-print-directory build; then echo "rebuilt $$(date +%H:%M:%S)"; \
	    else echo "build failed $$(date +%H:%M:%S)"; fi; \
	  fi; \
	done

## snapshot: cross-compile release tarballs + checksums into dist/ (no publish)
snapshot:
	rm -rf dist && mkdir -p dist
	@set -e; for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do \
	  os=$${target%/*}; arch=$${target#*/}; echo "==> $$os/$$arch"; \
	  if [ "$$os" = windows ]; then out=dist/$(BIN).exe; else out=dist/$(BIN); fi; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
	    go build -trimpath -ldflags "-s -w $(LDFLAGS)" -o "$$out" ./app; \
	  tar -czf "dist/$(BIN)_$${os}_$${arch}.tar.gz" -C dist $$(basename "$$out"); \
	  rm -f "$$out"; \
	done
	@cd dist && sha256sum *.tar.gz > checksums.txt && cat checksums.txt

## clean: remove the binary and dist/
clean:
	rm -rf $(BIN) $(BIN).exe dist

## install-deps: verify go is on PATH
install-deps:
	@go version

## docker: build and start gateway + surrealdb (one-command startup)
# 透传宿主 uid/gid：容器先把 ~/.xylem 属主归位，再降权到同一 uid 运行
export HOST_UID ?= $(shell id -u)
export HOST_GID ?= $(shell id -g)
# 正式 compose：只认 image:，不 build（构建走 docker-compose.build.yml 覆盖层）
COMPOSE := docker compose -f docker-compose.yml
# 本地开发用：正式 compose 只认 image:、不 build；build 覆盖层只多一个 build:，产物打成 image: 的本地 tag
COMPOSE_BUILD := docker compose -f docker-compose.yml -f docker-compose.build.yml

docker:
	@if [ ! -f .env ]; then \
		echo "Creating .env from .env.example..."; \
		cp .env.example .env; \
		echo "Please edit .env to set SURREAL_USER and SURREAL_PASS"; \
	fi
	@mkdir -p $(HOME)/.xylem
	@if [ ! -f $(HOME)/.xylem/config.json ]; then \
		echo "Creating $(HOME)/.xylem/config.json with sample config..."; \
		echo '{"storage":{"surrealdb":{"enable":true,"endpoint":"ws://surrealdb:20202","namespace":"xylem","database":"gateway"}}}' > $(HOME)/.xylem/config.json; \
	fi
	$(COMPOSE_BUILD) build
	$(COMPOSE_BUILD) up -d
	@echo ""
	@echo "Gateway started at http://localhost:10178"
	@echo "SurrealDB started at ws://localhost:20202"
	@echo ""
	@echo "Useful commands:"
	@echo "  docker compose logs -f    # follow logs"
	@echo "  docker compose ps         # check status"
	@echo "  docker compose down       # stop"

## docker-build: build the gateway image (local tag), do not start anything
docker-build:
	$(COMPOSE_BUILD) build

## docker-stop: stop docker containers
docker-stop:
	docker compose down

## logs: follow production gateway logs
logs:
	$(COMPOSE) logs -f gateway

## docker-logs: alias of logs
docker-logs: logs

## shell: exec into the running production gateway container
shell:
	$(COMPOSE) exec gateway sh

## restart: restart the gateway process without rebuilding the image
# 只重启进程、不重建镜像；要换镜像版本请先 make docker（build + up）
restart:
	$(COMPOSE) restart gateway

# ── 验证实例 ──────────────────────────────────────────────────────────
# -p xylem-verify 是隔离的核心：没有它两个实例会用同一个项目名（目录名）互相覆盖容器和网络。
# 端口（10179/20203）、数据目录（~/.xylem-verify）、卷名（surrealdb-data-verify）全部与正式错开。
COMPOSE_VERIFY := docker compose -p xylem-verify -f docker-compose.yml -f docker-compose.verify.yml

## verify: build → start verify stack → wait healthy → smoke → tear down
verify: docker-build
	@set -e; \
	tag="$(VERSION)"; \
	cleanup() { $(COMPOSE_VERIFY) down >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT; \
	echo "==> starting verify stack (image=xylem-gateway:$$tag)"; \
	XYLEM_IMAGE=xylem-gateway:$$tag XYLEM_HOME=$(HOME)/.xylem-verify XYLEM_PORT=10179 XYLEM_SURREAL_PORT=20203 $(COMPOSE_VERIFY) up -d; \
	echo "==> waiting for verify gateway (up to 60s, 10 attempts)"; \
	ok=0; \
	for i in $$(seq 1 10); do \
	  if curl -sf http://127.0.0.1:10179/health >/dev/null 2>&1; then ok=1; break; fi; \
	  echo "  attempt $$i/10 — not ready yet"; \
	  sleep 6; \
	done; \
	if [ $$ok -ne 1 ]; then \
	  echo "==> health check failed — last 30 lines of gateway log:"; \
	  $(COMPOSE_VERIFY) logs --tail=30 gateway || true; \
	  exit 1; \
	fi; \
	echo "==> smoke test"; \
	curl -sf http://127.0.0.1:10179/health >/dev/null || { echo "health not ok"; exit 1; }; \
	code=$$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:10179/v1/models); \
	case "$$code" in 200|401) ;; *) echo "/v1/models returned $$code"; exit 1;; esac; \
	echo "verify ok: image=xylem-gateway:$$tag gateway=10179"

## verify-up: start verify instances (ports 10179/20203, isolated data)
verify-up:
	XYLEM_IMAGE=xylem-gateway:$(VERSION) XYLEM_HOME=$(HOME)/.xylem-verify XYLEM_PORT=10179 XYLEM_SURREAL_PORT=20203 $(COMPOSE_VERIFY) up -d
	@echo ""
	@echo "Verify gateway at http://localhost:10179"
	@echo "Verify SurrealDB at ws://localhost:20203"
	@echo ""

## verify-down: stop verify instances (volumes kept)
verify-down:
	$(COMPOSE_VERIFY) down

## logs-verify: follow verify gateway logs
logs-verify:
	$(COMPOSE_VERIFY) logs -f gateway

## shell-verify: exec into the running verify gateway container
shell-verify:
	$(COMPOSE_VERIFY) exec gateway sh
