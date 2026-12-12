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
.PHONY: help build dev stable tui status gen fmt vet test vuln e2e check \
        snapshot clean install-deps \
        stable-docker stable-docker-down stable-logs stable-shell stable-restart \
        dev-docker dev-docker-down dev-logs dev-shell

## help: list targets
help:
	@echo "Xylem Gateway  (VERSION=$(VERSION))"
	@echo
	@grep -E '^## ' $(MAKEFILE_LIST) | sed -E 's/^## //' \
	  | awk -F': ' '{printf "  make %-19s %s\n", $$1, $$2}'

## build: compile ./app into ./xylem, version stamped from git
build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./app
	@./$(BIN) version

## dev: local binary, verify data (~/.xylem-verify), :10179, hot-reload on *.go (Ctrl-C to stop)
# 最轻的验证入口：不碰 docker，编译后本地跑，改 *.go 自动重建重启。
# 数据目录用 ~/.xylem-verify，和正式 ~/.xylem 隔离；端口 10179，和正式 10178 错开。
DEV_PORT  ?= 10179
DEV_HOME  ?= $(HOME)/.xylem-verify
STABLE_PORT ?= 10178
STABLE_HOME ?= $(HOME)/.xylem

dev:
	@echo "dev: http://localhost:$(DEV_PORT)  data=$(DEV_HOME)  (watching *.go — Ctrl-C to stop)"
	@mkdir -p $(DEV_HOME)
	@snap() { find . -name '*.go' -not -path './.git/*' -print0 | xargs -0 -r stat -c '%Y %s %n' | sort; }; \
	run() { XYLEM_CONFIG_DIR=$(DEV_HOME) ./$(BIN) serve --addr :$(DEV_PORT) & echo $$! > .dev.pid; }; \
	last=$$(snap); $(MAKE) --no-print-directory build || exit 1; run; \
	trap 'kill $$(cat .dev.pid 2>/dev/null) 2>/dev/null; rm -f .dev.pid; exit 0' INT TERM; \
	while true; do sleep 1; now=$$(snap); \
	  if [ "$$now" != "$$last" ]; then last=$$now; \
	    if $(MAKE) --no-print-directory build; then \
	      kill $$(cat .dev.pid 2>/dev/null) 2>/dev/null; sleep 0.3; run; echo "reloaded $$(date +%H:%M:%S)"; \
	    else echo "build failed $$(date +%H:%M:%S)"; fi; \
	  fi; \
	done

## stable: local binary, real data (~/.xylem), :10178 (stop the prod container first)
# 不想用容器时，本地跑正式数据。10178 被正式容器占着，所以先 make stable-docker-down。
stable: build
	@if ss -ltn 2>/dev/null | grep -q ':$(STABLE_PORT) '; then \
	  echo "!! :$(STABLE_PORT) is in use (the prod container?). run 'make stable-docker-down' first, or use 'make dev'."; exit 1; fi
	@mkdir -p $(STABLE_HOME)
	XYLEM_CONFIG_DIR=$(STABLE_HOME) ./$(BIN) serve --addr :$(STABLE_PORT)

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

# 正式栈 (PRODUCTION)：image=xylem-gateway:stable，:10178 / surreal 20202
# 正式环境只认镜像、不 build 源码；这里 build 一份 stable 镜像再起。
# 项目名固定 xylem-gateway（与主工作区起的正式容器同一个），从 worktree 跑也不会起成新栈。
# 透传宿主 uid/gid：容器先把 ~/.xylem 属主归位，再降权到同一 uid 运行
export HOST_UID ?= $(shell id -u)
export HOST_GID ?= $(shell id -g)
PROD_PROJECT := xylem-gateway
COMPOSE := docker compose -p $(PROD_PROJECT) -f docker-compose.yml
COMPOSE_BUILD := docker compose -p $(PROD_PROJECT) -f docker-compose.yml -f docker-compose.build.yml

