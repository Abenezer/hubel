# Design: etrade.gov.et TIN Ingestion & Registry Cache

**Date:** 2026-11-25  
**Status:** Draft for approval  
**Feature area:** Business Registry (backend), new `crawler` process  
**Approach chosen:** B — survey first, then a budgeted background sweep, with cache-through on lookup misses.

**Revision 2026-11-25 — shared ingestion spine.** This design now delivers etrade as one `Source` in the multi-source crawler defined by `docs/superpowers/specs/2026-11-25-addisbiz-directory-ingestion-design.md`. The shared package owns fetching, publishing, identity resolution, field authority, provenance, conflicts, and budgets. Etrade owns only its portal client, survey/ranges/probes, and mapping. Sections below are amended; where this document conflicts with §0, §0 wins.

---

## 0. Shared ingestion spine

Hubel has more than one acquisition source. AddisBiz (a public directory) and etrade (the government registry) must land in the same canonical business rows, with provenance and a defined winner when they disagree. Etrade is source #2, not a standalone pipeline.

### 0.1 One binary, many sources

`server/cmd/crawler` is a source registry with a uniform command grammar:

```bash
crawler run        --source etrade [--mode survey|sweep] [--resume] [--max-requests N]
crawler survey     --source etrade [--seed] [--samples N]
crawler status     --source etrade [--json]
crawler retry      --source etrade [--run <id>]
crawler revalidate --source etrade
crawler reindex    --source etrade
```

Advisory locks are **per source**, not one global lock. The shared request budget is per UTC day per source.

### 0.2 Source boundary

```go
type Source interface {
    Name() string
    Run(ctx context.Context, deps Deps) error
}

type Deps struct {
    Fetch   Fetcher
    Publish Publisher
    Store   Store
    Log     zerolog.Logger
    Config  Config
}
```

Etrade implements `Source` directly because its work is candidate-space, not page-space: survey → ranges → TINs, with `1 + N` HTTP requests per business. It calls `deps.Fetch` (shared rate limit, retries, TLS, budget) and `deps.Publish` (shared identity/authority), and never opens its own HTTP client or writes `businesses` directly. AddisBiz uses the shared `pagecrawl` driver instead; both end at the same publisher.

Package layout:

```
server/internal/ingest/
  source.go              Source, Deps, Record, Phone
  fetch/                 shared HTTP policy, robots, limiter, budget
  publish/               source records, identity, field authority, conflicts, merge
  identity/              normalization, blocking, scoring, review
  pagecrawl/             generic page queue (AddisBiz)
  sources/addisbiz/
  sources/etrade/        portal client, mapper, survey, ranges, probes
  store/                 shared queries
```

The old `server/internal/registry` package is not created; etrade code lives under `internal/ingest/sources/etrade`, and shared code under `internal/ingest`.

### 0.3 Shared data model

These tables are owned by the shared spine and defined in the AddisBiz design:

- `source_registry(source, trust_rank, kind, enabled)` — ranks: owner 10, etrade 20, manual 30, addisbiz 40.
- `business_sources(business_id, source, rank, link_method, confidence, ...)` — one canonical business, many contributors.
- `business_source_records(source, kind, external_key, tin, business_id, payload, ...)` — etrade uses `source='etrade'`, `kind='registration'|'license'`, `tin` populated.
- `business_field_provenance(business_id, field, source, ...)`.
- `business_conflicts(...)`, `business_match_candidates(...)`, `business_merges(...)`, `businesses.merged_into`.
- `crawl_usage(day, source, http_requests, details)` — shared day budget.
- `business_phones(business_id, source, kind, number, ...)`, `business_categories(...)`.

Etrade-specific tables are prefixed and stay source-local:

- `etrade_tin_probes`
- `etrade_crawl_ranges`
- `etrade_tin_fetch_jobs`
- `etrade_crawl_state`
- `etrade_survey_samples`

No shared table is duplicated in the etrade package.

### 0.4 Publisher and conflicts

Every etrade outcome is a `Record` handed to `deps.Publish`. The publisher:

1. Upserts `business_source_records(source='etrade', kind, external_key)`.
2. Resolves identity: exact TIN first; otherwise phone/domain/name blocking. High confidence auto-links; 0.70–0.90 creates a separate row and a review candidate.
3. Applies fields by authority. Etrade rank 20 beats `manual` (30) and `addisbiz` (40) for legal fields; owner-verified fields (rank 10) are never overwritten.
4. Keeps all phones/categories per source; primary phone is chosen by rank then recency.
5. Writes provenance and conflicts for every disagreement.
6. Indexes Typesense after commit.

The old rule "never overwrite `data_source='manual'`" is replaced by this field-level matrix. A manual row can accept etrade's TIN, legal name, and licence status while keeping manual contact data. An owner-verified field is never changed automatically.

Etrade's legal name handling: `registered_name` = `BusinessName`; `trade_name` = `TradeName` when present; `registered_name_am` = `BusinessNameAmh`. If the row originated from AddisBiz, the directory name is retained as `trade_name` when etrade has no trade name.

### 0.5 API

`GET /businesses/tin/{tin}` returns the canonical business plus its licences. It also returns `sources` (e.g. `["addisbiz","etrade"]`) and `data_source` as the **origin** (`addisbiz` is possible), not "the only source". Directory-only rows have `tin: null` and are not addressable by TIN.

### 0.6 What changes in the rest of this document

- §8 architecture → shared spine diagram.
- §9.1 `businesses` → only etrade-specific columns; shared relaxations are already applied by the AddisBiz migration.
- §9.3 `business_source_records` → shared shape with `source` and nullable `tin`.
- §9.7 `crawl_usage` → shared table, per source.
- §10 portal client → lives under `internal/ingest/sources/etrade` and uses the shared fetcher's TLS config.
- §12 conflict rules → field authority from §0.4.
- §13 API → `sources` array and origin semantics.
- §14–15 config/ops → `CRAWLER_*` shared, `ETRADE_*` source-specific, per-source lock.
- The plan is revised to the same shape.

---

## 1. Intent

Hubel should be able to answer "what does the government know about TIN `X`?" without calling the government portal at request time.

A separate long-running worker pulls public registration and licence data from `etrade.gov.et`, stores it in Hubel's Postgres database, and keeps filling coverage in the background. Hubel's public API then serves a business by TIN from its own database, with a cache-through fallback for TINs that have not been fetched yet.

The worker must be able to stop and restart without re-probing TINs it has already resolved, must keep working through portal downtime, and must never be the reason Hubel's lookup API is unavailable.

**Who this is for:** the external application that needs a business record by TIN, and Hubel's directory/onboarding features that need a local registry record to search, display, and let businesses claim.

---

## 2. Why

