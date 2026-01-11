# Research & Technical Decisions: Business Registry Backend

**Feature**: Business Registry & Directory (Backend)  
**Branch**: `001-business-registry-backend`  
**Date**: 2026-01-10

## Overview

This document consolidates research findings and technical decisions made during the planning phase for the Business Registry Backend. Each decision includes rationale and alternatives considered.

---

## 1. Performance Testing Tool Selection

### Decision: Vegeta + k6

**Rationale**:
- **Vegeta**: Simple, Go-native HTTP load testing tool for basic throughput and latency testing
  - Easy to integrate into CI/CD pipelines
  - Minimal dependencies (single binary)
  - Good for quick smoke tests and basic performance validation
  - Reports P50, P95, P99 latency metrics required by success criteria
  
- **k6**: JavaScript-based load testing for complex scenarios
  - Scripting capabilities for multi-step workflows (e.g., create business → search by name)
  - Better for bulk import performance testing (file upload simulation)
  - Cloud integration options for distributed load testing
  - Excellent reporting and visualization

**Alternatives Considered**:
- **Apache JMeter**: Too heavyweight and complex for our needs. Java dependency adds friction.
- **Gatling**: Scala-based, steeper learning curve. Overkill for API load testing.
- **wrk**: Fast but limited scripting capabilities. Hard to model realistic workflows.
- **Go's built-in benchmarking**: Good for unit-level benchmarks but insufficient for full API load testing.

**Implementation Plan**:
- Use Vegeta for basic endpoint benchmarks (integrated into `tests/benchmark/`)
- Use k6 for comprehensive performance testing scenarios
- Define performance test suite covering:
  - TIN lookup under concurrent load (verify <100ms p95)
  - Name search performance (verify <200ms p95)
  - Bulk import throughput (verify ≥10k records/min)
  - Concurrent operations (verify 10k simultaneous requests)

---

## 2. Database Schema Design Patterns

### Decision: Simple relational schema with strategic indexing

**Rationale**:
- **Single `businesses` table** for core data (no premature normalization)
- **Indexes on TIN (unique) and created_at (audit queries)**
- **PostgreSQL MVCC** handles concurrent reads/writes naturally
- **Row-level locking** for update isolation (PostgreSQL default)
- **Soft delete pattern** (`deleted_at` column) for audit trail

**Schema Essentials**:
```sql
CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tin VARCHAR(50) NOT NULL UNIQUE,
    registered_name VARCHAR(255) NOT NULL,
    trade_name VARCHAR(255),
    business_type VARCHAR(50) NOT NULL,
    operational_status VARCHAR(20) NOT NULL DEFAULT 'active',
    registration_date DATE NOT NULL,
    address TEXT NOT NULL,
    contact_phone VARCHAR(20),
    contact_email VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX idx_businesses_tin ON businesses(tin) WHERE deleted_at IS NULL;
CREATE INDEX idx_businesses_created_at ON businesses(created_at);
CREATE INDEX idx_businesses_operational_status ON businesses(operational_status) WHERE deleted_at IS NULL;
```

**Alternatives Considered**:
- **Separate address table**: Over-normalization for MVP. Single TEXT field sufficient.
- **JSONB for flexible fields**: Adds complexity. All required fields are known upfront.
- **Hard delete**: Loses audit trail. Soft delete better for compliance and recovery.
- **Auto-incrementing integer IDs**: UUIDs avoid coordination in distributed systems and prevent ID enumeration attacks.

---

## 3. Typesense Integration Pattern

### Decision: Dual-write with eventual consistency

**Rationale**:
- **Write to PostgreSQL first** (source of truth)
- **Async sync to Typesense** (via background worker or trigger)
- **Accept eventual consistency** for search (PostgreSQL always authoritative)
- **Typesense schema mirrors business fields** needed for search/display

**Sync Strategy**:
```
1. Write operation to PostgreSQL (transactional)
2. On success, enqueue Typesense sync job
3. Background worker processes queue, updates Typesense
4. On Typesense failure: log error, retry with exponential backoff
5. TIN lookups always hit PostgreSQL (authoritative, fastest)
6. Name searches hit Typesense (optimized for fuzzy matching)
```

