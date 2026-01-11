# Data Model: Business Registry Backend

**Feature**: Business Registry & Directory (Backend)  
**Branch**: `001-business-registry-backend`  
**Date**: 2026-01-10

## Overview

This document defines the data model for the Business Registry backend service. The model is intentionally simple, following the Constitution's "Simplicity Over Complexity" principle. A single `Business` entity serves as the core domain object, with strategic indexes for performance.

---

## Core Entity: Business

### Purpose
Represents an officially registered business entity in the Hubel ecosystem. This is the single source of truth for business identity information used by all other Hubel features.

### Entity Attributes

| Field | Type | Constraints | Description |
|-------|------|-------------|-------------|
| `id` | UUID | Primary Key, Auto-generated | Internal unique identifier for business record |
| `tin` | String (50) | Unique, Not Null, Immutable | Tax Identification Number - authoritative business identifier |
| `registered_name` | String (255) | Not Null | Full official legal name of the business |
| `trade_name` | String (255) | Nullable | Alias or "doing business as" name |
| `business_type` | Enum | Not Null | Type of business entity (see enum below) |
| `operational_status` | Enum | Not Null, Default: 'active' | Current operational state (see enum below) |
| `registration_date` | Date | Not Null | Official date of business registration |
| `address` | Text | Not Null | Official registered business address |
| `contact_phone` | String (20) | Nullable | Primary contact phone number |
| `contact_email` | String (100) | Nullable, Email format | Primary contact email address |
| `created_at` | Timestamp (TZ) | Not Null, Auto-generated | Record creation timestamp (audit) |
| `updated_at` | Timestamp (TZ) | Not Null, Auto-updated | Last modification timestamp (audit) |
| `deleted_at` | Timestamp (TZ) | Nullable | Soft delete timestamp for audit trail |

### Enumerations

#### BusinessType
Represents the legal structure of the business entity.

```go
type BusinessType string

const (
    SoleProprietorship BusinessType = "sole_proprietorship"
    Partnership        BusinessType = "partnership"
    PLC                BusinessType = "private_limited_company"
    Cooperative        BusinessType = "cooperative"
    NGO                BusinessType = "ngo"
    GovernmentEntity   BusinessType = "government_entity"
)
```

#### OperationalStatus
Represents the current operational state of the business.

```go
type OperationalStatus string

const (
    Active     OperationalStatus = "active"
    Inactive   OperationalStatus = "inactive"
    Suspended  OperationalStatus = "suspended"
    Closed     OperationalStatus = "closed"
)
```

**State Transitions**:
- `active` → `inactive`, `suspended`, `closed`
- `inactive` → `active`, `closed`
- `suspended` → `active`, `closed`
- `closed` → (terminal state, no transitions)

---

## Data Model Diagram

```
┌─────────────────────────────────────────────────────────────┐
│                        Business                              │
├─────────────────────────────────────────────────────────────┤
│ PK  id: UUID                                                │
│ UQ  tin: String(50)                     [IMMUTABLE]         │
│     registered_name: String(255)                            │
│     trade_name: String(255)?                                │
│     business_type: BusinessType                             │
│     operational_status: OperationalStatus                   │
│     registration_date: Date                                 │
│     address: Text                                           │
│     contact_phone: String(20)?                              │
│     contact_email: String(100)?                             │
│     created_at: Timestamp(TZ)           [AUTO]              │
│     updated_at: Timestamp(TZ)           [AUTO]              │
│     deleted_at: Timestamp(TZ)?          [SOFT DELETE]       │
└─────────────────────────────────────────────────────────────┘

Indexes:
  - PRIMARY KEY: id
  - UNIQUE: tin (WHERE deleted_at IS NULL)
  - INDEX: operational_status (WHERE deleted_at IS NULL)
  - INDEX: created_at
```

---

## Validation Rules

### Field-Level Validation

#### TIN (Tax Identification Number)
- **Format**: 10 digits (may vary by jurisdiction - configurable)
- **Pattern**: `^\d{10}$` (default pattern)
- **Uniqueness**: Must be unique across active (non-deleted) businesses
- **Immutability**: Once set, TIN cannot be changed (attempts return 422 error)
- **Error Codes**:
  - `TIN_INVALID_FORMAT`: TIN doesn't match expected pattern
  - `TIN_ALREADY_EXISTS`: Duplicate TIN in registry
  - `TIN_IMMUTABLE`: Attempt to modify existing TIN

