SHELL := /bin/bash

GO              ?= go
GOLANGCI_LINT   ?= golangci-lint
GOOSE           ?= goose
SQLC            ?= sqlc
DOCKER_COMPOSE  ?= docker compose

BIN_DIR := bin
API_BIN := $(BIN_DIR)/api
CRAWLER_BIN := $(BIN_DIR)/crawler

MIGRATIONS_DIR := internal/database/migrations

.PHONY: all build build-crawler run crawler-dry crawler-status test test-cover test-integration test-contract bench \
	fmt lint sqlc migrate-up migrate-down seed typesense-init docker-up docker-down

all: build

build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -o $(API_BIN) ./cmd/api

build-crawler:
	@mkdir -p $(BIN_DIR)
	$(GO) build -o $(CRAWLER_BIN) ./cmd/crawler

run:
	$(GO) run ./cmd/api/main.go

crawler-dry:
	$(GO) run ./cmd/crawler run --source addisbiz --dry-run --max-details 20

crawler-status:
	$(GO) run ./cmd/crawler status --source addisbiz --json

test:
	$(GO) test ./...

test-cover:
	$(GO) test -cover ./...

test-integration:
	$(GO) test -tags=integration ./tests/integration/...

test-contract:
	$(GO) test ./tests/contract/...

bench:
	$(GO) test -bench=. ./tests/benchmark/...

fmt:
	$(GO) fmt ./...

lint:
	$(GOLANGCI_LINT) run

sqlc:
	$(SQLC) generate

migrate-up:
	@if [ -z "$$DATABASE_URL" ]; then \
		echo "DATABASE_URL is not set" >&2; \
		exit 1; \
	fi
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$$DATABASE_URL" up

migrate-down:
	@if [ -z "$$DATABASE_URL" ]; then \
		echo "DATABASE_URL is not set" >&2; \
		exit 1; \
	fi
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$$DATABASE_URL" down

seed:
	$(GO) run ./cmd/tools/seed.go --count 100

typesense-init:
	$(GO) run ./cmd/tools/init-typesense/main.go

docker-up:
	$(DOCKER_COMPOSE) up -d postgres typesense

docker-down:
	$(DOCKER_COMPOSE) down

