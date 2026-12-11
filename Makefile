.PHONY: build web test test-integration test-perf e2e cover lint vuln image image-size up down pushrelay

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

build: web ## Build the binary with the web frontend embedded
	CGO_ENABLED=0 go build -trimpath -tags embedweb \
		-ldflags "-s -w -X github.com/mailsail-app/mailsail/internal/version.Version=$(VERSION)" \
		-o bin/mailsail ./cmd/mailsail

web: ## Build the frontend into internal/webui/dist
	pnpm --dir web install --frozen-lockfile
	pnpm --dir web build

test: ## Unit tests (no Docker needed)
	go test ./...
	pnpm --dir web test

test-integration: ## Unit + integration tests (needs Docker)
	go test -tags integration -count=1 ./...

test-perf: ## Performance acceptance tests: 1M messages, load, idle memory (needs Docker, ~15 min)
	MAILSAIL_PERF=1 go test -tags integration -count=1 -timeout 60m -v -run 'TestPerf|TestIdleMemory' ./internal/api/ ./cmd/mailsail/

e2e: ## Playwright suite against a full server (needs Docker)
	pnpm --dir web build
	pnpm --dir web exec playwright install chromium
	pnpm --dir web e2e

cover: ## All tests with coverage thresholds (needs Docker)
	./scripts/coverage.sh

lint:
	go vet -tags integration ./...
	go run honnef.co/go/tools/cmd/staticcheck@latest -tags integration ./...
	pnpm --dir web lint
	pnpm --dir web typecheck

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
	pnpm --dir web audit --audit-level high

pushrelay: ## Build the push relay
	go build -trimpath -o bin/pushrelay ./pushrelay/cmd/pushrelay

image: ## Local single-arch image
	docker build -t mailsail:local --build-arg VERSION=$(VERSION) .

image-size: ## Multi-arch build + compressed size check
	./scripts/check-image-size.sh

up:
	docker compose up -d --build

down:
	docker compose down