- The government portal is the authoritative public source, but it is slow, often down, and has no availability guarantee.
- The external app needs fast, predictable TIN lookups and should not depend on the portal directly.
- Hubel already owns a business registry (`businesses`), TIN lookup, name search, and a claim/onboarding flow. A local copy makes all of those usable even when the portal is unavailable.
- The data is public, but coverage is not free: the portal has no "list all businesses" endpoint, only lookup by TIN or licence number. Coverage has to be built deliberately.

---

## 3. Goals

1. Run a separate `crawler` binary/container with its own lifecycle, sharing Hubel's Postgres.
2. Persist every TIN the worker has attempted, with outcome, attempt count, and next recheck time.
3. Resolve a TIN end-to-end: registration record + each licence's detail (address, phone, status, validity, activity codes).
4. Serve cached records from Hubel with no portal call on the hot path.
5. Cache-through on a miss: enqueue a high-priority fetch, keep the default 200/404 contract, and serve it from cache on the next request. `?wait=true` opts into waiting for the fill.
6. Survive restarts, portal downtime, `417` rate limiting, and malformed responses without losing cursor progress.
7. Keep the crawler polite: one in-flight request by default, a daily budget, backoff, and a kill switch.
8. Keep provenance: raw official payloads, fetch time, source registration number, and a clear `data_source` on every record.
9. Populate the existing search index and claim flow with scraped records.
10. Publish through the shared multi-source spine, so etrade can link to AddisBiz/manual rows and both sources contribute to one canonical business.
11. Never overwrite owner-verified fields; resolve cross-source disagreements by field authority and record them.

## 4. Non-goals

- Scanning all 10¹⁰ possible TINs. The measured request ceiling makes that a multi-century job.
- Distributed crawling, proxies, or anything that evades the portal's rate limiting.
- Scraping authenticated/officer-only endpoints, documents, or manager photos.
- Guaranteeing real-time freshness. The cache is explicitly a snapshot with a recheck policy.
- Name search against the portal (it has no public search endpoint).
- Building a new frontend. This is a backend/worker feature.
- Replacing the portal's legal authority. Hubel labels scraped data as sourced, not self-verified.

## 5. Anti-goals

- A lookup that hangs for tens of seconds because the portal is down.
- Re-probing the same TIN every restart because the cursor was not persisted.
- Treating `204` ("no record") and `417` ("slow down") as the same outcome.
- Forcing partial government records into `businesses` by inventing an address or phone.
- A second database that duplicates the registry and drifts from it.
- Storing base64 manager photos (they dominate payload size and are not directory data).

---

## 6. What we measured (2026-11-25)

These findings drive the design. They are reproducible with the commands in Appendix A.

### 6.1 Endpoints

| Endpoint | Returns |
|---|---|
| `GET /api/Registration/GetRegistrationInfoByTin/{tin}/{lang}` | `Tin`, `LegalCondtion`, `RegNo`, `RegDate`, `BusinessName`, `BusinessNameAmh`, `PaidUpCapital`, managers, and `Businesses[]` (licence summaries) |
| `GET /api/BusinessMain/GetBusinessByLicenseNo?LicenseNo=…&Tin=…&Lang=en` | `MainGuid`, `OwnerTIN`, `TradeName`, `LicenceNumber`, `Status`, `StatusDescription`, `Capital`, `AssociateShortInfos[]`, `AddressInfo{Region,Zone,Woreda,Kebele,HouseNo,MobilePhone,RegularPhone}`, `SubGroups[]`, `RenewedFrom`, `RenewedTo`, `CancellationDate` |

- The second call is the useful one: it carries the address and phone that Hubel's business record needs.
- `Lang=en` returns Gregorian dates in `M/D/YYYY`; `Lang=am` returns Ethiopian-calendar dates. **Fetch with `Lang=en` and no calendar conversion is needed.**
- `RenewedTo` is also available as an ISO timestamp.
- Photos are inline base64 in `AssociateShortInfos[].Photo`; one response was 82 KB.
- A custom user-agent (`HubelBot/1.0`) returned `200`. We do not need to impersonate Chrome.
- `x-clientid` is accepted with any value (including none); we send `hubel-crawler`.

### 6.2 TLS

The live chain is broken: the leaf's issuer is `GlobalSign GCC R3 EV TLS CA 2025`, but the server sends `GlobalSign Extended Validation CA - SHA256 - G3` as the intermediate. Browsers fetch the missing intermediate via AIA; Go will not.

- Missing intermediate: `http://secure.globalsign.com/cacert/gsgccr3evtlsca2025.crt`
- Design fix: bundle that intermediate, add it to a custom `x509.CertPool` with system roots, and keep verification on.
- The leaf certificate expires **2026-12-09**. The intermediate/CA can rotate. Certificate failures must pause the worker and alert, not silently fall back to `InsecureSkipVerify`.

### 6.3 Throughput and density

- Sequential requests took ~0.85 s each.
- 5 concurrent requests produced immediate `417` responses. Sequential bursts did not.
- Practical ceiling until proven otherwise: **one in-flight request**, ~1 req/s.
- 10¹⁰ candidates at 0.85 s each is ~270 years for one full pass.

Sampled hit rates (`200` = record exists, `204` = no record):

| Range | Hit rate |
|---|---|
| `0000000200–0000000229` | ~80% |
| `0036747400–0036747429` | 2/30 (~7%) |
| `1000000000–1000000029` | 4/30 (~13%) |

Density is high near zero and low in the middle. The space is not uniformly populated, and the middle is not a good starting point. A survey is required to choose ranges with data.

### 6.4 Data quality

- The portal contains test/garbage records (for example `0000000009`, name `FVFVB VFGV FVDVGF`). They are stored and flagged, not silently dropped.
- Names may have leading/trailing whitespace.
- A TIN can have zero, one, or many licences.
- `AddressInfo` may be null; licences may have no `SubGroups`.
- One TIN lookup can cost `1 + N` HTTP requests (N licences), so budget accounting must count both.

---

## 7. Approaches considered

### A. Literal full sweep

Walk `0000000000` → `9999999999` with a persisted cursor and a probe table, as originally proposed.

- **Pros:** simple, complete in principle, resumable.
- **Cons:** ~270 years at the tolerated rate; guaranteed WAF blocking; storage grows without bound; no value until the walk reaches dense ranges.
- **Verdict:** rejected.

### B. Survey, then budgeted sweep, plus cache-through (chosen)

1. **Survey:** probe a bounded sample across the space, measure hit rates and 417 behaviour, and seed `etrade_crawl_ranges` with dense blocks.
2. **Sweep:** a background worker walks those ranges with a persisted cursor, a daily TIN budget, and a stop rule for sparse stretches.
3. **Cache-through:** any lookup miss enqueues a priority fetch, so real demand is always served ahead of the background walk. Waiting is opt-in; existing callers keep 200/404.

