# etrade TIN Ingestion & Registry Cache Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Revision 2026-11-25 — multi-source alignment.** Etrade is now source #2 in the shared crawler spine, not a standalone pipeline. The shared fetcher, publisher, identity resolution, field authority, provenance, conflicts, source registry, and per-source budget are defined by `docs/superpowers/specs/2026-11-25-addisbiz-directory-ingestion-design.md` and delivered by the AddisBiz plan. This plan assumes that shared spine is merged first. Etrade contributes its portal client, mapper, survey/ranges/probes, and a `Source` implementation. Where this plan and the shared design conflict, the shared design wins.

**Goal:** Add etrade as a `Source` in the shared `crawler` binary, fill a local TIN cache from `etrade.gov.et`, and enrich Hubel's TIN lookup with an opt-in cache-through wait. Etrade records publish through the shared publisher and may link to existing AddisBiz/manual businesses.

**Architecture:** One Postgres database. Etrade-specific tables (`etrade_tin_probes`, `etrade_crawl_ranges`, `etrade_tin_fetch_jobs`, `etrade_crawl_state`, `etrade_survey_samples`) hold candidate-space state. A shared `ingest.Fetcher` owns HTTP policy and TLS; a shared `ingest.Publisher` owns identity, field authority, provenance, and conflicts. Indexing happens after commit through `ingest.Indexer`, never inside the publisher. `etrade.Source.Run` does survey → ranges → TINs and calls `Fetch`/`Publish`. The API reads Postgres only; on a miss it can queue a priority fetch and, with `?wait=true`, wait briefly.

**Tech Stack:** Go 1.25.5 module, Fiber v2, pgx v5, sqlc v1.30, goose v3, zerolog, testify, testcontainers, Typesense.

**Specs:**
- `docs/superpowers/specs/2026-11-25-addisbiz-directory-ingestion-design.md` (shared spine, canonical)
- `docs/superpowers/specs/2026-11-25-etrade-tin-ingestion-design.md` (etrade source)

## Global Constraints

- Go module `hubel/server`; run all commands from `server/`.
- The shared ingestion spine from the AddisBiz plan is a prerequisite: `internal/ingest` (source, fetch, publish, identity, store) and its migrations must be merged.
- Etrade code lives under `server/internal/ingest/sources/etrade`; it never imports `business` for writes and never writes `businesses` directly.
- One portal request in flight per source; `ETRADE_MIN_INTERVAL=1s`.
- Always request `Lang=en`; parse dates with layout `1/2/2006`.
- Never persist manager photos; strip every `Photo` field before storage.
- No proxies, no distributed crawling, no authenticated portal endpoints.
- One Postgres database; no second database.
- Default TIN lookup contract stays `200`/`404`; `?wait=true` is opt-in.
- TIN is exactly 10 digits (`^[0-9]{10}$`); store as `CHAR(10)`.
- Migrations are additive and backward compatible. The shared migration is already applied; etrade adds only etrade-specific columns and tables.
- All timestamps are UTC.
- Per-source advisory lock, not one global lock.
- After every task: `cd server && gofmt -w . && go test ./...` (use `-short` where containers are not available), then commit.

## Review Focus

These are the inputs the spec implies but does not spell out. Each gets a test in the task that owns the code.

1. **Malformed-but-200 portal payloads** — null `AddressInfo`, null `SubGroups`, empty `Businesses`, empty `BusinessName`: the mapper must not panic; it must produce `partial`/`unknown`/`skipped` with flags.
2. **A `417` burst** — the worker must record `failed` (not `absent`), pause, and not advance the probe as if the TIN did not exist.
3. **Registration `200` with one licence `5xx`** — commit the registration and successful licences, mark the TIN `partial`, advance the cursor, retry detail in 6h.
4. **An existing `data_source='manual'` row** — the publisher applies etrade's legal fields by authority but keeps manual contact data and never overwrites owner-verified fields.
5. **An existing AddisBiz row** — an exact TIN links (keeping the directory trade name and phones); phone+name without a domain/TIN lands in the shared 0.70–0.90 review band and queues a pending candidate. The shared spec wins.
6. **A cold TIN with `?wait=true` while the worker is down** — return `503` within the wait budget; the default path stays `404` and queues nothing when the worker is stale.

---

## File Structure

**Prerequisite (from the AddisBiz plan; do not re-create)**

```
server/cmd/crawler/main.go                          source registry + command grammar
server/internal/ingest/source.go                    Source, Deps, Record, Phone
server/internal/ingest/fetch/                       shared HTTP policy, robots, limiter, budget, TLS hooks
server/internal/ingest/publish/                     source records, identity, field authority, conflicts, merge
server/internal/ingest/identity/                    normalization, blocking, scoring, review
server/internal/ingest/store/                       shared queries
server/internal/database/migrations/005_shared_ingestion.sql
server/internal/database/queries/ingestion.sql
```

**New (etrade)**

```
server/internal/ingest/sources/etrade/source.go         Source implementation + Run
server/internal/ingest/sources/etrade/types.go          portal payload structs
server/internal/ingest/sources/etrade/errors.go         ErrNotFound / ErrRateLimited / ErrTransient / ErrPermanent
server/internal/ingest/sources/etrade/client.go         endpoint methods over ingest/fetch
server/internal/ingest/sources/etrade/mapper.go         raw payload -> ingest.Record
server/internal/ingest/sources/etrade/store.go          etrade-specific reads/writes (probes, ranges, jobs, state)
server/internal/ingest/sources/etrade/survey.go         anchor survey + range seeding
server/internal/ingest/sources/etrade/worker.go         run loop
server/internal/ingest/sources/etrade/reader.go         Reader interface used by the API
server/internal/ingest/sources/etrade/status.go         Status/State types
server/internal/ingest/sources/etrade/*_test.go
server/internal/ingest/sources/etrade/testdata/*.json
server/internal/api/handlers/registry.go                admin status + source endpoints
server/internal/database/migrations/006_etrade_tables.sql
server/internal/database/queries/etrade.sql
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
server/cmd/crawler/main.go                  # register the etrade source
server/cmd/tools/init-typesense/main.go
server/Dockerfile
server/docker-compose.yml
```

