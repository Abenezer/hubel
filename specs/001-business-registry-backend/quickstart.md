# Quickstart Guide: Business Registry Backend

**Feature**: Business Registry & Directory (Backend)  
**Branch**: `001-business-registry-backend`  
**Last Updated**: 2026-01-10

## Overview

This guide walks you through setting up the Business Registry Backend service locally, running migrations, and executing basic API operations. By the end, you'll have a fully functional local development environment.

**Time to complete**: ~10 minutes

---

## Prerequisites

Ensure you have the following installed:

- **Go 1.25+**: [Download](https://go.dev/dl/)
- **Docker & Docker Compose**: [Download](https://docs.docker.com/get-docker/)
- **Git**: [Download](https://git-scm.com/downloads)
- **curl** or **httpie** (for testing API endpoints)

**Optional but recommended**:
- **Make**: For running convenience commands
- **Air**: For hot-reloading during development (`go install github.com/cosmtrek/air@latest`)

---

## Step 1: Clone the Repository

```bash
git clone https://github.com/your-org/hubel.git
cd hubel

# Switch to the feature branch
git checkout 001-business-registry-backend
```

---

## Step 2: Start Infrastructure Services

The project uses Docker Compose to run PostgreSQL and Typesense locally.

```bash
# Navigate to the server workspace
cd server

# Start PostgreSQL and Typesense
docker compose up -d postgres typesense

# Verify services are running
docker compose ps
```

**Expected output**:
```
NAME                COMMAND                  SERVICE      STATUS
hubel-postgres      "docker-entrypoint.s…"   postgres     Up 5 seconds
hubel-typesense     "/opt/typesense-serv…"   typesense    Up 5 seconds
```

**Service URLs**:
- **PostgreSQL**: `localhost:5432` (user: `hubel`, password: `dev-only-password`, database: `hubel`)
- **Typesense**: `http://localhost:8108` (API key: `dev-xyz123`)

---

## Step 3: Run Database Migrations

Apply the database schema using Goose migrations.

```bash
# Install goose if not already installed
go install github.com/pressly/goose/v3/cmd/goose@latest

# Run migrations
export DATABASE_URL="postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable"
goose -dir internal/database/migrations postgres "$DATABASE_URL" up

# Verify migration status
goose -dir internal/database/migrations postgres "$DATABASE_URL" status
```

**Expected output**:
```
Applied At                  Migration
=======================================
2026-01-10 12:00:00 UTC    001_create_businesses_table.sql
```

---

## Step 4: Initialize Typesense Collection

Create the business search collection in Typesense.

```bash
# Initialize Typesense schema
go run cmd/tools/init-typesense.go
```

**Alternative (using curl)**:
```bash
curl -X POST 'http://localhost:8108/collections' \
  -H 'X-TYPESENSE-API-KEY: dev-xyz123' \
  -H 'Content-Type: application/json' \
  -d '{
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
  }'
```

**Expected response**: `{"created_at":1610000000,"fields":[...],"name":"businesses"}`

---

## Step 5: Configure Environment Variables

Create a `.env` file in the `server/` directory with the following configuration:

```bash
# Server
PORT=3000
READ_TIMEOUT=10s
WRITE_TIMEOUT=10s

# Database
DATABASE_URL=postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable
DB_MAX_OPEN_CONNS=25
DB_MAX_IDLE_CONNS=5
DB_CONN_MAX_LIFETIME=5m

# Typesense
TYPESENSE_URL=http://localhost:8108
TYPESENSE_API_KEY=dev-xyz123

# TruAuth (for development, use mock or test instance)
TRUAUTH_URL=http://localhost:8080
TRUAUTH_CACHE_TTL=5m

# Performance
BULK_IMPORT_BATCH_SIZE=250
```

**Note**: For local development, you can either:
1. Run a TruAuth mock server (see TruAuth docs)
2. Point to a shared development TruAuth instance
3. Temporarily disable auth middleware (development only)

---

## Step 6: Build and Run the API Server

### Option A: Using Air (Hot Reload)

```bash
# Start with hot reload (recommended for development)
air
```

### Option B: Using Go Run

```bash
# Run directly without hot reload
go run cmd/api/main.go
```

### Option C: Build and Execute

```bash
# Build the binary
go build -o bin/api cmd/api/main.go

# Run the binary
./bin/api
```

**Expected output**:
```
2026-01-10T12:00:00Z INF Starting Hubel Business Registry API
2026-01-10T12:00:00Z INF Database connection established
2026-01-10T12:00:00Z INF Typesense connection established
2026-01-10T12:00:00Z INF Server listening on :3000
```

---

## Step 7: Verify API is Running

### Health Check

```bash
curl http://localhost:3000/api/v1/health
```

**Expected response**:
```json
{
  "status": "healthy",
  "timestamp": "2026-01-10T12:00:00Z",
  "version": "1.0.0",
  "checks": {
    "database": "up",
    "typesense": "up"
  }
}
```

---

## Step 8: Test Basic Operations

### Create a Business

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

**Expected response** (201 Created):
```json
{
  "data": {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "tin": "1234567890",
    "registered_name": "Addis Ababa Coffee Export PLC",
    "trade_name": "AA Coffee",
    "business_type": "private_limited_company",
    "operational_status": "active",
    "registration_date": "2020-01-15",
    "address": "Bole Road, Addis Ababa, Ethiopia",
    "contact_phone": "+251911234567",
    "contact_email": "contact@aacoffee.et",
    "created_at": "2026-01-10T12:00:00Z",
    "updated_at": "2026-01-10T12:00:00Z"
  }
}
```

### Get Business by TIN

```bash
curl http://localhost:3000/api/v1/businesses/tin/1234567890
```

**Expected response** (200 OK): Same as create response above.

### Search Businesses by Name

```bash
curl http://localhost:3000/api/v1/businesses/search?q=coffee
```

**Expected response** (200 OK):
```json
{
  "data": [
    {
      "id": "550e8400-e29b-41d4-a716-446655440000",
      "tin": "1234567890",
      "registered_name": "Addis Ababa Coffee Export PLC",
      "trade_name": "AA Coffee",
      "business_type": "private_limited_company",
      "operational_status": "active",
      "score": 0.95
    }
  ],
  "query": "coffee",
  "count": 1
}
```

### List All Businesses

```bash
curl http://localhost:3000/api/v1/businesses?limit=10&offset=0
```

**Expected response** (200 OK):
```json
{
  "data": [
    {
      "id": "550e8400-e29b-41d4-a716-446655440000",
      "tin": "1234567890",
      "registered_name": "Addis Ababa Coffee Export PLC",
      "...": "..."
    }
  ],
  "total": 1,
  "offset": 0,
  "limit": 10
}
```

---

## Step 9: Seed Test Data (Optional)

Load sample business data for testing.

```bash
# Run the seed script
go run cmd/tools/seed.go --count 100

# Or use the make command (if Makefile is configured)
make seed
```

This will create 100 random business records for testing search and pagination.

---

## Development Workflow

### Running Tests

```bash
# Run all tests
go test ./...

# Run tests with coverage
go test -cover ./...

# Run integration tests (requires Docker services)
go test -tags=integration ./tests/integration/...

# Run a specific test
go test -v -run TestCreateBusiness ./internal/business
```

### Database Management

```bash
# Check migration status
goose -dir internal/database/migrations postgres "$DATABASE_URL" status

# Rollback last migration
goose -dir internal/database/migrations postgres "$DATABASE_URL" down

# Create new migration
goose -dir internal/database/migrations create add_new_field sql
```

### Regenerate sqlc Code

After modifying SQL queries in `internal/database/queries/*.sql`:

```bash
# Generate Go code from SQL
sqlc generate
```

### Linting and Formatting

```bash
# Format code
go fmt ./...

# Run linter
golangci-lint run

# Fix auto-fixable issues
golangci-lint run --fix
```

### Viewing Logs

```bash
# Follow API server logs
docker compose logs -f api

# View PostgreSQL logs
docker compose logs postgres

# View Typesense logs
docker compose logs typesense
```

---

## Troubleshooting

### Issue: Database connection refused

**Symptoms**: `ERROR: connection refused (SQLSTATE: 08006)`

**Solution**:
```bash
# Ensure PostgreSQL is running
docker compose ps postgres

# Restart PostgreSQL if needed
docker compose restart postgres

# Check logs for errors
docker compose logs postgres
```

### Issue: Typesense collection not found

**Symptoms**: `404 Not Found: Collection businesses not found`

**Solution**:
```bash
# Reinitialize Typesense collection
go run cmd/tools/init-typesense.go

# Or delete and recreate
curl -X DELETE 'http://localhost:8108/collections/businesses' \
  -H 'X-TYPESENSE-API-KEY: dev-xyz123'

# Then create again (see Step 4)
```

### Issue: 401 Unauthorized on write operations

**Symptoms**: `{"type":"https://hubel.dev/errors/unauthorized","title":"Unauthorized","status":401}`

**Solution**:
```bash
# Ensure TruAuth is configured and running
# For development, you can:
# 1. Use dev API key: "dev-api-key"
# 2. Disable auth middleware temporarily (see config)
# 3. Run TruAuth mock server
```

### Issue: Port 3000 already in use

**Symptoms**: `bind: address already in use`

**Solution**:
```bash
# Find process using port 3000
lsof -i :3000

# Kill the process
kill -9 <PID>

# Or change the port in .env
PORT=3001
```

---

## Project Structure Reference

```
server/
├── cmd/
│   ├── api/
│   │   └── main.go              # API server entry point
│   └── tools/
│       ├── init-typesense.go    # Initialize Typesense schema
│       └── seed.go              # Seed test data
├── internal/
│   ├── business/                # Business domain logic
│   │   ├── models.go
│   │   ├── repository.go
│   │   ├── repository_postgres.go
│   │   ├── search.go
│   │   ├── search_typesense.go
│   │   └── service.go
│   ├── api/
│   │   ├── routes.go
│   │   └── handlers/
│   │       └── business.go
│   ├── database/
│   │   ├── migrations/          # Goose migrations
│   │   └── queries/             # sqlc queries
│   └── config/
│       └── config.go
├── tests/
│   ├── integration/
│   └── benchmark/
├── docker-compose.yml
├── .env
├── go.mod
└── README.md
```

---

## Next Steps

Now that you have the API running locally:

1. **Explore the API**: Use the OpenAPI spec at [`/specs/001-business-registry-backend/contracts/openapi.yaml`](./contracts/openapi.yaml)
2. **Review the data model**: See [`data-model.md`](./data-model.md) for entity definitions and validation rules
3. **Read the research doc**: Check [`research.md`](./research.md) for technical decisions and rationale
4. **Start implementing**: Follow the tasks in [`tasks.md`](./tasks.md) (generated by `/speckit.tasks` command)

---

## Additional Resources

- **Go Documentation**: https://go.dev/doc/
- **Fiber Framework**: https://docs.gofiber.io/
- **sqlc Documentation**: https://docs.sqlc.dev/
- **Typesense Docs**: https://typesense.org/docs/
- **PostgreSQL Docs**: https://www.postgresql.org/docs/

---

## Getting Help

If you encounter issues not covered in this guide:

1. Check the project README in `/server/README.md`
2. Review the feature specification at [`spec.md`](./spec.md)
3. Ask in the team Slack channel: `#hubel-dev`
4. Open an issue on GitHub with the `question` label

---

**Happy coding! 🚀**