- **Pros:** uses the portal's actual density; reaches useful coverage in weeks, not centuries; real demand is prioritized; bounded storage and request volume; survives restarts and downtime.
- **Cons:** partial coverage by design; ranges need a survey; still a long-running operational commitment.

### C. Cache-through only

No background sweep; fetch only when the app asks.

- **Pros:** cheapest, no wasted requests, ships fastest.
- **Cons:** a business directory that only knows businesses someone already looked up; no bulk coverage.
- **Verdict:** good as a fallback, not as the whole feature.

**Chosen:** B, with C's cache-through always on. The bulk worker is an explorer, not a mirror.

---

## 8. Architecture

```
                    ┌──────────────────────────────┐
  external app ───▶ │ Hubel API (Fiber, existing)   │
                    │  GET /businesses/tin/:tin     │
                    └──────────────┬───────────────┘
                                   │ read
                                   ▼
                    ┌──────────────────────────────┐
                    │ PostgreSQL (existing DB)      │
                    │  businesses                   │
                    │  business_licenses            │
                    │  business_source_records      │
                    │  business_sources             │
                    │  field provenance / conflicts │
                    │  etrade_tin_probes            │
                    │  etrade_tin_fetch_jobs        │
                    │  etrade_crawl_ranges / state  │
                    │  crawl_usage (shared)         │
                    └──────────────┬───────────────┘
                                   │ read/write
                                   ▼
                    ┌──────────────────────────────┐
                    │ crawler (shared binary)       │
                    │  sources: addisbiz | etrade   │
                    │  shared Fetch + Publish       │
                    │  per-source advisory lock     │
                    └──────────────┬───────────────┘
                                   │ HTTPS, 1 req/s
                                   ▼
                    ┌──────────────────────────────┐
                    │ etrade.gov.et public API      │
                    └──────────────────────────────┘
```

- The API never calls the portal directly. It reads Postgres and, on a miss, inserts a job.
- The crawler is the only portal client. It owns the rate limiter, budget, retry policy, and cursor.
- The crawler and API share one Postgres. No second database.
- Etrade is one `Source` in the shared crawler; AddisBiz is another. Both publish through the same identity/authority pipeline (§0).

---

## 9. Data model

All migrations are additive except for the `businesses` relaxations noted below. SQL lives in `server/internal/database/migrations/`.

### 9.1 `businesses` (existing, altered)

The shared migration defined by the AddisBiz design lands first and already applies: nullable `tin`/`registration_date`, `address` default `''`, dropped `chk_contact_method`, `contact_phone VARCHAR(50)`, `registered_name`/`trade_name` widened to 512, `website`, `data_source` with `('manual','addisbiz','etrade')`, `source_synced_at`, `quality_flags`, `merged_into`, `'other'` business type, `'unknown'` status, and the three etrade legal columns below (so the shared publisher compiles before etrade lands).

Etrade's migration verifies/creates these with `IF NOT EXISTS`:

- `registered_name_am VARCHAR(512)` — `BusinessNameAmh`.
- `source_reg_no VARCHAR(100)` — registration number.
- `paid_up_capital NUMERIC(18,2)` — `PaidUpCapital`.

Why: a scraped record is still a first-class business that can be searched and claimed, but it may be partial. The alternative — a second canonical table — forces every lookup, claim, and search path to union two sources.

`data_source` is the **origin** of the canonical row, not its sole owner. A row can originate in AddisBiz and later receive etrade's TIN/legal name; `business_sources` records both. Existing manual rows are not wholesale-overwritten; field authority (§0.4) decides what etrade may update.

### 9.2 `business_licenses` (new)

One row per government licence. A TIN can have many.

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `business_id` | UUID FK → `businesses.id` | |
| `main_guid` | UUID UNIQUE | portal `MainGuid` |
| `license_number` | TEXT UNIQUE | portal `LicenceNumber` |
| `trade_name` | TEXT | |
| `status` | INT | portal `Status` |
| `status_description` | TEXT | |
| `capital` | NUMERIC(18,2) | |
| `region`, `zone`, `woreda`, `kebele`, `house_no` | TEXT | address parts |
| `mobile_phone`, `regular_phone` | VARCHAR(50) | |
| `renewed_from`, `renewed_to`, `cancellation_date` | DATE | `renewed_to` from ISO field |
| `activity_groups` | JSONB | `SubGroups[]` |
| `detail_fetched_at` | TIMESTAMPTZ | null when only the registration summary is known |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

Indexes: `business_id`, `license_number`, `renewed_to`.

A row is created from the registration summary even when the detail call has not succeeded yet; `detail_fetched_at` records whether the address/phone/status fields are populated. This lets a TIN be committed productively while licence detail is retried.

### 9.3 `business_source_records` (shared, new)

This is the shared provenance table defined in the AddisBiz design; etrade does **not** define its own. Etrade rows use `source='etrade'`, `kind IN ('registration','license')`, `external_key` = `RegNo` or `MainGuid`/`LicenceNumber`, and a populated `tin`.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `source` | TEXT NOT NULL | `etrade` |
| `kind` | TEXT NOT NULL | `registration`, `license` |
| `external_key` | TEXT NOT NULL | `RegNo` or `MainGuid`/`LicenceNumber` |
| `tin` | CHAR(10) NULL | indexed for cross-source lookup |
| `business_id` | UUID NULL FK → `businesses.id` | set by the publisher |
| `source_url` | TEXT NOT NULL | |
| `payload` | JSONB NOT NULL | photos stripped |
| `payload_hash` | TEXT NOT NULL | SHA-256 of canonicalized payload |
| `publish_status` | TEXT NOT NULL | shared enum |
| `first_seen_at`, `last_seen_at` | TIMESTAMPTZ | |
| `applied_at`, `indexed_at` | TIMESTAMPTZ | |

Unique `(source, kind, external_key)`; index `(source, tin)`. Keep the latest payload; no history in v1. The shared publisher writes the canonical business, identity/provenance, and the registration source record. The etrade store writes licence and manager rows, and licence-level source records (`kind='license'`), after `Publish` returns the business ID.

### 9.4 `etrade_tin_probes` (source-local, new)

The answer to "have we tried this TIN, and what happened?" This is etrade state, not shared identity state.

| Column | Type | Notes |
|---|---|---|
| `tin` | CHAR(10) PK | check `^[0-9]{10}$` |
| `status` | TEXT | `fetched`, `partial`, `absent`, `failed`, `skipped` |
| `attempts` | INT | |
| `last_http_status` | INT | |
| `last_error` | TEXT | |
| `first_attempt_at`, `last_attempt_at` | TIMESTAMPTZ | |
| `next_attempt_at` | TIMESTAMPTZ | when this TIN may be tried again |
| `fetched_at` | TIMESTAMPTZ | last successful commit |
| `quality_flags` | JSONB | |