**Alternatives Considered**:
- **Synchronous dual-write**: Slower write operations, introduces partial failure complexity
- **Change Data Capture (CDC)**: Overkill for MVP. Debezium/Kafka adds significant complexity.
- **PostgreSQL full-text search only**: Lacks typo tolerance and advanced ranking of Typesense
- **Typesense as single source**: Not ACID-compliant, unsuitable for financial/legal data

**Typesense Schema**:
```json
{
  "name": "businesses",
  "fields": [
    {"name": "id", "type": "string"},
    {"name": "tin", "type": "string", "facet": true},
    {"name": "registered_name", "type": "string"},
    {"name": "trade_name", "type": "string", "optional": true},
    {"name": "business_type", "type": "string", "facet": true},
    {"name": "operational_status", "type": "string", "facet": true}
  ],
  "default_sorting_field": "registered_name"
}
```

---

## 4. TruAuth Integration Approach

### Decision: Middleware-based API key validation

**Rationale**:
- **TruAuth centralizes authentication** (no local password storage)
- **Fiber middleware intercepts requests** before reaching handlers
- **API key validated against TruAuth service** (caching recommended)
- **Role-based access control (RBAC)** handled by TruAuth responses

**Middleware Flow**:
```
1. Extract API key from Authorization header (Bearer token)
2. Check in-memory cache (5-minute TTL)
3. If cache miss: call TruAuth validation endpoint
4. TruAuth returns user identity + permissions
5. Store in request context for handlers
6. On invalid key: return 401 Unauthorized
```

**Alternatives Considered**:
- **JWT tokens**: TruAuth may provide JWTs, in which case validate signature locally (faster)
- **Session-based auth**: Stateful, doesn't fit microservice architecture
- **OAuth2 flow**: Overkill for internal service-to-service communication
- **Direct database user table**: Violates requirement to externalize auth

**TruAuth Client Interface**:
```go
type TruAuthClient interface {
    ValidateAPIKey(ctx context.Context, apiKey string) (*UserIdentity, error)
    RefreshCache() error
}

type UserIdentity struct {
    UserID      string
    Roles       []string
    Permissions []string
}
```

---

## 5. Bulk Import Strategy

### Decision: Streaming CSV parser with batch inserts

**Rationale**:
- **Stream CSV rows** (avoid loading entire file into memory)
- **Batch inserts** (100-500 rows per transaction for performance)
- **COPY protocol** or prepared statements with pgx (faster than individual INSERTs)
- **Validation per row** with detailed error reporting
- **Continue on error** (skip invalid rows, log for later review)
- **Idempotency via TIN** (skip existing TINs, report as "already exists")

**Implementation Approach**:
```
1. Upload CSV via POST /api/v1/businesses/bulk-import
2. Validate CSV headers match expected columns
3. Stream rows in batches of 250
4. For each batch:
   a. Validate all rows (TIN format, required fields, data types)
   b. BEGIN transaction
   c. Use pgx CopyFrom or batch prepared statement
   d. COMMIT transaction
   e. Sync batch to Typesense (async, best-effort)
5. Return summary: {total, succeeded, failed, duplicates}
6. Provide downloadable error report for failed rows
```

**Alternatives Considered**:
- **Process entire file in single transaction**: Risk timeout on large files, all-or-nothing semantics undesirable
- **Individual INSERT per row**: Too slow (10k+ rows would take minutes)
- **Background job queue**: Adds complexity. Streaming approach fast enough (<1 min for 10k rows)
- **Direct database COPY command**: Requires file on database server, doesn't fit API pattern

---

## 6. API Versioning Strategy

### Decision: URL path versioning (v1, v2, etc.)

**Rationale**:
- **Simple and explicit**: Clients know exactly which version they're calling
- **No header parsing complexity**: Version in URL path (`/api/v1/businesses`)
- **Easy deprecation**: Run multiple versions simultaneously, sunset old versions gracefully
- **Standard practice**: Widely understood by API consumers

