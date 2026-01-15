# Hubel Business Registry API (Backend)

## Overview

The Hubel Business Registry API is the authoritative backend service for
business identity data and onboarding flows. It provides:

- Exact TIN lookup for verification
- Fuzzy name-based search via Typesense
- CRUD operations for business records
- High-throughput bulk import of official business data
- Business membership and claims (onboarding)
- Editable public business profiles with completion + publish gating

This service is implemented in Go 1.25+ and is designed as a read-heavy, low-latency registry
backed by PostgreSQL and Typesense.

---

## Architecture

### Components

- **API Server**: Go + Fiber HTTP server (`/api/v1/...` routes)
- **Database**: PostgreSQL (registry + onboarding tables)
- **Search Index**: Typesense collection `businesses` for fuzzy name search
- **Auth**: TruAuth service via reusable client and Fiber middleware
- **Migrations**: Goose SQL migrations embedded and executed at startup / via CLI

### Logical Flow (simplified)

```text
Client → Fiber HTTP API → Business domain (repository + search) →
  PostgreSQL (source of truth) & Typesense (search index)
```

TIN lookup always hits PostgreSQL for authoritative data. Name search uses Typesense with
eventual consistency (writes first to PostgreSQL, then asynchronously to Typesense).

---

## Project Layout

All backend code for this feature lives under the `server/` workspace:

```text
server/
├── cmd/
│   ├── api/                    # API server entry point
│   │   └── main.go
│   └── tools/
│       ├── init-typesense/    # Typesense collection initialization tool
│       │   └── main.go
│       └── seed.go            # Test data seeding tool
├── internal/
│   ├── api/
│   │   ├── routes.go          # Route registration
│   │   ├── errors.go          # RFC 7807 error types
│   │   ├── error_handler.go   # Error → HTTP response mapping
│   │   ├── handlers/
│   │   │   ├── business.go    # Business HTTP handlers
│   │   │   └── health.go      # Health handler
│   │   └── middleware/
│   │       ├── auth.go        # TruAuth auth middleware
│   │       └── logging.go     # Structured logging middleware
│   ├── business/              # Registry domain (existing)
│   │   ├── models.go
│   │   ├── repository.go
│   │   ├── repository_postgres.go
│   │   ├── search.go
│   │   ├── search_typesense.go
│   │   ├── csv_parser.go
│   │   ├── validation.go
│   │   └── validation_test.go
│   ├── membership/            # NEW: claim/ownership domain (onboarding)
│   ├── profile/               # NEW: onboarding profile domain
│   ├── config/
│   │   └── config.go          # Env-based configuration loading
│   └── database/
│       ├── connection.go      # DB connection setup
│       ├── migrations.go      # Migration helpers
│       ├── models.go          # sqlc-generated models
│       ├── querier.go         # sqlc interfaces
│       ├── businesses.sql.go  # sqlc-generated queries
│       ├── copyfrom.go        # Bulk import helpers
│       ├── migrations/
│       │   └── 001_create_businesses_table.sql
│       └── queries/
│           └── businesses.sql
├── pkg/
│   └── truauth/               # TruAuth client
├── tests/
│   ├── contract/              # API contract tests
│   ├── integration/           # Integration tests (Postgres + Typesense)
│   └── benchmark/             # Performance benchmarks
├── docker-compose.yml         # Local dev stack
├── Dockerfile                 # Production build
├── go.mod
├── go.sum
├── .golangci.yml              # Linter configuration
├── .air.toml                  # Hot reload config (development)
└── Makefile                   # Common developer commands
```

For detailed design, see the feature docs under `specs/001-business-registry-backend/`.

---

## Getting Started

### 1. Prerequisites

- Go 1.25+
- Docker + Docker Compose
- PostgreSQL and Typesense images pulled by Docker
- `golangci-lint` (for linting)

### 2. Configure Environment

Copy the example environment file and adjust values as needed:

```bash
cd server
cp .env.example .env.development
```

Key variables (see `.env.example` for full list):

- `DATABASE_URL` – PostgreSQL connection string
- `TYPESENSE_URL`, `TYPESENSE_API_KEY` – Typesense endpoint and API key
- `TRUAUTH_URL` – TruAuth service base URL
- `BULK_IMPORT_BATCH_SIZE` – Batch size for bulk import operations