One timestamp, `next_attempt_at`, drives both freshness and retries; there is no separate `recheck_after`/`next_retry_at` pair to get out of sync.

Rules:

- `fetched` → `next_attempt_at = now + RECHECK_FETCHED_DAYS`.
- `partial` → `next_attempt_at = now + 6h` (retry missing licence details).
- `absent` → `next_attempt_at = now + RECHECK_ABSENT_DAYS`.
- `failed` → `next_attempt_at` from backoff; after the final attempt, `now + 6h`.
- `skipped` → `next_attempt_at = now + 30 days` (e.g. unparseable date or empty legal name).
- The crawler never re-probes a TIN whose `next_attempt_at` is in the future.
- Every committed outcome advances the range cursor, so a permanently failing TIN cannot stall the sweep.
- `revalidate` enqueues any TIN whose `next_attempt_at <= now`, whatever its status.

### 9.5 `etrade_crawl_ranges` (source-local, new)

The persisted work plan and cursor.

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `name` | TEXT | e.g. `survey-0000-9999` |
| `start_tin`, `end_tin` | BIGINT | inclusive |
| `last_tin` | BIGINT | next candidate; survives restarts |
| `priority` | INT | lower runs first |
| `status` | TEXT | `queued`, `active`, `done`, `paused` |
| `consecutive_absent` | INT | for the stop rule |
| `probe_count`, `hit_count` | BIGINT | reporting |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

### 9.6 `etrade_tin_fetch_jobs` (source-local, new)

Priority work from the API.

| Column | Type | Notes |
|---|---|---|
| `tin` | CHAR(10) PK | one job per TIN |
| `priority` | INT | default 100 |
| `status` | TEXT | `queued`, `running`, `done`, `failed` |
| `requested_at`, `started_at`, `finished_at` | TIMESTAMPTZ | |
| `attempts` | INT | |
| `last_error` | TEXT | |

The worker claims the oldest queued job before touching `etrade_crawl_ranges`.

### 9.7 Shared `crawl_usage`, source-local `etrade_crawl_state` and `etrade_survey_samples` (new)

- `crawl_usage(day DATE, source TEXT, http_requests BIGINT, details JSONB, updated_at TIMESTAMPTZ)` — shared daily budget, primary key `(day, source)`. Etrade writes `source='etrade'` and `details = {"tin_lookups":N,"license_lookups":M}`; AddisBiz writes its own row.
- `etrade_crawl_state(id SMALLINT PK DEFAULT 1, mode TEXT, last_seen TIMESTAMPTZ, current_tin CHAR(10), note TEXT)` — heartbeat for the status endpoint.
- `etrade_survey_samples(block_start BIGINT, tin CHAR(10), http_status INT, hit BOOL, sampled_at TIMESTAMPTZ)` — survey evidence.

### 9.8 `business_managers` (new)

Public manager/owner names from the registration and licence payloads.

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `business_id` | UUID FK | |
| `position` | TEXT | e.g. "Manager" |
| `name` | TEXT | Amharic `ManagerName` |
| `name_en` | TEXT | `ManagerNameEng` |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

No photo. No manager phone in this table in v1; the public business phone lives on `businesses`/`business_licenses`. The raw payload keeps whatever the portal published.

### 9.9 `legal_conditions` (new)

Small lookup table used to map `LegalCondtion` codes.

| Column | Type | Notes |
|---|---|---|
| `code` | TEXT PK | portal `LegalCondtion` |
| `business_type` | TEXT | one of the `business_type` values |
| `description` | TEXT | |
| `updated_at` | TIMESTAMPTZ | |

Seeded with `1 → sole_proprietorship` (observed for an individual/sole trader). The survey attempts `GET /api/LegalStatus`; if it is unavailable, unknown codes map to `other` and are flagged for review. The mapper never guesses silently.

### 9.10 Not adding

No MongoDB. Postgres JSONB covers the raw payload, and keeping one store preserves joins, transactions, and the existing claim/search paths.

### 9.11 Claim state, capacity, and physical layout

Claim state is a relationship, not a stored category and not a partition key.

| Concept | Lives in | Changes when |
|---|---|---|
| Government record | `businesses`, `business_licenses`, `business_managers` | crawler refresh |
| Provenance | `business_sources`, `business_field_provenance`, `business_source_records` | every link/apply |
| Origin | `businesses.data_source` (`manual`/`addisbiz`/`etrade`) | set at creation, never changed by a later source |
| Ownership | `memberships` (`role='owner'`) | claim approved |
| Claim request | `membership_claims` | claim workflow |
| Public profile | `profiles` | owner edits / publishes |

- **Unclaimed:** a `businesses` row with no owner membership.
- **Claimed:** an owner membership exists.
- **Published:** `profiles.publish_status = 'published'`.
- The `businesses` row never moves when a claim is approved; the claim writes one `memberships` row.
- Derive the state in queries/views. Do not add a mutable `is_claimed` column that can drift from `memberships`.

```sql
-- unclaimed registry records
SELECT b.*
FROM businesses b
WHERE b.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM memberships m
    WHERE m.business_id = b.id AND m.role = 'owner'
  );
```

Add `idx_memberships_business_role ON memberships(business_id, role)` so the `EXISTS` stays cheap.

**Capacity.** At 1M businesses, 2M licences, and 2M managers, the core tables are under ~2 GB; the raw payload table is the only large one (~5 GB per million records and the main autovacuum/TOAST consumer). That is a small Postgres database. TIN lookup stays a 3–4 page B-tree read. The claimed set is a tiny hot subset and stays cached; the cold scraped rows do not evict it.

**Partitioning policy:**

- Do not partition `businesses` by claim state. A claim would move a row between partitions, every query would need to union partitions, and the unique TIN index would be harder to enforce.
- Partition only on stable keys, and only after measurement:
  - `business_source_records` by `fetched_at` month (append-only, largest table), with old partitions archived.
  - `tin_probes` by TIN prefix if it grows past ~100M rows. (Table is `etrade_tin_probes`.)
  - `businesses` by `HASH(id)` only if it grows past ~50M rows.
- Revalidate claimed businesses less often (`CLAIMED_RECHECK_DAYS`, default 30) to avoid rewriting hot rows.

**Search visibility:**

- TIN lookup returns every registry record, claimed or not, with `claim_state`.
- Name search follows the shared design: all sources are indexed and labeled by `data_source`/`sources`. Hiding registry-only rows from search is deferred until `claim_state` is part of the shared index; the API still computes `claim_state` for TIN detail responses.

---

## 10. Portal client

Package: `server/internal/ingest/sources/etrade`. The HTTP transport is the shared `ingest/fetch` client configured with etrade's base URL, headers, TLS roots, and rate limit. The etrade package owns payload structs, the mapper, survey/ranges, and probes; it does not own the rate limiter or the publisher.

