# battlesship · common tasks. `make help` lists them.
SHELL := /bin/bash
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: help
help: ## list targets
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

.PHONY: setup
setup: ## install web dependencies and the Playwright browser
	cd web && pnpm install --frozen-lockfile && pnpm exec playwright install chromium

.PHONY: gen
gen: ## regenerate Go/TS/CSS from design/*.json
	go run ./cmd/gen

.PHONY: gen-check
gen-check: ## fail if generated files are stale
	go run ./cmd/gen -check

.PHONY: web
web: ## build the web client into web/dist (embedded by the binary)
	cd web && pnpm build

.PHONY: build
build: web ## build the single binary into bin/battlesship
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/battlesship ./cmd/battlesship

.PHONY: dev
dev: ## run Go (air, :8080 + :2222) and Vite (:5173) together
	@trap 'kill 0' EXIT; \
	  go tool air -c .air.toml & \
	  (cd web && pnpm dev) & \
	  wait

.PHONY: test
test: ## Go tests (race) + web unit tests
	go test -race ./...
	cd web && pnpm test

.PHONY: e2e
e2e: web ## end-to-end tests against the real binary
	cd web && pnpm test:e2e

.PHONY: lint
lint: ## Go and web linters
	go tool golangci-lint run ./...
	cd web && pnpm lint && pnpm typecheck

.PHONY: botbench
botbench: ## measure the bots and rewrite docs/bots.md
	go run ./cmd/botbench > docs/bots.md

.PHONY: golden
golden: ## refresh TUI golden files and the shared sonar fixture
	go test ./internal/tui -update -update-fixture

.PHONY: ssh
ssh: ## connect to the local dev server
	ssh -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null localhost

.PHONY: check
check: gen-check lint test e2e ## everything CI runs
