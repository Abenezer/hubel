# AddisBiz Directory Ingestion (Shared Ingestion Spine) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the shared ingestion spine and AddisBiz source that fills Hubel's registry with directory listings, resumably and politely, and publishes them as first-class searchable businesses with provenance.

**Architecture:** One `crawler` binary with a source registry. `internal/ingest` defines the source, fetch, publisher, identity, store, and page-driver contracts. AddisBiz is a pure `PageSource`; `pagecrawl` turns it into a Postgres-backed resumable queue. Every source publishes through one publisher that owns identity, field authority, provenance, conflicts, and merges. Etrade is source #2 and consumes the same spine.

**Tech Stack:** Go 1.25.5, Fiber v2, pgx v5, sqlc v1.30, goose v3, zerolog, testify, testcontainers, Typesense, `github.com/PuerkitoBio/goquery` for HTML.

**Specs:**
- `docs/superpowers/specs/2026-11-25-addisbiz-directory-ingestion-design.md` (canonical for the shared spine)
- `docs/superpowers/specs/2026-11-25-etrade-tin-ingestion-design.md` (source #2; must stay compatible)
- `docs/superpowers/plans/2026-11-25-etrade-tin-ingestion.md` (depends on this plan's shared packages and migrations)

## Global Constraints

- Go module `hubel/server`; run every command from `server/`.
- SQL migrations are additive except the documented `businesses` relaxations. The shared migration is `server/internal/database/migrations/005_shared_ingestion.sql`.
- Use `sqlc` for fixed queries. Hand-write pgx only for candidate matching and the field-authority loop, where the query shape depends on the record.
- `businesses.tin` and `businesses.registration_date` become nullable. Manual create and CSV import stay strict: TIN, legal form, date, and a contact method are still required on those paths.
- Directory rows publish immediately with `data_source='addisbiz'`, `business_type='other'`, `operational_status='unknown'`, and quality flags. Never invent a TIN, date, or address.
- Every source publishes through `ingest.Publisher`. No source writes `businesses` directly.
- `Publish` is transaction-only. Typesense indexing happens in the caller after commit, so an index failure never rolls back the database and the index never sees uncommitted rows.
- One HTTP request in flight per source; `CRAWLER_MIN_INTERVAL=1s`. Do not raise it before a clean full run.
- User agent is `HubelBot/1.0 (+<CRAWLER_CONTACT_URL>)`. Never impersonate a browser or an AI-training crawler.
- Respect `robots.txt`: `*` is allowed; AI-training user agents are disallowed by name. Do not send their names.
- Per-source Postgres advisory lock, per UTC day per source request budget in `crawl_usage(day, source)`.
- All timestamps UTC. `crawl_work.next_attempt_at` is never null.
- Adapter unit tests never touch the network. Engine tests use `httptest` plus testcontainers Postgres and a fake page source.
- Claim creation/approval and profile read paths stay unchanged. Editing a claimed directory row remains out of scope.
- After every task: `cd server && gofmt -w . && go test ./...` (use `-short` when Docker is unavailable). Commit at the end of each task.

## Review Focus

These are the inputs and failure modes the spec implies but no single happy-path test covers. Each line is pinned to the task that owns the code.

1. **A detail page with no JSON-LD and no usable name** — the source record is stored as `invalid`, no business is published, the run continues, and the counter increments.
2. **A listing missing every phone, or showing only a truncated card phone** — `contact_phone` is null, `missing_phone` is set, and no partial number from a listing card is ever stored.
3. **Pagination loops and duplicate listing links** — the same detail is enqueued once per run, fetched once, and published once.
4. **A crash or `SIGKILL` while an item is `running`** — restart reclaims the stale item after the lease, does not lose it, and does not duplicate published rows.
5. **Rerunning an unchanged listing** — no business write, no phone/category replacement, and no Typesense reindex.
6. **The same business from AddisBiz and etrade** — one canonical row, two `business_sources` rows, etrade legal fields win, the directory trade name survives, and an owner-verified field is never overwritten.

---

## File Structure

**New shared spine**

```
server/internal/ingest/source.go              Source, PageSource, Deps, Record, WorkItem, errors
server/internal/ingest/errors.go              sentinels + HTTPError
server/internal/ingest/fetch/client.go        HTTP client, pacing, retries, circuit breaker
server/internal/ingest/fetch/robots.go        robots.txt parsing and matching
server/internal/ingest/identity/normalize.go  name/phone/domain normalization
server/internal/ingest/identity/score.go      feature scoring and thresholds
server/internal/ingest/store/store.go         registry, locks, runs, work, usage
server/internal/ingest/store/status.go        latest run, counters, status, stale-index queries
server/internal/ingest/publish/publish.go     Publish entry point, source records, create/link
server/internal/ingest/publish/authority.go   field matrix, provenance, conflicts
server/internal/ingest/publish/merge.go       merge transaction + candidate review
server/internal/ingest/pagecrawl/driver.go    generic page queue driver
server/internal/ingest/sources/addisbiz/adapter.go   Name, Seeds, Parse switch
server/internal/ingest/sources/addisbiz/index.go     root/sector/subcategory extraction
server/internal/ingest/sources/addisbiz/detail.go    JSON-LD + visible detail extraction
server/internal/ingest/sources/addisbiz/normalize.go phones, names, addresses, website
server/internal/ingest/sources/addisbiz/testdata/*.html
server/cmd/crawler/main.go                    command grammar + wiring
server/cmd/crawler/status.go                  status/retry/reindex commands
server/cmd/crawler/indexer.go                 repository + Typesense adapter
server/internal/database/migrations/005_shared_ingestion.sql
server/internal/database/queries/ingestion.sql
```

**Modified**

```
server/internal/database/queries/businesses.sql
server/internal/business/models.go
server/internal/business/repository.go
server/internal/business/repository_postgres.go
server/internal/business/csv_parser.go
server/internal/business/validation.go
server/internal/business/search.go
server/internal/business/search_typesense.go
server/internal/api/handlers/business.go
server/internal/config/config.go
server/cmd/tools/init-typesense/main.go
specs/001-business-registry-backend/contracts/openapi.yaml
server/Dockerfile
server/docker-compose.yml
server/Makefile
server/README.md
```

---

### Task 1: Shared schema migration

**Files:**
- Create: `server/internal/database/migrations/005_shared_ingestion.sql`
- Create: `server/internal/database/migrations_shared_test.go` (package `database`, so it can use the embedded `migrations` FS)
- Test: same file

**Interfaces:**
- Produces tables: `source_registry`, `business_sources`, `business_phones`, `business_categories`, `business_source_records`, `business_match_candidates`, `business_field_provenance`, `business_conflicts`, `business_merges`, `crawl_runs`, `crawl_work`, `crawl_usage`.
- Produces `businesses` columns: nullable `tin`/`registration_date`, `website`, `data_source`, `source_synced_at`, `quality_flags`, `merged_into`, `normalized_name`.
- Produces the `pg_trgm` extension and a GIN trigram index on `businesses.normalized_name`.

- [ ] **Step 1: Write the failing migration test**

```go
func TestSharedIngestionSchema(t *testing.T) {
    // testcontainers postgres:16-alpine, database.RunMigrations(pool)
    // assert every table below resolves via to_regclass
    for _, table := range []string{
        "source_registry", "business_sources", "business_phones", "business_categories",
        "business_source_records", "business_match_candidates", "business_field_provenance",
        "business_conflicts", "business_merges", "crawl_runs", "crawl_work", "crawl_usage",
    } { /* require.NotNil(to_regclass) */ }

    // registry seeds and ranks
    // SELECT source, trust_rank FROM source_registry ORDER BY trust_rank
    // expect owner=10, etrade=20, manual=30, addisbiz=40, unknown=50
}

func TestSharedIngestionBusinessRelaxations(t *testing.T) {
    // two rows with tin NULL succeed
    // two rows with tin '1234567890' fail on the second
    // registration_date NULL, address default '', no contact columns succeed
    // business_type 'other' and operational_status 'unknown' succeed
    // contact_phone column is varchar(50), registered_name/trade_name varchar(512)
    // registered_name_am/source_reg_no/paid_up_capital columns exist
    // data_source rejects 'other' and accepts manual/addisbiz/etrade
}

func TestSharedMigrationsUpDown(t *testing.T) {
    // empty database: goose.Up -> goose.DownTo(0) -> goose.Up again
    // no error, and source_registry has five seed rows after the second Up
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/database -run 'TestShared' -v`
Expected: FAIL — tables and columns missing.

- [ ] **Step 3: Write `005_shared_ingestion.sql`**

Create every table exactly as specified in design §9.2–§9.13. Lock these decisions:

- `CREATE EXTENSION IF NOT EXISTS pg_trgm;`
- `businesses`: drop `idx_businesses_tin`; drop `chk_contact_method`; drop/recreate `chk_business_type` (adds `other`) and `chk_operational_status` (adds `unknown`); alter `contact_phone` to `VARCHAR(50)`, `registered_name`/`trade_name` to `VARCHAR(512)`; drop `NOT NULL` on `tin` and `registration_date`; set `address DEFAULT ''`; add `website TEXT`, `data_source TEXT NOT NULL DEFAULT 'manual'`, `source_synced_at TIMESTAMPTZ`, `quality_flags JSONB NOT NULL DEFAULT '{}'`, `merged_into UUID REFERENCES businesses(id)`, `normalized_name TEXT`.
- Also add `registered_name_am VARCHAR(512)`, `source_reg_no VARCHAR(100)`, and `paid_up_capital NUMERIC(18,2)` now, so the shared publisher can address etrade legal fields without a second compile-time schema change. The etrade migration uses `ADD COLUMN IF NOT EXISTS` and is a no-op for these three.
- Recreate the TIN unique index as `ON businesses(tin) WHERE tin IS NOT NULL AND deleted_at IS NULL`.
- `normalized_name` gets `CREATE INDEX idx_businesses_normalized_name_trgm ON businesses USING gin (normalized_name gin_trgm_ops);`. Backfill existing rows with `lower(registered_name)`.
- `source_registry` seeds: `owner` (claim, 10), `etrade` (api, 20), `manual` (manual, 30), `addisbiz` (page, 40), `unknown` (manual, 50).
- Backfill `business_sources` for existing rows: `manual` rank 30, `link_method='manual'`, `status='active'`; then one `owner` rank 10 row for each existing `memberships.role='owner'`, `link_method='claim'`. Both use `ON CONFLICT DO NOTHING`.
- `business_source_records` uniqueness is `(source, kind, external_key)`; `tin` is nullable `CHAR(10)`.
- `business_phones` has `UNIQUE (business_id, source, kind, normalized)` and a partial unique index `ON business_phones(business_id) WHERE is_primary`.
- `business_categories` has `UNIQUE (business_id, source, category_slug)`.
- `business_match_candidates` has a unique expression index over the coalesced pair key so null `right_source`/`right_key` still dedupe.
- `crawl_work` has `UNIQUE (run_id, kind, external_key)` and index `(run_id, status, next_attempt_at, priority, id)`.
- `crawl_usage` is `PRIMARY KEY (day, source)` with `details JSONB NOT NULL DEFAULT '{}'`.
- Write the matching `+goose Down` that drops in reverse order and restores the old constraints. Keep `other`/`unknown` in the restored checks so Down still applies when directory rows exist.

- [ ] **Step 4: Run the migration tests**

Run: `cd server && go test ./internal/database -run 'TestShared' -v`
Expected: PASS, including up/down/up.

- [ ] **Step 5: Commit**

```bash
git add server/internal/database/migrations/005_shared_ingestion.sql server/internal/database/migrations_shared_test.go
git commit -m "feat(db): add shared ingestion schema"
```

---

### Task 2: Nullable TIN contract and API ripple

**Files:**
- Modify: `server/internal/database/queries/businesses.sql`
- Modify: `server/internal/business/models.go`, `repository.go`, `repository_postgres.go`, `csv_parser.go`, `validation.go`, `search.go`, `search_typesense.go`
- Modify: `server/internal/api/handlers/business.go`
- Modify: `server/cmd/tools/init-typesense/main.go`
- Modify: `specs/001-business-registry-backend/contracts/openapi.yaml`
- Regenerate: `server/internal/database/*.go` via `sqlc generate`
- Test: `server/internal/business/models_test.go`, `validation_test.go`, `repository_postgres_test.go`, `search_typesense_test.go`

**Interfaces:**
- `Business.TIN *string`, `RegistrationDate *time.Time`, `Website *string`, `DataSource string`, `SourceSyncedAt *time.Time`, `QualityFlags map[string]any`, `MergedInto *uuid.UUID`, `Sources []string`, `RegisteredNameAm *string`, `SourceRegNo *string`, `PaidUpCapital *float64`.
- `BusinessSearchResult.TIN *string`, `DataSource string`, `Sources []string`.
- `BusinessRepository` signatures do not change.
- `GetByID` and `GetByTIN` follow `merged_into` up to three hops and return the survivor.
- `Create` still calls `ValidateBusiness`, which rejects a nil TIN on manual input.

- [ ] **Step 1: Write the failing tests**

```go
func TestBusinessJSONNullTINAndDate(t *testing.T) {
    b := Business{RegisteredName: "AARAN HOTEL", DataSource: "addisbiz"}
    raw, _ := json.Marshal(b)
    assert.Contains(t, string(raw), `"tin":null`)
    assert.Contains(t, string(raw), `"registration_date":null`)
}

func TestValidateBusinessRequiresTIN(t *testing.T) {
    b := &Business{RegisteredName: "X", BusinessType: Other, OperationalStatus: Unknown}
    errs := ValidateBusiness(b)
    assert.Contains(t, errs.Error(), "TIN is required")
}

func TestRepositoryRoundTripsDirectoryRow(t *testing.T) {
    // insert via SQL with tin NULL, registration_date NULL, data_source='addisbiz'
    // GetByID returns nil TIN/date, address, website, quality flags, sources=["addisbiz"]
}

func TestRepositoryFollowsMergedInto(t *testing.T) {
    // seed survivor + loser with loser.merged_into=survivor.id
    // GetByID(loser) returns survivor.ID
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/business -run 'TestBusinessJSON|TestValidateBusinessRequiresTIN|TestRepositoryRoundTripsDirectoryRow|TestRepositoryFollowsMergedInto' -v`
Expected: FAIL — types still use `string`/`time.Time`.

- [ ] **Step 3: Update queries and regenerate**

Add the new columns to every `businesses` SELECT/RETURNING list in `queries/businesses.sql`:

```text
website, data_source, source_synced_at, quality_flags, merged_into, normalized_name,
registered_name_am, source_reg_no, paid_up_capital
```

Add `queries/ingestion.sql` with `ListBusinessSources`:

```sql
-- name: ListBusinessSources :many
SELECT business_id, source
FROM business_sources
WHERE business_id = ANY($1::uuid[])
ORDER BY business_id, source;
```

Run `cd server && sqlc generate`. Do not hand-edit generated files.

- [ ] **Step 4: Update the domain, repository, handlers, and search**

- `convertFromDB` maps `pgtype.Text`/`pgtype.Date`/`pgtype.Timestamptz` to pointers, `QualityFlags []byte` to `map[string]any`, and `PaidUpCapital pgtype.Numeric` to `*float64` via `Float64Value()`.
- `Create`/`BulkCreate` pass `pgtype.Text{Valid: business.TIN != nil}` and `pgtype.Date{Valid: business.RegistrationDate != nil}`. Their duplicate checks call `GetBusinessByTIN` with the same `pgtype.Text`, not a raw `*string`.
- `Update` compares `*string` TINs by value (both nil, or both equal); nil vs non-nil is `ErrImmutableField`.
- `GetByID` and `GetByTIN` follow `MergedInto`; a directory-only row (`tin IS NULL`) is never returned by `GetByTIN`.
- After loading one or many businesses, call `ListBusinessSources` once per page and fill `Sources` (always include `DataSource` if the list is empty).
- Handlers: guard nil TIN in logs, set pointers when building `Business` from create/update requests, keep create/update validation strict.
- `csv_parser.go`: build `TIN` as `*string`; a missing/blank TIN is still a row error, not a directory row.
- `ValidateBusiness` takes `TIN *string`; `validateTIN` rejects nil/empty; length checks allow 512 for names.
- Add `Other BusinessType = "other"` and `Unknown OperationalStatus = "unknown"` constants for directory rows. Keep `validateBusinessType`/`validateOperationalStatus` rejecting them, so manual create and CSV import remain strict.
- `BusinessSearchResult.TIN` is `*string`; `SearchByName` only sets it when the document has a string.
- `TypesenseSearcher.Index`/`BulkIndex` omit `tin` when nil and add `data_source` and `sources`; `init-typesense` marks `tin` optional and adds `data_source` (facet) and `sources` (`string[]`, optional). Update `init-typesense`'s `indexBusinessData` SELECT to scan `tin` as `*string`, include `data_source`, and omit `tin` from the document when null.
- OpenAPI `Business` schema: `tin` and `registration_date` nullable, add `website`, `data_source`, `sources`, `quality_flags`, `source_synced_at`; keep `GET /businesses/tin/{tin}` semantics unchanged.

- [ ] **Step 5: Run the package and contract tests**

Run: `cd server && go test ./internal/business ./internal/api/... ./tests/contract/...`
Expected: PASS. Fix every compile error caused by the nullable TIN; do not weaken manual validation.

- [ ] **Step 6: Commit**

```bash
git add server/internal/business server/internal/database server/internal/api/handlers/business.go \
  server/cmd/tools/init-typesense/main.go specs/001-business-registry-backend/contracts/openapi.yaml
git commit -m "feat(api): allow directory businesses without a TIN"
```

---

### Task 3: Ingest contracts, config, and shared store

**Files:**
- Create: `server/internal/ingest/source.go`
- Create: `server/internal/ingest/errors.go`
- Create: `server/internal/ingest/store/store.go`
- Create: `server/internal/database/queries/ingestion.sql` (append run/work/usage/lock queries)
- Modify: `server/internal/config/config.go`
- Test: `server/internal/ingest/store/store_integration_test.go`, `server/internal/config/config_test.go`

**Interfaces:**

```go
// internal/ingest/source.go
type Source interface {
    Name() string
    Run(ctx context.Context, deps Deps) error
}

type PageSource interface {
    Name() string
    Seeds() []WorkItem
    Parse(item WorkItem, body []byte) (Result, error)
}

type WorkItem struct {
    Kind     string
    URL      string
    Key      string
    Depth    int
    Priority int
}

type Result struct {
    Next   []WorkItem
    Record *Record
}

type Record struct {
    SourceKey string
    Kind      string
    SourceURL string
    TIN       string
    Name      string
    Phones    []Phone
    Website   string
    Address   Address
    Sector    string
    Category  string
    SectorSlug   string // path slug, e.g. "hospitality"
    CategorySlug string // path slug, e.g. "hotels"
    Extras    map[string]any
    Flags     []string
    Raw       map[string]any
}

type Phone struct {
    Kind   string // mobile | office | fax | other
    Number string
}

type Address struct {
    Street  string
    City    string
    Region  string
    Country string
}

type Response struct {
    StatusCode  int
    Body        []byte
    ContentType string
    FinalURL    string
    Attempts    int // total HTTP attempts, including retries; used for the day budget
}

type Fetcher interface {
    Get(ctx context.Context, url string) (Response, error)
}

type Publisher interface {
    Publish(ctx context.Context, tx pgx.Tx, rec *Record) (PublishResult, error)
}

type PublishResult struct {
    BusinessID uuid.UUID
    Created    bool
    Linked     bool
    Conflicts  int
    Status     string // applied, updated, unchanged, linked, skipped_*, invalid
}

type SourceInfo struct {
    Source      string
    DisplayName string
    TrustRank   int
    Enabled     bool
}

type Store interface {
    ResolveSource(ctx context.Context, source string) (SourceInfo, error)
    TryLock(ctx context.Context, source string) (release func(), ok bool, err error)
    Usage(ctx context.Context, source string, day time.Time) (int64, error)
    AddUsage(ctx context.Context, tx pgx.Tx, source string, day time.Time, requests int, details map[string]int) error
}

type Indexer interface {
    IndexBusiness(ctx context.Context, businessID uuid.UUID) error
}

type Deps struct {
    Fetch   Fetcher
    Publish Publisher
    Store   Store
    Indexer Indexer // optional; nil disables indexing
    Log     zerolog.Logger
    Config  Config
}

type Config struct {
    Source                string
    ContactURL            string
    MinInterval           time.Duration
    MaxConcurrency        int
    HTTPTimeout           time.Duration
    MaxAttempts           int
    LeaseTimeout          time.Duration
    MaxDepth              int
    DailyRequestBudget    int64
    Enabled               bool
    SearchEnabled         bool
    MatchAutoLink         float64
    MatchReview           float64
    MatchRejectMemoryDays int
}

type Run struct {
    ID     uuid.UUID
    Source string
    Status string
}

type Work struct {
    ID       int64
    RunID    uuid.UUID
    Kind     string
    URL      string
    Key      string
    Depth    int
    Priority int
    Attempts int
    Status   string
}

type WorkOutcome struct {
    Status        string // queued, done, failed, skipped
    HTTPStatus    int
    ErrText       string
    NextAttemptAt time.Time
    Next          []WorkItem
    Requests      int
    Published     *PublishResult
    Invalid       bool
}

type RunCounters struct {
    IndexDone  int64
    DetailDone int64
    New        int64
    Updated    int64
    Skipped    int64
    Invalid    int64
    Requests   int64
    Errors     int64
}
```

```go
// internal/ingest/store/store.go
type Postgres struct { /* pool, queries */ }

func New(pool *pgxpool.Pool) *Postgres

func (s *Postgres) ResolveSource(ctx context.Context, source string) (ingest.SourceInfo, error)
func (s *Postgres) TryLock(ctx context.Context, source string) (release func(), ok bool, err error)
func (s *Postgres) Usage(ctx context.Context, source string, day time.Time) (int64, error)
func (s *Postgres) AddUsage(ctx context.Context, tx pgx.Tx, source string, day time.Time, requests int, details map[string]int) error

func (s *Postgres) CreateRun(ctx context.Context, source string, cfg map[string]any) (ingest.Run, error)
func (s *Postgres) IncompleteRun(ctx context.Context, source string) (*ingest.Run, error)
func (s *Postgres) ResumeRun(ctx context.Context, runID uuid.UUID) (ingest.Run, error)
func (s *Postgres) SeedWork(ctx context.Context, runID uuid.UUID, items []ingest.WorkItem) error
func (s *Postgres) ReclaimStale(ctx context.Context, runID uuid.UUID, lease time.Duration) (int64, error)
func (s *Postgres) ClaimWork(ctx context.Context, runID uuid.UUID) (*ingest.Work, error)
func (s *Postgres) Begin(ctx context.Context) (pgx.Tx, error)
func (s *Postgres) CompleteWork(ctx context.Context, tx pgx.Tx, runID uuid.UUID, workID int64, out ingest.WorkOutcome) error
func (s *Postgres) HasRunning(ctx context.Context, runID uuid.UUID) (bool, error)
func (s *Postgres) MarkRun(ctx context.Context, runID uuid.UUID, status string) error
func (s *Postgres) Heartbeat(ctx context.Context, runID uuid.UUID) error
func (s *Postgres) Counters(ctx context.Context, runID uuid.UUID) (ingest.RunCounters, error)
func (s *Postgres) ResetFailed(ctx context.Context, runID uuid.UUID) (int64, error)
```

- [ ] **Step 1: Write the failing config test**

```go
func TestCrawlerDefaults(t *testing.T) {
    cfg, err := Load()
    require.NoError(t, err)
    assert.Equal(t, time.Second, cfg.CrawlerMinInterval)
    assert.Equal(t, 1, cfg.CrawlerMaxConcurrency)
    assert.Equal(t, 30*time.Second, cfg.CrawlerHTTPTimeout)
    assert.Equal(t, 3, cfg.CrawlerMaxAttempts)
    assert.Equal(t, 15*time.Minute, cfg.CrawlerLeaseTimeout)
    assert.Equal(t, int64(100000), cfg.CrawlerDailyRequestBudget)
    assert.True(t, cfg.CrawlerEnabled)
    assert.Equal(t, 0.90, cfg.MatchAutoLink)
    assert.Equal(t, 0.70, cfg.MatchReview)
}
```

- [ ] **Step 2: Write the failing store integration tests**

```go
func TestResolveSourceRejectsMissingOrDisabled(t *testing.T)
func TestTryLockIsPerSource(t *testing.T) // addisbiz locked; etrade lock still succeeds
func TestSeedWorkDedupes(t *testing.T)    // same (kind,key) inserted twice -> 1 row
func TestClaimWorkOrdersByPriorityThenID(t *testing.T)
func TestClaimWorkSkipsLockedRows(t *testing.T) // two concurrent claims get different rows
func TestReclaimStaleRunning(t *testing.T)      // old started_at -> queued, fresh row untouched
func TestCompleteWorkInsertsNextAndCounter(t *testing.T)
func TestUsageIsPerDayPerSource(t *testing.T)
```

- [ ] **Step 3: Run them to verify they fail**

Run: `cd server && go test ./internal/config -run TestCrawlerDefaults -v && go test ./internal/ingest/store -run Test -v`
Expected: FAIL — config fields and package missing.

- [ ] **Step 4: Implement config and the ingest contracts**

Add the `Crawler*`, `Match*` fields from the design §12.2 to `config.Config`, using the exact env names and defaults. Add `internal/ingest/source.go` and `errors.go` with the interfaces above plus:

```go
var (
    ErrNotFound          = errors.New("not found")
    ErrPermanent         = errors.New("permanent")
    ErrRateLimited       = errors.New("rate limited")
    ErrTransient         = errors.New("transient")
    ErrRobotsDisallowed  = errors.New("robots disallowed")
)

type HTTPError struct { Code int; URL, Body string; Attempts int }
func (e *HTTPError) Error() string
func (e *HTTPError) Unwrap() error // 204/404/410 -> ErrNotFound; 401/403/417/429 -> ErrRateLimited; 5xx -> ErrTransient; other 4xx -> ErrPermanent
```

- [ ] **Step 5: Implement the store**

- `ResolveSource` reads `source_registry`; missing or `enabled=false` is an error.
- `TryLock` acquires a dedicated pool connection and calls `pg_try_advisory_lock(hashtext('crawler:' || $1))`; the returned release unlocks and releases the connection.
- `CreateRun`/`ResumeRun` enforce one incomplete run per source. `IncompleteRun` returns the newest `running`/`paused` run or nil.
- `SeedWork` uses `ON CONFLICT (run_id, kind, external_key) DO NOTHING`.
- `ClaimWork` is one statement with `FOR UPDATE SKIP LOCKED`, sets `status='running'`, `started_at=now()`, `attempts=attempts+1`.
- `ReclaimStale` resets `running` rows older than the lease to `queued` with `next_attempt_at=now()`.
- `CompleteWork` runs in the caller's transaction: update the work row, insert `Next` idempotently, update run counters from `Published`/`Invalid`/`Status`.
- `AddUsage` upserts `crawl_usage` and merges `details` JSONB.
- `ClaimWork` must not use `next_attempt_at IS NULL`; the column is `NOT NULL`.

- [ ] **Step 6: Run the tests**

Run: `cd server && go test ./internal/config ./internal/ingest/...`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add server/internal/ingest server/internal/config server/internal/database/queries/ingestion.sql
git commit -m "feat(ingest): add source contracts, config, and shared store"
```

---

### Task 4: Shared fetch client

**Files:**
- Create: `server/internal/ingest/fetch/client.go`
- Create: `server/internal/ingest/fetch/robots.go`
- Test: `server/internal/ingest/fetch/client_test.go`, `robots_test.go`

**Interfaces:**

```go
type Config struct {
    UserAgent             string
    MinInterval           time.Duration
    Timeout               time.Duration
    MaxAttempts           int
    RetryDelays           []time.Duration // default 1m, 10m, 1h
    MaxConsecutiveBlocked int               // default 5
    PauseDuration         time.Duration     // default 1h
    Now                   func() time.Time
    Sleep                 func(context.Context, time.Duration) error
    HTTPClient            *http.Client
}

func New(cfg Config) *Client
func (c *Client) Get(ctx context.Context, rawURL string) (ingest.Response, error)
func (c *Client) Pause(d time.Duration)
func (c *Client) PausedUntil() time.Time
```

- [ ] **Step 1: Write the failing tests**

```go
func TestSendsHonestUserAgentAndAcceptsGzip(t *testing.T)
func TestEnforcesMinimumStartInterval(t *testing.T) // fake clock records sleeps
func TestRetriesTransientThenSucceeds(t *testing.T) // 500,500,200 -> 3 calls
func Test404IsPermanentNotFound(t *testing.T)
func Test403PausesAfterFiveConsecutive(t *testing.T)
func TestErrorRateTripsBreaker(t *testing.T)          // >50% failures in the last 50 requests pauses
func TestOffsiteRedirectIsPermanent(t *testing.T)     // 3xx to another host -> ErrPermanent
func TestRobotsDisallowBlocksPath(t *testing.T) // ClaudeBot disallowed, HubelBot allowed
func TestRobotsMissingAllowsAll(t *testing.T)   // 404 robots -> allowed
func TestRobotsServerErrorIsTransient(t *testing.T)
func TestNonHTMLIsReturnedForCallerToReject(t *testing.T) // content type is not silently accepted
func TestResponseCountsAttempts(t *testing.T)            // 500,500,200 -> Attempts == 3
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/fetch -run Test -v`
Expected: FAIL — package missing.

- [ ] **Step 3: Implement pacing, retries, and circuit breaker**

- `Get` waits for the pause window, then for `MinInterval` since the last request start.
- On 429/5xx, timeout, reset, or gzip error, retry up to `MaxAttempts` using `RetryDelays`.
- 204/404/410 return `HTTPError` unwrapping to `ErrNotFound`. 401/403 return `ErrRateLimited` immediately and count toward the circuit breaker. 417/429 return `ErrRateLimited` after `Retry-After`/retry handling.
- Track consecutive 403/429 and a 50-request error window; trip `Pause` for `PauseDuration`.
- Parse `Retry-After` seconds on 417/429 and use it as the pause when larger.
- Follow redirects, but if the final host differs from the requested host, return `HTTPError` unwrapping to `ErrPermanent` so off-site redirects are skipped.
- Set `Response.Attempts` to the number of HTTP calls made for that `Get`; error values carry the same count.
- Accept gzip and cap the body at 8 MiB.

- [ ] **Step 4: Implement `robots.go`**

- Fetch `<scheme>://<host>/robots.txt` once per host and cache the parsed groups.
- Match the product token of `UserAgent` first, then `*`; the most specific matching group wins.
- Longest matching `Allow`/`Disallow` path wins; `Allow: /` with no disallow permits everything.
- 404 permits all; 5xx returns `ErrTransient`; disallowed path returns `ErrRobotsDisallowed`.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/fetch -run Test -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/fetch
git commit -m "feat(ingest): add polite shared fetch client"
```

---

### Task 4A: Per-source fetch headers and TLS roots

**Files:**
- Modify: `server/internal/ingest/fetch/client.go`
- Test: `server/internal/ingest/fetch/client_test.go`

**Interfaces:**
- Extend `fetch.Config` with:
  - `DefaultHeaders map[string]string` — applied to every request unless the request already sets the header.
  - `CAFile string` — PEM file appended to the system roots.
  - `InsecureSkipVerify bool` — debug only.
- `New(cfg Config) *Client` keeps its signature.

- [ ] **Step 1: Write the failing tests**

```go
func TestDefaultHeadersAreApplied(t *testing.T)      // x-clientid/referer/accept-language observed by httptest
func TestPerRequestHeaderWinsOverDefault(t *testing.T)
func TestCAFileIsUsedForTLS(t *testing.T)            // httptest.NewTLSServer cert written to a temp PEM
func TestMissingCAFileFallsBackToSystemRoots(t *testing.T)
func TestInsecureSkipVerifyIsOptIn(t *testing.T)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/fetch -run 'TestDefaultHeaders|TestPerRequest|TestCAFile|TestMissingCA|TestInsecure' -v`
Expected: FAIL — config fields/behavior missing.

- [ ] **Step 3: Implement**

- Build the `tls.Config` once in `New`: system roots, then append the PEM in `CAFile` if non-empty. A missing/unreadable CA file logs a warning and falls back to system roots; `InsecureSkipVerify` is honored only when explicitly true.
- Copy `DefaultHeaders` into every request before the request-specific headers; an existing header on the request wins.
- Keep robots requests on the same header/TLS policy.

- [ ] **Step 4: Run the tests**

Run: `cd server && go test ./internal/ingest/fetch -run Test -v`
Expected: PASS, including the original fetch tests.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/fetch
git commit -m "feat(ingest): support per-source fetch headers and TLS roots"
```

---

### Task 5: Identity normalization and scoring

**Files:**
- Create: `server/internal/ingest/identity/normalize.go`
- Create: `server/internal/ingest/identity/score.go`
- Test: `server/internal/ingest/identity/normalize_test.go`, `score_test.go`

**Interfaces:**

```go
func NormalizeName(s string) string                 // NFKC, casefold, punctuation -> space, legal suffixes removed, whitespace collapsed
func NormalizePhone(s string) (e164, last9 string)  // +251... when derivable; last 9 digits for blocking
func NormalizeDomain(raw string) string             // lowercase, strip scheme/www/path/query

type Features struct {
    TINMatch      bool
    TINMismatch   bool
    PhoneExact    bool
    DomainExact   bool
    NameSimilarity float64
    SameCity      bool
    SameCategory  bool
}

type Thresholds struct {
    AutoLink float64 // default 0.90
    Review   float64 // default 0.70
}

type Decision int
const (
    DecisionNew Decision = iota
    DecisionReview
    DecisionLink
    DecisionReject
)

func Score(f Features, t Thresholds) (float64, Decision)
```

- [ ] **Step 1: Write the failing normalization tests**

```go
func TestNormalizePhone(t *testing.T) {
    // "+251 91 574 1674", "00251915741674", "0915741674", "251915741674"
    // all -> "+251915741674", last9 "915741674"
    // "12345" -> cleaned original, last9 "12345"
}

func TestNormalizeName(t *testing.T) {
    // "  ABAY   MINCH LODGE PLC " -> "abay minch lodge"
    // "ኃ/የተ/የግ/ማ አበበ" keeps the Amharic words, removes the suffix token
}

func TestNormalizeDomain(t *testing.T) {
    // "https://WWW.Example.COM/path?utm=1" -> "example.com"
    // "not a url" -> ""
}

func TestTruncatedPhoneIsNotPromoted(t *testing.T) {
    // "+25111433..." -> e164 "" and last9 ""
}
```

- [ ] **Step 2: Write the failing scoring tests**

```go
func TestTINExactIsHardLink(t *testing.T)
func TestTINMismatchIsHardReject(t *testing.T)
func TestPhonePlusNameAutoLinks(t *testing.T) // phone + name>=0.85 + city -> >=0.90 -> Link
func TestNameOnlyNeverLinks(t *testing.T)     // 0.25 + 0.10 + 0.05 < 0.70
func TestMiddleBandReviews(t *testing.T)      // 0.70..0.90 -> Review
func TestPhoneWithoutNameEvidenceDoesNotCount(t *testing.T) // name <0.60 -> no +0.45
```

- [ ] **Step 3: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/identity -run Test -v`
Expected: FAIL — package missing.

- [ ] **Step 4: Implement normalization and scoring**

Use `golang.org/x/text/unicode/norm` and `golang.org/x/text/cases` for NFKC and casefolding. Add those modules with `go get`. Use the exact weights from design §10.5. `PhoneExact` contributes only when `NameSimilarity >= 0.60`. A TIN match returns `DecisionLink`; a TIN mismatch returns `DecisionReject` before any score is computed.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/identity -run Test -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/identity server/go.mod server/go.sum
git commit -m "feat(ingest): add identity normalization and scoring"
```

---

### Task 6: Publisher core — source records, identity, create/link, phones, categories

**Files:**
- Create: `server/internal/ingest/publish/publish.go`
- Create: `server/internal/ingest/publish/store.go`
- Append: `server/internal/database/queries/ingestion.sql`
- Test: `server/internal/ingest/publish/publish_test.go`

**Interfaces:**

```go
type Config struct {
    Source                string
    AutoLink              float64
    Review                float64
    RejectMemoryDays      int
}

type Publisher struct { /* pool, config, ranks */ }

func New(ctx context.Context, pool *pgxpool.Pool, cfg Config) (*Publisher, error)
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, rec *ingest.Record) (ingest.PublishResult, error)
```

`New` loads `source_registry`, fails if `cfg.Source` is missing or disabled, and snapshots `trust_rank` per source.

- [ ] **Step 1: Write the failing publisher tests**

```go
func TestPublishCreatesDirectoryBusiness(t *testing.T) {
    // record AARAN HOTEL, phones mobile+office+fax, address Addis Ababa/Ethiopia,
    // sector Hospitality/category Hotels
    // expect: tin NULL, registered_name and trade_name AARAN HOTEL,
    // business_type other, operational_status unknown, data_source addisbiz,
    // normalized_name "aaran hotel", quality_flags unverified_directory+missing_tin,
    // business_sources addisbiz rank 40, 3 phones, 1 category, provenance rows
}

func TestPublishIsIdempotent(t *testing.T) {
    // same record twice -> 1 business, 1 source record, 1 set of phones,
    // second result.Status == "unchanged", business.updated_at unchanged
}

func TestPublishReviewsPhoneAndName(t *testing.T) // exact phone + name >=0.85 + city = 0.80 -> separate business + pending candidate
func TestPublishLinksOnPhoneDomainAndName(t *testing.T) // phone + domain + name >=0.85 -> same business
func TestPublishDoesNotAutoLinkTwoGovernmentRecords(t *testing.T) // both sources etrade -> review/new, never auto-link
func TestPublishDoesNotLinkOnNameAlone(t *testing.T) // -> new business, no candidate (below review)
func TestPublishMiddleBandCreatesReviewCandidate(t *testing.T)
func TestPublishLinksExactTIN(t *testing.T)
func TestPublishInvalidEmptyName(t *testing.T) // source record invalid, no business
func TestPublishSkipsDeletedBusiness(t *testing.T) // skipped_deleted, no field/phone writes
func TestPublishManualCandidateLeavesFieldsUntouched(t *testing.T) // link only; authority is Task 7
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/publish -run TestPublish -v`
Expected: FAIL — package missing.

- [ ] **Step 3: Implement `Publish`**

Follow design §10.4 steps 1–5 and 7–9, with these decisions:

- Canonical JSON is `json.Marshal` of `rec` (Go sorts map keys); `payload_hash` is SHA-256 hex.
- Upsert `business_source_records(source=cfg.Source, kind=rec.Kind, external_key=rec.SourceKey)`; set `tin` when non-empty.
- If the hash is unchanged and the record is already linked/applied: update `last_seen_at`, set `Status="unchanged"`, return without business writes.
- Empty `rec.Name` → store the source record with `publish_status='invalid'`, return `Status="invalid"` and a nil `BusinessID`.
- If `rec.TIN` is non-empty, look up a live business by TIN first. Never auto-link two records with different non-empty TINs.
- Otherwise block on:
  - `business_phones.normalized` last 9 equal to any record phone,
  - `split_part(split_part(lower(regexp_replace(b.website,'^https?://(www\.)?','')), '/', 1), '?', 1) = $domain`,
  - `similarity(b.normalized_name, $name) >= 0.45` and `b.address ILIKE '%'||$city||'%'` when city is non-empty.
  Limit 50, exclude `deleted_at IS NOT NULL` and `merged_into IS NOT NULL`.
- Score every candidate with `identity.Score`. Pass `SameCity` when the candidate's address contains the record city and `SameCategory` when it shares a `business_categories.category_slug`. Store every scored pair at or above the review threshold with status `pending`, `auto_linked` when it is chosen, or `rejected` when it hard-rejects. Auto-link only when `DecisionLink` and the best candidate has a strong signal (TIN, phone, or domain). `DecisionReview` creates a separate business plus a `pending` candidate. `DecisionReject` skips that candidate.
- Never auto-link two government records. If `cfg.Source == "etrade"` and the best candidate's contributing source is also `etrade`, force review/new even when the score would link. The publisher owns this rule because `identity.Features` has no source-kind field.
- Do not re-propose a pair with a `rejected` candidate newer than `RejectMemoryDays`.
- Insert a new business with design §10.8's mapping for `addisbiz`. For any other source, use `rec.Name` for `registered_name`, read `trade_name`/`business_type`/`operational_status`/`registration_date` from `Extras` when present, and fall back to `other`/`unknown`/null. Set `normalized_name = identity.NormalizeName(rec.Name)` and `quality_flags` from the record flags plus `unverified_directory` and `missing_tin` only for directory sources.
- Insert `business_categories` rows from `rec.SectorSlug`/`rec.CategorySlug` and the labels. If a slug is empty, slugify the label (`identity.NormalizeName` with spaces → hyphens) so the row is still storable.
- Insert `business_sources` with the source's rank, `link_method` (`tin`, `phone`, `domain`, `name`, `manual`), and confidence.
- Replace only this source's `business_phones` and `business_categories` rows. Recompute `businesses.contact_phone` from the primary phone (owner first, then rank, then recency). Never delete another source's rows.
- Write `business_field_provenance` for every field this publisher sets, with `value_hash = SHA-256(canonical JSON of the chosen value)` and the source record ID.
- Set `source_synced_at`, `applied_at`, `publish_status`.
- Never call `business.ValidateBusiness`; enforce ingestion invariants instead: non-empty name (unless invalid), valid source key/kind, at least one URL, normalized phones, at most one primary.

- [ ] **Step 4: Run the tests**

Run: `cd server && go test ./internal/ingest/publish -run TestPublish -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/publish server/internal/database/queries/ingestion.sql
git commit -m "feat(ingest): add shared publisher core"
```

---

### Task 7: Field authority, conflicts, owner protection, and merges

**Files:**
- Create: `server/internal/ingest/publish/authority.go`
- Create: `server/internal/ingest/publish/merge.go`
- Test: `server/internal/ingest/publish/authority_test.go`, `merge_test.go`

**Interfaces:**

```go
type MergeHook func(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error

func (p *Publisher) applyFields(ctx context.Context, tx pgx.Tx, businessID uuid.UUID, rec *ingest.Record, recordID int64) (int, error)
func (p *Publisher) Merge(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID, reason string, candidateID *int64, actor string) error
func (p *Publisher) ConfirmCandidate(ctx context.Context, candidateID int64, actor string) error
func (p *Publisher) RejectCandidate(ctx context.Context, candidateID int64, actor string) error
```

`publish.Config` gains `MergeHook MergeHook` (optional, default no-op). `Merge` calls it after repointing the shared tables and before the caller commits, so a source with owned tables (etrade's licences/managers) can repoint them in the same transaction. A hook error rolls the whole merge back.

The field matrix is the design §10.6 table. The hard rule on top of it: a field whose current provenance source is `owner` is never changed automatically, whatever the matrix says; record an open suggestion instead.

- [ ] **Step 1: Write the failing authority tests**

```go
func TestEtradeRecordUpgradesDirectoryRow(t *testing.T) {
    // seed an addisbiz AARAN HOTEL row with a website that matches the etrade record,
    // so phone+domain+name crosses the auto-link threshold; publish etrade record with
    // TIN, legal name, trade name, registration date, active licence status
    // expect: tin set, registered_name = legal name, trade_name = directory name
    // (etrade has no trade name), operational_status = active, 2 business_sources,
    // provenance points legal fields at etrade.
    // Note: phone+strong-name+city alone is 0.80 (Review), so the domain is deliberate.
}

func TestEtradeCreatesBusinessWithLegalFields(t *testing.T) {
    // no candidate -> businesses row with tin, registered_name, business_type,
    // registration_date, operational_status, paid_up_capital, data_source='etrade'
}

func TestWeakerSourceDoesNotReplaceStrongerValue(t *testing.T)
func TestOwnerVerifiedFieldIsNeverOverwrittenAndSuggestionIsQueued(t *testing.T)
func TestEqualRankDisagreementQueuesReview(t *testing.T)
func TestDirectoryNeverSetsTIN(t *testing.T)
func TestPrimaryPhoneFollowsAuthorityAndRecency(t *testing.T)
```

- [ ] **Step 2: Write the failing merge tests**

```go
func TestConfirmedMergeMovesRowsAndLeavesRedirect(t *testing.T) {
    // source records, phones, categories, provenance repointed
    // loser.merged_into = survivor.id; business_merges audit row; loser not deleted
}

func TestMergeDoesNotMoveClaimsWhenSurvivorHasOwner(t *testing.T)
func TestMergeHookRunsInTransactionAndRollsBack(t *testing.T) // fake hook sees tx; hook error rolls back the merge
func TestRejectedCandidateIsNotReproposed(t *testing.T) // 90-day memory
```

- [ ] **Step 3: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/publish -run 'TestEtrade|TestWeaker|TestOwner|TestEqual|TestDirectory|TestPrimary|TestConfirmed|TestMerge|TestRejected' -v`
Expected: FAIL — authority and merge missing.

- [ ] **Step 4: Implement `applyFields`**

Call `applyFields` from `Publish` for both newly created and linked rows, and remove the direct field-assignment block that Task 6 used for the create path. `applyFields` is now the only place that writes canonical business fields.

- Map the record into explicit values: `registered_name`/`trade_name` for AddisBiz use `rec.Name`; for etrade use `rec.Name` as legal name and `rec.Extras["trade_name"]` when present. Apply `Extras["registration_date"]`, `Extras["operational_status"]`, `Extras["business_type"]`, `Extras["paid_up_capital"]`, `Extras["source_reg_no"]`, `Extras["registered_name_am"]` only for the etrade source.
- For each provided field, read the current value and the current provenance source (fallback rank: `manual` 30 when no row exists, otherwise the row's source rank).
- Owner provenance → write `business_conflicts(status='open', rule='owner_override')`, do not change.
- Stronger rank → write the value, upsert provenance, and record the old value as a conflict with `rule='trust_rank'` when it differed. When `registered_name` changes, also update `businesses.normalized_name = identity.NormalizeName(newName)`.
- Weaker rank → keep the value; record the losing value with `rule='trust_rank'` only when it differed.
- Equal rank and different value → keep the value and write an `open` conflict for review.
- Categories are not field-authority decisions; they coexist.
- Return the number of conflicts written.

- [ ] **Step 5: Implement merge and candidate review**

`Merge` runs in the caller's transaction and follows design §9.10 for the shared tables: repoint `business_source_records`, `business_sources`, `business_phones`, `business_categories`, and `business_field_provenance`; move memberships only when the survivor has no owner; set `from.merged_into`; set source records on the loser to `status='merged'`; insert `business_merges`. Never delete the loser. When repointing a unique collection (`business_sources`, phones, categories) that already exists on the survivor, merge into the existing row (`ON CONFLICT ... DO UPDATE`, keep the earlier `first_linked_at`/`created_at`) instead of failing. If both rows carry the same non-null TIN, clear the loser's `tin` before setting `merged_into` so the unique TIN index still holds.

Etrade-owned tables (`business_licenses`, `business_managers`) are added by the etrade plan. That plan extends this same merge transaction to repoint them; this plan does not create those tables and must not reference them in SQL.

`ConfirmCandidate` loads a `pending` candidate, runs `Merge`, and marks the candidate `confirmed`. `RejectCandidate` marks it `rejected` and `reviewed_at=now()`. The API and CLI can call these later; no review UI in this feature.

After repointing the shared tables and before returning, `Merge` calls `p.MergeHook(ctx, tx, fromID, intoID)` when non-nil. This is the extension point the etrade plan uses to repoint `business_licenses`/`business_managers` in the same transaction. A hook error must abort the merge and roll back every repoint.

- [ ] **Step 6: Run the tests**

Run: `cd server && go test ./internal/ingest/publish -run Test -v`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add server/internal/ingest/publish
git commit -m "feat(ingest): add field authority, conflicts, and merges"
```

---

### Task 8: AddisBiz index parsing

**Files:**
- Create: `server/internal/ingest/sources/addisbiz/adapter.go`
- Create: `server/internal/ingest/sources/addisbiz/index.go`
- Create: `server/internal/ingest/sources/addisbiz/testdata/root.html`, `sector.html`, `subcategory.html`
- Test: `server/internal/ingest/sources/addisbiz/index_test.go`

**Interfaces:**

```go
const BaseURL = "https://addisbiz.com"
const DirectoryPath = "/business-directory"

type Adapter struct{}
func New() *Adapter
func (a *Adapter) Name() string // "addisbiz"
func (a *Adapter) Seeds() []ingest.WorkItem
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error)
```

`Seeds()` returns one item: `Kind="index"`, `URL=BaseURL+DirectoryPath+"/"`, `Key="root"`, `Depth=0`, `Priority=0`.

- [ ] **Step 1: Write the failing index tests**

```go
func TestSeedsRoot(t *testing.T)
func TestRootYieldsSectorItems(t *testing.T) {
    // only /business-directory/{sector} links become sector items; nav,
    // /register-your-business, /bannerclick/... and detail links are not sector items
}
func TestRootEnqueuesFeaturedDetails(t *testing.T) {
    // a featured /business-directory/{id}-{slug} link on the root becomes a detail item
}
func TestSectorYieldsSubcategoryItems(t *testing.T)
func TestSubcategoryYieldsDetailsAndPagination(t *testing.T) {
    // /business-directory/22378-aaran-hotel -> Kind detail, Key "22378", absolute URL
    // ?page=2 -> Kind index, Key path+query; ?page=1 ignored; max+1 ignored
}
func TestDuplicateLinksAreDedupedWithinResult(t *testing.T)
func TestMalformedHTMLDoesNotPanic(t *testing.T)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run 'TestSeed|TestRoot|TestSector|TestSubcategory|TestDuplicate|TestMalformed' -v`
Expected: FAIL — package missing.

- [ ] **Step 3: Implement URL classification and index parsing**

Use `goquery`. Add it with `go get github.com/PuerkitoBio/goquery`.

- `classify(url)` returns `index` for the root, one/two-segment directory paths, and `?page=N`; `detail` for `/business-directory/\d+-[a-z0-9-]+`.
- Root: sector links are exactly one path segment after `/business-directory/`. Valid detail links in featured blocks are also enqueued at `Depth=1`; work dedupe makes the duplicate safe.
- Sector: subcategory links are exactly two segments; skip the sector itself and detail links.
- Subcategory: detail links match the detail regex; pagination links are `?page=<n>` with `n >= 2`; ignore `?page=1`, off-host links, and links beyond the largest displayed page.
- Resolve relative URLs against `item.URL`. Keys: index `path?query`, detail numeric prefix.
- Depth increments by one and is capped by the caller; do not enqueue a detail deeper than `item.Depth+1`.
- `Parse` dispatches `index` to index parsing and `detail` to `parseDetail` (Task 9). For Task 8, `parseDetail` returns a `Result{}` with an `ErrPermanent` until Task 9 implements it; index tests do not call it.

- [ ] **Step 4: Run the tests**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run 'TestSeed|TestRoot|TestSector|TestSubcategory|TestDuplicate|TestMalformed' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/addisbiz server/go.mod server/go.sum
git commit -m "feat(addisbiz): parse directory index pages"
```

---

### Task 9: AddisBiz detail extraction and normalization

**Files:**
- Create: `server/internal/ingest/sources/addisbiz/detail.go`
- Create: `server/internal/ingest/sources/addisbiz/normalize.go`
- Create: `server/internal/ingest/sources/addisbiz/testdata/detail_normal.html`, `detail_no_jsonld.html`, `detail_website.html`, `detail_no_phone.html`, `detail_malformed.html`
- Test: `server/internal/ingest/sources/addisbiz/detail_test.go`, `normalize_test.go`

**Interfaces:**

```go
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error)
func normalizePhones(values []ingest.Phone) []ingest.Phone
func normalizeAddress(a ingest.Address) string
func normalizeWebsite(raw string) string
```

- [ ] **Step 1: Write the failing detail tests**

```go
func TestDetailBuildsRecordFromJSONLD(t *testing.T) {
    // AARAN HOTEL fixture -> Name "AARAN HOTEL", mobile +251915741674,
    // office +251116392240, fax +251116392240, address Addis Ababa/Addis Ababa/Ethiopia,
    // sector Hospitality, category Hotels, Kind "listing", Key "22378",
    // flags unverified_directory + missing_tin, Raw retains jsonld/phones/breadcrumb/website
}

func TestDetailFallsBackWhenJSONLDMissing(t *testing.T) // heading name, visible labels, jsonld_missing
func TestDetailReadsWebsiteAnchor(t *testing.T)         // only http(s)
func TestDetailWithNoPhoneSetsFlag(t *testing.T)        // contact phone absent, missing_phone
func TestTruncatedCardPhoneIsNeverUsed(t *testing.T)    // "+25111433..." produces no phone
func TestDetailWithNoNameIsInvalid(t *testing.T)        // Record non-nil, Name "", flag invalid
func TestAddressDeduplicatesRepeatedParts(t *testing.T)
func TestWebsiteRejectsJavascriptAndMailto(t *testing.T)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run 'TestDetail|TestTruncated|TestAddress|TestWebsite' -v`
Expected: FAIL — detail parser missing.

- [ ] **Step 3: Implement detail extraction**

Follow design §11.2:

1. Parse `script[type="application/ld+json"]` blocks, decode each, accept the object whose `@type` equals `localBusiness` case-insensitively.
2. Name from JSON-LD, else the page `h1`; trim and collapse whitespace but preserve case.
3. Phones from `telephone`/`faxNumber` plus visible labels `Mobile:`, `Telephone:`, `Office:`, `Fax:`. Deduplicate by `(kind, normalized last9)`.
4. Address from `PostalAddress` (`streetAddress`, `addressLocality`, `addressRegion`, `addressCountry`).
5. Breadcrumbs: last two non-root items. `Sector`/`Category` are the breadcrumb labels; `SectorSlug`/`CategorySlug` come from the breadcrumb anchor hrefs (`/business-directory/{sector}` and `/business-directory/{sector}/{subcategory}`), which are stable when labels change.
6. Website: anchor text `Website` or an external link in the contact block; accept only `http(s)`.
7. `Raw` keeps the JSON-LD object, visible phone labels, breadcrumb labels, and website href.
8. `Record{SourceKey: item.Key, Kind: "listing", SourceURL: item.URL}`.
9. Flags: `unverified_directory`, `missing_tin`, plus `jsonld_missing`, `missing_phone`, `missing_address`, `missing_website`, and `invalid` when no name.

- [ ] **Step 4: Implement normalization**

- `normalizePhones`: map `Mobile`→`mobile`, `Telephone`/`Office`→`office`, `Fax`→`fax`; keep the published string as `Number`; drop truncated values (`...`) and values with fewer than 7 digits.
- `normalizeAddress`: join non-empty city, region, country with `, `, dedupe identical consecutive parts.
- `normalizeWebsite`: trim, parse URL, accept only `http`/`https`, reject `javascript:`, `mailto:`, and empty hosts.
- Name display stays as published; matching normalization lives in `identity`.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run Test -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/addisbiz
git commit -m "feat(addisbiz): extract and normalize listing details"
```

---

### Task 10: Page crawl driver

**Files:**
- Create: `server/internal/ingest/pagecrawl/driver.go`
- Test: `server/internal/ingest/pagecrawl/driver_test.go`

**Interfaces:**

```go
type Options struct {
    Mode       string // "new" or "resume"
    RunID      uuid.UUID
    DryRun     bool
    MaxDetails int
    MaxRequests int
    Now        func() time.Time
    Sleep      func(context.Context, time.Duration) error // optional; tests inject a fake
}

type Store interface {
    CreateRun(ctx context.Context, source string, cfg map[string]any) (ingest.Run, error)
    IncompleteRun(ctx context.Context, source string) (*ingest.Run, error)
    GetRun(ctx context.Context, runID uuid.UUID) (ingest.Run, error)
    ResumeRun(ctx context.Context, runID uuid.UUID) (ingest.Run, error)
    CancelRun(ctx context.Context, runID uuid.UUID) error
    SeedWork(ctx context.Context, runID uuid.UUID, items []ingest.WorkItem) error
    ReclaimStale(ctx context.Context, runID uuid.UUID, lease time.Duration) (int64, error)
    ClaimWork(ctx context.Context, runID uuid.UUID) (*ingest.Work, error)
    Begin(ctx context.Context) (pgx.Tx, error)
    CompleteWork(ctx context.Context, tx pgx.Tx, runID uuid.UUID, workID int64, out ingest.WorkOutcome) error
    HasRunning(ctx context.Context, runID uuid.UUID) (bool, error)
    HasPending(ctx context.Context, runID uuid.UUID) (bool, error)       // queued or running
    NextQueuedAt(ctx context.Context, runID uuid.UUID) (*time.Time, error)
    MarkRun(ctx context.Context, runID uuid.UUID, status string) error
    Heartbeat(ctx context.Context, runID uuid.UUID) error
    Counters(ctx context.Context, runID uuid.UUID) (ingest.RunCounters, error)
}

func New(ps ingest.PageSource, st Store, opts Options) ingest.Source
```

Retry semantics: `CRAWLER_MAX_ATTEMPTS` is total work-item attempts, aligned with `fetch.Client`. Retry only while `work.Attempts < MaxAttempts`. The completion condition requires no due work, no running item, and no pending queued item; future retries sleep until the earliest `next_attempt_at` (capped at 5 minutes) instead of marking the run completed.

- [ ] **Step 1: Write the failing driver tests**

```go
func TestRunCrawlsSeedsToDetailsAndPublishes(t *testing.T) {
    // fake site: / -> sector; /sector -> subcategory; /sub -> detail; /detail -> record
    // expect 4 http requests, index counters 3, detail 1, one business published
}

func TestDuplicateLinksAreFetchedOnce(t *testing.T)
func TestPermanent404SkipsAndContinues(t *testing.T)
func TestRetryableErrorRequeuesThenFailsAtMaxAttempts(t *testing.T)
func TestRestartReclaimsStaleRunningItem(t *testing.T)
func TestResumeBeforeLeaseExpiresReclaimsAndContinues(t *testing.T)
func TestFutureRetryIsNotMarkedCompleted(t *testing.T)
func TestBudgetPauseAndNextDayResume(t *testing.T)
func TestContextCancelMarksRunPaused(t *testing.T)
func TestDisabledCrawlerStartsPaused(t *testing.T)
func TestDryRunPrintsRecordsAndWritesNothing(t *testing.T)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/pagecrawl -run Test -v`
Expected: FAIL — package missing.

- [ ] **Step 3: Implement the run loop**

Follow design §10.1:

1. Resolve the source via `deps.Store.ResolveSource`; missing/disabled is fatal.
2. Acquire the per-source lock; if not acquired, return an error naming the source.
3. If `Mode=="resume"`, load that run; cancelled/terminal runs are rejected. Otherwise, if `IncompleteRun` exists: in `Mode=="new"` cancel it with `CancelRun` (`status='cancelled'`, `finished_at=now()`) and create a fresh run; in default/empty mode return an error containing the run ID. With no incomplete run, `CreateRun` with `config = {min_interval, max_concurrency, max_depth, daily_request_budget, user_agent}`.
4. If `!Config.Enabled`, `MarkRun(run.ID, "paused")`, log, release the lock, and return nil.
5. `ReclaimStale` before seeding; then `SeedWork(ps.Seeds())`.
6. Loop until ctx cancelled:
   - Check budget: `Usage(source, utcToday) >= DailyRequestBudget` → `MarkRun("paused")`, log, return nil.
   - `ClaimWork`; nil and `HasPending==false` → `MarkRun("completed")`, return nil. If `HasPending==true` and the earliest `NextQueuedAt` is in the future, sleep until it (cap 5m), heartbeat, and continue; if `HasRunning==true`, call `ReclaimStale` again on each idle tick, heartbeat, sleep 1s, and continue. This prevents a resume before the lease expires from wedging, and prevents future retries from being marked completed.
   - `deps.Fetch.Get`; classify errors:
     - `ErrNotFound` → outcome `skipped`.
     - `ErrRobotsDisallowed` → `skipped` with error text, except on a `Depth==0` seed: `MarkRun("failed")` and return an error, because the whole site is now disallowed for our user agent.
     - `ErrRateLimited` → outcome `queued` with `NextAttemptAt=now+1h`; `MarkRun("paused")`; return nil.
     - `ErrTransient`/other → `queued` with backoff `1m,10m,1h` while `work.Attempts < MaxAttempts`, else `failed`. `MaxAttempts` is total attempts.
   - Require `Content-Type` containing `text/html`; otherwise `failed` with a parse-content error.
   - `ps.Parse`. A parse error is `failed` (retryable once); a record with empty name is published (publisher marks `invalid`). Filter `Next` items whose `Depth > MaxDepth` before handing them to `CompleteWork`.
   - Begin tx; if `Record != nil`, `deps.Publish.Publish`; `CompleteWork`; `AddUsage(requests=fetchAttempts)`; commit. `fetchAttempts` is `max(1, response.Attempts or HTTPError.Attempts)` so retries count against the day budget.
   - After commit, if `Indexer != nil` and `SearchEnabled` and the publish status is `applied`, `updated`, or `linked`, call `IndexBusiness`; log failure only. `unchanged`, `invalid`, and `skipped_*` results are not reindexed. The publisher never indexes.
   - Heartbeat every 30s or every 100 items.
   - Stop after `MaxDetails` detail items or `MaxRequests` HTTP attempts.
7. On context cancellation, `MarkRun("paused")`, release lock, return nil.

- [ ] **Step 4: Implement dry-run**

`DryRun` does not create a run or work rows. Use an in-memory FIFO seeded from `ps.Seeds()`, dedupe `(kind,key)`, fetch/parse, print one JSON object per record with `json.Encoder`, and respect `MaxDetails`/`MaxRequests`. Fetch errors are logged and skipped; they never write.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/pagecrawl -run Test -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/pagecrawl
git commit -m "feat(ingest): add resumable page crawl driver"
```

---

### Task 11: Crawler CLI, status, retry, and reindex

**Files:**
- Create: `server/cmd/crawler/main.go`
- Create: `server/cmd/crawler/status.go`
- Create: `server/cmd/crawler/indexer.go`
- Test: `server/cmd/crawler/main_test.go`, `server/cmd/crawler/status_test.go`

**Interfaces:**

```go
type cliDeps struct {
    LoadConfig func() (*config.Config, error)
    OpenDB     func(dsn string) (*pgxpool.Pool, error)
    Out        io.Writer
    Err        io.Writer
    Now        func() time.Time
}

func run(args []string, deps cliDeps) error // returns errUsage for exit 2

// Added to internal/ingest/store/status.go
type RunStatus struct {
    Run             ingest.Run
    Counters        ingest.RunCounters
    Queued          int64
    Running         int64
    Failed          int64
    Skipped         int64
    StartedAt       time.Time
    LastHeartbeatAt time.Time
    ThroughputPerSecond float64
    ETA             *time.Time
    Errors          map[string]int64
}

func (s *Postgres) LatestRun(ctx context.Context, source string) (*ingest.Run, error)
func (s *Postgres) RunStatus(ctx context.Context, runID uuid.UUID) (RunStatus, error)
func (s *Postgres) StaleSourceRecords(ctx context.Context, source string, limit int) ([]uuid.UUID, error)
func (s *Postgres) MarkIndexed(ctx context.Context, source string, businessIDs []uuid.UUID) error

// Optional source capabilities (internal/ingest/source.go)
type Reporter interface {
    Status(ctx context.Context, runID uuid.UUID) (any, error)
}
type Retryer interface {
    Retry(ctx context.Context, runID uuid.UUID) (int64, error)
}
```

`pagecrawl`'s source implements `Reporter` and `Retryer` by delegating to the store. A source without them (an early etrade stub) returns a clear usage error, not a panic. The CLI branches on the capability; it never special-cases a source name outside the registry.

Command grammar (design §12.1): `run`, `status`, `retry`, `reindex`; every command requires `--source`. `status` and `retry` accept `--run`; without it they use `LatestRun`. `run` resolves the source from the registry and calls `Source.Run(ctx, deps)`. `survey`/`revalidate` are reserved for etrade and return `errUsage` for `addisbiz`.

- [ ] **Step 1: Write the failing CLI tests**

```go
func TestRunRequiresSource(t *testing.T)          // errUsage
func TestUnknownSourceIsUsageError(t *testing.T)
func TestRunDispatchesSourceRun(t *testing.T)     // fake Source records Run(ctx,deps)
func TestRunRefusesIncompleteRunWithoutResumeOrNew(t *testing.T) // error contains run ID
func TestRunResumeUsesExistingRun(t *testing.T)
func TestStatusUsesReporterCapability(t *testing.T) // fake Reporter; missing capability -> usage error
func TestRetryUsesRetryerCapability(t *testing.T)   // fake Retryer; missing capability -> usage error
func TestRetryResetsOnlyFailedItems(t *testing.T)
func TestStatusJSONShape(t *testing.T)             // run, counters, queued/running/failed/skipped, errors
func TestReindexPicksStaleSourceRecords(t *testing.T)
func TestLoadConfigRequiresContactURLForRun(t *testing.T)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./cmd/crawler -run Test -v`
Expected: FAIL — package missing.

- [ ] **Step 3: Implement wiring**

- `main` loads config, calls `database.RunMigrations`, opens the pool, builds `store.New`, `publish.New`, `fetch.New`, `business.PostgresRepository`, and `business.TypesenseSearcher`.
- User agent: `HubelBot/1.0 (+cfg.CrawlerContactURL)`; `run` fails if `CrawlerContactURL` is empty.
- Build a `map[string]ingest.Source` registry. AddisBiz is `"addisbiz": pagecrawl.New(addisbiz.New(), st, opts)`. `run` resolves the source and calls `src.Run(ctx, deps)`; do not call the driver directly from the CLI.
- `pagecrawl`'s source implements `ingest.Reporter`/`ingest.Retryer` by delegating to the store; add those methods in Task 11 if Task 10 did not.
- `run` flags: `--resume <run-id>`, `--new`, `--dry-run`, `--max-details`, `--max-requests`.
- `Indexer` implementation in `indexer.go`: load the business via repository `GetByID`, call `businessSearcher.Index`, then `store.MarkIndexed(ctx, source, []uuid.UUID{id})`.
- Signal handling: `signal.NotifyContext(ctx, SIGINT, SIGTERM)`; engine marks the run paused.
- Exit codes: 0 success, 1 runtime error, 2 usage error.

- [ ] **Step 4: Implement status, retry, and reindex**

- `status`: resolve the source; require `ingest.Reporter`. AddisBiz's implementation calls `store.RunStatus`: run row, counters, queued/running/failed/skipped counts, started/last heartbeat, throughput (completed items / elapsed), ETA from remaining items and throughput, and top error strings. Print indented JSON with `--json`, otherwise a short text block.
- `retry`: resolve the source; require `ingest.Retryer`. AddisBiz's implementation calls `store.ResetFailed(runID)` (`failed` → `queued`, `attempts=0`, `next_attempt_at=now()`). Require `--run` or use the latest run for the source.
- `reindex`: `store.StaleSourceRecords(source, 500)` selects `business_source_records` with `business_id IS NOT NULL` and `(indexed_at IS NULL OR indexed_at < applied_at)`, joined to `businesses` where `deleted_at IS NULL`. Index each, then `MarkIndexed`. Repeat until empty or `--limit` is reached. This stays source-generic.

- [ ] **Step 5: Run the tests and build**

Run: `cd server && go test ./cmd/crawler -run Test -v && go build ./cmd/crawler`
Expected: PASS and a `crawler` binary builds.

- [ ] **Step 6: Commit**

```bash
git add server/cmd/crawler
git commit -m "feat(crawler): add source-aware CLI with status and reindex"
```

---

### Task 12: Deployment and runbook

**Files:**
- Modify: `server/Dockerfile`
- Modify: `server/docker-compose.yml`
- Modify: `server/Makefile`
- Modify: `server/README.md`
- Test: none (verification by build/config)

- [ ] **Step 1: Build both binaries**

Update the Dockerfile builder to produce `/api` and `/crawler`; keep `ENTRYPOINT ["/api"]`. Copy both binaries into the runtime stage.

- [ ] **Step 2: Add a non-default compose service**

```yaml
  crawler:
    build: .
    command: ["/crawler", "run", "--source", "addisbiz"]
    profiles: ["crawler"]
    environment:
      DATABASE_URL: postgres://hubel:dev-only-password@postgres:5432/hubel?sslmode=disable
      TYPESENSE_URL: http://typesense:8108
      TYPESENSE_API_KEY: dev-xyz123
      CRAWLER_CONTACT_URL: https://hubel.example/bot
      CRAWLER_ENABLED: "true"
      CRAWLER_DAILY_REQUEST_BUDGET: "100000"
    depends_on:
      postgres:
        condition: service_healthy
      typesense:
        condition: service_healthy
    restart: unless-stopped
```

It is started explicitly with `docker compose --profile crawler up crawler`; `docker compose up` must not start it. One crawler process per source.

- [ ] **Step 3: Add Make targets and the runbook**

- `make build-crawler` → `go build -o bin/crawler ./cmd/crawler`.
- `make crawler-dry` → `go run ./cmd/crawler run --source addisbiz --dry-run --max-details 20`.
- `make crawler-status` → `go run ./cmd/crawler status --source addisbiz --json`.
- README section "Directory ingestion": first run, `make typesense-init` (or alias swap) before the first limited run, dry run, limited run, pause/resume, retry, reindex, budget, robots/ToS policy, lease recovery, and the fact that a monthly rerun is manual.

- [ ] **Step 4: Verify**

Run: `cd server && go build ./... && docker compose config`
Expected: build succeeds; compose config is valid and `crawler` is profile-gated.

- [ ] **Step 5: Commit**

```bash
git add server/Dockerfile server/docker-compose.yml server/Makefile server/README.md
git commit -m "chore(crawler): add deployment and runbook"
```

---

### Task 13: End-to-end verification and live smoke

**Files:**
- Create: `server/tests/live/addisbiz_live_test.go` (build tag `live`)
- Create: `server/scripts/smoke-addisbiz.sh`
- Test: build-tagged live test; script run manually

- [ ] **Step 1: Write the live smoke test**

```go
//go:build live

func TestAddisBizLivePages(t *testing.T) {
    if os.Getenv("ADDISBIZ_LIVE") != "1" {
        t.Skip("set ADDISBIZ_LIVE=1 to run")
    }
    // fetch root, /business-directory/hospitality/hotels?page=1, /business-directory/22378-aaran-hotel
    // with HubelBot UA and 1s spacing
    // parse with addisbiz.New()
    // assert root yields sector items, hotels yields detail items,
    // detail record has a non-empty name and no truncated phone
}
```

Write `server/scripts/smoke-addisbiz.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

export CRAWLER_CONTACT_URL="${CRAWLER_CONTACT_URL:-https://hubel.example/bot}"
go run ./cmd/crawler run --source addisbiz --new --dry-run --max-details 20
go run ./cmd/crawler run --source addisbiz --new --max-details "${MAX_DETAILS:-200}"
go run ./cmd/crawler status --source addisbiz --json
```

- [ ] **Step 2: Run the local suite**

Run: `cd server && gofmt -w . && go test ./...`
Expected: PASS (testcontainers may require `-short` for a unit-only pass).

- [ ] **Step 3: Run the live smoke test manually**

Run: `cd server && ADDISBIZ_LIVE=1 go test -tags=live ./tests/live -run TestAddisBizLivePages -v`
Expected: PASS against the live site. Do not run in CI.

- [ ] **Step 4: Run the documented limited publish**

Against a dev database:

```bash
cd server
go run ./cmd/crawler run --source addisbiz --new --dry-run --max-details 20
go run ./cmd/crawler run --source addisbiz --new --max-details 200
go run ./cmd/crawler status --source addisbiz --json
```

Verify:

```sql
SELECT count(*) FROM businesses WHERE data_source='addisbiz';
SELECT count(*) FROM business_source_records WHERE source='addisbiz' AND publish_status='applied';
SELECT tin, registered_name, business_type, operational_status, contact_phone
FROM businesses WHERE data_source='addisbiz' ORDER BY random() LIMIT 10;
```

Expected: rows have `tin NULL`, `registered_name` set, `business_type='other'`, `operational_status='unknown'`, and either a full phone or null.

- [ ] **Step 5: Verify resume and claim**

- Start a run, `SIGINT` it, confirm `crawl_runs.status='paused'`, restart with `--resume <id>`, and confirm no duplicate source records.
- Create a claim on one published directory business, approve it, and confirm the business row is unchanged and the claim/membership flow still returns the expected responses.

- [ ] **Step 6: Commit**

```bash
git add server/tests/live server/scripts
git commit -m "test(crawler): add live AddisBiz smoke and verification script"
```

---

## Self-Review

**Spec coverage**

| Spec area | Task |
|---|---|
| `businesses` relaxations and nullable TIN/date (§9.1) | 1, 2 |
| Source registry, contributors, phones, categories, provenance, conflicts, merges (§9.2–§9.10) | 1, 6, 7 |
| `crawl_runs`, `crawl_work`, `crawl_usage` (§9.11–§9.13) | 1, 3, 10 |
| Run loop, crash lease, budget, signals (§10.1) | 3, 10 |
| Fetch policy: UA, robots, rate, retry, circuit breaker (§10.2) | 4 |
| Parsing, normalization, no card phones (§10.3) | 8, 9 |
| Publishing pipeline and validation split (§10.4) | 6, 7 |
| Identity normalization, blocking, scoring, review (§10.5) | 5, 6 |
| Field authority matrix (§10.6) | 7 |
| Conflicts and merges (§10.7) | 7 |
| Initial publication mapping (§10.8) | 6 |
| Idempotency and reruns (§10.9) | 6, 10 |
| Typesense indexing and reindex (§10.10) | 2, 11 |
| AddisBiz discovery and detail extraction (§11) | 8, 9 |
| CLI and configuration (§12) | 3, 11 |
| API and model changes (§13) | 2 |
| Operations, first run, pause/resume, deployment (§14) | 11, 12, 13 |
| Testing (§15) | every task, plus 13 |
| Rollout (§16) | 13 (documented order) |
| Risks (§17) | constraints, 7, 10 |

**Type consistency**

- `ingest.WorkItem` is used by the adapter, store, and driver with the same field names.
- `ingest.Record`/`Phone`/`Address` are defined once in Task 3; Tasks 6–10 consume them.
- `Publisher.Publish(ctx, tx, *Record)` matches the etrade plan's assumed signature.
- `source_registry` ranks are seeded in Task 1 and consumed by `publish.New` in Task 6.
- `business_source_records` identity is `(source, kind, external_key)` everywhere.
- `crawl_usage` is `(day, source)` everywhere; `details` is JSONB.
- `pagecrawl.New(ps, st, opts)` is the only constructor; the design's shorthand `pagecrawl.New(addisbiz.New())` is superseded by the option-bearing form.

**Review Focus tests**

1. No-JSON-LD/no-name detail → Task 9 `TestDetailWithNoNameIsInvalid`; Task 6 `TestPublishInvalidEmptyName`.
2. Missing/truncated phone → Task 9 `TestDetailWithNoPhoneSetsFlag`, `TestTruncatedCardPhoneIsNeverUsed`.
3. Pagination loops/duplicates → Task 8 `TestDuplicateLinksAreDedupedWithinResult`; Task 10 `TestDuplicateLinksAreFetchedOnce`.
4. Crash/lease recovery → Task 3 `TestReclaimStaleRunning`; Task 10 `TestRestartReclaimsStaleRunningItem`.
5. Unchanged rerun → Task 6 `TestPublishIsIdempotent`.
6. AddisBiz + etrade same business → Task 7 `TestEtradeRecordUpgradesDirectoryRow`, `TestOwnerVerifiedFieldIsNeverOverwrittenAndSuggestionIsQueued`.

**Proportion**

The plan names files, signatures, test cases, and the decisions the spec leaves open. It does not transcribe function bodies. The largest task is the publisher, which is the one place a wrong interface would ripple into both sources.