**Version Policy**:
- **v1 is MVP**: Initial implementation with all core features
- **Breaking changes require new major version**: v1 → v2 for schema changes, endpoint removals
- **Additive changes in same version**: New optional fields, new endpoints don't break compatibility
- **Deprecation notice period**: 6 months warning before removing old version

**Alternatives Considered**:
- **Header-based versioning**: More complex for clients, harder to test in browsers
- **Query parameter versioning**: Easy to forget, less discoverable
- **Content negotiation (Accept header)**: Overcomplicates simple REST API

---

## 7. Error Handling & Validation Standards

### Decision: RFC 7807 Problem Details for HTTP APIs

**Rationale**:
- **Standardized error format**: Machine-readable and human-friendly
- **Consistent error structure** across all endpoints
- **Field-level validation errors** for better client experience

**Error Response Format**:
```json
{
  "type": "https://hubel.dev/errors/validation-error",
  "title": "Validation Failed",
  "status": 400,
  "detail": "One or more fields are invalid",
  "instance": "/api/v1/businesses",
  "errors": [
    {
      "field": "tin",
      "message": "TIN must be exactly 10 digits",
      "code": "INVALID_FORMAT"
    },
    {
      "field": "contact_email",
      "message": "Invalid email format",
      "code": "INVALID_FORMAT"
    }
  ]
}
```

**Error Categories**:
- **400 Bad Request**: Validation errors, malformed requests
- **401 Unauthorized**: Missing or invalid API key
- **403 Forbidden**: Valid API key but insufficient permissions
- **404 Not Found**: Resource doesn't exist
- **409 Conflict**: Duplicate TIN, concurrent modification conflict
- **422 Unprocessable Entity**: Business rule violation (e.g., invalid state transition)
- **500 Internal Server Error**: Unexpected server errors (logged but not exposed)
- **503 Service Unavailable**: Database or Typesense unavailable

**Alternatives Considered**:
- **Custom error format**: Reinventing the wheel, harder for clients to consume
- **Simple string messages**: Insufficient for complex validation errors
- **HTTP status only**: Lacks detail for debugging and user feedback

---

## 8. Logging & Observability

### Decision: Structured logging with zerolog + OpenTelemetry traces

**Rationale**:
- **zerolog**: High-performance, zero-allocation structured logging for Go
- **JSON format**: Machine-parseable for log aggregation (ELK, Loki, etc.)
- **Context-aware logging**: Request ID, user ID, trace ID in every log entry
- **OpenTelemetry**: Distributed tracing for request flows (API → DB → Typesense)

**Log Levels**:
- **DEBUG**: Query execution details, cache hits/misses (disabled in production)
- **INFO**: Request started/completed, business operations (create, update, delete)
- **WARN**: Retryable errors (Typesense sync failed, will retry), deprecated API usage
- **ERROR**: Unexpected errors requiring investigation
- **FATAL**: Unrecoverable errors (database connection failed, config invalid)

**Key Metrics to Track**:
- **Request latency**: P50, P95, P99 for all endpoints (verify <100ms, <200ms goals)
- **Throughput**: Requests per second by endpoint
- **Error rate**: 4xx and 5xx responses as percentage of total
- **Database query performance**: Slow query log (>50ms)
- **Typesense sync lag**: Time between PostgreSQL write and Typesense update
- **Bulk import stats**: Records processed per minute, error rate

**Alternatives Considered**:
- **logrus**: Popular but slower than zerolog, more allocations
- **standard log package**: Insufficient for production observability
- **Prometheus client only**: Need both metrics and structured logs
- **Jaeger directly**: OpenTelemetry provides vendor-agnostic abstraction

---

## 9. Development & Deployment Workflow

### Decision: Docker Compose for local dev + Dockerfile for production

**Rationale**:
- **docker-compose.yml**: Single command to start PostgreSQL, Typesense, API server locally
- **Hot reload**: Air or fresh for automatic Go code reloading during development
- **Dockerfile multi-stage build**: Optimized production image (<50MB with distroless base)
- **Health checks**: Container health checks for proper orchestration

