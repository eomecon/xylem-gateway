# Xylem Gateway — local shortcuts.
# Recipes clear GOROOT: gvm exports a stale one and go/xgo then report a version
# mismatch (see AGENTS.md "Known pitfalls").

unexport GOROOT

SHELL   := /bin/bash
BIN     := xylem
PORT    ?= 10178
ADDR    ?= :$(PORT)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed -e 's/^v//' -e 's/-g[0-9a-f]*$$//')
LDVERSION := github.com/eomecon/xylem-gateway/internal/cli.version
LDFLAGS := -X $(LDVERSION)=$(VERSION)

# Packages that own a generated xgo_autogen.go. Leaf packages first: ./internal/core
# imports modelspec, so its .go must be regenerated before core is compiled.
XGO_PKGS := ./internal/modelspec \
            ./internal/core ./internal/protocol ./internal/httpapi \
            ./internal/install ./internal/web ./internal/cli ./internal/i18n

.DEFAULT_GOAL := build
.PHONY: help build run serve tui status gen autogen fmt vet test check dev \
        snapshot clean clean-gen install-deps

## help: list targets
help:
	@echo "Xylem Gateway  (VERSION=$(VERSION))"
	@echo
	@grep -E '^## ' $(MAKEFILE_LIST) | sed -E 's/^## //' \
	  | awk -F': ' '{printf "  make %-13s %s\n", $$1, $$2}'

## build: compile ./app into ./xylem, version stamped from git
build:
	xgo build -ldflags "$(LDFLAGS)" -o $(BIN) ./app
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

## gen: regenerate app/*.yap from routes/routes.json
gen:
	go run ./tools/genroutes

## autogen: refresh xgo_autogen.go per package — run after editing any .xgo
autogen:
	@for pkg in $(XGO_PKGS); do echo "==> $$pkg"; xgo build "$$pkg" || exit 1; done

## fmt: format XGo sources (reformats the tree — commit first)
fmt:
	xgo fmt $(XGO_PKGS) ./app

## vet: go vet across the module
vet:
	go vet ./...

## test: unit tests across the module
test:
	go test ./...

## check: pre-commit gate, same failures as CI
check:
	go run ./tools/genroutes --check
	go build ./...
	go vet ./...
	go test ./...

## dev: rebuild ./xylem whenever a .xgo/*_test.go file changes (Ctrl-C to stop)
dev:
	@echo "watching .xgo / *_test.go — Ctrl-C to stop"
	@snap() { find . \( -name '*.xgo' -o -name '*_test.go' \) -not -path './.git/*' -print0 | xargs -0 -r stat -c '%Y %s %n' | sort; }; \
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

## clean-gen: delete generated files — destructive, commit before running
clean-gen:
	xgo clean $(XGO_PKGS) ./app

## install-deps: verify xgo / go are on PATH
install-deps:
	@command -v xgo >/dev/null || { echo "xgo missing: go install github.com/goplus/xgo/cmd/xgo@latest"; exit 1; }
	@xgo version && go version