#### Registered Name
- **Length**: 1-255 characters
- **Required**: Cannot be null or empty
- **Allowed characters**: Unicode letters, numbers, spaces, hyphens, apostrophes, periods
- **Trimming**: Leading/trailing whitespace automatically removed
- **Error Codes**:
  - `NAME_REQUIRED`: Field is required
  - `NAME_TOO_LONG`: Exceeds 255 characters
  - `NAME_INVALID_CHARS`: Contains disallowed characters

#### Trade Name
- **Length**: 0-255 characters (optional)
- **Allowed characters**: Same as registered name
- **Trimming**: Leading/trailing whitespace automatically removed
- **Error Codes**:
  - `TRADE_NAME_TOO_LONG`: Exceeds 255 characters
  - `TRADE_NAME_INVALID_CHARS`: Contains disallowed characters

#### Business Type
- **Required**: Must be one of the defined BusinessType enum values
- **Case-insensitive**: Input normalized to lowercase with underscores
- **Error Codes**:
  - `BUSINESS_TYPE_REQUIRED`: Field is required
  - `BUSINESS_TYPE_INVALID`: Value not in allowed enum

#### Operational Status
- **Optional on create**: Defaults to `active`
- **Required on update**: Must be one of the defined OperationalStatus enum values
- **State transition validation**: Must follow allowed transitions (see above)
- **Error Codes**:
  - `STATUS_INVALID`: Value not in allowed enum
  - `STATUS_TRANSITION_INVALID`: Transition not permitted (e.g., closed → active)

#### Registration Date
- **Required**: Cannot be null
- **Format**: ISO 8601 date (YYYY-MM-DD)
- **Range**: Cannot be future date, cannot be before 1900-01-01
- **Error Codes**:
  - `REGISTRATION_DATE_REQUIRED`: Field is required
  - `REGISTRATION_DATE_FUTURE`: Date is in the future
  - `REGISTRATION_DATE_INVALID`: Invalid date format or out of range

#### Address
- **Required**: Cannot be null or empty
- **Length**: 1-2000 characters
- **Format**: Free-form text (street address, city, region, postal code)
- **Error Codes**:
  - `ADDRESS_REQUIRED`: Field is required
  - `ADDRESS_TOO_LONG`: Exceeds 2000 characters

#### Contact Phone
- **Optional**: Can be null
- **Format**: E.164 format recommended but not enforced (e.g., +251911234567)
- **Length**: 1-20 characters
- **Pattern**: `^\+?[\d\s\-()]+$` (digits, spaces, hyphens, parentheses)
- **Error Codes**:
  - `CONTACT_PHONE_INVALID`: Doesn't match expected pattern
  - `CONTACT_PHONE_TOO_LONG`: Exceeds 20 characters

#### Contact Email
- **Optional**: Can be null
- **Format**: RFC 5322 email format
- **Length**: 1-100 characters
- **Pattern**: Standard email regex
- **Error Codes**:
  - `CONTACT_EMAIL_INVALID`: Invalid email format
  - `CONTACT_EMAIL_TOO_LONG`: Exceeds 100 characters

### Cross-Field Validation

#### At least one contact method
- **Rule**: Either `contact_phone` or `contact_email` must be provided (both can also be provided)
- **Error Code**: `CONTACT_REQUIRED`
- **Message**: "At least one contact method (phone or email) is required"

---

## Repository Pattern

The data access layer follows the Repository pattern for testability and separation of concerns.

### Interface Definition

```go
type BusinessRepository interface {
    // Create inserts a new business record
    // Returns error if TIN already exists or validation fails
    Create(ctx context.Context, business *Business) error
    
    // GetByID retrieves a business by internal UUID
    // Returns ErrNotFound if business doesn't exist or is soft-deleted
    GetByID(ctx context.Context, id uuid.UUID) (*Business, error)
    
    // GetByTIN retrieves a business by Tax Identification Number
    // Returns ErrNotFound if TIN doesn't exist or is soft-deleted
    GetByTIN(ctx context.Context, tin string) (*Business, error)
    
    // Update modifies an existing business record
    // Returns ErrNotFound if business doesn't exist
    // Returns ErrImmutableField if attempting to change TIN
    Update(ctx context.Context, business *Business) error
    
    // SoftDelete marks a business as deleted without removing the record
    // Returns ErrNotFound if business doesn't exist
    SoftDelete(ctx context.Context, id uuid.UUID) error
    
    // List returns paginated business records
    // Filter by operational_status if provided (nil = all statuses)
    List(ctx context.Context, opts ListOptions) ([]Business, int64, error)
    
    // BulkCreate inserts multiple businesses in a single transaction
    // Returns slice of errors (nil for successful rows, error for failed rows)
    BulkCreate(ctx context.Context, businesses []*Business) []error
}

type ListOptions struct {
    Offset           int
    Limit            int
    OperationalStatus *OperationalStatus
    IncludeDeleted   bool
}
```

