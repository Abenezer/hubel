SHELL := /bin/bash

GO              ?= go
GOLANGCI_LINT   ?= golangci-lint
GOOSE           ?= goose
SQLC            ?= sqlc
DOCKER_COMPOSE  ?= docker compose

BIN_DIR := bin
API_BIN := $(BIN_DIR)/api

MIGRATIONS_DIR := internal/database/migrations

.PHONY: all build run test test-cover test-integration test-contract bench \
	fmt lint sqlc migrate-up migrate-down seed typesense-init docker-up docker-down

all: build

build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -o $(API_BIN) ./cmd/api

run:
	$(GO) run ./cmd/api/main.go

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

