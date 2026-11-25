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
│   ├── crawler/                # Directory ingestion CLI (manual, opt-in)
│   │   ├── main.go
│   │   └── status.go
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
make build-crawler   # Build ./bin/crawler
make run             # Run API with go run
make crawler-dry     # Dry-run the AddisBiz crawler (20 detail pages)
make crawler-status  # Latest AddisBiz run status as JSON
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

## Directory ingestion

AddisBiz listings are ingested by a separate `crawler` binary. It is **manual and
opt-in**: the API never calls it, nothing schedules it, and plain
`docker compose up` does not start it. Run **one crawler process per source**; a
Postgres advisory lock enforces this, and a second process exits with status 1.

`run` and `reindex` apply migrations in-process. `status`, `retry`, and `reindex`
build only the runtime they need, so they work without the full write path.

### First run

From `server/`:

```bash
make docker-up
# or: docker compose up -d postgres typesense

export DATABASE_URL="postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable"
export TYPESENSE_URL="http://localhost:8108"
export TYPESENSE_API_KEY="dev-xyz123"
export CRAWLER_CONTACT_URL="https://hubel.example/bot"   # your real contact page or address

# Migrations must run before typesense-init: the tool reads business tables.
# The crawler also applies migrations during run/reindex, but a brand-new
# database needs this explicit step first.
make migrate-up

# Required once before the first limited run. Recreates the "businesses"
# collection so nullable tin, data_source, and sources are supported, then
# indexes existing business rows.
make typesense-init
```

`CRAWLER_CONTACT_URL` is required by `run` and is appended to the
`HubelBot/1.0` user agent, so use a real contact before touching the live site.

Start with a dry run:

```bash
make crawler-dry
# equivalent to:
go run ./cmd/crawler run --source addisbiz --dry-run --max-details 20
```

A dry run fetches and parses pages and prints one JSON record per line. It writes
no crawl state and publishes or indexes nothing: no run, work item, usage row,
business, or search document. Review names, phones, categories, and websites in
the output.

Then do a limited real run:

```bash
go run ./cmd/crawler run --source addisbiz --max-details 200
# or cap HTTP attempts instead:
go run ./cmd/crawler run --source addisbiz --max-requests 500
```

A limited run uses the real write path (publish plus Typesense indexing), so check
API reads, search results, and claim creation before running the full directory.

Watch progress with:

```bash
make crawler-status
# equivalent to:
go run ./cmd/crawler status --source addisbiz --json
```

### Pause and resume

Send `SIGINT` or `SIGTERM` (`Ctrl-C`, `docker stop`). The crawler stops before
committing the in-flight item, marks the run `paused`, releases the advisory lock,
and exits 0. The in-flight item stays `running` until `CRAWLER_LEASE_TIMEOUT`
expires and a `--resume` of that run reclaims it.

Find the run id in `status` output, then resume:

```bash
go run ./cmd/crawler run --source addisbiz --resume <run-id>
```

`--new` abandons the incomplete run (marking it `cancelled`) and starts over;
queued work in the old run is not continued. A source may have only one
incomplete (`running` or `paused`) run. If `run` reports an incomplete run,
either resume it with `--resume <run-id>` or explicitly abandon it with `--new`.

### Retry failed items

```bash
go run ./cmd/crawler retry --source addisbiz              # latest run
go run ./cmd/crawler retry --source addisbiz --run <id>   # specific run
```

`retry` resets only the run's `failed` work items back to `queued`; it does not
change the run's status. Use it on a `paused` run and then `--resume` that run.
It cannot reopen a `completed` run: for a completed run, start a new run instead.

### Reindex

```bash
go run ./cmd/crawler reindex --source addisbiz
go run ./cmd/crawler reindex --source addisbiz --limit 1000
```

`reindex` repairs stale search records only: rows that were never indexed or whose
source data was applied after their last index. It is not a full rebuild and cannot
refresh an already-indexed document or recreate a wiped collection. To recreate the
collection and index existing business rows, run `make typesense-init` after
migrations. Neither command fetches AddisBiz. `reindex` takes the per-source
advisory lock with a try-lock and refuses to run while a crawl owns that source;
wait for the crawl to finish (or pause it) before reindexing.

### Daily request budget