### Search Interface

Separate interface for search operations (implemented by Typesense).

```go
type BusinessSearcher interface {
    // SearchByName performs fuzzy name search
    // Returns up to limit results ranked by relevance
    SearchByName(ctx context.Context, query string, limit int) ([]BusinessSearchResult, error)
    
    // Index adds or updates a business in the search index
    Index(ctx context.Context, business *Business) error
    
    // BulkIndex adds or updates multiple businesses in the search index
    BulkIndex(ctx context.Context, businesses []*Business) error
    
    // Delete removes a business from the search index
    Delete(ctx context.Context, id uuid.UUID) error
}

type BusinessSearchResult struct {
    ID               uuid.UUID
    TIN              string
    RegisteredName   string
    TradeName        *string
    BusinessType     BusinessType
    OperationalStatus OperationalStatus
    Score            float64  // Relevance score from Typesense
}
```

---

## Database Schema (PostgreSQL)

### Table Definition

```sql
CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tin VARCHAR(50) NOT NULL,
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
    deleted_at TIMESTAMPTZ,
    
    CONSTRAINT chk_business_type CHECK (
        business_type IN (
            'sole_proprietorship',
            'partnership',
            'private_limited_company',
            'cooperative',
            'ngo',
            'government_entity'
        )
    ),
    CONSTRAINT chk_operational_status CHECK (
        operational_status IN ('active', 'inactive', 'suspended', 'closed')
    ),
    CONSTRAINT chk_contact_method CHECK (
        contact_phone IS NOT NULL OR contact_email IS NOT NULL
    )
);

-- Indexes for performance
CREATE UNIQUE INDEX idx_businesses_tin 
    ON businesses(tin) 
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_operational_status 
    ON businesses(operational_status) 
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_created_at 
    ON businesses(created_at);

CREATE INDEX idx_businesses_registration_date 
    ON businesses(registration_date);

-- Trigger to auto-update updated_at timestamp
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER update_businesses_updated_at 
    BEFORE UPDATE ON businesses
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();
```

### Migration Files (Goose)

**File**: `server/internal/database/migrations/001_create_businesses_table.sql`

```sql
-- +goose Up
CREATE TABLE businesses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tin VARCHAR(50) NOT NULL,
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
    deleted_at TIMESTAMPTZ,
    
    CONSTRAINT chk_business_type CHECK (
        business_type IN (
            'sole_proprietorship',
            'partnership',
            'private_limited_company',
            'public_limited_company',
            'cooperative',
            'ngo',
            'government_entity'
        )
    ),
    CONSTRAINT chk_operational_status CHECK (
        operational_status IN ('active', 'inactive', 'suspended', 'closed')
    ),
    CONSTRAINT chk_contact_method CHECK (
        contact_phone IS NOT NULL OR contact_email IS NOT NULL
    )
);

CREATE UNIQUE INDEX idx_businesses_tin 
    ON businesses(tin) 
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_operational_status 
    ON businesses(operational_status) 
    WHERE deleted_at IS NULL;

CREATE INDEX idx_businesses_created_at 
    ON businesses(created_at);

CREATE INDEX idx_businesses_registration_date 
    ON businesses(registration_date);

CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER update_businesses_updated_at 
    BEFORE UPDATE ON businesses
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TRIGGER IF EXISTS update_businesses_updated_at ON businesses;
DROP FUNCTION IF EXISTS update_updated_at_column;
DROP TABLE IF EXISTS businesses;
```

---

## Typesense Schema

### Collection Definition

```json
{
  "name": "businesses",
  "fields": [
    {
      "name": "id",
      "type": "string",
      "facet": false
    },
    {
      "name": "tin",
      "type": "string",
      "facet": true
    },
    {
      "name": "registered_name",
      "type": "string",
      "facet": false
    },
    {
      "name": "trade_name",
      "type": "string",
      "facet": false,
      "optional": true
    },
    {
      "name": "business_type",
      "type": "string",
      "facet": true
    },
    {
      "name": "operational_status",
      "type": "string",
      "facet": true
    }
  ],
  "default_sorting_field": "registered_name"
}
```

### Sync Strategy

1. **On business creation**: Async job enqueued to index in Typesense
2. **On business update**: Async job enqueued to re-index in Typesense
3. **On business soft delete**: Async job enqueued to remove from Typesense
4. **Bulk operations**: Batch sync to Typesense after transaction commit
5. **Failure handling**: Exponential backoff retry (3 attempts), alert on persistent failure