### 10.1 Requests

Base URL: `https://etrade.gov.et` (configurable).

Headers on every request:

```
accept: application/json, text/plain, */*
accept-language: en-GB,en-US;q=0.9
user-agent: HubelBot/1.0 (+<configured contact URL>)
x-clientid: hubel-crawler
referer: https://etrade.gov.et/business-license-checker
```

`Lang=en` on both endpoints.

Flow for one TIN:

1. `GET /api/Registration/GetRegistrationInfoByTin/{tin}/en`
2. If `200`: store the registration payload; for each `Businesses[].LicenceNumber`, `GET /api/BusinessMain/GetBusinessByLicenseNo?LicenseNo=…&Tin=…&Lang=en`.
3. If `204`: mark `absent`.
4. If `417`: back off without marking the TIN absent.
5. If `5xx`, timeout, or invalid JSON: retry per policy, then mark `failed`.
6. On success, map to one `ingest.Record` and call `deps.Publish`; the publisher upserts source records, resolves identity, and applies field authority. After the transaction commits, the worker indexes the canonical business through `ingest.Indexer`. Etrade never writes `businesses` directly.

### 10.2 Rate limiting

- One in-flight request per process (`ETRADE_MAX_CONCURRENCY=1`).
- Minimum interval between request starts: `ETRADE_MIN_INTERVAL=1s`.
- A per-source Postgres advisory lock prevents two etrade crawler processes from running at once. AddisBiz has its own lock. The API never calls the portal, so it does not need a lock.

### 10.3 Backoff and circuit breaker

| Condition | Action |
|---|---|
| `417` | wait `max(30s, Retry-After)`; exponential ×2 up to 30 min |
| 5 consecutive `417`s | pause 6 h, set heartbeat note `paused_waf`, log warn |
| `5xx` / timeout | retry 3× (30 s, 2 min, 10 min), then `failed` with `next_attempt_at = now + 6h` |
| malformed `200` | treat as transient, retry, then `failed` |
| `>50%` errors in a 100-request window | pause 1 h and alert |
| TLS verification failure | pause, do not bypass automatically |

### 10.4 TLS

- Load system roots plus `ETRADE_CA_FILE` (default `deploy/certs/gsgccr3evtlsca2025.crt`).
- `ETRADE_INSECURE_SKIP_VERIFY` exists for local debugging only, defaults `false`, and is logged loudly when enabled.
- Add a small `scripts/fetch-etrade-intermediate.sh` that re-downloads the AIA certificate when the chain rotates.

### 10.5 Response mapping

Mapping produces one `ingest.Record`; the shared publisher decides which canonical fields it may set.

- Trim names.
- `Record.Name` = `BusinessName`; `Extras["registered_name_am"]` = `BusinessNameAmh`.
- `Extras["trade_name"]` = primary licence `TradeName`.
- `Record.Address` = non-empty parts of `HouseNo, Kebele, Woreda, Zone, Region` joined with `, `.
- `Record.Phones`: `mobile` from `AddressInfo.MobilePhone`, `office` from `RegularPhone`; store as returned, normalize for matching only. `contact_email` is never set (the portal does not return one).
- `Extras["registration_date"]` = parsed `RegDate` with layout `1/2/2006` (English mode). If parsing fails, do not promote the business; keep the source record and mark `skipped` with an error.
- `Extras["operational_status"]` (business-level aggregation):
  - any licence has `Status == 1` and `CancellationDate == null` → `active`
  - all licences have `CancellationDate != null` → `closed`
  - other licences exist but none active → `inactive`
  - no licences at all → `unknown`
- `Extras["business_type"]`:
  - map `LegalCondtion` through `legal_conditions`
  - unknown code → `other`, with `quality_flags.unknown_legal_condition = true`
- `Extras["paid_up_capital"]` = registration `PaidUpCapital`.
- `Extras["managers"]`: from `AssociateShortInfos` (position, both name fields); never the `Photo`.
- `quality_flags`:
  - `suspicious_name` when the name looks like keyboard/test data (all-consonant short tokens)
  - `missing_address`, `missing_phone`, `no_licenses`
- Primary licence for `Record.Address` and the primary phone: the active licence with the latest `renewed_to`; otherwise the latest licence.
- If no address part is present, the record carries an empty address. It never
  invents `Ethiopia`, so `missing_address` stays true and a real manual address
  is not replaced by a country-only value.
- Phone + name without a domain or TIN lands in the shared review band
  (0.70–0.90): the publisher keeps a separate row and queues a pending match
  candidate. Exact TIN links; the shared spec wins over any plan wording that
  implies otherwise.
- Strip every `Photo` field recursively before persistence.
- Store `PaidUpCapital` in `Extras`; store licence `Capital` as licence capital. The publisher writes the canonical row and `business_licenses` is written by the etrade store after `Publish` returns the business ID.

---

## 11. Survey phase

Command: `crawler survey --source etrade [--seed]`.

Purpose: choose where to spend requests instead of guessing.

1. Probe 100 consecutive TINs at each anchor:
   `0, 1k, 10k, 100k, 1M, 2M, 5M, 10M, 20M, 50M, 100M, 200M, 500M, 1B, 2B, 5B, 9B`.
   That is ~1,700 requests (~30 minutes at 1 req/s).
2. Find the boundary between the last dense anchor and the first sparse one with a short binary search (~20 anchors × 30 samples).
3. Write every sample to `etrade_survey_samples`.
4. Print a report: start, hit rate, and recommended range width.
5. With `--seed`, insert `etrade_crawl_ranges` rows for blocks with a hit rate at or above `SURVEY_MIN_HIT_RATE` (default 0.20), capped at `SURVEY_MAX_RANGE_WIDTH` (default 1,000,000), ordered by estimated yield.

The survey is resumable and counts against the same daily budget. It is a one-off operational step, not part of the steady-state loop. The operator reviews the report before starting the sweep.

**Why ranges are capped:** the stop rule is only safe if a range is bounded. A 1M-wide range with 10k consecutive misses ends quickly in a sparse stretch and resumes cleanly later.

---

## 12. Crawl worker

Command: `crawler run --source etrade`.

Loop:

1. Acquire the **etrade** Postgres advisory lock; exit if another etrade worker holds it. AddisBiz's lock is separate.
2. Write heartbeat (`etrade_crawl_state`).
3. Check `CRAWLER_ENABLED`; if false, idle with a heartbeat.
4. Claim an `etrade_tin_fetch_jobs` row (priority work) if any.
5. Otherwise pick the active/queued `etrade_crawl_ranges` row by priority.
6. For the next `last_tin`:
   - If `etrade_tin_probes.next_attempt_at > now`, advance the cursor and continue.
   - Else call the portal (registration + licences) through the shared fetcher.
   - Map the payloads to one `ingest.Record` and hand it to `deps.Publish`. The shared publisher upserts `business_source_records`, resolves identity, applies field authority, and writes licences/managers.
   - On a licence detail failure, keep the registration record with `detail_fetched_at = null`, mark the TIN `partial`, and set `next_attempt_at = now + 6h`.
   - In one transaction: update `business_licenses`, `business_managers`, `business_source_records`, `etrade_tin_probes`, `etrade_crawl_ranges.last_tin`, `crawl_usage`, and `etrade_crawl_state.current_tin`. The publisher owns the `businesses` write.
   - Advance `etrade_crawl_ranges.last_tin` for every committed outcome, including `failed` and `skipped`, so a single bad TIN cannot stall a range.
   - After commit, the worker indexes the returned business through `ingest.Indexer`; failure is logged and retried by `reindex`.
7. Stop rule: if `consecutive_absent >= ETRADE_STOP_AFTER_ABSENT` (default 10,000), mark the range `done` and move on.
8. Budget: count **portal HTTP requests**, not TINs. Background work stops starting new TINs at `ETRADE_DAILY_REQUEST_BUDGET` (default 30,000, an etrade override of the shared `CRAWLER_DAILY_REQUEST_BUDGET` of 100,000, stored as `crawl_usage(day, 'etrade')`). Priority jobs may use up to `ETRADE_PRIORITY_RESERVE` (default 4,000) *beyond* that cap; the hard daily total is 34,000.
9. On `SIGINT`/`SIGTERM`: finish the current request, persist the cursor, release the lock, exit.

**State machine:** every attempted TIN ends in exactly one of `fetched`, `partial`, `absent`, `failed`, or `skipped`, and every one of those advances the cursor and sets `next_attempt_at`. `failed` and `skipped` are retried only when due (via the background loop or `revalidate`), never in a tight loop. A public lookup of a `skipped` TIN returns `422` with `meta.next_attempt_at`; it does not enqueue a job that will be skipped again.

**Idempotency:** a crash between the portal call and the transaction can re-fetch one TIN. The upserts are idempotent, so this is acceptable at-least-once behaviour.

**No re-probing:** the cursor advances only after a success/absent result is committed. The probe table is the authority for freshness and retries.

### 12.1 Revalidation

Command: `crawler revalidate --source etrade` (or a nightly step in `run`).

- Enqueue TINs whose `next_attempt_at <= now` into `etrade_tin_fetch_jobs` with low priority.
- Re-fetch on the next cycle. A changed payload goes through the shared publisher, which updates the canonical business, provenance, and `source_synced_at`.

### 12.2 Conflict rules

- Cross-source rules are the field matrix in §0.4. There is no row-level "never overwrite manual" rule.
- Etrade rank 20 wins legal fields (TIN, legal name, registration date, licence status, address) over `manual` (30) and `addisbiz` (40).
- Owner-verified fields (rank 10) are never changed automatically; the publisher records a suggestion in `business_conflicts`.
- Contact fields keep every source's number in `business_phones`; only the primary is chosen by rank then recency.
- User-editable profile fields live in `profiles` and are untouched.
- If a licence disappears from the portal, mark it `cancellation_date` if provided; otherwise leave it and let `renewed_to` age it out. Do not delete rows.

---

## 13. API changes

### 13.1 Enriched TIN lookup

`GET /api/v1/businesses/tin/{tin}` (public, unchanged path).

On a cache hit:

```json
{
  "data": {
    "id": "…",
    "tin": "0036747459",
    "registered_name": "ASSEFA DEMISSE WELDEMARIAM",
    "registered_name_am": "አሰፋ ደምሴ ወልደማርያም",
    "trade_name": "ASSEFA DEMISSE WELDEMARIAM",
    "business_type": "sole_proprietorship",
    "operational_status": "active",
    "registration_date": "2020-04-15T00:00:00Z",
    "address": "1440, 01, Bole, Addis Ababa, Addis Ababa",
    "contact_phone": "0913566550",
    "contact_email": null,
    "paid_up_capital": 80000,
    "managers": [
      {"position": "Manager", "name": "አሰፋ ደምሴ", "name_en": "ASSEFA DEMISSE"}
    ],
    "data_source": "etrade",
    "sources": ["etrade"],
    "claim_state": "unclaimed",
    "source_synced_at": "2026-11-25T12:00:00Z",
    "source_reg_no": "AA/BO/01/1/0003563/2012",
    "licenses": [
      {
        "license_number": "AACATB/14/673/43371532/2018",
        "trade_name": "ASSEFA DEMISSE WELDEMARIAM",
        "status": 1,
        "status_description": "Is active",
        "region": "Addis Ababa",
        "zone": "Addis Ababa",
        "woreda": "Bole",
        "kebele": "01",
        "house_no": "1440",
        "mobile_phone": "0913566550",
        "renewed_to": "2026-07-07",
        "activity_groups": [{"code": 71113, "description": "(71113) …"}]
      }
    ]
  },
  "meta": {"cache": "hit", "source": "etrade", "synced_at": "2026-11-25T12:00:00Z"}
}
```

- `licenses` is always included; the external app needs the full record.
- `data_source` is the **origin** of the canonical row. `sources` lists every contributor (for example `["addisbiz","etrade"]` after a match). A TIN lookup returns the merged record.
- Existing fields keep their names and types; this is additive.
- Raw payload retrieval is admin-only: `GET /api/v1/admin/registry/tin/{tin}/source`.

On a miss:

- If `etrade_tin_probes.status='absent'` and `next_attempt_at > now` → `404` with `meta.cache="absent"` and `meta.next_attempt_at`. No job is queued.
- Otherwise, enqueue an `etrade_tin_fetch_jobs` row (`priority=100`) unless the worker is unavailable, then choose the response mode.

**Default mode (no `?wait`): existing contract preserved.**

- Always `200` on a hit, `404` on a miss. No new status codes for existing callers.
- A miss that is not known-absent still queues the fetch, so the next request is usually a cache hit. The `404` carries `meta.cache="miss"` and `meta.fetch_queued=true`.
- If the worker is stale or disabled, the miss is not queued; `meta.fetch_queued=false`.
- `status='partial'` still returns `200` with `meta.cache="partial"` and `meta.missing_license_details=true`.

**Opt-in wait mode (`?wait=true`): for the app that wants the record now.**

- Wait up to `LOOKUP_WAIT` (default 3 s) for the worker to fill the cache, polling Postgres every 150 ms. This is not a portal call from the API.
- Then:
  - `200` if filled;
  - `202` with `{"status":"fetching","tin":"…","retry_after_seconds":2}` if still queued/running;
  - `422` with `meta.next_attempt_at` if `status IN ('failed','skipped')`;
  - `503` with `Retry-After` if the worker is unavailable or the last attempt failed transiently.

