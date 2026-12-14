# Riskwatch developer tasks. Run `make help` for a list.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --verify -q HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG     := github.com/Soup9x/Riskwatch/internal/version
LDFLAGS := -s -w -X '$(PKG).Version=$(VERSION)' -X '$(PKG).Commit=$(COMMIT)' -X '$(PKG).Date=$(DATE)'

.PHONY: help all build web web-deps go-build run dev test test-go test-web lint lint-go lint-web gen gen-check docker clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-12s %s\n", $$1, $$2}'

all: lint test build ## Lint, test and build everything

build: web go-build ## Build the frontend and the riskwatch binary

web-deps:
	cd web && npm ci

web: ## Build the frontend into web/dist
	cd web && npm run build

go-build: ## Build bin/riskwatch (embeds whatever is in web/dist)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/riskwatch ./cmd/riskwatch

run: go-build ## Run the server with ./data as the data dir
	RISKWATCH_DATA_DIR=./data ./bin/riskwatch serve

dev: ## Run the Vite dev server (proxies /api to :9191)
	cd web && npm run dev

test: test-go test-web ## Run all tests

test-go:
	go test -race ./...

test-web:
	cd web && npm test

lint: lint-go lint-web ## Run all linters and type checks

lint-go:
	golangci-lint run ./...

lint-web:
	cd web && npm run typecheck && npm run lint

gen: ## Regenerate the typed API client from api/openapi.yaml
	cd web && npm run gen:api

gen-check: gen ## Fail if the generated client is out of date
	git diff --exit-code -- web/src/api/schema.d.ts

docker: ## Build the Docker image riskwatch:dev
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t riskwatch:dev .

clean:
	rm -rf bin web/dist/assets web/dist/index.html web/dist/favicon.svg