---

### Task 0: Verify the shared ingestion spine is merged

**Files:** none (read-only gate).

- [ ] **Step 1: Confirm the shared packages exist**

```bash
cd server
test -f internal/ingest/source.go
test -d internal/ingest/publish
test -d internal/ingest/fetch
test -d internal/ingest/identity
grep -q 'type Publisher interface' internal/ingest/source.go
grep -q 'business_field_provenance' internal/database/migrations/*.sql
grep -q 'source_registry' internal/database/migrations/*.sql
```

All commands must succeed. If any fail, stop and execute the AddisBiz plan first; this plan is not standalone.

- [ ] **Step 2: Run the shared tests**

Run: `cd server && go test ./internal/ingest/...`
Expected: PASS (or only etrade packages missing, which this plan adds).

- [ ] **Step 3: Confirm the shared-spine change request is resolved**

Read `docs/superpowers/plans/2026-11-25-spine-change-request.md` and confirm all four items are merged:

- per-source request headers and TLS in `fetch.Config`;
- `run` dispatches through `Source.Run`;
- `status`/`retry` have a source-specific capability;
- `publish.Merge` has a merge hook.

If any are missing, stop and land that change first.

- [ ] **Step 4: Confirm the source registry contract**

Read `internal/ingest/source.go` and confirm:

- `Source` is `{ Name() string; Run(ctx, Deps) error }`.
- `Deps` contains `Fetch`, `Publish`, `Store`, `Log`, `Config`.
- `Publisher` exposes `Publish(ctx, tx, *Record) (PublishResult, error)`.
- `Record` has `SourceKey`, `Kind`, `SourceURL`, `TIN`, `Name`, `Phones`, `Address`, `Extras`, `Flags`, `Raw`.

Record any deviation in the implementation notes before continuing.

---

### Task 1: Etrade schema, migrations, and sqlc queries

**Prerequisite:** the shared ingestion migration from the AddisBiz plan is merged. It has already made `tin`/`registration_date` nullable, added `data_source` with `addisbiz`, created `business_source_records(source, kind, external_key, tin, business_id, ...)`, `business_sources`, `business_field_provenance`, `business_conflicts`, `business_match_candidates`, `business_merges`, `business_phones`, `business_categories`, and `crawl_usage(day, source)`.

**Files:**
- Create: `server/internal/database/migrations/006_etrade_tables.sql`
- Create: `server/internal/database/queries/etrade.sql`
- Test: `server/internal/database/migrations_etrade_test.go`
- Regenerate: `server/internal/database/*.go` via `sqlc generate`

**Interfaces:**
- Produces etrade-only tables: `etrade_tin_probes`, `etrade_crawl_ranges`, `etrade_tin_fetch_jobs`, `etrade_crawl_state`, `etrade_survey_samples`, `legal_conditions`, `business_licenses`, `business_managers`.
- Verifies/creates etrade `businesses` columns with `IF NOT EXISTS`: `registered_name_am`, `source_reg_no`, `paid_up_capital`. The AddisBiz migration already creates them; this migration is idempotent.
- Etrade does **not** add `data_source`/`quality_flags`/`source_synced_at` or its own `business_source_records`; those are shared.
- Etrade does **not** upsert `businesses` directly. Publishing is `ingest.Publisher`'s job.

- [ ] **Step 1: Write the failing migration test**

```go
func TestMigrationsCreateEtradeSchema(t *testing.T) {
    // testcontainers postgres, RunMigrations (same pattern as repository_postgres_test.go)
    for _, table := range []string{"etrade_tin_probes","etrade_crawl_ranges","etrade_tin_fetch_jobs",
        "etrade_crawl_state","etrade_survey_samples","legal_conditions","business_licenses","business_managers"} {
        var reg *string
        require.NoError(t, db.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg))
        require.NotNil(t, reg, table)
    }
    // shared tables must already exist
    for _, table := range []string{"business_source_records","business_sources","business_field_provenance",
        "business_match_candidates","business_conflicts","crawl_usage"} {
        var reg *string
        require.NoError(t, db.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg))
        require.NotNil(t, reg, table)
    }
    // etrade-specific columns only
    var n int
    require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
        WHERE table_name='businesses' AND column_name IN ('registered_name_am','source_reg_no','paid_up_capital')`).Scan(&n))
    require.Equal(t, 3, n)
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/database -run TestMigrationsCreateEtradeSchema -v`
Expected: FAIL on the missing etrade tables.

- [ ] **Step 3: Write the etrade migration**

Only these changes; the shared migration owns the rest:

```sql
-- +goose Up
ALTER TABLE businesses
  ADD COLUMN IF NOT EXISTS registered_name_am VARCHAR(512),
  ADD COLUMN IF NOT EXISTS source_reg_no VARCHAR(100),
  ADD COLUMN IF NOT EXISTS paid_up_capital NUMERIC(18,2);