The wait costs one job row and a handful of reads. The external app can switch to `?wait=true` once it can handle `202`/`503`/`Retry-After`; after that, the default can be flipped.

### 13.2 Admin status

`GET /api/v1/admin/registry/status` (admin auth):

```json
{
  "worker": {"mode": "run", "last_seen": "…", "healthy": true, "note": ""},
  "today": {"tin_lookups": 1234, "budget": 10000, "http_requests": 2710},
  "totals": {"probed": 0, "fetched": 0, "absent": 0, "failed": 0},
  "ranges": [{"name": "…", "status": "active", "progress": 0.42, "hit_rate": 0.31}],
  "recent_errors": [{"tin": "…", "status": 417, "error": "…", "at": "…"}]
}
```

### 13.3 Search indexing

- After a successful commit, call the existing `BusinessSearcher.Index` for the business.
- On failure, log and insert into a `search_reindex_queue` (small table) or rely on `crawler reindex` that re-indexes `data_source='etrade'` rows. Prefer the explicit `reindex` command for v1; no extra table.
- Typesense schema changes: add `data_source` and `registered_name_am` if the collection schema uses explicit fields (check `search_typesense.go`). Recreate/reindex if needed.

### 13.4 Claim/onboarding

No change required: scraped rows are normal `businesses` rows, so `POST /businesses/:businessId/claim` works. Partial records may fail profile publish gating, which is correct: the owner must supply the missing profile fields.

---

## 14. Configuration

Add to `server/internal/config`:

| Variable | Default | Purpose |
|---|---|---|
| `CRAWLER_ENABLED` | `true` | kill switch, shared |
| `ETRADE_DAILY_REQUEST_BUDGET` | `30000` | etrade's per-UTC-day cap (shared default stays 100000), stored in `crawl_usage` |
| `CRAWLER_CONTACT_URL` | empty | shared UA contact |
| `ETRADE_BASE_URL` | `https://etrade.gov.et` | source |
| `ETRADE_USER_AGENT` | `HubelBot/1.0 (+https://hubel.example/bot)` | identity |
| `ETRADE_MIN_INTERVAL` | `1s` | politeness (source override) |
| `ETRADE_MAX_CONCURRENCY` | `1` | must stay 1 until proven |
| `ETRADE_TIMEOUT` | `30s` | request timeout |
| `ETRADE_CA_FILE` | `deploy/certs/gsgccr3evtlsca2025.crt` | extra root/intermediate |
| `ETRADE_INSECURE_SKIP_VERIFY` | `false` | debug only |
| `ETRADE_PRIORITY_RESERVE` | `4000` | on-demand requests allowed above the cap |
| `ETRADE_HEARTBEAT_TTL` | `2m` | worker liveness for the API |
| `ETRADE_STOP_AFTER_ABSENT` | `10000` | sparse-stop rule |
| `ETRADE_MAX_RANGE_WIDTH` | `1000000` | survey cap |
| `LOOKUP_WAIT` | `3s` | wait budget, only with `?wait=true` |
| `RECHECK_FETCHED_DAYS` | `90` | freshness |
| `RECHECK_ABSENT_DAYS` | `180` | freshness |
| `CLAIMED_RECHECK_DAYS` | `30` | refresh owned rows less often |

The budget is counted in HTTP requests because that is what the portal rate-limits on. 30,000 requests/day is roughly 10,000 TINs with licence calls (~300k TINs/month at 1 req/s). It is deliberately conservative; raise it to 150,000 requests/day (~50k TINs) once the 417 rate stays near zero for a week.

---

## 15. Operations

- **Image:** the existing Dockerfile builds both `api` and `crawler` binaries. The crawler binary hosts every source.
- **Compose:** add a `crawler` service using the same image, command `["/crawler","run","--source","etrade"]`, no published ports, `restart: unless-stopped`, depends on Postgres. AddisBiz uses the same binary with `--source addisbiz`.
- **Migrations:** goose runs with a Postgres lock; both API and crawler may call `RunMigrations` safely, but the deploy should run them once and the crawler should fail fast if the schema is missing.
- **Advisory lock:** per source, e.g. `pg_try_advisory_lock(hashtext('crawler:etrade'))`, held on a dedicated connection. AddisBiz uses `crawler:addisbiz`.
- **Kill switch:** set `CRAWLER_ENABLED=false`, or `docker compose stop crawler`. The cache keeps serving.
- **Monitoring:** admin status endpoint, heartbeat age, 417 rate, daily budget usage, per-range hit rate, failed-job count.
- **Backups:** source payloads and probes are in Postgres; normal database backups cover them.
- **Retention:** source payloads are the largest table. Keep latest per `(source, kind, external_key)`. If storage grows, add a 1-year archival policy for `business_source_records` only.

---

## 16. Testing

### Unit

- Header builder and `Lang=en` URL construction.
- Photo stripping (recursive).
- Address assembly (all parts, some parts, none).
- Phone selection (mobile, regular, manager, none).
- `RegDate` parsing (`1/2/2026`, `12/31/2025`, invalid).
- Status mapping (`Status=1`, cancelled, unknown).
- `LegalCondtion` mapping with unknown fallback.
- 204 / 417 / 500 / timeout / malformed JSON state transitions.
- Backoff schedule and circuit-breaker threshold with a fake clock.

### Integration (testcontainers Postgres, already a dependency)

- Migrations apply cleanly from an empty database.
- Upsert idempotency: the same TIN twice produces one business, N licences, and one probe row.
- Cursor persistence across a simulated restart.
- Budget accounting across a restart and across a day boundary.
- Advisory lock prevents a second worker for the same source, not for another source.
- A `data_source='manual'` row keeps manual contact data but accepts etrade's TIN/legal name/licence status per the field matrix; an owner-verified field is never overwritten.
- An etrade record links to a seeded AddisBiz row by phone/name and both sources appear in `sources`.
- API miss enqueues a job and returns `404` by default; the second lookup is a `200` hit.
- API miss with `?wait=true` returns `200` when the worker fills it in time, `202` when it does not, and `503` when the worker is stale.

### Fixtures

- 3–5 real portal responses under `server/internal/ingest/sources/etrade/testdata/`, with photos stripped.
- A golden JSON test for the mapper and the shared `Record`.
- A `httptest` fake that serves 200/204/417/500 sequences.

### Manual / staging

- Run `survey` against the live portal and review the report.
- Crawl a tiny range (e.g., `0000000000–0000000999`) and inspect data completeness.
- Kill the worker mid-range, restart, confirm it resumes at the next TIN.
- Block the portal (bad base URL), confirm the API still serves the cache and returns 202/503 cleanly.

---

## 17. Rollout

