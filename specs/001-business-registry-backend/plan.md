# Implementation Plan: Business Registry & Directory (Backend)

**Branch**: `001-business-registry-backend` | **Date**: 2026-01-10 | **Spec**: [spec.md](./spec.md)
**Input**: Feature specification from `/specs/001-business-registry-backend/spec.md`

**Note**: This template is filled in by the `/speckit.plan` command. See `.specify/templates/commands/plan.md` for the execution workflow.

## Summary

The Business Registry & Directory backend service provides a single, authoritative source of business identity data for Hubel. It enables business lookup by TIN (Tax Identification Number), fuzzy name-based search, CRUD operations for business records, and bulk import capabilities. The service is designed as a high-performance, read-heavy registry with strict data integrity constraints, serving as the foundational layer for all other Hubel features.

## Technical Context

**Language/Version**: Go 1.25+
**Primary Dependencies**:
- Web Framework: [Fiber](https://gofiber.io/) (Express-inspired web framework)
- Database Driver: [pgx/v5](https://github.com/jackc/pgx) (High-performance PostgreSQL driver)
- Query Builder: [sqlc](https://sqlc.dev/) (Compile-time SQL verification with Go code generation)
- Search Engine: [Typesense](https://typesense.org/) (Fast, typo-tolerant search for fuzzy name lookup)
- Migrations: [Goose](https://github.com/pressly/goose) with go:embed (Embedded migration files)

**Storage**:
- Primary: PostgreSQL (structured business data, ACID guarantees)
- Search Index: Typesense (optimized for fuzzy name search with relevance ranking)

**Authentication**:
- TruAuth (Externalized authentication service)
- No local password storage or user registration logic
- All internal services validate TruAuth API key

**Testing**:
- Unit Tests: Go standard library `testing` package
- Integration Tests: testcontainers-go for PostgreSQL and Typesense
- Contract Tests: API contract validation against OpenAPI spec
- Performance Tests: skip for now

**Target Platform**: Linux server (containerized deployment)
**Project Type**: Backend service (REST API)


**Scale/Scope**:
- Expected data volume: Millions of business records
- Concurrent users: Up to 10,000 during peak hours
- API surface: RESTful endpoints for CRUD + search operations

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

Verify compliance with the Hubel Constitution (`.specify/memory/constitution.md`):

- [x] **Clean Code First**: Architecture uses sqlc for type-safe queries, Fiber for clear routing, and standard Go project structure. Dependencies are minimal and well-established.
- [x] **Performance by Design**: Explicit performance targets defined (100ms TIN lookup, 200ms search). Typesense optimizes fuzzy search. PostgreSQL with pgx provides high-performance data access. Async operations via Fiber's goroutine-based handlers.
- [x] **Rapid Development Flow**: sqlc eliminates ORM complexity while maintaining type safety. Goose with go:embed simplifies migrations. Fiber enables rapid API development. Standard REST patterns avoid over-engineering.
- [x] **Simplicity Over Complexity**: Direct PostgreSQL + Typesense approach is simpler than full-text search in PostgreSQL alone. No custom frameworks. Standard CRUD + search patterns. TruAuth externalization avoids authentication complexity.
- [x] **Repository Structure**: Backend service resides in `/server` workspace per constitution. Frontend (Next.js) in `/web` workspace (out of scope for this backend feature).
- [x] **Testing Standards**: Unit tests with Go stdlib, integration tests with testcontainers-go, contract tests against OpenAPI spec. Performance testing tool selection needed (see research).
- [x] **Code Quality**: Go standard tooling (gofmt, golangci-lint). Quality gates: linter zero warnings, all tests pass, no security vulnerabilities.

**Complexity Justification Required**: No constitution violations. All gates pass.

## Project Structure

### Documentation (this feature)

```text
specs/[###-feature]/
├── plan.md              # This file (/speckit.plan command output)
├── research.md          # Phase 0 output (/speckit.plan command)
├── data-model.md        # Phase 1 output (/speckit.plan command)
├── quickstart.md        # Phase 1 output (/speckit.plan command)
├── contracts/           # Phase 1 output (/speckit.plan command)
└── tasks.md             # Phase 2 output (/speckit.tasks command - NOT created by /speckit.plan)
```

### Source Code (repository root)
<!--
  ACTION REQUIRED: Replace the placeholder tree below with the concrete layout
  for this feature. Delete unused options and expand the chosen structure with
  real paths (e.g., apps/admin, packages/something). The delivered plan must
  not include Option labels.
-->

```text
# Hubel Repository Structure (Backend Focus)

server/                             # Backend workspace (this feature)
├── cmd/
│   └── api/
│       └── main.go                # Application entry point
├── internal/
│   ├── business/                  # Business registry domain
│   │   ├── models.go             # Business entity definitions (sqlc generated)
│   │   ├── repository.go         # Data access interface
│   │   ├── repository_postgres.go # PostgreSQL implementation
│   │   ├── search.go             # Search interface
│   │   ├── search_typesense.go   # Typesense implementation
│   │   └── service.go            # Business logic layer
│   ├── api/
│   │   ├── routes.go             # Fiber route registration
│   │   ├── handlers/
│   │   │   └── business.go       # HTTP handlers for business endpoints
│   │   └── middleware/
│   │       ├── auth.go           # TruAuth validation middleware
│   │       └── logging.go        # Request logging middleware
│   ├── database/
│   │   ├── migrations/           # SQL migration files (go:embed)
│   │   ├── queries/              # sqlc query definitions
│   │   └── sqlc.yaml             # sqlc configuration
│   └── config/
│       └── config.go             # Application configuration
├── pkg/                          # Shared packages (if needed)
│   └── truauth/
│       └── client.go             # TruAuth API client
├── tests/
│   ├── integration/              # Integration tests with testcontainers
│   ├── contract/                 # API contract tests
│   └── benchmark/                # Performance benchmarks
├── api/
│   └── openapi.yaml              # OpenAPI 3.0 specification
├── go.mod
├── go.sum
├── Dockerfile
├── docker-compose.yml            # Local development stack
└── README.md

web/                               # Frontend workspace (out of scope)
├── [Next.js app router structure - not modified by this feature]
```

**Structure Decision**: Standard Go project layout with `internal/` for private packages and `cmd/` for application entry points. The `internal/business/` package encapsulates the business registry domain. sqlc generates type-safe Go code from SQL queries defined in `internal/database/queries/`. Migrations are embedded via go:embed for simplicity. Fiber handles HTTP routing with middleware for auth and logging. Typesense is abstracted behind a search interface for potential future replacement.

## Complexity Tracking

> **Fill ONLY if Constitution Check has violations that must be justified**

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| N/A | No constitution violations | All design decisions align with Hubel Constitution |

---

## Post-Design Constitution Re-Check

*Re-evaluated after Phase 1 design completion*

- [x] **Clean Code First**:
  - Data model uses clear entity definitions with explicit validation rules
  - Repository pattern separates concerns (data access vs. business logic)
  - OpenAPI contract provides self-documenting API
  - sqlc generates type-safe database code (no manual SQL string building)
  - All error responses follow RFC 7807 standard

- [x] **Performance by Design**:
  - Database schema includes strategic indexes (TIN unique, operational_status, created_at)
  - Typesense offloads fuzzy search from PostgreSQL
  - Bulk import uses batching (250 records/transaction) for throughput
  - Async Typesense sync avoids blocking write operations
  - Connection pooling configured (25 max, 5 idle)
  - Performance monitoring queries documented in data-model.md

- [x] **Rapid Development Flow**:
  - sqlc eliminates manual DTO mapping (SQL → Go structs)
  - Goose migrations embedded via go:embed (no external files to manage)
  - Docker Compose provides one-command local setup
  - Quickstart guide enables new developers to run API in <10 minutes
  - Standard REST patterns (no custom protocol)
  - API contract can be used to generate client SDKs

- [x] **Simplicity Over Complexity**:
  - Single Business entity (no over-normalization)
  - Two storage systems (PostgreSQL + Typesense) justified by specific needs
  - Standard Go project layout (cmd/, internal/, tests/)
  - No custom frameworks or abstractions beyond necessary interfaces
  - Soft delete pattern simpler than separate archive table
  - Optimistic locking via updated_at timestamp (simple, no version columns)

**Final Assessment**: All constitution principles upheld. Design is the simplest viable approach for the requirements. No complexity justifications needed.