---

## Concurrency & Transactions

### Concurrent Update Handling

**Strategy**: Optimistic locking via `updated_at` timestamp

```go
// Update checks updated_at to prevent lost updates
func (r *PostgresRepository) Update(ctx context.Context, business *Business) error {
    query := `
        UPDATE businesses
        SET 
            registered_name = $1,
            trade_name = $2,
            business_type = $3,
            operational_status = $4,
            address = $5,
            contact_phone = $6,
            contact_email = $7,
            updated_at = NOW()
        WHERE id = $8 AND updated_at = $9 AND deleted_at IS NULL
        RETURNING updated_at
    `
    
    var newUpdatedAt time.Time
    err := r.db.QueryRow(ctx, query,
        business.RegisteredName,
        business.TradeName,
        business.BusinessType,
        business.OperationalStatus,
        business.Address,
        business.ContactPhone,
        business.ContactEmail,
        business.ID,
        business.UpdatedAt,
    ).Scan(&newUpdatedAt)
    
    if err == pgx.ErrNoRows {
        return ErrConcurrentModification
    }
    
    business.UpdatedAt = newUpdatedAt
    return err
}
```

### Bulk Import Transaction Strategy

- Batch size: 250 records per transaction
- Isolation level: READ COMMITTED (default)
- Each batch is atomic (all-or-nothing within batch)
- Continue on batch failure (log errors, process next batch)

---

## Performance Considerations

### Read Optimization
- **TIN lookup**: Uses unique index (`idx_businesses_tin`), expected <5ms query time
- **Name search**: Offloaded to Typesense, expected <50ms including network
- **List operations**: Indexed by `operational_status` and `created_at` for fast pagination
- **Connection pooling**: 25 max open connections, 5 idle

### Write Optimization
- **Bulk insert**: Uses pgx `CopyFrom` for maximum throughput (10k+ rows/sec)
- **Async Typesense sync**: Write to PostgreSQL doesn't wait for Typesense
- **Prepared statements**: Reuse for repeated operations (update, soft delete)

### Monitoring Queries
```sql
-- Slow queries (>50ms)
SELECT * FROM pg_stat_statements 
WHERE mean_exec_time > 50 
ORDER BY mean_exec_time DESC;

-- Index usage
SELECT schemaname, tablename, indexname, idx_scan
FROM pg_stat_user_indexes
WHERE schemaname = 'public';

-- Connection stats
SELECT count(*) AS total_connections,
       sum(CASE WHEN state = 'active' THEN 1 ELSE 0 END) AS active,
       sum(CASE WHEN state = 'idle' THEN 1 ELSE 0 END) AS idle
FROM pg_stat_activity
WHERE datname = 'hubel';
```

---

## Testing Strategy

### Unit Tests
- Validation rule enforcement (each field, cross-field)
- State transition logic (OperationalStatus)
- Repository interface mocks

### Integration Tests
- PostgreSQL operations (CRUD, pagination, soft delete)
- Typesense sync (create, update, delete, bulk)
- Concurrent update conflict detection
- Bulk import batching and error handling

### Performance Tests
- TIN lookup latency (verify <100ms p95)
- Name search latency (verify <200ms p95)
- Bulk import throughput (verify ≥10k records/min)
- Concurrent read load (10k simultaneous requests)

---

## Migration & Rollback Plan

### Initial Deployment
1. Run migration 001 (create businesses table)
2. Initialize Typesense collection
3. Deploy API service (no data load yet)
4. Perform initial bulk import of existing business data
5. Verify search index populated correctly

### Schema Evolution
- **Additive changes**: ADD COLUMN with DEFAULT or NULL (backwards compatible)
- **Breaking changes**: Requires new major version (v2 API)
- **Data migration**: Use Goose migrations for schema + data transforms
- **Rollback**: Down migrations must preserve data integrity

### Example: Adding a field (non-breaking)
```sql
-- +goose Up
ALTER TABLE businesses ADD COLUMN industry VARCHAR(100);

-- +goose Down
ALTER TABLE businesses DROP COLUMN industry;
```

---

## Summary

The data model centers on a single `Business` entity with clear validation rules, strategic indexing, and dual storage (PostgreSQL + Typesense). The design prioritizes:

1. **Simplicity**: One core entity, no over-normalization
2. **Performance**: Indexes on lookup paths (TIN, status, dates)
3. **Data integrity**: Constraints, soft deletes, audit timestamps
4. **Flexibility**: Enums for extensibility, soft deletes for historical data
5. **Scalability**: Async search sync, connection pooling, batch operations

All design decisions align with the Hubel Constitution's core principles.