1. **Client + mapper + fixtures** (no DB writes): prove the data mapping.
2. **Migrations + repositories + probe/cursor logic**: integration tests.
3. **Survey command + report**: choose ranges.
4. **Worker `run`** with budget, backoff, lock, heartbeat.
5. **API enrichment + cache-through queue**.
6. **Typesense indexing + admin status**.
7. **Deploy** the crawler service; start with 1,000 TINs/day for a week, review 417/data quality, then raise to the configured budget.
8. **Revalidation** and `reindex` commands.

Each step is shippable; the API can gain the `licenses` field before the worker has bulk data.

---

## 18. Risks and mitigations

| Risk | Mitigation |
|---|---|
| Portal ToS / Computer Crime Proclamation notice | public read endpoints only; identified `HubelBot` UA; 1 req/s; daily budget; kill switch; seek written permission/data-sharing if possible |
| WAF `417` or IP block | single in-flight request, exponential backoff, circuit breaker, pause + alert; never rotate proxies |
| Portal schema changes | raw payload retained, mapper isolated, fixtures + contract tests, versioned parser |
| TLS chain changes | bundled intermediate + AIA refresh script; fail closed with an alert |
| Portal disappears or restricts access | cache keeps serving; coverage is bounded; export source payloads regularly |
| Storage growth | strip photos, keep latest payload, 1-year archive policy for source records |
| Bad records (test/garbage) | `quality_flags`, no silent deletion; directory can filter |
| Partial records break claims | empty address/phone allowed; profile gating tells the owner what to add |
| Two workers | per-source Postgres advisory lock |
| Duplicate/repeat work | `etrade_tin_probes` + persisted `last_tin` + recheck timestamps |
| API latency on cold TIN | default miss returns `404` immediately and queues; `?wait=true` is bounded by 3 s; never call the portal from the API |
| Overwriting curated data | field authority + provenance; owner rank 10 never overwritten; conflicts recorded |
| Wrong cross-source merge | auto-link only on strong signals; middle band queues review; merges keep a redirect |

---

## 19. Decisions made in this design (review these)

1. **One Postgres, no MongoDB.** JSONB + joins + transactions; no second store.
2. **Etrade is a `Source` in the shared crawler**, not a standalone binary. AddisBiz and etrade share fetch, publisher, identity, provenance, and budgets.
3. **`Lang=en` everywhere.** Gregorian dates and English addresses; no Ethiopian-calendar converter. Amharic legal name still stored.
4. **Fetch licence detail per licence.** This is where address/phone/status live; it doubles request count but is required.
5. **Queue-based cache-through**, not a direct portal call from the API. One writer and one rate limiter. Waiting is opt-in via `?wait=true`; the default response contract stays 200/404.
6. **Default budget 30,000 etrade requests/day**, plus a 4,000-request on-demand reserve. Stored in shared `crawl_usage(day, 'etrade')`.
7. **Stop rule: 10,000 consecutive `204`s** ends a range. Ranges capped at 1M wide.
8. **Survey with 100-sample anchors** at 17 magnitudes, then a boundary search. ~2,000 requests.
9. **Strip manager photos**, keep manager names/titles and the public business phone.
10. **Bundle the missing GlobalSign intermediate**; TLS verification stays on by default.
11. **`crawler` is one binary with `--source`**; etrade exposes `survey`, `run`, `status`, `retry`, `revalidate`, `reindex`.
12. **Cache-through is opt-in.** A cold miss returns `404` and queues the fetch in the background; `?wait=true` waits up to 3 s and may return `202`/`422`/`503`. Known-absent TINs return `404` immediately.
13. **Every outcome advances the cursor**; `next_attempt_at` is the single freshness/retry clock; `partial` commits successful licences and retries missing detail.
14. **Zero-licence TINs are `unknown`**, not falsely `active` or `inactive`.
15. **Managers are stored without photos or phone numbers**; the business phone is the public contact.
16. **`LegalCondtion` maps through a small seeded table**; unknown codes become `other` and are flagged.
17. **Claim state is derived from `memberships`/`profiles`**, never stored as a mutable flag and never used as a partition key.
18. **One Postgres, partitioned only on stable keys** (source records by month) and only when size demands it.
19. **Unclaimed records stay searchable and labeled by `data_source`/`sources`**; hiding them is deferred until `claim_state` is part of the shared index.
20. **Cross-source conflicts use field authority**, not row ownership. Etrade rank 20 wins legal fields; owner rank 10 always wins; directory rank 40 fills what others do not.
21. **Etrade source state is `etrade_*`**, so `tin_probes`, ranges, jobs, and survey samples cannot collide with another source.

---

## 20. Left to the builder

- Exact SQL and sqlc query shape for the shared and etrade-specific tables.
- Whether to use sqlc for the crawler or hand-written pgx (sqlc is preferred for consistency).
- Survey anchor list tuning after the first live report.
- Typesense collection schema details for the new fields (`sources`, `data_source`, nullable `tin`).
- Docker/systemd specifics for the target deployment; the compose service is `--source etrade`, with a sibling addisbiz service or manual run.
- Whether the external app needs authenticated read access (today the endpoint is public).
- Whether to expose Amharic trade names/addresses in v1 (currently English only, Amharic legal name stored).
- When to flip the default from 200/404 to wait mode after the external app adopts `?wait=true`.
- Matching thresholds and review behaviour against the first 500 etrade/AddisBiz pairs.
- How the etrade mapper distinguishes `TradeName` vs legal name when both exist, and which one becomes `trade_name` after a merge.

---

## Appendix A — reproduction commands

```bash
# registration (English → Gregorian dates)
curl -sk 'https://etrade.gov.et/api/Registration/GetRegistrationInfoByTin/0036747459/en' \
  -H 'accept: application/json' \
  -H 'user-agent: HubelBot/1.0' \
  -H 'x-clientid: hubel-crawler'

# licence detail (address, phone, status)
curl -sk -G 'https://etrade.gov.et/api/BusinessMain/GetBusinessByLicenseNo' \
  --data-urlencode 'LicenseNo=AACATB/14/673/43371532/2018' \
  --data-urlencode 'Tin=0036747459' \
  --data-urlencode 'Lang=en' \
  -H 'accept: application/json' \
  -H 'user-agent: HubelBot/1.0' \
  -H 'x-clientid: hubel-crawler'
```

Observed on 2026-11-25:

- `Lang=en` registration `RegDate` = `4/15/2020`; `Lang=am` = `7/8/2012`.
- Licence `AddressInfo` = `{Region: Addis Ababa, Zone: Addis Ababa, Woreda: Bole, Kebele: 01, HouseNo: 1440, MobilePhone: 0913566550}`.
- Licence `RenewedTo` = `2026-07-07T00:00:00`.
- 82 KB response with photos; ~2 KB after stripping.
- 5 concurrent requests → `417`; sequential did not.
- Missing intermediate: `http://secure.globalsign.com/cacert/gsgccr3evtlsca2025.crt`.
