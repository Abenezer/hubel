# etrade TIN Ingestion & Registry Cache Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a separate `crawler` that fills a local registry cache from `etrade.gov.et`, and enrich Hubel's TIN lookup to serve that cache with an opt-in cache-through wait.

**Architecture:** One Postgres database. New registry tables hold probes, crawl ranges, licences, managers, and raw source payloads. A `crawler` binary runs `survey` and `run` modes against a single-in-flight HTTP client. The API reads Postgres only; on a cache miss it can queue a priority fetch and, with `?wait=true`, wait briefly for the worker.

**Tech Stack:** Go 1.25.5 module, Fiber v2, pgx v5, sqlc v1.30, goose v3, zerolog, testify, testcontainers, Typesense.

**Spec:** `docs/superpowers/specs/2026-11-25-etrade-tin-ingestion-design.md`

## Global Constraints

- Go module `hubel/server`; run all commands from `server/`.
- One portal request in flight per process; `ETRADE_MIN_INTERVAL=1s`.
- Always request `Lang=en`; parse dates with layout `1/2/2006`.
- Never persist manager photos; strip every `Photo` field before storage.
- No proxies, no distributed crawling, no authenticated portal endpoints.
- One Postgres database; no second database.
- Default TIN lookup contract stays `200`/`404`; `?wait=true` is opt-in.
- TIN is exactly 10 digits (`^[0-9]{10}$`); store as `CHAR(10)`.
- Migrations are additive and backward compatible.
- All timestamps are UTC.
- After every task: `cd server && gofmt -w . && go test ./...` (use `-short` where containers are not available), then commit.

## Review Focus

These are the inputs the spec implies but does not spell out. Each gets a test in the task that owns the code.

1. **Malformed-but-200 portal payloads** — null `AddressInfo`, null `SubGroups`, empty `Businesses`, empty `BusinessName`: the mapper must not panic; it must produce `partial`/`unknown`/`skipped` with flags.
2. **A `417` burst** — the worker must record `failed` (not `absent`), pause, and not advance the probe as if the TIN did not exist.
3. **Registration `200` with one licence `5xx`** — commit the registration and successful licences, mark the TIN `partial`, advance the cursor, retry detail in 6h.
4. **An existing `data_source='manual'` row** — the crawler must not overwrite `businesses`, but must still attach licences/managers so lookups are enriched.
5. **A cold TIN with `?wait=true` while the worker is down** — return `503` within the wait budget; the default path stays `404` and queues nothing when the worker is stale.

---

## File Structure

**New**

```
server/internal/registry/types.go          portal payload structs
server/internal/registry/errors.go         ErrNotFound / ErrRateLimited / ErrTransient / ErrPermanent
server/internal/registry/limiter.go        pacing + pause
server/internal/registry/client.go         HTTP client for the two endpoints
server/internal/registry/mapper.go         raw payload -> business.Record
server/internal/registry/store.go          Postgres reads + transactional CommitOutcome
server/internal/registry/survey.go         anchor survey + range seeding
server/internal/registry/worker.go         run loop
server/internal/registry/reader.go         Reader interface used by the API
server/internal/registry/status.go         Status/State types
server/internal/registry/*_test.go
server/internal/registry/testdata/*.json
server/cmd/crawler/main.go
server/internal/api/handlers/registry.go   admin status + source endpoints
server/internal/database/migrations/005_registry_businesses.sql
server/internal/database/migrations/006_registry_tables.sql
server/internal/database/queries/registry.sql
server/deploy/certs/gsgccr3evtlsca2025.crt
server/scripts/fetch-etrade-intermediate.sh
```

**Modified**

```
server/internal/business/models.go
server/internal/business/repository_postgres.go
server/internal/business/search_typesense.go
server/internal/database/queries/businesses.sql
server/internal/config/config.go
server/internal/api/handlers/business.go
server/internal/api/routes.go
server/cmd/api/main.go
server/cmd/tools/init-typesense/main.go
server/Dockerfile
server/docker-compose.yml
```

---

### Task 1: Schema, migrations, and sqlc queries

**Files:**
- Create: `server/internal/database/migrations/005_registry_businesses.sql`
- Create: `server/internal/database/migrations/006_registry_tables.sql`
- Create: `server/internal/database/queries/registry.sql`
- Test: `server/internal/database/migrations_registry_test.go`
- Regenerate: `server/internal/database/*.go` via `sqlc generate`

**Interfaces:**
- Produces tables from spec §9: `business_licenses`, `business_managers`, `business_source_records`, `tin_probes`, `crawl_ranges`, `crawl_usage`, `crawl_state`, `tin_fetch_jobs`, `crawl_survey_samples`, `legal_conditions`.
- Produces `database.Business` fields: `RegisteredNameAm`, `DataSource`, `SourceSyncedAt`, `SourceRegNo`, `PaidUpCapital`, `QualityFlags`.

- [ ] **Step 1: Write the failing migration test**

```go
func TestMigrationsCreateRegistrySchema(t *testing.T) {
    // testcontainers postgres, RunMigrations (same pattern as repository_postgres_test.go)
    var n int
    err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
        WHERE table_name='businesses' AND column_name IN
        ('registered_name_am','data_source','source_synced_at','source_reg_no','paid_up_capital','quality_flags')`).Scan(&n)
    require.NoError(t, err)
    assert.Equal(t, 6, n)

    for _, table := range []string{"business_licenses","business_managers","business_source_records",
        "tin_probes","crawl_ranges","crawl_usage","crawl_state","tin_fetch_jobs","crawl_survey_samples","legal_conditions"} {
        var reg *string
        require.NoError(t, db.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg))
        require.NotNil(t, reg, table)
    }

    // relaxed constraints: empty address, no contact, unknown status, other type
    _, err = db.Exec(ctx, `INSERT INTO businesses
        (tin, registered_name, business_type, operational_status, registration_date, address)
        VALUES ('0000000000','Test','other','unknown','2020-04-15','')`)
    require.NoError(t, err)
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/database -run TestMigrationsCreateRegistrySchema -v`
Expected: FAIL on the missing columns/tables.

- [ ] **Step 3: Write migration 005**

```sql
-- +goose Up
ALTER TABLE businesses ALTER COLUMN address SET DEFAULT '';
ALTER TABLE businesses ALTER COLUMN registered_name TYPE VARCHAR(512);
ALTER TABLE businesses ALTER COLUMN trade_name TYPE VARCHAR(512);
ALTER TABLE businesses ALTER COLUMN contact_phone TYPE VARCHAR(50);
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_contact_method;
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_business_type;
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_operational_status;
ALTER TABLE businesses
  ADD CONSTRAINT chk_business_type CHECK (business_type IN
    ('sole_proprietorship','partnership','private_limited_company','cooperative','ngo','government_entity','other')),
  ADD CONSTRAINT chk_operational_status CHECK (operational_status IN
    ('active','inactive','suspended','closed','unknown'));