### 3. Start Local Infrastructure

```bash
cd server
docker compose up -d postgres typesense
```

Verify services:

```bash
docker compose ps
```

### 4. Run Database Migrations

```bash
export DATABASE_URL="postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable"
go install github.com/pressly/goose/v3/cmd/goose@latest
goose -dir internal/database/migrations postgres "$DATABASE_URL" up
```

### 5. Initialize Typesense Collection

```bash
go run ./cmd/tools/init-typesense/main.go
```

### 6. Run the API Server

Development (with [Air](https://github.com/cosmtrek/air)):

```bash
air
```

Or directly with Go:

```bash
go run ./cmd/api/main.go
```

The server listens on `:3000` by default (`PORT` env var).

---

## Makefile Commands

From the `server/` directory you can use the provided `Makefile`:

```bash
make build           # Build ./bin/api
make run             # Run API with go run
make test            # Run all unit + integration tests (default tags)
make test-integration
make test-contract
make bench           # Run benchmarks
make lint            # Run golangci-lint
make fmt             # go fmt ./...
make migrate-up      # Apply DB migrations
make migrate-down    # Roll back last migration
make seed            # Seed sample business data
make typesense-init  # Initialize Typesense collection
make docker-up       # Start postgres + typesense
make docker-down     # Stop services
```

See the `Makefile` for the exact commands and environment expectations.

---

## API Usage Examples

All endpoints are prefixed with `/api/v1`.

### Health Check

```bash
curl http://localhost:3000/api/v1/health
```

### Create Business

```bash
curl -X POST http://localhost:3000/api/v1/businesses \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer dev-api-key' \
  -d '{
    "tin": "1234567890",
    "registered_name": "Addis Ababa Coffee Export PLC",
    "trade_name": "AA Coffee",
    "business_type": "private_limited_company",
    "registration_date": "2020-01-15",
    "address": "Bole Road, Addis Ababa, Ethiopia",
    "contact_phone": "+251911234567",
    "contact_email": "contact@aacoffee.et"
  }'
```

### Lookup Business by TIN

```bash
curl http://localhost:3000/api/v1/businesses/tin/1234567890
```

### Search Businesses by Name

```bash
curl "http://localhost:3000/api/v1/businesses/search?q=coffee"
```

### List Businesses (with pagination)

```bash
curl "http://localhost:3000/api/v1/businesses?limit=10&offset=0"
```

### Update Business

```bash
curl -X PUT http://localhost:3000/api/v1/businesses/{id} \
  -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer dev-api-key' \
  -d '{
    "registered_name": "Updated Name",
    "address": "New Address",
    "operational_status": "active"
  }'
```

### Soft Delete Business

```bash
curl -X DELETE http://localhost:3000/api/v1/businesses/{id} \
  -H 'Authorization: Bearer dev-api-key'
```

### Bulk Import Businesses (CSV)

```bash
curl -X POST http://localhost:3000/api/v1/businesses/bulk-import \
  -H 'Content-Type: text/csv' \
  -H 'Authorization: Bearer dev-api-key' \
  --data-binary @sample-businesses.csv
```

For full contract details, refer to the OpenAPI spec at
`specs/001-business-registry-backend/contracts/openapi.yaml`.

---

## Testing & Quality

- **Unit tests**: Go `testing` package for validation, repository logic, and helpers
- **Integration tests**: `server/tests/integration` using testcontainers-go
- **Contract tests**: `server/tests/contract` validating API behavior against OpenAPI
- **Benchmarks**: `server/tests/benchmark` for bulk import throughput and latency
- **Linting**: `golangci-lint` configured via `.golangci.yml` (target: zero warnings)

Common commands:

```bash
go test ./...
go test -tags=integration ./tests/integration/...
go test ./tests/contract/...
golangci-lint run
```

---

## Observability & Logging

- Structured JSON logs via zerolog
- Request-scoped logging middleware attaches request IDs and context
- Recommended to forward logs to a central system (e.g., Loki, ELK)

Performance and behavior targets are defined in the feature spec under
`specs/001-business-registry-backend/spec.md`.