# 镜像 tag 固定，不跟 git tag（避免 build 与 run 用不同 tag 时 compose 去 registry 拉）：
IMAGE_STABLE := xylem-gateway:stable
IMAGE_DEV    := xylem-gateway:dev

## stable-docker: build image + start PRODUCTION stack (image xylem-gateway:stable, :10178/20202)
stable-docker: .env
	@mkdir -p $(HOME)/.xylem
	@if [ ! -f $(HOME)/.xylem/config.json ]; then \
	  echo "Creating $(HOME)/.xylem/config.json with sample config..."; \
	  echo '{"storage":{"surrealdb":{"enable":true,"endpoint":"ws://surrealdb:20202","namespace":"xylem","database":"gateway"}}}' > $(HOME)/.xylem/config.json; \
	fi
	XYLEM_IMAGE=$(IMAGE_STABLE) XYLEM_PORT=10178 XYLEM_SURREAL_PORT=20202 $(COMPOSE_BUILD) build
	XYLEM_IMAGE=$(IMAGE_STABLE) XYLEM_PORT=10178 XYLEM_SURREAL_PORT=20202 $(COMPOSE_BUILD) up -d
	@echo ""
	@echo "PROD gateway   http://localhost:10178   (image $(IMAGE_STABLE))"
	@echo "PROD SurrealDB ws://localhost:20202"
	@echo "logs: make stable-logs   down: make stable-docker-down"

## stable-docker-down: stop the production stack (volumes kept)
stable-docker-down:
	XYLEM_IMAGE=$(IMAGE_STABLE) $(COMPOSE) down

## stable-logs: follow the production gateway logs
stable-logs:
	$(COMPOSE) logs -f gateway

## stable-shell: exec into the production gateway container
stable-shell:
	$(COMPOSE) exec gateway sh

## stable-restart: restart the production gateway process (no rebuild)
stable-restart:
	$(COMPOSE) restart gateway

# .env: create from .env.example if missing (dependency of stable-docker)
.env:
	@if [ ! -f .env ]; then \
	  echo "Creating .env from .env.example..."; cp .env.example .env; \
	  echo "Please edit .env to set SURREAL_USER and SURREAL_PASS"; \
	fi

# ── 验证实例（docker）──────────────────────────────────────────────────
# -p xylem-verify 隔离项目名；端口 10179/20203、数据 ~/.xylem-verify、卷 surrealdb-data-verify 与正式错开。
# 镜像固定 xylem-gateway:dev，永不触发 registry 拉取。
COMPOSE_VERIFY := docker compose -p xylem-verify -f docker-compose.yml -f docker-compose.verify.yml

## dev-docker: build image + start the VERIFY stack (image xylem-gateway:dev, :10179/20203)
dev-docker:
	@mkdir -p $(HOME)/.xylem-verify
	XYLEM_IMAGE=$(IMAGE_DEV) XYLEM_HOME=$(HOME)/.xylem-verify XYLEM_PORT=10179 XYLEM_SURREAL_PORT=20203 $(COMPOSE_VERIFY) build
	XYLEM_IMAGE=$(IMAGE_DEV) XYLEM_HOME=$(HOME)/.xylem-verify XYLEM_PORT=10179 XYLEM_SURREAL_PORT=20203 $(COMPOSE_VERIFY) up -d
	@echo ""
	@echo "VERIFY gateway   http://localhost:10179   (image $(IMAGE_DEV))"
	@echo "VERIFY SurrealDB ws://localhost:20203"
	@echo "logs: make dev-logs   down: make dev-docker-down"

## dev-docker-down: stop the verify stack (volumes kept)
dev-docker-down:
	XYLEM_IMAGE=$(IMAGE_DEV) $(COMPOSE_VERIFY) down

## dev-logs: follow the verify gateway logs
dev-logs:
	$(COMPOSE_VERIFY) logs -f gateway

## dev-shell: exec into the verify gateway container
dev-shell:
	$(COMPOSE_VERIFY) exec gateway sh