ALTER TABLE businesses
  ADD COLUMN registered_name_am VARCHAR(512),
  ADD COLUMN data_source VARCHAR(20) NOT NULL DEFAULT 'manual',
  ADD COLUMN source_synced_at TIMESTAMPTZ,
  ADD COLUMN source_reg_no VARCHAR(100),
  ADD COLUMN paid_up_capital NUMERIC(18,2),
  ADD COLUMN quality_flags JSONB NOT NULL DEFAULT '{}';
ALTER TABLE businesses
  ADD CONSTRAINT chk_businesses_data_source CHECK (data_source IN ('manual','etrade'));
CREATE INDEX idx_businesses_data_source ON businesses(data_source);
CREATE INDEX idx_businesses_source_synced_at ON businesses(source_synced_at) WHERE data_source = 'etrade';

-- +goose Down
DROP INDEX IF EXISTS idx_businesses_source_synced_at;
DROP INDEX IF EXISTS idx_businesses_data_source;
ALTER TABLE businesses
  DROP COLUMN IF EXISTS quality_flags,
  DROP COLUMN IF EXISTS paid_up_capital,
  DROP COLUMN IF EXISTS source_reg_no,
  DROP COLUMN IF EXISTS source_synced_at,
  DROP COLUMN IF EXISTS data_source,
  DROP COLUMN IF EXISTS registered_name_am;
-- Down: drop the new indexes and columns, drop `chk_businesses_data_source`,
-- restore the address default and the varchar(255)/varchar(20) types, and restore
-- `chk_contact_method`. Keep `other` and `unknown` in the status checks so the
-- Down migration still applies when scraped rows exist.
```

- [ ] **Step 4: Write migration 006**

Add the tables exactly as specified in spec §9.2–§9.9. Required details:

- `tin_probes.tin CHAR(10) PRIMARY KEY CHECK (tin ~ '^[0-9]{10}$')`; `status` check `('fetched','partial','absent','failed','skipped')`; index `idx_tin_probes_next_attempt_at (next_attempt_at)`.
- `crawl_ranges(id UUID PK, name TEXT, start_tin BIGINT, end_tin BIGINT, last_tin BIGINT, priority INT, status TEXT CHECK (...), consecutive_absent INT, probe_count BIGINT, hit_count BIGINT, created_at, updated_at)`.
- `business_licenses` with `license_number TEXT UNIQUE`, `main_guid UUID` plus a partial unique index `WHERE main_guid IS NOT NULL`, `business_id UUID FK`, `detail_fetched_at`, `activity_groups JSONB`.
- `business_managers` with FK and no photo/phone columns.
- `business_source_records` unique `(tin, kind, external_key)`.
- `tin_fetch_jobs(tin CHAR(10) PK, priority INT, status TEXT, requested_at, started_at, finished_at, attempts, last_error)`.
- `crawl_usage(day DATE PK, tin_lookups INT, license_lookups INT, http_requests INT)`.
- `crawl_state(id SMALLINT PK DEFAULT 1 CHECK (id=1), mode TEXT, last_seen TIMESTAMPTZ, current_tin CHAR(10), note TEXT)` and `INSERT INTO crawl_state (id) VALUES (1) ON CONFLICT DO NOTHING`.
- `crawl_survey_samples(id BIGSERIAL PK, block_start BIGINT, tin CHAR(10), http_status INT, hit BOOLEAN, sampled_at TIMESTAMPTZ)`.
- `legal_conditions(code TEXT PK, business_type TEXT, description TEXT, updated_at TIMESTAMPTZ)` and seed `('1','sole_proprietorship','Sole proprietorship',NOW()) ON CONFLICT DO NOTHING`.
- `CREATE INDEX idx_memberships_business_role ON memberships(business_id, role);`

- [ ] **Step 5: Write `queries/registry.sql`**

Queries needed (exact names later tasks rely on): `GetProbe`, `UpsertProbe`, `EnqueueFetch`, `ClaimJob`, `FinishJob`, `GetCrawlState`, `UpdateCrawlState`, `GetActiveRange`, `UpdateRange`, `GetUsage`, `IncrementUsage`, `GetClaimState`, `GetLicensesByBusiness`, `GetManagersByBusiness`, `GetSourceRecords`, `ListEtradeBusinesses`, `GetLegalConditions`, `RecordSurveySample`, `SeedRange`, `UpsertEtradeBusiness`, `UpsertLicense`, `DeleteManagers`, `InsertManager`, `UpsertSourceRecord`.

For `UpsertEtradeBusiness`, use:

```sql
-- name: UpsertEtradeBusiness :one
INSERT INTO businesses (tin, registered_name, registered_name_am, trade_name, business_type,
    operational_status, registration_date, address, contact_phone, data_source, source_synced_at,
    source_reg_no, paid_up_capital, quality_flags)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'etrade',$10,$11,$12,$13)
ON CONFLICT (tin) WHERE deleted_at IS NULL DO UPDATE SET
    registered_name = EXCLUDED.registered_name,
    registered_name_am = EXCLUDED.registered_name_am,
    trade_name = EXCLUDED.trade_name,
    business_type = EXCLUDED.business_type,
    operational_status = EXCLUDED.operational_status,
    registration_date = EXCLUDED.registration_date,
    address = EXCLUDED.address,
    contact_phone = EXCLUDED.contact_phone,
    source_synced_at = EXCLUDED.source_synced_at,
    source_reg_no = EXCLUDED.source_reg_no,
    paid_up_capital = EXCLUDED.paid_up_capital,
    quality_flags = EXCLUDED.quality_flags
WHERE businesses.data_source = 'etrade'
RETURNING *;
```

- [ ] **Step 6: Generate and verify**

Run: `cd server && sqlc generate`
Run: `cd server && go test ./internal/database -run TestMigrationsCreateRegistrySchema -v`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add server/internal/database server/internal/database/queries/registry.sql
git commit -m "feat(db): add registry cache schema and queries"
```

---

### Task 2: Domain models and existing repository fields

**Files:**
- Modify: `server/internal/business/models.go`
- Modify: `server/internal/business/repository_postgres.go:312-349` (`convertFromDB`)
- Modify: `server/internal/database/queries/businesses.sql` (add new columns to SELECT/RETURNING lists)
- Test: `server/internal/business/models_test.go`