`CRAWLER_DAILY_REQUEST_BUDGET` defaults to **100,000 requests per UTC calendar
day**. Every attempt recorded by a completed work item counts, including retries,
and the count is tracked in `crawl_usage`, so a resumed run continues the same
day's total. Robots fetches, dry-run traffic, and attempts from interrupted items
are not recorded, so treat the budget as a lower bound on outbound traffic. When
the cap is reached the run pauses cleanly; `--resume` it after the next UTC day
starts.

`CRAWLER_ENABLED=false` is the kill switch: `run` marks the run `paused` and exits
without fetching. Starting a default/new run while disabled still creates a run
and leaves it paused; while that paused run exists, a normal run is refused.
Re-enable the crawler and `--resume` that run, or abandon it with `--new`.

### Robots, rate, and terms

- **User agent:** `HubelBot/1.0 (+<CRAWLER_CONTACT_URL>)` on every request. Never
  impersonate a browser.
- **Rate:** one in-flight request per process, with a minimum start interval of
  `CRAWLER_MIN_INTERVAL` (default `1s`). Default concurrency is 1; do not raise it
  without a clean full run.
- **Robots:** fetch and cache `robots.txt` lazily on the first request to each
  host, skip paths disallowed for our user agent, and stop the run if the whole
  site becomes disallowed.
- **AI-training agents:** AddisBiz robots allows `*` for search/reference
  (`search=yes, ai-train=no, use=reference`) and disallows AI-training crawlers by
  name (for example `ClaudeBot`, `GPTBot`, `anthropic-ai`, `Claude-Web`). Use the
  `HubelBot` identity only; never send an AI-training user agent.
- **Terms:** read public pages only. If the site operator objects, stop the run.
- **Failures:** 404/410 items are skipped. The blocked set is `401/403/417/429`;
  five consecutive blocked responses, or more than 50% errors in the last 50
  requests, pause outbound requests for an hour by default. A rate-limited fetch
  queues the item for a backoff, marks the run `paused`, and exits, so the operator
  must `--resume` it later. Wait rather than lowering the interval and retrying
  immediately.
- **Permanent errors:** unexpected 4xx responses, off-site redirects, and
  oversized bodies are terminal after one work attempt. They are marked `failed`
  (or `skipped` for off-site/size) with the error text and are never requeued.
  `CRAWLER_MAX_ATTEMPTS` applies at the work-item layer; the fetch client also
  retries transient HTTP failures inside one work attempt, so the worst case per
  item is bounded but multiplicative (work attempts × HTTP attempts).

### Crash recovery and leases

A `SIGKILL`, OOM, or reboot can leave a claimed work item `running`. On every
`run` or `--resume` startup, and while idle, the crawler resets `running` items
whose `crawl_work.started_at` is older than `CRAWLER_LEASE_TIMEOUT` (default
`15m`) back to `queued`. Reclaim is keyed to the work item's own start time, not
the run heartbeat; safety comes from the one-process-per-source advisory lock,
which prevents a second process from racing a live crawler. That lock is released
when the process dies, so no manual cleanup is needed: just resume the run.

### Running in Docker

The compose `crawler` service is gated behind a profile, so it is never part of a
plain `docker compose up`:

```bash
docker compose --profile crawler up crawler
```

The service runs `/crawler` with `run --source addisbiz` and already sets
`DATABASE_URL`, `TYPESENSE_URL`, `TYPESENSE_API_KEY`, `CRAWLER_CONTACT_URL`,
`CRAWLER_ENABLED`, and `CRAWLER_DAILY_REQUEST_BUDGET` for local development.
Replace the placeholder contact URL before a real crawl. There is no restart
policy: a clean exit or pause is final, and reruns are manual.

Because there is one crawler process per source, use a separate service (or
one-off container) per source. Use one-off containers for the other commands;
arguments after the service name replace the default `command` and are passed to
the `/crawler` entrypoint:

```bash
docker compose --profile crawler run --rm crawler status --source addisbiz
docker compose --profile crawler run --rm crawler retry --source addisbiz
docker compose --profile crawler run --rm crawler reindex --source addisbiz
```

There is no cron in v1; systemd or a one-off container is enough.

### Monthly rerun

The monthly rerun is **manual**. There is no cron or scheduler. A rerun updates
names, phones, and websites and adds new listings; it does not remove listings
that have disappeared. Keep the `crawl_runs` rows as the audit trail for what was
fetched and when.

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