CREATE TABLE etrade_tin_probes (
    tin CHAR(10) PRIMARY KEY CHECK (tin ~ '^[0-9]{10}$'),
    status TEXT NOT NULL CHECK (status IN ('fetched','partial','absent','failed','skipped')),
    attempts INT NOT NULL DEFAULT 0,
    last_http_status INT,
    last_error TEXT,
    first_attempt_at TIMESTAMPTZ,
    last_attempt_at TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ,
    fetched_at TIMESTAMPTZ,
    quality_flags JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_etrade_tin_probes_next_attempt_at ON etrade_tin_probes(next_attempt_at);

CREATE TABLE etrade_crawl_ranges (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    start_tin BIGINT NOT NULL,
    end_tin BIGINT NOT NULL,
    last_tin BIGINT NOT NULL,
    priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL CHECK (status IN ('queued','active','done','paused')),
    consecutive_absent INT NOT NULL DEFAULT 0,
    probe_count BIGINT NOT NULL DEFAULT 0,
    hit_count BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE etrade_tin_fetch_jobs (
    tin CHAR(10) PRIMARY KEY,
    priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL CHECK (status IN ('queued','running','done','failed')),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    attempts INT NOT NULL DEFAULT 0,
    last_error TEXT
);

CREATE TABLE etrade_crawl_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    mode TEXT,
    last_seen TIMESTAMPTZ,
    current_tin CHAR(10),
    note TEXT
);
INSERT INTO etrade_crawl_state (id) VALUES (1) ON CONFLICT DO NOTHING;

CREATE TABLE etrade_survey_samples (
    id BIGSERIAL PRIMARY KEY,
    block_start BIGINT NOT NULL,
    tin CHAR(10) NOT NULL,
    http_status INT,
    hit BOOLEAN NOT NULL DEFAULT false,
    sampled_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE legal_conditions (
    code TEXT PRIMARY KEY,
    business_type TEXT,
    description TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO legal_conditions (code, business_type, description)
VALUES ('1','sole_proprietorship','Sole proprietorship') ON CONFLICT DO NOTHING;

-- business_licenses and business_managers: copy the schema from spec §9.2 and §9.8.
-- business_source_records is shared and already exists.

CREATE INDEX IF NOT EXISTS idx_memberships_business_role ON memberships(business_id, role);
```

Add `business_licenses` and `business_managers` exactly as spec §9.2/§9.8 define them. `business_licenses.license_number TEXT UNIQUE`, `main_guid UUID` with a partial unique index `WHERE main_guid IS NOT NULL`, `detail_fetched_at`, `activity_groups JSONB`.

- [ ] **Step 4: Write `queries/etrade.sql`**

Etrade-only queries: `GetProbe`, `UpsertProbe`, `EnqueueFetchJob`, `ClaimFetchJob`, `FinishFetchJob`, `GetEtradeState`, `UpdateEtradeState`, `GetActiveRange`, `UpdateRange`, `GetLicensesByBusiness`, `GetManagersByBusiness`, `ListEtradeBusinesses`, `GetLegalConditions`, `RecordSurveySample`, `SeedRange`, `UpsertLicense`, `DeleteManagers`, `InsertManager`, `UpsertLicenseSourceRecord`.

Do not add usage queries here: `crawl_usage(day, source)` is owned by the shared `ingest/store` and exposed as `Usage`/`AddUsage`.

Shared-publisher queries (`UpsertSourceRecord`, `LinkSourceRecord`, field authority, conflicts, matching) live in `queries/ingestion.sql` from the AddisBiz plan. Do not duplicate them here.

- [ ] **Step 5: Generate and verify**

Run: `cd server && sqlc generate`
Run: `cd server && go test ./internal/database -run TestMigrationsCreateEtradeSchema -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/database server/internal/database/queries/etrade.sql
git commit -m "feat(db): add etrade source tables and queries"
```

---

### Task 2: Etrade domain models and repository fields

**Prerequisite:** the shared spine has already made `Business.TIN *string`, `RegistrationDate *time.Time`, and added `Website`, `DataSource`, `QualityFlags`, `SourceSyncedAt`, `MergedInto`.

**Files:**
- Modify: `server/internal/business/models.go`
- Modify: `server/internal/business/repository_postgres.go` (`convertFromDB`)
- Modify: `server/internal/database/queries/businesses.sql` (add etrade-only columns to SELECT/RETURNING lists)
- Test: `server/internal/business/models_test.go`

**Interfaces:**
- Produces `business.BusinessLicense`, `business.ActivityGroup`, `business.Manager`, `business.ClaimState`, `business.Detail`.
- Uses the shared `Business.RegisteredNameAm *string`, `SourceRegNo *string`, `PaidUpCapital *float64`; the AddisBiz plan adds these columns and model fields. Do not add them again.
- Uses the shared `DataSource`, `SourceSyncedAt`, `QualityFlags`, `Sources []string`, `TIN *string`, `RegistrationDate *time.Time`.

- [ ] **Step 1: Write the failing test**

```go
func TestDetailJSONShape(t *testing.T) {
    d := Detail{
        Business: Business{TIN: ptr("0036747459"), RegisteredName: "ASSEFA", DataSource: "etrade"},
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

- [ ] **Step 3: Add the types and verify the generated column lists**

Add the licence/manager/detail types from spec §9.2/§9.8/§9.11. The AddisBiz plan already added `registered_name_am`, `source_reg_no`, and `paid_up_capital` to every `SELECT`/`RETURNING` list and to `Business`; verify they are present and do not duplicate them.

Do not add the new columns to `CreateBusiness`/`UpdateBusiness` parameter lists; they use defaults. Do not add shared columns (`data_source`, `quality_flags`, `source_synced_at`) again; the shared plan already did.

- [ ] **Step 4: Regenerate and verify `convertFromDB`**

Run `sqlc generate`. The shared plan already maps the three etrade fields (`pgtype.Numeric` → `*float64` via `Float64Value()`); verify and do not re-map. Do not re-map the shared nullable fields.

- [ ] **Step 5: Run tests**

Run: `cd server && go test ./internal/business -run 'TestDetailJSONShape|TestValidation|TestPostgresRepository' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/business server/internal/database
git commit -m "feat(business): add etrade fields and licence/manager models"
```

---

### Task 3: Portal client over the shared fetcher

**Files:**
- Create: `server/internal/ingest/sources/etrade/types.go`
- Create: `server/internal/ingest/sources/etrade/errors.go`
- Create: `server/internal/ingest/sources/etrade/client.go`
- Test: `server/internal/ingest/sources/etrade/client_test.go`

**Interfaces:**
- Produces portal methods over the shared `ingest.Fetcher`:

```go
type Portal interface {
    Registration(ctx context.Context, tin string) (*Registration, error)
    License(ctx context.Context, licenseNo, tin string) (*LicenseDetail, error)
}
```

- Produces `NewPortal(fetch ingest.Fetcher, cfg PortalConfig) *PortalClient`, `ErrNotFound`, `ErrRateLimited`, `ErrTransient`, `ErrPermanent`, `*StatusError`.
- The shared `ingest/fetch` client owns pacing, retries, budget, robots, and TLS hooks. Etrade configures its base URL, headers, CA file, and minimum interval; it does not implement its own limiter.
- `PortalConfig` fields: `BaseURL`, `UserAgent`, `ClientID`, `CAFile`, `InsecureSkipVerify`, `MinInterval` (passed to the shared fetcher); retry delays and budget are shared config.

- [ ] **Step 1: Write the failing client tests**

```go
func TestRegistrationUsesEnglishAndHeaders(t *testing.T) {
    var gotPath, gotUA, gotClientID string
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        gotPath, gotUA, gotClientID = r.URL.Path, r.UserAgent(), r.Header.Get("x-clientid")
        json.NewEncoder(w).Encode(Registration{Tin: "0000000000", BusinessName: "TEST"})
    }))
    f := fetch.New(fetch.Config{MinInterval: 0, MaxAttempts: 1})
    p := NewPortal(f, PortalConfig{BaseURL: srv.URL, UserAgent: "HubelBot/1.0", ClientID: "hubel-crawler"})
    _, err := p.Registration(ctx, "0000000000")
    require.NoError(t, err)
    assert.Equal(t, "/api/Registration/GetRegistrationInfoByTin/0000000000/en", gotPath)
    assert.Equal(t, "HubelBot/1.0", gotUA)
    assert.Equal(t, "hubel-crawler", gotClientID)
}

func TestLicenseUsesQueryParams(t *testing.T) { /* assert LicenseNo, Tin, Lang=en */ }
func Test204IsErrNotFound(t *testing.T) { /* status 204 -> errors.Is(err, ErrNotFound) */ }
func Test417IsErrRateLimited(t *testing.T) { /* status 417 -> ErrRateLimited; shared fetcher pauses */ }
func Test500IsErrTransient(t *testing.T) { /* status 500 -> ErrTransient after shared retries */ }
func TestMalformed200IsTransient(t *testing.T) { /* body "{" -> ErrTransient */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/etrade -run Test -v`
Expected: FAIL — package/types missing.

- [ ] **Step 3: Implement types, errors, and the portal over `ingest.Fetcher`**

- `StatusError{Code int; Body string}` implements `error`; `Unwrap` returns `ErrRateLimited` for 417, `ErrNotFound` for 204, `ErrPermanent` for other 4xx, `ErrTransient` for 5xx.
- `Portal.get(ctx, path, query, out)` calls `fetch.Get` with headers:
  `accept`, `accept-language: en-GB,en-US;q=0.9`, `user-agent`, `x-clientid`, `referer: https://etrade.gov.et/business-license-checker`.
- TLS, timeout, pacing, retries, and the daily budget are owned by `ingest/fetch`. Etrade only supplies the CA file and minimum interval through `PortalConfig`; do not construct an `http.Client` here.
- `Registration` path: `/api/Registration/GetRegistrationInfoByTin/{tin}/en`.
- `License` path: `/api/BusinessMain/GetBusinessByLicenseNo?LicenseNo=…&Tin=…&Lang=en` via `url.Values`.
- On 417: parse `Retry-After` seconds (default 30s), return `ErrRateLimited`; the shared fetcher applies the pause.

- [ ] **Step 4: Run the tests**

Run: `cd server && go test ./internal/ingest/sources/etrade -run 'TestRegistration|TestLicense|Test204|Test417|Test500|TestMalformed' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/etrade
git commit -m "feat(registry): add etrade portal over the shared fetcher"
```

---

### Task 4: Mapper and photo stripping

**Files:**
- Create: `server/internal/ingest/sources/etrade/mapper.go`
- Create: `server/internal/ingest/sources/etrade/testdata/sole_proprietor.json`
- Create: `server/internal/ingest/sources/etrade/testdata/multi_license.json`
- Create: `server/internal/ingest/sources/etrade/testdata/no_license.json`
- Test: `server/internal/ingest/sources/etrade/mapper_test.go`

**Interfaces:**
- Produces `BuildRecord(reg *Registration, details map[string]*LicenseDetail, legalTypes map[string]business.BusinessType) (*ingest.Record, error)`.
- `ingest.Record{SourceKey: RegNo, Kind: "registration", SourceURL: portal URL, TIN: tin, Name: registered name, Phones, Address, Extras: {licenses, managers, registration_no, business_type, status, paid_up_capital}, Flags, Raw}`.
- Produces `StripPhotos(v any) ([]byte, error)`.
- The mapper does not construct `business.Business`; the shared publisher owns canonical row creation.

- [ ] **Step 1: Write the failing mapper tests**

```go
func TestMapsSoleProprietor(t *testing.T) { /* RegDate "4/15/2020" -> Extras["registration_date"]; Address.Street/City/Region populated; phone mobile */ }
func TestEmptyRegNoIsInvalid(t *testing.T) { /* RegNo "" -> BuildRecord error; caller marks skipped */ }
func TestAggregatesMultipleLicences(t *testing.T) { /* any active -> Extras["operational_status"]="active"; primary = active with latest RenewedTo */ }
func TestNoLicencesIsUnknown(t *testing.T) { /* Extras["operational_status"] == "unknown" */ }
func TestAllCancelledIsClosed(t *testing.T) { /* CancellationDate non-null on every licence */ }
func TestUnknownLegalConditionFallsBackToOther(t *testing.T) { /* quality flag unknown_legal_condition */ }
func TestUnparseableRegDateReturnsError(t *testing.T) { /* BuildRecord returns error; caller marks skipped */ }
func TestStripsPhotosRecursively(t *testing.T) { /* no "Photo" key in output; other fields retained */ }
func TestNullAddressAndSubGroupsDoNotPanic(t *testing.T) { /* missing_address flag; empty activity groups */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/etrade -run 'TestMaps|TestAggregates|TestNoLicences|TestAllCancelled|TestUnknownLegal|TestUnparseable|TestStrips|TestNullAddress' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the mapper**

Rules from spec §10.5:

- `Name = strings.TrimSpace(BusinessName)`; empty → error.
- `Extras["registered_name_am"] = BusinessNameAmh`.
- `Extras["registration_date"] = time.Parse("1/2/2006", RegDate)`; invalid → error.
- `SourceKey = RegNo`; an empty `RegNo` is an error (the shared source record key is `(source, kind, external_key)`, and an empty key would collide).
- `Address` is the shared `ingest.Address`, not a string:
  `Street = join(HouseNo, Kebele, Woreda)`, `City = Zone` (else `Region`), `Region = Region`, `Country = "Ethiopia"`.
  The shared publisher joins the non-empty parts; do not pre-join the whole line.
- `Phones`: mobile from `AddressInfo.MobilePhone`, office from `RegularPhone`, fax if the portal publishes one; trim.
- `Extras["operational_status"]`: any active licence → active; all cancelled → closed; other licences → inactive; none → unknown.
- `Extras["business_type"]`: `legalTypes[LegalCondition]`, else `other` and flag.
- `Extras["source_reg_no"] = RegNo`; `Extras["paid_up_capital"] = PaidUpCapital`.
- Primary licence = active with latest `RenewedTo`, else latest `RenewedTo`; use its trade name/address/phone for the record.
- `Extras["licenses"]`: one source-local `LicenseRecord` per registration summary; fill detail fields when available and set `detail_fetched_at`.
- `Extras["managers"]`: from `AssociateShortInfos`, position + both names; no photos or phones.
- `Extras["data_source"] = "etrade"` is informational; the publisher sets the canonical origin. `TIN` is set on the record.
- Flags: `missing_address`, `missing_phone`, `no_licenses`, `unknown_legal_condition`, `partial_detail`.
- `StripPhotos`: marshal to `map[string]any`, recursively delete keys equal to `Photo`, marshal back. Use it for both raw payloads.

- [ ] **Step 4: Create fixtures from the observed responses**

Copy the 2026-11-25 responses (registration + licence) into `testdata/`, remove the photo blobs, and use the values in the tests: `0036747459`, `4/15/2020`, `1440, 01, Bole, Addis Ababa, Addis Ababa`, `0913566550`.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/sources/etrade -run 'TestMaps|TestAggregates|TestNoLicences|TestAllCancelled|TestUnknownLegal|TestUnparseable|TestStrips|TestNullAddress' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/etrade/mapper.go server/internal/ingest/sources/etrade/testdata server/internal/ingest/sources/etrade/mapper_test.go
git commit -m "feat(registry): map etrade payloads into registry records"
```

---

### Task 5: Etrade store, transactional outcome, shared publish

**Files:**
- Create: `server/internal/ingest/sources/etrade/store.go`
- Create: `server/internal/ingest/sources/etrade/outcome.go`
- Test: `server/internal/ingest/sources/etrade/store_integration_test.go`

**Interfaces:**
- Produces `NewPostgresStore(pool *pgxpool.Pool, shared ingest.Store) *PostgresStore`.
- Produces `CommitOutcome(ctx context.Context, out Outcome, pub ingest.Publisher) (uuid.UUID, error)`, `TryLock(ctx) (release func(), ok bool, err error)`, `Usage(ctx, day) (int64, error)`, `GetDetail`, `GetProbe`, `EnqueueFetch`, `EnqueueDueTINs`, `WorkerHealthy`, `Status`, `IsClaimed`, `LegalConditions`.
- `TryLock` and `Usage` **delegate** to the shared `ingest.Store` (`shared.TryLock(ctx, "etrade")`, `shared.Usage(ctx, "etrade", day)`, `shared.AddUsage(...)`); do not implement a second lock or usage table writer.
- `ingest.Publisher` exposes `Publish(ctx, tx pgx.Tx, rec *Record) (PublishResult, error)` so the shared publisher can write in the etrade transaction.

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

type Outcome struct {
    TIN               string
    Status            ProbeStatus
    HTTPStatus        int
    ErrText           string
    NextAttemptAt     time.Time
    Record            *ingest.Record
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
func TestCommitOutcomeIsIdempotent(t *testing.T) { /* same Record twice -> 1 business, N licences, 1 probe, 1 source record */ }
func TestCommitOutcomePublishesThroughSharedPublisher(t *testing.T) { /* etrade record creates a business with tin, source='etrade' */ }
func TestCommitOutcomeLinksToAddisBizRow(t *testing.T) { /* seeded addisbiz row + matching etrade record -> one business, two business_sources, directory trade_name retained */ }
func TestCommitOutcomeRespectsOwnerFields(t *testing.T) { /* owner-verified name/phone unchanged; conflict row written */ }
func TestCommitOutcomeAbsentAdvancesCursor(t *testing.T) { /* last_tin == NextTIN; hit_count unchanged */ }
func TestCommitOutcomeCountsUsage(t *testing.T) { /* usage row increments by 1 tin + N licences under source='etrade' */ }
func TestCommitOutcomeFinishesJob(t *testing.T) { /* etrade_tin_fetch_jobs.status == done */ }
func TestCommitOutcomeWritesLicenceSourceRecords(t *testing.T) { /* one business_source_records row per licence, kind='license' */ }
func TestCommitOutcomeAttachesLicencesToClaimedRow(t *testing.T) { /* owner-protected fields unchanged, licences still attached, BusinessID non-zero */ }
func TestTryLockExcludesSecondEtradeWorker(t *testing.T) { /* second TryLock returns ok=false; addisbiz lock is independent */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/etrade -run 'TestCommit|TestTryLock' -v`
Expected: FAIL — store missing.

- [ ] **Step 3: Implement `CommitOutcome`**

One transaction:

1. If `Record != nil`, call `pub.Publish(ctx, tx, Record)`. The shared publisher resolves identity, creates/links the canonical business, applies field authority, writes provenance/conflicts/phones/categories, and upserts the shared `business_source_records` for `kind='registration'`. **Do not** insert or update `businesses` here.
2. Handle the publish outcome:
   - `skipped_deleted`: do not write licences/managers; mark the probe `skipped`; return a zero `BusinessID`.
   - `applied`, `updated`, `unchanged`, `linked`, `skipped_claimed`: `BusinessID` must be non-zero; continue. `skipped_claimed` protects owner-verified fields only; licences/managers still attach.
   - `invalid`: no business; mark the probe `skipped`.
3. Upsert licences by `license_number` against `BusinessID`; delete + insert managers.
4. Upsert one shared `business_source_records` row per licence: `source='etrade'`, `kind='license'`, `external_key=LicenceNumber`, `tin`, `business_id`, `source_url`, `payload` (summary + detail, photos stripped), `payload_hash`, `publish_status='applied'`.
5. Upsert `etrade_tin_probes` with status/attempts/next_attempt_at/quality_flags.
6. If `RangeID != zero`, update `etrade_crawl_ranges` (`last_tin`, counters, `consecutive_absent`, status `done` when `CompleteRange`).
7. Call `shared.AddUsage(ctx, tx, "etrade", day, out.HTTPRequests, map[string]int{"tin_lookups": out.TinLookups, "license_lookups": out.LicenseLookups})`.
8. Update `etrade_crawl_state.last_seen` and `current_tin`.
9. If `JobTIN != ""`, mark the job done.

Return `BusinessID` from `CommitOutcome` (zero UUID when there is no record or the row is skipped) so the worker can index after commit.

- [ ] **Step 4: Implement the read methods**

- `GetDetail`: business by TIN + licences + managers + claim state (`EXISTS` queries) + `sources` array from `business_sources`.
- `GetProbe`: `etrade_tin_probes` row; `ErrNotFound` if missing.
- `EnqueueFetch`: `INSERT ... ON CONFLICT (tin) DO UPDATE SET priority=GREATEST(priority,100), status='queued' WHERE status IN ('queued','failed')`.
- `WorkerHealthy`: `etrade_crawl_state.last_seen >= now - ttl`.
- `IsClaimed`: `EXISTS (SELECT 1 FROM memberships WHERE business_id = $1 AND role='owner')`.
- `LegalConditions`: `SELECT code, business_type FROM legal_conditions`.
- `EnqueueDueTINs`: insert probes with `next_attempt_at <= NOW()` into `etrade_tin_fetch_jobs` with priority 200.
- `TryLock`: `return shared.TryLock(ctx, "etrade")`; the shared store uses `pg_try_advisory_lock(hashtext('crawler:' || source))` on a dedicated connection.
- `Usage`: `return shared.Usage(ctx, "etrade", day)`. Do not add an etrade-specific usage query.

- [ ] **Step 5: Run the tests**

Run: `cd server && go test ./internal/ingest/sources/etrade -run 'TestCommit|TestTryLock|TestGetDetail|TestEnqueue|TestUsage' -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/etrade/store.go server/internal/ingest/sources/etrade/outcome.go server/internal/ingest/sources/etrade/store_integration_test.go
git commit -m "feat(registry): add etrade store over the shared publisher"
```

---

### Task 6: Survey command and range seeding

**Files:**
- Create: `server/internal/ingest/sources/etrade/survey.go`
- Create: `server/cmd/crawler/main.go` (mode dispatch; `survey` wired)
- Modify: `server/internal/config/config.go`
- Test: `server/internal/ingest/sources/etrade/survey_test.go`, `server/internal/config/config_test.go`

**Interfaces:**
- `SurveyConfig{Anchors []int64; SamplesPerAnchor int; MinHitRate float64; MaxRangeWidth int64; DailyRequestBudget int}`.
- `RunSurvey(ctx, portal Portal, store SurveyStore, cfg SurveyConfig) (*SurveyReport, error)`.
- `SurveyStore{RecordSurveySample; SeedRange; Usage}`.
- CLI: `crawler survey --source etrade [--seed] [--samples N]`.

- [ ] **Step 1: Write the failing survey tests**

```go
func TestSurveySamplesEveryAnchor(t *testing.T) { /* 3 anchors x 5 samples -> 15 calls */ }
func TestSurveyComputesHitRates(t *testing.T) { /* 3 hits / 5 -> 0.6 */ }
func TestSurveySeedsOnlyDenseRanges(t *testing.T) { /* >= MinHitRate only; width capped */ }
func TestSurveyStopsAtBudget(t *testing.T) { /* budget 5 -> 5 calls max */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/etrade -run TestSurvey -v`
Expected: FAIL.

- [ ] **Step 3: Implement the survey**

Default anchors (17): `0, 1k, 10k, 100k, 1M, 2M, 5M, 10M, 20M, 50M, 100M, 200M, 500M, 1B, 2B, 5B, 9B`. Probe `SamplesPerAnchor` consecutive TINs from each (default 100). A `200` is a hit; `204` is a miss; `417` pauses and retries. Write samples. Binary-search the boundary between the last dense anchor and the first sparse one with 30 samples per probe. Print a report with anchor, hit rate, and recommended ranges. With `--seed`, insert ranges `[anchor, min(anchor+width-1, 9_999_999_999)]` for hit rate >= `MinHitRate`, priority `int((1-hitRate)*1000)`.

- [ ] **Step 4: Add the shared + etrade configuration fields**

Add the shared `CRAWLER_*` and matching variables from the AddisBiz spec §12.2, plus etrade's `ETRADE_*` and `SURVEY_*` values from this spec §14. Use the spec defaults. The shared config is not etrade-specific.

`CRAWLER_DAILY_REQUEST_BUDGET` stays the shared default (`100000`); etrade's worker uses the source override `ETRADE_DAILY_REQUEST_BUDGET=30000`. Likewise `ETRADE_MIN_INTERVAL` overrides `CRAWLER_MIN_INTERVAL` for the etrade fetcher. Do not change the shared defaults to etrade's numbers.

Write `config_test.go`:

```go
func TestIngestionDefaults(t *testing.T) {
    cfg, err := Load()
    require.NoError(t, err)
    assert.Equal(t, "https://etrade.gov.et", cfg.EtradeBaseURL)
    assert.Equal(t, time.Second, cfg.EtradeMinInterval)
    assert.Equal(t, int64(30000), cfg.EtradeDailyRequestBudget)
    assert.Equal(t, int64(100000), cfg.CrawlerDailyRequestBudget) // shared default; etrade overrides
    assert.Equal(t, 3*time.Second, cfg.LookupWait)
}
```

Run: `cd server && go test ./internal/config -run TestIngestionDefaults -v`

- [ ] **Step 5: Wire `cmd/crawler/main.go`**

The shared binary already dispatches `run`, `status`, `retry`, `reindex`, and `--source`. Register `etrade` in the source map, constructing `etrade.NewPostgresStore(pool, sharedStore)` and passing it to the etrade `Source`; dispatch `survey` and `revalidate` for it. Unknown source prints usage and exits 2.

If the shared CLI has not yet been generalized to call `Source.Run` (see the spine change request), stop here and land that change first; do not add a second `run` path.

- [ ] **Step 6: Run tests and build**

Run: `cd server && go test ./internal/ingest/sources/etrade -run TestSurvey -v`
Run: `cd server && go test ./internal/config -run TestIngestionDefaults -v`
Run: `cd server && go build ./cmd/crawler`
Expected: PASS and build.

- [ ] **Step 7: Commit**

```bash
git add server/internal/ingest/sources/etrade/survey.go server/internal/ingest/sources/etrade/survey_test.go server/cmd/crawler server/internal/config
git commit -m "feat(crawler): add survey, config, and range seeding"
```

---

### Task 7: Worker run loop

**Files:**
- Create: `server/internal/ingest/sources/etrade/worker.go`
- Create: `server/internal/ingest/sources/etrade/status.go`
- Modify: `server/cmd/crawler/main.go` (wire `run`)
- Test: `server/internal/ingest/sources/etrade/worker_test.go`

**Interfaces:**
- `Worker{portal Portal; store WorkerStore; publisher ingest.Publisher; indexer ingest.Indexer; cfg WorkerConfig; now func() time.Time; sleep func(context.Context, time.Duration) error}`.
- `NewWorker(portal Portal, store WorkerStore, publisher ingest.Publisher, indexer ingest.Indexer, cfg WorkerConfig) *Worker`, `Run(ctx) error`.
- `WorkerStore{TryLock; Heartbeat; Usage; ClaimJob; NextRange; CommitOutcome; IsClaimed; LegalConditions}`.
- `CommitOutcome(ctx, out, pub)` delegates the business write to the shared publisher and returns the canonical business ID. The worker calls `indexer.IndexBusiness` after the transaction commits; the publisher never indexes.
- `WorkerConfig{Enabled bool; Budget, PriorityReserve, StopAfterAbsent int; RecheckFetched, RecheckAbsent, ClaimedRecheck time.Duration}`.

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
func TestWorkerPausesAfterFiveRateLimits(t *testing.T) { /* heartbeat note paused_waf; no more fetches until the shared pause expires */ }
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/etrade -run TestWorker -v`
Expected: FAIL.

- [ ] **Step 3: Implement the run loop**

1. `TryLock`; exit if not acquired.
2. Heartbeat every 30s (`mode:"run"`, current TIN).
3. If `!cfg.Enabled`, heartbeat `mode:"disabled"` and sleep 1 min.
4. If a priority job exists, process it before any range. Priority jobs may run until `budget + priorityReserve`.
5. Else check the shared day usage (`shared.Usage(ctx, "etrade", today)`) against `budget`; if reached, sleep until next UTC midnight (or 5 min in tests).
6. Else `NextRange`; if none, sleep 1 min.
7. Before the loop, load `LegalConditions(ctx)` into `map[string]business.BusinessType` and pass it to `BuildRecord`.
8. `process(tin, rangeID, nextTIN, consecutiveAbsent, isJob)`:
   - `Registration` through the portal; on `ErrNotFound` → `absent`; on `ErrRateLimited` → `failed` with backoff and increment the 417 streak; on other errors → retry policy then `failed`.
   - On 200: fetch each licence; count requests. A `204`/`ErrNotFound` on a licence means "summary only": keep the row and set `Partial`. A `5xx`/timeout also sets `Partial`; a successful detail fills the row.
   - `BuildRecord`; an error → `skipped`.
   - Compute `NextAttemptAt`: fetched → `RECHECK_FETCHED_DAYS`, or `CLAIMED_RECHECK_DAYS` when `IsClaimed(tin)`; partial → 6h; absent → `RECHECK_ABSENT_DAYS`; failed → backoff; skipped → 30d.
   - `businessID, err := CommitOutcome(ctx, out, w.publisher)`. The shared publisher writes the business; after commit the worker calls `w.indexer.IndexBusiness(ctx, businessID)` and logs failures.
9. Five consecutive `ErrRateLimited` → the shared fetcher pauses; the worker sets heartbeat note `paused_waf`.
10. On context cancellation, finish the current request and return.

**`revalidate` mode:** call `EnqueueDueTINs` (add to the store: `INSERT INTO etrade_tin_fetch_jobs ... SELECT tin FROM etrade_tin_probes WHERE next_attempt_at <= NOW() ...`), then exit. This is the nightly gap-filler; `run` also picks those jobs up.

- [ ] **Step 4: Run tests and build**

Run: `cd server && go test ./internal/ingest/sources/etrade -run TestWorker -v`
Run: `cd server && go build ./cmd/crawler`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/etrade/worker.go server/internal/ingest/sources/etrade/status.go server/internal/ingest/sources/etrade/worker_test.go server/cmd/crawler
git commit -m "feat(crawler): add budgeted worker loop"
```

---

### Task 8: Enriched TIN lookup

**Files:**
- Create: `server/internal/ingest/sources/etrade/reader.go`
- Modify: `server/internal/api/handlers/business.go:67` (constructor) and `:203-270` (`GetByTIN`)
- Modify: `server/internal/api/routes.go:35`
- Modify: `server/cmd/api/main.go:114`
- Modify: `specs/001-business-registry-backend/contracts/openapi.yaml`
- Test: `server/tests/contract/business_tin_registry_test.go`

**Interfaces:**
- `TINReader` is declared in `handlers` (not imported from the source package); the business handler depends only on this surface:

```go
type TINReader interface {
    GetDetail(ctx context.Context, tin string) (*business.Detail, error)
    GetProbe(ctx context.Context, tin string) (*etrade.Probe, error)
    EnqueueFetch(ctx context.Context, tin string) error
    WorkerHealthy(ctx context.Context, ttl time.Duration) (bool, error)
}
```

`etrade.PostgresStore` satisfies it. The admin handler may depend on the full `etrade.Reader`; the public lookup does not.

- Full `Reader` interface used by the admin endpoints:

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

- `NewBusinessHandler(repo, search, opts ...Option)`; `WithEtrade(store TINReader, wait time.Duration) Option`.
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
- When `etradeReader == nil` (no `WithEtrade` option), keep the current code path exactly.
- When set, `GetDetail` returns `business.Detail` (base + claim state + licences + managers); respond `{"data": detail, "meta": {"cache":"hit","source":...,"synced_at":...}}`.
- Add `ClaimState` queries to the store (`EXISTS memberships role='owner'`, `EXISTS profiles publish_status='published'`); published wins over claimed.
- Update `SetupRoutes` signature to accept the reader and `lookupWait`; only `cmd/api` calls it.
- Update `cmd/api/main.go` to construct `etrade.NewPostgresStore(dbPool, sharedStore)` and pass it.
- Update the OpenAPI spec for the enriched TIN response: `licenses`, `managers`, `claim_state`, `sources`, and the shared nullable `tin`/`registration_date` contract.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./tests/contract -run 'TestGetByTINReturnsLicenses|TestGetByTINWithoutRegistry|TestGetByTINClaimed' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/api server/cmd/api/main.go server/internal/ingest/sources/etrade/reader.go server/tests/contract/business_tin_registry_test.go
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

Use `c.QueryBool("wait")`. Poll with `time.NewTicker(150 * time.Millisecond)` and the request context. Return `Retry-After: 2` on `202`. The `LOOKUP_WAIT` value comes from `WithEtrade`.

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
- `NewRegistryHandler(store etrade.Reader) *RegistryHandler`.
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

- `GET /api/v1/admin/registry/status` → `etrade.Status`.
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

`Status` reads counts by probe status, today's usage, active ranges, heartbeat, and recent errors. `Source` validates the TIN and returns `business_source_records` for it. Register the routes only when the etrade reader is configured.

Wire `crawler status --source etrade`: load the store, print `store.Status()` as indented JSON, exit 0.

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
- Test: `server/internal/business/search_typesense_registry_test.go`

**Interfaces:**
- Extend `BusinessSearcher.Index`'s document with `registered_name_am`, `data_source`, and `sources`.
- The worker uses the shared `ingest.Indexer.IndexBusiness` (already in `Deps`/`Worker`); there is **no** etrade-specific `IndexDocument` and no second indexing path.
- `crawler reindex --source etrade` is the shared command from the AddisBiz plan; it already selects `business_source_records(source='etrade')`. Do not add another reindex command.
- Do **not** index `claim_state`: it is derived from memberships/profiles and is not on `business.Business`. `SEARCH_INCLUDE_UNCLAIMED` is deferred until/if `claim_state` is added to the shared index. Search visibility follows the shared design: all sources are indexed and labeled by `data_source`/`sources`.

- [ ] **Step 1: Write the failing test**

```go
func TestIndexIncludesRegistryFields(t *testing.T) {
    // fake Typesense HTTP server captures the upsert body
    // assert registered_name_am, data_source, and sources are present
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/business -run TestIndexIncludesRegistryFields -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

- In `TypesenseSearcher.Index`, add `registered_name_am` when non-nil, `data_source`, and `sources` (from `business.Sources`; default to `[business.DataSource]` when empty).
- Add the matching optional fields to the `init-typesense` collection schema: `registered_name_am` (string, optional), `data_source` (string, facet, optional), `sources` (string[], optional).
- Confirmed by the shared `Indexer`: after `CommitOutcome` commits, the worker calls `indexer.IndexBusiness(ctx, businessID)`; failures are logged and repaired by `crawler reindex --source etrade`.
- The shared `reindex` already handles source records; no code here.

- [ ] **Step 4: Run the test**

Run: `cd server && go test ./internal/business -run TestIndexIncludesRegistryFields -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/business/search_typesense.go server/cmd/tools/init-typesense server/internal/business/search_typesense_registry_test.go
git commit -m "feat(search): index etrade fields through the shared indexer"
```

---

### Task 12: Deployment, TLS certificate, and runbook

**Files:**
- Create: `server/deploy/certs/gsgccr3evtlsca2025.crt`
- Create: `server/scripts/fetch-etrade-intermediate.sh`
- Modify: `server/Dockerfile`
- Modify: `server/docker-compose.yml`
- Create: `server/README-registry.md` (runbook)
- Test: `server/internal/ingest/sources/etrade/tls_test.go`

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
    command: ["/crawler", "run", "--source", "etrade"]
    environment:
      DATABASE_URL: postgres://hubel:dev-only-password@postgres:5432/hubel?sslmode=disable
      ETRADE_CA_FILE: /certs/gsgccr3evtlsca2025.crt
      CRAWLER_ENABLED: "true"
      ETRADE_DAILY_REQUEST_BUDGET: "30000"
    depends_on:
      postgres:
        condition: service_healthy
    restart: unless-stopped
```

AddisBiz runs as a separate service or manual invocation of the same image: `["/crawler","run","--source","addisbiz"]`. Do not start both crawlers with the same `--source`.

- [ ] **Step 5: Run verification**

Run: `cd server && go build ./...`
Run: `cd server && go test ./internal/ingest/sources/etrade -run TestBundledIntermediateParses -v`
Run: `cd server && docker compose config`
Expected: build, PASS, valid config.

- [ ] **Step 6: Commit**

```bash
git add server/Dockerfile server/docker-compose.yml server/deploy server/scripts server/README-registry.md server/internal/ingest/sources/etrade/tls_test.go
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

Run: `cd server && go run ./cmd/crawler survey --source etrade --samples 5`
Expected: a report; at least one anchor has a non-zero hit rate; no `417` storm.

- [ ] **Step 3: Crawl and inspect**

Insert a range covering `0000000000–0000000099`, then run the crawler:

```sql
INSERT INTO etrade_crawl_ranges (name, start_tin, end_tin, last_tin, priority, status)
VALUES ('smoke', 0, 99, 0, 0, 'queued');
```

```bash
cd server && go run ./cmd/crawler run --source etrade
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