**Interfaces:**
- Produces `business.BusinessLicense`, `business.ActivityGroup`, `business.Manager`, `business.ClaimState`, `business.Detail`.
- Extends `business.Business` with `RegisteredNameAm *string`, `DataSource string`, `SourceSyncedAt *time.Time`, `SourceRegNo *string`, `PaidUpCapital *float64`, `QualityFlags json.RawMessage`.

- [ ] **Step 1: Write the failing test**

```go
func TestDetailJSONShape(t *testing.T) {
    d := Detail{
        Business: Business{TIN: "0036747459", RegisteredName: "ASSEFA", DataSource: "etrade"},
        ClaimState: ClaimUnclaimed,
        Licenses: []BusinessLicense{{LicenseNumber: "AACATB/14/673/43371532/2018", Status: 1}},
        Managers: []Manager{{NameEN: ptr("ASSEFA DEMISSE")}},
    }
    b, err := json.Marshal(d)
    require.NoError(t, err)
    assert.Contains(t, string(b), `"claim_state":"unclaimed"`)
    assert.Contains(t, string(b), `"licenses":[`)
    assert.Contains(t, string(b), `"managers":[`)
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/business -run TestDetailJSONShape -v`
Expected: FAIL — undefined types.

- [ ] **Step 3: Add the types and update the generated column lists**

Add the types from spec §9.2/§9.8 and §9.11. Update every `SELECT id, tin, ...` in `queries/businesses.sql` to include:

```
registered_name_am, data_source, source_synced_at, source_reg_no, paid_up_capital, quality_flags
```

Do the same for every `RETURNING` list. Do not add the new columns to `CreateBusiness`/`UpdateBusiness` parameter lists; they use defaults.

- [ ] **Step 4: Regenerate and update `convertFromDB`**

Run `sqlc generate`. Extend `convertFromDB` for the six new fields using `pgtype` validity checks (`pgtype.Numeric` → `float64` via `Float64Value()`; `QualityFlags []byte` → `json.RawMessage`).

- [ ] **Step 5: Run tests**

Run: `cd server && go test ./internal/business -run 'TestDetailJSONShape|TestValidation|TestPostgresRepository' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/business server/internal/database
git commit -m "feat(business): add registry fields and licence/manager models"
```

---

### Task 3: Portal client and rate limiter

**Files:**
- Create: `server/internal/registry/types.go`
- Create: `server/internal/registry/errors.go`
- Create: `server/internal/registry/limiter.go`
- Create: `server/internal/registry/client.go`
- Test: `server/internal/registry/client_test.go`, `limiter_test.go`

**Interfaces:**
- Produces `Source`:

```go
type Source interface {
    Registration(ctx context.Context, tin string) (*Registration, error)
    License(ctx context.Context, licenseNo, tin string) (*LicenseDetail, error)
    Pause(d time.Duration)
}
```

- Produces `NewClient(ClientConfig) (*Client, error)`, `ErrNotFound`, `ErrRateLimited`, `ErrTransient`, `ErrPermanent`, `*StatusError`.
- `ClientConfig` fields: `BaseURL`, `UserAgent`, `ClientID`, `Timeout`, `MinInterval`, `CAFile`, `InsecureSkipVerify`, `HTTPClient`, `RetryDelays []time.Duration`, `Now func() time.Time`, `Sleep func(context.Context, time.Duration) error`.

- [ ] **Step 1: Write the failing client tests**

```go
func TestRegistrationUsesEnglishAndHeaders(t *testing.T) {
    var gotPath, gotUA, gotClientID string
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        gotPath, gotUA, gotClientID = r.URL.Path, r.UserAgent(), r.Header.Get("x-clientid")
        json.NewEncoder(w).Encode(Registration{Tin: "0000000000", BusinessName: "TEST"})
    }))
    c, err := NewClient(ClientConfig{BaseURL: srv.URL, UserAgent: "HubelBot/1.0", ClientID: "hubel-crawler", RetryDelays: []time.Duration{0}})
    require.NoError(t, err)
    _, err = c.Registration(ctx, "0000000000")
    require.NoError(t, err)
    assert.Equal(t, "/api/Registration/GetRegistrationInfoByTin/0000000000/en", gotPath)
    assert.Equal(t, "HubelBot/1.0", gotUA)
    assert.Equal(t, "hubel-crawler", gotClientID)
}

func TestLicenseUsesQueryParams(t *testing.T) { /* assert LicenseNo, Tin, Lang=en */ }
func Test204IsErrNotFound(t *testing.T) { /* status 204 -> errors.Is(err, ErrNotFound) */ }
func Test417PausesAndIsErrRateLimited(t *testing.T) { /* Retry-After: 2 -> ErrRateLimited, limiter paused */ }
func Test500RetriesThenSucceeds(t *testing.T) { /* 500,500,200 -> nil, 3 calls */ }
func TestMalformed200IsTransient(t *testing.T) { /* body "{" -> ErrTransient */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/registry -run Test -v`
Expected: FAIL — package/types missing.

- [ ] **Step 3: Implement types, errors, limiter**

- `Limiter` with `Wait(ctx)`, `Pause(d)`, `PausedUntil()`, injected clock/sleep.
- `StatusError{Code int; Body string}` implements `error`; `Unwrap` returns `ErrRateLimited` for 417, `ErrNotFound` for 204, `ErrPermanent` for other 4xx, `ErrTransient` for 5xx.
- `Client.get(ctx, path, query, out)` sets headers:
  `accept`, `accept-language: en-GB,en-US;q=0.9`, `user-agent`, `x-clientid`, `referer: https://etrade.gov.et/business-license-checker`.
- `NewClient` builds `http.Client` with the timeout and a `tls.Config` containing system roots plus `CAFile` if the file exists. If `CAFile` is non-empty but missing, log a warning and fall back to system roots; the production bundle is added in Task 12. `InsecureSkipVerify` only when explicitly true.
- `Registration` path: `/api/Registration/GetRegistrationInfoByTin/{tin}/en`.
- `License` path: `/api/BusinessMain/GetBusinessByLicenseNo?LicenseNo=…&Tin=…&Lang=en` via `url.Values`.
- On 417: parse `Retry-After` seconds (default 30s), `limiter.Pause`, return `ErrRateLimited`.
- On 5xx/timeout/malformed: retry `RetryDelays` (default `30s, 2m, 10m`), then return `ErrTransient`.

- [ ] **Step 4: Run the tests**

Run: `cd server && go test ./internal/registry -run 'TestRegistration|TestLicense|Test204|Test417|Test500|TestMalformed|TestLimiter' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/registry
git commit -m "feat(registry): add etrade client with pacing and retries"
```

---

### Task 4: Mapper and photo stripping

**Files:**
- Create: `server/internal/registry/mapper.go`
- Create: `server/internal/registry/testdata/sole_proprietor.json`
- Create: `server/internal/registry/testdata/multi_license.json`
- Create: `server/internal/registry/testdata/no_license.json`
- Test: `server/internal/registry/mapper_test.go`

**Interfaces:**
- Produces `BuildRecord(reg *Registration, details map[string]*LicenseDetail, legalTypes map[string]business.BusinessType) (*Record, error)`.
- `Record{Business *business.Business; Licenses []business.BusinessLicense; Managers []business.Manager; RegistrationJSON []byte; LicenseJSON map[string][]byte; Partial bool}`.
- Produces `StripPhotos(v any) ([]byte, error)`.

- [ ] **Step 1: Write the failing mapper tests**

```go
func TestMapsSoleProprietor(t *testing.T) { /* RegDate "4/15/2020" -> 2020-04-15; address from AddressInfo; phone mobile */ }
func TestAggregatesMultipleLicences(t *testing.T) { /* any active -> active; primary = active with latest RenewedTo */ }
func TestNoLicencesIsUnknown(t *testing.T) { /* operational_status == unknown */ }
func TestAllCancelledIsClosed(t *testing.T) { /* CancellationDate non-null on every licence */ }
func TestUnknownLegalConditionFallsBackToOther(t *testing.T) { /* quality flag unknown_legal_condition */ }
func TestUnparseableRegDateReturnsError(t *testing.T) { /* BuildRecord returns error; caller marks skipped */ }
func TestStripsPhotosRecursively(t *testing.T) { /* no "Photo" key in output; other fields retained */ }
func TestNullAddressAndSubGroupsDoNotPanic(t *testing.T) { /* missing_address flag; empty activity groups */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/registry -run 'TestMaps|TestAggregates|TestNoLicences|TestAllCancelled|TestUnknownLegal|TestUnparseable|TestStrips|TestNullAddress' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the mapper**

Rules from spec §10.5:

- `registered_name = strings.TrimSpace(BusinessName)`; empty → error.
- `registered_name_am = BusinessNameAmh`.
- `registration_date = time.Parse("1/2/2006", RegDate)`; invalid → error.
- `address` = non-empty `HouseNo, Kebele, Woreda, Zone, Region` joined with `, `.
- `contact_phone` = `AddressInfo.MobilePhone`, else `RegularPhone`, else first manager phone; trim.
- `operational_status`: any active licence → active; all cancelled → closed; other licences → inactive; none → unknown.
- `business_type`: `legalTypes[LegalCondition]`, else `other` and flag.
- `data_source = "etrade"`; `source_reg_no = RegNo`; `source_synced_at = now`.
- `paid_up_capital = PaidUpCapital`.
- Primary licence = active with latest `RenewedTo`, else latest `RenewedTo`; use its trade name/address/phone for the business row.
- Licences: one `business.BusinessLicense` per registration summary; fill detail fields when available and set `detail_fetched_at`.
- Managers: from `AssociateShortInfos`, position + both names; no photos or phones.
- Flags: `missing_address`, `missing_phone`, `no_licenses`, `unknown_legal_condition`, `partial_detail`.
- `StripPhotos`: marshal to `map[string]any`, recursively delete keys equal to `Photo`, marshal back. Use it for both raw payloads.

- [ ] **Step 4: Create fixtures from the observed responses**

Copy the 2026-11-25 responses (registration + licence) into `testdata/`, remove the photo blobs, and use the values in the tests: `0036747459`, `4/15/2020`, `1440, 01, Bole, Addis Ababa, Addis Ababa`, `0913566550`.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/registry -run 'TestMaps|TestAggregates|TestNoLicences|TestAllCancelled|TestUnknownLegal|TestUnparseable|TestStrips|TestNullAddress' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/registry/mapper.go server/internal/registry/testdata server/internal/registry/mapper_test.go
git commit -m "feat(registry): map etrade payloads into registry records"
```

---

### Task 5: Postgres store and transactional `CommitOutcome`

**Files:**
- Create: `server/internal/registry/store.go`
- Create: `server/internal/registry/outcome.go`
- Test: `server/internal/registry/store_integration_test.go`

**Interfaces:**
- Produces `NewPostgresStore(*pgxpool.Pool) *PostgresStore`.
- Produces `CommitOutcome(ctx context.Context, out Outcome) error`, `TryLock(ctx) (release func(), ok bool, err error)`, `GetDetail`, `GetProbe`, `EnqueueFetch`, `EnqueueDueTINs`, `WorkerHealthy`, `SourceRecords`, `Status`, `IsClaimed`, `LegalConditions`.

```go
type ProbeStatus string
const (
    ProbeFetched ProbeStatus = "fetched"
    ProbePartial ProbeStatus = "partial"
    ProbeAbsent  ProbeStatus = "absent"
    ProbeFailed  ProbeStatus = "failed"
    ProbeSkipped ProbeStatus = "skipped"
)

type Probe struct {
    TIN            string
    Status         ProbeStatus
    Attempts       int
    LastHTTPStatus int
    LastError      string
    NextAttemptAt  *time.Time
    QualityFlags   json.RawMessage
}

type Job struct { TIN string; Priority int; Attempts int }
type Range struct {
    ID uuid.UUID; Name string; Status string
    StartTIN, EndTIN, LastTIN int64
    ConsecutiveAbsent int
    ProbeCount, HitCount int64
}
type Usage struct { Day time.Time; TinLookups, LicenseLookups, HTTPRequests int }
type State struct { Mode string; LastSeen time.Time; CurrentTIN *string; Note string }
type SourceRecord struct {
    TIN string; Kind string; ExternalKey string
    Payload json.RawMessage; FetchedAt time.Time
}

type Outcome struct {
    TIN               string
    Status            ProbeStatus
    HTTPStatus        int
    ErrText           string
    NextAttemptAt     time.Time
    Record            *Record
    RangeID           uuid.UUID
    NextTIN           int64
    ConsecutiveAbsent int
    CompleteRange     bool
    JobTIN            string
    TinLookups        int
    LicenseLookups    int
    HTTPRequests      int
}
```

- [ ] **Step 1: Write the failing integration tests**

```go
func TestCommitOutcomeIsIdempotent(t *testing.T) { /* same Record twice -> 1 business, N licences, 1 probe */ }
func TestCommitOutcomeDoesNotOverwriteManual(t *testing.T) { /* manual row name unchanged; licences attached */ }
func TestCommitOutcomeAbsentAdvancesCursor(t *testing.T) { /* last_tin == NextTIN; hit_count unchanged */ }
func TestCommitOutcomeCountsUsage(t *testing.T) { /* usage row increments by 1 tin + N licences */ }
func TestCommitOutcomeFinishesJob(t *testing.T) { /* tin_fetch_jobs.status == done */ }
func TestTryLockExcludesSecondWorker(t *testing.T) { /* second TryLock returns ok=false */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/registry -run 'TestCommit|TestTryLock' -v`
Expected: FAIL — store missing.

- [ ] **Step 3: Implement `CommitOutcome`**

One transaction:

1. If `Record != nil`, `UpsertEtradeBusiness`; if `pgx.ErrNoRows` (manual row), `SELECT id FROM businesses WHERE tin=$1 AND deleted_at IS NULL`.
2. Upsert licences by `license_number`; delete + insert managers; upsert source records.
3. Upsert `tin_probes` with status/attempts/next_attempt_at/quality_flags.
4. If `RangeID != zero`, update `crawl_ranges` (`last_tin`, counters, `consecutive_absent`, status `done` when `CompleteRange`).
5. Upsert `crawl_usage` increments.
6. Update `crawl_state.last_seen` and `current_tin`.
7. If `JobTIN != ""`, mark the job done.

- [ ] **Step 4: Implement the read methods**

- `GetDetail`: business by TIN + licences + managers + claim state (`EXISTS` queries).
- `GetProbe`: `tin_probes` row; `ErrNotFound` if missing.
- `EnqueueFetch`: `INSERT ... ON CONFLICT (tin) DO UPDATE SET priority=GREATEST(priority,100), status='queued' WHERE status IN ('queued','failed')`.
- `WorkerHealthy`: `crawl_state.last_seen >= now - ttl`.
- `IsClaimed`: `EXISTS (SELECT 1 FROM memberships WHERE business_id = $1 AND role='owner')`.
- `LegalConditions`: `SELECT code, business_type FROM legal_conditions`.
- `EnqueueDueTINs`: insert probes with `next_attempt_at <= NOW()` into `tin_fetch_jobs` with priority 200.
- `TryLock`: dedicated `pool.Acquire` + `pg_try_advisory_lock(0x485542454C)`; release unlocks and closes.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/registry -run 'TestCommit|TestTryLock|TestGetDetail|TestEnqueue' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/registry/store.go server/internal/registry/outcome.go server/internal/registry/store_integration_test.go
git commit -m "feat(registry): add transactional registry store"
```

---

### Task 6: Survey command and range seeding

**Files:**
- Create: `server/internal/registry/survey.go`
- Create: `server/cmd/crawler/main.go` (mode dispatch; `survey` wired)
- Modify: `server/internal/config/config.go`
- Test: `server/internal/registry/survey_test.go`, `server/internal/config/config_test.go`

**Interfaces:**
- `SurveyConfig{Anchors []int64; SamplesPerAnchor int; MinHitRate float64; MaxRangeWidth int64; DailyRequestBudget int}`.
- `RunSurvey(ctx, client Source, store SurveyStore, cfg SurveyConfig) (*SurveyReport, error)`.
- `SurveyStore{RecordSurveySample; SeedRange; Usage}`.
- CLI: `crawler survey [--seed] [--samples N]`.

- [ ] **Step 1: Write the failing survey tests**

```go
func TestSurveySamplesEveryAnchor(t *testing.T) { /* 3 anchors x 5 samples -> 15 calls */ }
func TestSurveyComputesHitRates(t *testing.T) { /* 3 hits / 5 -> 0.6 */ }
func TestSurveySeedsOnlyDenseRanges(t *testing.T) { /* >= MinHitRate only; width capped */ }
func TestSurveyStopsAtBudget(t *testing.T) { /* budget 5 -> 5 calls max */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/registry -run TestSurvey -v`
Expected: FAIL.

- [ ] **Step 3: Implement the survey**

Default anchors (17): `0, 1k, 10k, 100k, 1M, 2M, 5M, 10M, 20M, 50M, 100M, 200M, 500M, 1B, 2B, 5B, 9B`. Probe `SamplesPerAnchor` consecutive TINs from each (default 100). A `200` is a hit; `204` is a miss; `417` pauses and retries. Write samples. Binary-search the boundary between the last dense anchor and the first sparse one with 30 samples per probe. Print a report with anchor, hit rate, and recommended ranges. With `--seed`, insert ranges `[anchor, min(anchor+width-1, 9_999_999_999)]` for hit rate >= `MinHitRate`, priority `int((1-hitRate)*1000)`.

- [ ] **Step 4: Add the registry configuration fields**

Add every variable from spec §14 to `config.Config`, including `CRAWLER_ENABLED`, `ETRADE_*`, `CRAWL_*`, `LOOKUP_WAIT`, `RECHECK_FETCHED_DAYS`, `RECHECK_ABSENT_DAYS`, `CLAIMED_RECHECK_DAYS`, `SEARCH_INCLUDE_UNCLAIMED`, and `SURVEY_MIN_HIT_RATE`. Use the spec's defaults.

Write `config_test.go`:

```go
func TestRegistryDefaults(t *testing.T) {
    cfg, err := Load()
    require.NoError(t, err)
    assert.Equal(t, "https://etrade.gov.et", cfg.EtradeBaseURL)
    assert.Equal(t, time.Second, cfg.EtradeMinInterval)
    assert.Equal(t, 30000, cfg.CrawlDailyRequestBudget)
    assert.Equal(t, 3*time.Second, cfg.LookupWait)
    assert.True(t, cfg.SearchIncludeUnclaimed)
}
```

Run: `cd server && go test ./internal/config -run TestRegistryDefaults -v`

- [ ] **Step 5: Wire `cmd/crawler/main.go`**

Dispatch `survey`, `run`, `status`, `revalidate`, `reindex`; load config, DB, migrations, client, store. Unknown mode prints usage and exits 2.

- [ ] **Step 6: Run tests and build**

Run: `cd server && go test ./internal/registry -run TestSurvey -v`
Run: `cd server && go test ./internal/config -run TestRegistryDefaults -v`
Run: `cd server && go build ./cmd/crawler`
Expected: PASS and build.

- [ ] **Step 7: Commit**

```bash
git add server/internal/registry/survey.go server/internal/registry/survey_test.go server/cmd/crawler server/internal/config
git commit -m "feat(crawler): add survey, config, and range seeding"
```

---

### Task 7: Worker run loop

**Files:**
- Create: `server/internal/registry/worker.go`
- Create: `server/internal/registry/status.go`
- Modify: `server/cmd/crawler/main.go` (wire `run`)
- Test: `server/internal/registry/worker_test.go`

**Interfaces:**
- `Worker{client Source; store WorkerStore; indexer DocumentIndexer; cfg WorkerConfig; now func() time.Time; sleep func(context.Context, time.Duration) error}`.
- `NewWorker(client Source, store WorkerStore, indexer DocumentIndexer, cfg WorkerConfig) *Worker`, `Run(ctx) error`.
- `WorkerStore{TryLock; Heartbeat; Usage; ClaimJob; NextRange; CommitOutcome; IsClaimed; LegalConditions}`.
- `WorkerConfig{Enabled bool; Budget, PriorityReserve, StopAfterAbsent int; RecheckFetched, RecheckAbsent, ClaimedRecheck time.Duration}`.
- `DocumentIndexer interface { IndexDocument(ctx context.Context, doc map[string]any) error }` — implemented in Task 11; pass `nil` until then.

- [ ] **Step 1: Write the failing worker tests**

```go
func TestWorkerFetchesAndCommitsFetched(t *testing.T) { /* registration + 2 licences -> status fetched, requests 3 */ }
func TestWorkerAbsentAdvancesCursor(t *testing.T) { /* ErrNotFound -> absent, NextTIN advanced */ }
func TestWorkerRateLimitMarksFailedNotAbsent(t *testing.T) { /* ErrRateLimited -> failed, NextAttemptAt set */ }
func TestWorkerLicenceFailureIsPartial(t *testing.T) { /* one licence 500 -> partial, successful licences committed */ }
func TestWorkerLicenceNotFoundIsPartial(t *testing.T) { /* one licence 204 -> summary row kept, partial */ }
func TestWorkerUsesClaimedRecheck(t *testing.T) { /* IsClaimed true -> NextAttemptAt = now + 30d */ }
func TestWorkerSkipsEmptyLegalName(t *testing.T) { /* skipped, cursor advanced */ }
func TestWorkerStopsRangeAfterConsecutiveAbsent(t *testing.T) { /* CompleteRange true at threshold */ }
func TestWorkerPriorityJobBeatsRange(t *testing.T) { /* ClaimJob first */ }
func TestWorkerHonorsBackgroundBudget(t *testing.T) { /* usage >= budget -> sleeps, no fetch */ }
func TestWorkerPausesAfterFiveRateLimits(t *testing.T) { /* Pause(6h) called */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/registry -run TestWorker -v`
Expected: FAIL.

- [ ] **Step 3: Implement the run loop**

1. `TryLock`; exit if not acquired.
2. Heartbeat every 30s (`mode:"run"`, current TIN).
3. If `!cfg.Enabled`, heartbeat `mode:"disabled"` and sleep 1 min.
4. If a priority job exists, process it before any range. Priority jobs may run until `budget + priorityReserve`.
5. Else check `Usage().HTTPRequests >= budget`; if so, sleep until next UTC midnight (or 5 min in tests).
6. Else `NextRange`; if none, sleep 1 min.
7. Before the loop, load `LegalConditions(ctx)` into `map[string]business.BusinessType` and pass it to `BuildRecord`.
8. `process(tin, rangeID, nextTIN, consecutiveAbsent, isJob)`:
   - `Registration`; on `ErrNotFound` → `absent`; on `ErrRateLimited` → `failed` with backoff and increment the 417 streak; on other errors → retry policy then `failed`.
   - On 200: fetch each licence; count requests. A `204`/`ErrNotFound` on a licence means "summary only": keep the row and set `Partial`. A `5xx`/timeout also sets `Partial`; a successful detail fills the row.
   - `BuildRecord`; an error → `skipped`.
   - Compute `NextAttemptAt`: fetched → `RECHECK_FETCHED_DAYS`, or `CLAIMED_RECHECK_DAYS` when `IsClaimed(tin)`; partial → 6h; absent → `RECHECK_ABSENT_DAYS`; failed → backoff; skipped → 30d.
   - `CommitOutcome`.
   - On success, call `w.indexer.IndexDocument` when `indexer != nil` (the concrete method arrives in Task 11); log failures.
9. Five consecutive `ErrRateLimited` → `client.Pause(6h)`, heartbeat note `paused_waf`.
10. On context cancellation, finish the current request and return.

**`revalidate` mode:** call `EnqueueDueTINs` (add to the store: `INSERT INTO tin_fetch_jobs ... SELECT tin FROM tin_probes WHERE next_attempt_at <= NOW() ...`), then exit. This is the nightly gap-filler; `run` also picks those jobs up.

- [ ] **Step 4: Run tests and build**

Run: `cd server && go test ./internal/registry -run TestWorker -v`
Run: `cd server && go build ./cmd/crawler`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/registry/worker.go server/internal/registry/status.go server/internal/registry/worker_test.go server/cmd/crawler
git commit -m "feat(crawler): add budgeted worker loop"
```

---

### Task 8: Enriched TIN lookup

**Files:**
- Create: `server/internal/registry/reader.go`
- Modify: `server/internal/api/handlers/business.go:67` (constructor) and `:203-270` (`GetByTIN`)
- Modify: `server/internal/api/routes.go:35`
- Modify: `server/cmd/api/main.go:114`
- Test: `server/tests/contract/business_tin_registry_test.go`

**Interfaces:**
- `Reader` interface:

```go
type Reader interface {
    GetDetail(ctx context.Context, tin string) (*business.Detail, error)
    GetProbe(ctx context.Context, tin string) (*Probe, error)
    EnqueueFetch(ctx context.Context, tin string) error
    WorkerHealthy(ctx context.Context, ttl time.Duration) (bool, error)
    SourceRecords(ctx context.Context, tin string) ([]SourceRecord, error)
    Status(ctx context.Context) (*Status, error)
}
```

- `NewBusinessHandler(repo, search, opts ...Option)`; `WithRegistry(store registry.Reader, wait time.Duration) Option`.
- Response: `{"data": <Detail>, "meta": LookupMeta}`.

```go
type LookupMeta struct {
    Cache                 string     `json:"cache"`
    Source                string     `json:"source,omitempty"`
    SyncedAt              *time.Time `json:"synced_at,omitempty"`
    FetchQueued           bool       `json:"fetch_queued,omitempty"`
    NextAttemptAt         *time.Time `json:"next_attempt_at,omitempty"`
    MissingLicenseDetails bool       `json:"missing_license_details,omitempty"`
}
```

- [ ] **Step 1: Write the failing contract tests**

```go
func TestGetByTINReturnsLicensesAndManagers(t *testing.T) { /* fake Reader -> 200, data.licenses len 1, managers len 1, claim_state unclaimed */ }
func TestGetByTINWithoutRegistryKeepsOldShape(t *testing.T) { /* no option -> 200, no meta wrapper? existing behavior */ }
func TestGetByTINClaimedState(t *testing.T) { /* membership -> claim_state claimed */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./tests/contract -run 'TestGetByTINReturnsLicenses|TestGetByTINWithoutRegistry|TestGetByTINClaimed' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the option and detail path**

- Add the variadic `opts ...Option` to `NewBusinessHandler`; existing two-argument calls compile unchanged.
- When `registryStore == nil`, keep the current code path exactly.
- When set, `GetDetail` returns `business.Detail` (base + claim state + licences + managers); respond `{"data": detail, "meta": {"cache":"hit","source":...,"synced_at":...}}`.
- Add `ClaimState` queries to the store (`EXISTS memberships role='owner'`, `EXISTS profiles publish_status='published'`); published wins over claimed.
- Update `SetupRoutes` signature to accept `registry.Reader` and `lookupWait`; only `cmd/api` calls it.
- Update `cmd/api/main.go` to construct `registry.NewPostgresStore(dbPool)` and pass it.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./tests/contract -run 'TestGetByTINReturnsLicenses|TestGetByTINWithoutRegistry|TestGetByTINClaimed' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/api server/cmd/api/main.go server/internal/registry/reader.go server/tests/contract/business_tin_registry_test.go
git commit -m "feat(api): enrich TIN lookup with registry details"
```

---

### Task 9: Opt-in cache-through wait

**Files:**
- Modify: `server/internal/api/handlers/business.go` (`GetByTIN` miss branch)
- Test: `server/tests/contract/business_tin_wait_test.go`

**Interfaces:**
- Default miss: `404` with `meta.cache="miss"` and `meta.fetch_queued`.
- `?wait=true`: poll `GetDetail` every 150ms up to `LOOKUP_WAIT`; return `200`, `202`, `422`, or `503` per spec §13.1.
- No enqueue when `WorkerHealthy` is false or the probe is absent/fresh.

- [ ] **Step 1: Write the failing tests**

```go
func TestDefaultMissReturns404AndQueues(t *testing.T) { /* probe missing, worker healthy -> 404, EnqueueFetch called once */ }
func TestDefaultMissWorkerDownDoesNotQueue(t *testing.T) { /* healthy false -> 404, no enqueue */ }
func TestWaitReturns200WhenFilled(t *testing.T) { /* fake reader: miss, miss, hit; wait=500ms -> 200 */ }
func TestWaitTimesOutWith202(t *testing.T) { /* always miss; wait=100ms -> 202, retry_after_seconds */ }
func TestWaitWorkerDownReturns503(t *testing.T) { /* healthy false -> 503 */ }
func TestWaitFailedReturns422(t *testing.T) { /* probe failed -> 422, next_attempt_at */ }
func TestPartialReturns200WithMeta(t *testing.T) { /* detail partial -> 200, missing_license_details */ }
func TestAbsentFreshReturns404WithoutQueue(t *testing.T) { /* next_attempt_at future -> 404, no enqueue */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./tests/contract -run 'TestDefaultMiss|TestWait|TestPartialReturns|TestAbsentFresh' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the miss branch**

Use `c.QueryBool("wait")`. Poll with `time.NewTicker(150 * time.Millisecond)` and the request context. Return `Retry-After: 2` on `202`. The `LOOKUP_WAIT` value comes from `WithRegistry`.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./tests/contract -run 'TestDefaultMiss|TestWait|TestPartialReturns|TestAbsentFresh' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/api/handlers/business.go server/tests/contract/business_tin_wait_test.go
git commit -m "feat(api): add opt-in cache-through wait for TIN lookup"
```

---

### Task 10: Admin registry status and source endpoints

**Files:**
- Create: `server/internal/api/handlers/registry.go`
- Modify: `server/internal/api/routes.go`
- Test: `server/tests/contract/registry_admin_test.go`

**Interfaces:**
- `NewRegistryHandler(store registry.Reader) *RegistryHandler`.
- `Status` shape:

```go
type Status struct {
    Worker       State                    `json:"worker"`
    Today        Usage                    `json:"today"`
    Totals       map[ProbeStatus]int64    `json:"totals"`
    Ranges       []Range                  `json:"ranges"`
    RecentErrors []Probe                  `json:"recent_errors"`
}
```

- `GET /api/v1/admin/registry/status` → `registry.Status`.
- `GET /api/v1/admin/registry/tin/:tin/source` → `{"data": []SourceRecord}`.
- Both behind `AuthMiddleware` + `RequireRole("admin")`.

- [ ] **Step 1: Write the failing tests**

```go
func TestRegistryStatusReturnsCounts(t *testing.T) { /* fake Reader -> status JSON with worker/today/totals/ranges */ }
func TestRegistrySourceReturnsPayloads(t *testing.T) { /* fake Reader -> 200, one registration + one licence */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./tests/contract -run 'TestRegistryStatus|TestRegistrySource' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the handler and routes**

`Status` reads counts by probe status, today's usage, active ranges, heartbeat, and recent errors. `Source` validates the TIN and returns `business_source_records` for it. Register the routes only when `registryStore != nil`.

Wire `crawler status`: load the store, print `store.Status()` as indented JSON, exit 0.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./tests/contract -run 'TestRegistryStatus|TestRegistrySource' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/api/handlers/registry.go server/internal/api/routes.go server/tests/contract/registry_admin_test.go
git commit -m "feat(api): add admin registry status endpoints"
```

---

### Task 11: Typesense indexing and reindex command

**Files:**
- Modify: `server/internal/business/search_typesense.go`
- Modify: `server/cmd/tools/init-typesense/main.go`
- Modify: `server/internal/registry/worker.go` (index after commit)
- Modify: `server/cmd/crawler/main.go` (`reindex`)
- Test: `server/internal/business/search_typesense_registry_test.go`, `server/internal/registry/reindex_test.go`

**Interfaces:**
- Add `IndexDocument(ctx context.Context, doc map[string]any) error` to `*TypesenseSearcher`.
- Worker index doc fields: `id`, `tin`, `registered_name`, `registered_name_am`, `trade_name`, `business_type`, `operational_status`, `data_source`, `claim_state`.
- `crawler reindex` batches 500 rows from `ListEtradeBusinesses`.

- [ ] **Step 1: Write the failing tests**

```go
func TestIndexDocumentIncludesRegistryFields(t *testing.T) { /* fake Typesense HTTP server captures body */ }
func TestReindexUpsertsEtradeRows(t *testing.T) { /* 3 rows -> 3 documents */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/business -run TestIndexDocument -v`
Run: `cd server && go test ./internal/registry -run TestReindex -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

- Add `registered_name_am` (optional string), `data_source` (facet), `claim_state` (facet, default `unclaimed`) to the collection schema and `IndexDocument`.
- After a successful `CommitOutcome`, call `IndexDocument` with the doc; log and continue on failure.
- `reindex` reads `businesses` joined to claim state in batches and calls `IndexDocument`.
- Add `WithIncludeUnclaimed(bool)` to `TypesenseSearcher`. When false, `SearchByName` sets `FilterBy: "claim_state:!=unclaimed"`. Wire `cfg.SearchIncludeUnclaimed` in `cmd/api/main.go`.
- Test: `TestSearchByNameExcludesUnclaimedWhenConfigured` with a fake Typesense HTTP server asserting the `filter_by` query parameter.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/business -run TestIndexDocument -v`
Run: `cd server && go test ./internal/registry -run TestReindex -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/business/search_typesense.go server/cmd/tools/init-typesense server/internal/registry/worker.go server/cmd/crawler server/internal/business/search_typesense_registry_test.go server/internal/registry/reindex_test.go
git commit -m "feat(search): index registry fields and add reindex"
```

---

### Task 12: Deployment, TLS certificate, and runbook

**Files:**
- Create: `server/deploy/certs/gsgccr3evtlsca2025.crt`
- Create: `server/scripts/fetch-etrade-intermediate.sh`
- Modify: `server/Dockerfile`
- Modify: `server/docker-compose.yml`
- Create: `server/README-registry.md` (runbook)
- Test: `server/internal/registry/tls_test.go`

- [ ] **Step 1: Fetch the missing intermediate**

```bash
#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
mkdir -p "$ROOT/deploy/certs"
curl -fsS http://secure.globalsign.com/cacert/gsgccr3evtlsca2025.crt \
  -o "$ROOT/deploy/certs/gsgccr3evtlsca2025.crt"
openssl x509 -in "$ROOT/deploy/certs/gsgccr3evtlsca2025.crt" -noout -subject
```

Run it once and commit the PEM.

- [ ] **Step 2: Write the failing TLS test**

```go
func TestBundledIntermediateParses(t *testing.T) {
    pemBytes, err := os.ReadFile("../../deploy/certs/gsgccr3evtlsca2025.crt")
    require.NoError(t, err)
    pool := x509.NewCertPool()
    require.True(t, pool.AppendCertsFromPEM(pemBytes))
}
```

- [ ] **Step 3: Update the Dockerfile**

Build both binaries and copy the cert:

```dockerfile
RUN CGO_ENABLED=0 GOOS=linux go build -o api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -o crawler ./cmd/crawler
COPY --from=builder /build/api /api
COPY --from=builder /build/crawler /crawler
COPY --from=builder /build/deploy/certs/gsgccr3evtlsca2025.crt /certs/gsgccr3evtlsca2025.crt
```

The build context is `server/`, so the cert lives at `server/deploy/certs/` and is copied into the image at `/certs/`. `ETRADE_CA_FILE` is `/certs/gsgccr3evtlsca2025.crt` in the container and `deploy/certs/gsgccr3evtlsca2025.crt` when running from `server/`.

- [ ] **Step 4: Add the compose service**

```yaml
  crawler:
    build: .
    command: ["/crawler", "run"]
    environment:
      DATABASE_URL: postgres://hubel:dev-only-password@postgres:5432/hubel?sslmode=disable
      ETRADE_CA_FILE: /certs/gsgccr3evtlsca2025.crt
      CRAWLER_ENABLED: "true"
    depends_on:
      postgres:
        condition: service_healthy
    restart: unless-stopped
```

- [ ] **Step 5: Run verification**

Run: `cd server && go build ./...`
Run: `cd server && go test ./internal/registry -run TestBundledIntermediateParses -v`
Run: `cd server && docker compose config`
Expected: build, PASS, valid config.

- [ ] **Step 6: Commit**

```bash
git add server/Dockerfile server/docker-compose.yml server/deploy server/scripts server/README-registry.md server/internal/registry/tls_test.go
git commit -m "chore(crawler): add deployment and TLS bundle"
```

---

### Task 13: End-to-end verification

**Files:** none.

- [ ] **Step 1: Start dependencies**

Run: `cd server && docker compose up -d postgres typesense`

Then run the API against the compose database (migrations run at startup):

```bash
cd server
DATABASE_URL='postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable' \
TYPESENSE_URL='http://localhost:8108' TYPESENSE_API_KEY='dev-xyz123' \
go run ./cmd/api
```

- [ ] **Step 2: Survey a small slice**

Run: `cd server && go run ./cmd/crawler survey --samples 5`
Expected: a report; at least one anchor has a non-zero hit rate; no `417` storm.

- [ ] **Step 3: Crawl and inspect**

Insert a range covering `0000000000–0000000099`, then run the crawler:

```sql
INSERT INTO crawl_ranges (name, start_tin, end_tin, last_tin, priority, status)
VALUES ('smoke', 0, 99, 0, 0, 'queued');
```

```bash
cd server && go run ./cmd/crawler run
curl -s localhost:3000/api/v1/businesses/tin/0000000000 | jq
```

Expected: `200`, `data.licenses`, `data.managers`, `data.claim_state`, `meta.cache="hit"`.

- [ ] **Step 4: Kill and resume**

Stop the crawler mid-range, restart it, and confirm the next call starts at the persisted `last_tin` and does not re-fetch `fetched`/`absent` TINs.

- [ ] **Step 5: Cold-TIN wait**

Request a TIN outside the crawled range:

```bash
curl -i "localhost:3000/api/v1/businesses/tin/0036747459"
curl -i "localhost:3000/api/v1/businesses/tin/0036747459?wait=true"
```

Expected: first `404` with `fetch_queued=true`; after the worker runs, `200` (or `202` if the worker is busy).

- [ ] **Step 6: Final checks**

Run: `cd server && gofmt -l . && go vet ./... && go test ./...`
Expected: no formatting output, no vet errors, all tests pass.

---

## Self-Review

- **Spec coverage:** goals §3 → tasks 1–13; data model §9 → tasks 1, 2, 5; client §10 → task 3; mapping §10.5 → task 4; survey §11 → task 6; worker §12 → task 7; API §13 → tasks 8–10; config §14 → tasks 7, 12; operations §15 → task 12; testing §16 → every task; rollout §17 → task order; risks §18 → Review Focus + tests; decisions §19 → reflected in tasks; capacity/claim state §9.11 → tasks 5, 8, 11.
- **Type consistency:** `Source`, `Record`, `Outcome`, `ProbeStatus`, `Reader`, `Detail`, `ClaimState` are defined once and reused.
- **Review Focus:** each of the five items has a named test in the owning task (Task 4 #1, Task 7 #2/#3, Task 5 #4, Task 9 #5).
- **Proportion:** signatures and test assertions only; bodies are left to the implementer except the migration SQL and headers.