**Local Development Stack**:
```yaml
# docker-compose.yml
services:
  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_DB: hubel
      POSTGRES_USER: hubel
      POSTGRES_PASSWORD: dev-only-password
    ports:
      - "5432:5432"
    volumes:
      - postgres-data:/var/lib/postgresql/data

  typesense:
    image: typesense/typesense:26.0
    command: '--data-dir /data --api-key=dev-xyz123'
    ports:
      - "8108:8108"
    volumes:
      - typesense-data:/data

  api:
    build: .
    ports:
      - "3000:3000"
    environment:
      DATABASE_URL: postgres://hubel:dev-only-password@postgres:5432/hubel
      TYPESENSE_URL: http://typesense:8108
      TYPESENSE_API_KEY: dev-xyz123
      TRUAUTH_URL: http://truauth.local:8080
    depends_on:
      - postgres
      - typesense
    volumes:
      - ./:/app
```

**Production Dockerfile**:
```dockerfile
# Stage 1: Build
FROM golang:1.25-alpine AS builder
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o api ./cmd/api

# Stage 2: Runtime
FROM gcr.io/distroless/static:nonroot
COPY --from=builder /build/api /api
EXPOSE 3000
ENTRYPOINT ["/api"]
```

**Alternatives Considered**:
- **Air/fresh in production**: Dev tools, not production-ready
- **Alpine with full Go toolchain**: Unnecessary binary size (300MB+ vs <50MB)
- **Manual dependency management**: Docker Compose provides consistency across team

---

## 10. Configuration Management

### Decision: Environment variables + config struct validation

**Rationale**:
- **12-factor app principle**: Config via environment variables
- **Validation at startup**: Fail fast if required config missing
- **Type-safe config struct**: Using envconfig or viper for parsing
- **Sensible defaults**: Default port, timeouts, batch sizes

**Configuration Structure**:
```go
type Config struct {
    // Server
    Port         int           `env:"PORT" envDefault:"3000"`
    ReadTimeout  time.Duration `env:"READ_TIMEOUT" envDefault:"10s"`
    WriteTimeout time.Duration `env:"WRITE_TIMEOUT" envDefault:"10s"`
    
    // Database
    DatabaseURL         string `env:"DATABASE_URL" required:"true"`
    MaxOpenConns        int    `env:"DB_MAX_OPEN_CONNS" envDefault:"25"`
    MaxIdleConns        int    `env:"DB_MAX_IDLE_CONNS" envDefault:"5"`
    ConnMaxLifetime     time.Duration `env:"DB_CONN_MAX_LIFETIME" envDefault:"5m"`
    
    // Typesense
    TypesenseURL    string `env:"TYPESENSE_URL" required:"true"`
    TypesenseAPIKey string `env:"TYPESENSE_API_KEY" required:"true"`
    
    // TruAuth
    TruAuthURL          string `env:"TRUAUTH_URL" required:"true"`
    TruAuthCacheTTL     time.Duration `env:"TRUAUTH_CACHE_TTL" envDefault:"5m"`
    
    // Performance
    BulkImportBatchSize int `env:"BULK_IMPORT_BATCH_SIZE" envDefault:"250"`
}
```

**Alternatives Considered**:
- **YAML/TOML config files**: Less flexible for containerized deployments, secret management harder
- **Consul/etcd for dynamic config**: Overkill for MVP, adds operational complexity
- **Hard-coded defaults**: Not configurable per environment (dev/staging/prod)

---

## Summary of Resolved Clarifications

| Original "NEEDS CLARIFICATION" | Resolution |
|-------------------------------|------------|
| Performance testing tool | Vegeta (simple benchmarks) + k6 (complex scenarios) |

All other technical decisions have been documented to support Phase 1 design work (data model, API contracts, quickstart guide).

---

## Next Steps (Phase 1)

1. **Generate data-model.md**: Entity definitions, validation rules, state transitions
2. **Generate API contracts**: OpenAPI 3.0 specification in `/contracts/`
3. **Generate quickstart.md**: Local setup guide for developers
4. **Update agent context**: Run `.specify/scripts/bash/update-agent-context.sh kilocode`
