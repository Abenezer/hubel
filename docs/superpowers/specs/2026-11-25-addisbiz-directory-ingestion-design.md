# Design: AddisBiz Directory Ingestion (adapter-based crawler)

**Date:** 2026-11-25
**Status:** Approved for implementation (2026-11-25)
**Feature area:** Business acquisition, new `crawler` binary
**Approach chosen:** A — one Go crawler binary with a shared fetch/publish spine and a per-site adapter.

---

## 1. Intent

Hubel should be able to seed its business registry with the businesses already listed on AddisBiz, a public Ethiopian business directory, so the directory has real companies to discover, search, and claim.

A separate long-running `crawler` binary walks `addisbiz.com`, extracts one structured record per listing, stores the raw extraction for provenance, and publishes a first-class `businesses` row. It runs on one machine, can stop and resume, and is polite enough to run unattended.

The site-specific knowledge lives in an adapter. The fetch policy, work queue, retries, persistence, deduplication, and search indexing live in a shared spine that the next directory adapter can reuse without changes.

**Who this is for:** people discovering businesses on Hubel, businesses claiming their profile, and the onboarding flow that needs a local business row before a claim can exist.

---

## 2. Why

- AddisBiz is a large, public, already-structured directory of Ethiopian businesses: roughly 50k–80k listings across 20 sectors and 738 subcategories (measurements in §6).
- Hubel's registry is currently empty of directory data. Without a seed, discovery and claim both depend on businesses finding Hubel first.
- Writing a fully generic multi-site crawler is not worth it yet. A per-site adapter with a shared spine gets the data now and makes the second site cheap.
- The source carries useful identity signals — name, one or more phone numbers, city/country, industry category, sometimes a website — but no TIN, street address, or registration date. Hubel must store what exists and be honest about what does not.

---

## 3. Goals

1. Run a separate `crawler` binary with its own lifecycle, sharing Hubel's Postgres.
2. Keep a clean adapter boundary: `PageSource` adapters are pure `URL + HTML → work items + record` functions, and any `Source` reaches the network/database only through `Deps`.
3. Crawl the whole AddisBiz directory once, resumably, at a polite fixed rate.
4. Persist raw extractions plus a content hash, so reruns are idempotent and every published field is traceable.
5. Publish records into `businesses` with `data_source = 'addisbiz'`, flagged as unverified, and immediately searchable.
6. Store multiple phones by kind (mobile/office/fax) and the source category labels.
7. Never overwrite manual or claimed business data; source updates apply only to source-owned fields.
8. Make a rerun safe: same source listing updates the same business, unchanged payloads cause no write or reindex.
9. Leave the existing claim and profile flows working unchanged.
10. Provide `status`, `resume`, `retry`, and `reindex` operations so an unattended run can be monitored and repaired.

---

## 4. Non-goals

- A generic crawler configuration language, plugin system, or runtime-loaded adapters. A second site means a new Go adapter package and one registry entry.
- Scheduling. Reruns are manual in v1.
- Deletion tracking. A listing that disappears from AddisBiz is not removed or closed in Hubel in v1.
- Cross-source identity matching (AddisBiz row ↔ etrade TIN record ↔ manual row). Source records stay separate until a human claim or future matching feature links them.
- Building a category taxonomy or browse UI. Source labels are stored; mapping them to a Hubel taxonomy is a separate product decision.
- Street-level geocoding, reviews, opening hours, or images.
- Evading bot protection, rotating proxies, or using authenticated endpoints.
- Scraping any part of AddisBiz other than public directory pages.

---

## 5. Anti-goals

- Letting a day-long crawl share a process or lifecycle with the API.
- Inventing a TIN, registration date, or street address to satisfy `NOT NULL` columns.
- Silently overwriting a claimed business's name or phone with directory data.
- Re-fetching and re-writing all 80k records on every restart.
- Treating a truncated listing-card phone (`+25111433...`) as a real number.
- Dropping a malformed listing without a trace. Every attempted URL gets a terminal status and an error, and a parse failure keeps enough evidence to fix the adapter.
- Making the adapter talk to Postgres or HTTP. That coupling is what makes the next site expensive.

---

## 6. What we measured (2026-11-25)

| Property | Finding |
|---|---|
| Platform | WordPress + a business-directory plugin. |
| REST API | `/wp-json/wp/v2/types` exposes `post`, `page`, `project`, etc. The directory post type is **not** exposed. HTML parsing is required. |
| Listing URL | `https://addisbiz.com/business-directory/{sector}/{subcategory}?page=N`. `?page=1` is implicit; `/page/2` returns 404. |
| Detail URL | `https://addisbiz.com/business-directory/{numeric-id}-{slug}`. The numeric ID is stable (`22378`). |
| Directory size | 20 sectors, 738 subcategories. |
| Pagination | 45 cards per page maximum. Hotels = 22 pages. |
| Sample of 80 subcategories | median 1 page, mean 2.44 pages, max 19 pages; mean 28.5 listing cards per page. |
| Estimated listings | **~50k–80k** (≈50k using mean cards, ≈81k using 45 cards × mean pages). |
| Detail data | schema.org `LocalBusiness` JSON-LD: `name`, `telephone`, `faxNumber`, `address.addressLocality`, `address.addressRegion`, `address.addressCountry`. Visible labels add `Mobile`, `Telephone`, `Fax`; breadcrumbs add sector → category; some pages have a `Website` link. |
| Missing data | no TIN, no registration date, no street address, rarely an email. Many listings have no phone at all. |
| Data dirt | the Hotels category contains restaurants and tour operators; duplicate names appear with different IDs (e.g. "ABAY MINCH LODGE" variants); names are uppercase and sometimes have irregular spacing. |
| robots.txt | `User-agent: *` → `Allow: /`, `Content-Signal: search=yes, ai-train=no, use=reference`. `ClaudeBot`, `GPTBot`, `anthropic-ai`, and other AI-training crawlers are disallowed by name. |
| Crawl cost | one detail request per listing; 1,800-ish list pages. At 1 request/second, **14–24 hours** for a full pass on one machine. |

This is a one-machine, one-day crawl, not a distributed job. Sampling and the first live runs are reproducible with the commands in Appendix A.

---

## 7. Approaches considered

### A. Adapter-based crawler inside this repo (chosen)

A `server/cmd/crawler` binary, a shared `server/internal/ingest` package (fetch policy, publisher, identity, queue, store), and one `addisbiz` PageSource containing seeds, URL rules, and HTML extraction. Etrade is the second `Source`.

- **Pros:** one language and module, existing pgx/goose/sqlc/zerolog stack, one Postgres, provenance and idempotency in one place, a new site is one package plus a registry line, fully testable adapters from HTML fixtures.
- **Cons:** more structure up front than a script; adapter interface must be right enough to survive the second site.

### B. Standalone script → JSONL → importer

Write a Python/Node scraper, dump JSONL, import it.

- **Pros:** fastest first selector, runs anywhere.
- **Cons:** two stacks, a second record shape, dedupe/retry/provenance pushed into the importer, no shared resume state. The adapter separation the user asked for becomes a file boundary. The second site forces a rewrite of the importer anyway.

### C. Worker inside the API process

- **Pros:** one binary.
- **Cons:** a 20-hour crawl competes with request serving; a deploy restarts the crawl; contradicts the existing decision that the API never depends on a crawl. Rejected.

**Chosen: A.** B is a tempting spike, but its output would not be reusable and its import step would duplicate the pipeline we already need. C fails the operational boundary.

---

## 8. Architecture

Three layers, shared by every source:

```
                 ┌────────────────────────────────────────────────────┐
                 │ cmd/crawler  (source registry + command grammar)    │
                 └───────────────┬──────────────────┬─────────────────┘
                                 │                  │
                 ┌───────────────▼──────┐   ┌───────▼────────────────┐
                 │ pagecrawl driver     │   │ etrade source          │
                 │ (generic queue)      │   │ survey → ranges → TINs │
                 │  └─ addisbiz         │   │ 1 + N requests / TIN   │
                 │     PageSource       │   │ Source                 │
                 └───────────┬──────────┘   └───────────┬────────────┘
                             │                          │
                             └────────────┬─────────────┘
                                          ▼
                 ┌────────────────────────────────────────────────────┐
                 │ shared ingestion core                             │
                 │  Fetcher: rate, robots, retry, budget, TLS, locks │
                 │  Publisher: source records → match → authority    │
                 │  Store: runs, work, usage, provenance, conflicts  │
                 └───────────────┬───────────────────┬────────────────┘
                                 │                   │
                                 ▼                   ▼
                            PostgreSQL          Typesense
```

- The API never calls a source. It only reads Postgres and Typesense.
- The crawler is the only outbound client. It owns rate limits, robots policy, retries, budgets, advisory locks, and cursors.
- One Postgres. No staging database.
- Every source publishes through the same `Publisher`. No source writes `businesses` directly.

### 8.1 Package layout

```
server/
  cmd/crawler/main.go              # command grammar + source registry
  internal/ingest/
    source.go                      # Source, Deps, WorkItem, Result, Record
    fetch/                         # shared HTTP policy, robots, limiter, retry, budget
    publish/                       # source records, matching, field authority, conflicts, merge
    identity/                      # normalization, blocking, scoring, review
    pagecrawl/                     # reusable queue driver for directory sites
    store/                         # shared pgx queries and transactions
    sources/addisbiz/              # PageSource: seeds, list/detail parsing
    sources/etrade/                # Source: survey, ranges, TIN fetch/mapping
```

`cmd/crawler` is the only package that imports concrete sources:

```go
var sources = map[string]ingest.Source{
    "addisbiz": pagecrawl.New(addisbiz.New()),
    "etrade":   etrade.New(),
}
```

### 8.2 Two adapter levels

A **Source** is anything the crawler can run. It owns how work is discovered, because a page directory and a TIN-space registry are not the same shape.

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

type Publisher interface {
    Publish(ctx context.Context, tx pgx.Tx, rec *Record) (PublishResult, error)
}

type PublishResult struct {
    BusinessID uuid.UUID
    Created    bool // new canonical business
    Linked     bool // attached to an existing business
    Conflicts  int  // disagreements recorded
}
```

A **PageSource** is the narrower interface for directory sites. The shared `pagecrawl` driver turns it into a resumable queue.

```go
type PageSource interface {
    Name() string
    Seeds() []WorkItem
    Parse(item WorkItem, body []byte) (Result, error)
}

type WorkItem struct {
    Kind     string // source-defined: index, detail for addisbiz
    URL      string
    Key      string // stable identity within the source; numeric listing ID for details
    Depth    int
    Priority int
}

type Result struct {
    Next   []WorkItem
    Record *Record // nil for list pages
}

type Record struct {
    SourceKey string
    Kind      string // listing, registration, ...
    SourceURL string
    TIN       string // optional; empty for directory sources
    Name      string
    Phones    []Phone
    Website   string
    Address   Address
    Sector    string // source label, e.g. "Hospitality"
    Category  string // source label, e.g. "Hotels"
    Extras    map[string]any // licences, managers, source-specific detail
    Flags     []string
    Raw       map[string]any // normalized extraction kept as provenance
}

type Phone struct {
    Kind   string // mobile | office | fax | other
    Number string // as published
}
```

Rules:

- **PageSource is pure.** No I/O. Input is a URL plus body; output is next work items and an optional record. The page driver owns fetch, retry, and persistence.
- **Source may orchestrate**, but only through `Deps`. It never creates an `http.Client`, a pgx pool, or a transaction. Etrade needs this because one TIN costs `1 + N` requests.
- Return absolute URLs; resolve relative links against the item URL.
- Be idempotent: same body → same work items and record.
- Use `Key` for identity, not the URL slug; slugs change, IDs do not.
- Return a parse error only when the payload cannot be understood. A structurally valid record with missing optional fields is valid and flagged.
- List pages may return zero next items; that ends the branch.

### 8.3 Page work lifecycle

```
queued ──▶ running ──▶ done
                    ├── failed   (retryable; attempts exhausted)
                    └── skipped  (permanent: 404, robots-disallowed, out of scope)
```

- `done` means the page was fetched and parsed. For a detail page it also means a source record was committed, even if publishing was skipped.
- `failed` items are retried with backoff up to `CRAWLER_MAX_ATTEMPTS`; the run continues past them.
- `skipped` items are not retried. `crawler retry --source addisbiz --run <id>` resets `failed` items only.
- Every next item is inserted with `ON CONFLICT (run_id, kind, external_key) DO NOTHING`, so duplicate links and pagination loops are harmless.
- `Depth` is capped by `CRAWLER_MAX_DEPTH` (default 6). AddisBiz needs root → sector → subcategory → page → detail = 5.

### 8.4 Etrade as source #2

Etrade does not use `pagecrawl`; it implements `Source` directly:

1. `survey` samples TIN blocks and writes `etrade_crawl_ranges` (source-specific state).
2. `run` walks a range cursor; each TIN becomes a unit of work in `etrade_tin_probes`.
3. For a TIN it calls registration, then each licence, through `deps.Fetch`.
4. It maps the payloads into one `ingest.Record` (TIN, legal name, trade name, address, phones, status, licences, managers) and hands it to `deps.Publish`.
5. It keeps its own probe/range/cursor tables; it does not use `crawl_work`.

The publisher is identical for both sources, so a TIN record can link to an AddisBiz record, and vice versa. The etrade spec and plan are revised to this shape; see §20.

---

## 9. Data model

All migrations are additive except the `businesses` relaxations below. SQL lives in `server/internal/database/migrations/`; the builder writes the final goose migration and sqlc queries.

### 9.1 `businesses` (existing, altered)

AddisBiz has no TIN, registration date, legal form, street address, or official status. The row must be storable without inventing them.

| Change | Why |
|---|---|
| `tin` drop `NOT NULL`; unique index becomes `WHERE tin IS NOT NULL AND deleted_at IS NULL` | Directory rows have no TIN; a fake TIN would corrupt identity. |
| `registration_date` drop `NOT NULL` | Not published by AddisBiz. |
| `address` default `''` | City/country string may still be empty. |
| Drop `chk_contact_method` | Many listings have no phone at all. |
| Drop and recreate `chk_business_type` with `'other'` added | Directory listings have no legal form. |
| Drop and recreate `chk_operational_status` with `'unknown'` added | Being listed is not evidence of current operation. |
| `contact_phone` → `VARCHAR(50)` | International numbers with separators. |
| Add `website TEXT` | Present on some listings. |
| Add `data_source TEXT NOT NULL DEFAULT 'manual'` with `CHECK (data_source IN ('manual','addisbiz','etrade'))` | **Origin** of the canonical row, not its sole owner. Contributors are tracked in `business_sources`. |
| Add `source_synced_at TIMESTAMPTZ` | Last successful source refresh. |
| Add `quality_flags JSONB NOT NULL DEFAULT '{}'` | Machine-readable gaps, e.g. `{"missing_phone":true}`. |
| Add `merged_into UUID NULL FK → businesses.id` | Redirect for merged duplicates; see §9.10. |
| Add index on `(data_source)` and `(merged_into)` | Reindex, reporting, and redirect lookup. |

`registered_name` and `trade_name` are widened to 512 characters in the same migration, matching the etrade design's expectation.

**Name semantics across sources.** `registered_name` is the legal name when one exists (etrade), otherwise the best available display name (AddisBiz). `trade_name` is the trading/display name (AddisBiz, or etrade's `TradeName`). When etrade links to a directory row, etrade's legal name replaces `registered_name`; the directory name is retained in `trade_name` and in the source record. This is a field-level authority decision, not an overwrite of the whole row.

**Go model ripples** (builder must handle all of them):

- `business.Business.TIN` → `*string`; `RegistrationDate` → `*time.Time`.
- `BusinessSearchResult.TIN` → `*string`.
- API responses serialize `tin: null` and `registration_date: null`. This is a contract change; document it in the OpenAPI spec.
- Handlers that log `Str("tin", biz.TIN)` must guard nil.
- Create/CSV validation stays strict: those paths still require a TIN, legal form, date, and at least one contact method.
- `GetByTIN` is unchanged and simply never returns directory-only rows.
- Typesense `tin` becomes `optional: true`.

### 9.2 `source_registry` (new)

Trust ranks and source metadata are data, not code.

| Column | Type | Notes |
|---|---|---|
| `source` | TEXT PK | `owner`, `etrade`, `manual`, `addisbiz` |
| `display_name` | TEXT NOT NULL | |
| `kind` | TEXT NOT NULL | `claim`, `api`, `manual`, `page` |
| `trust_rank` | INT NOT NULL | lower wins |
| `enabled` | BOOLEAN NOT NULL DEFAULT true | adapter kill switch |
| `notes` | TEXT | |
| `updated_at` | TIMESTAMPTZ | |

Seed rows:

| Source | Rank | Meaning |
|---|---|---|
| `owner` | 10 | Claimed and owner-confirmed; overrides all sources. |
| `etrade` | 20 | Government registry. |
| `manual` | 30 | Hubel admin or pre-existing manual row. |
| `addisbiz` | 40 | Public directory. |
| `unknown` | 50 | Imports of unknown origin. |

The crawler reads the row at startup and fails if its source is missing or disabled. Ops can change a rank without a deploy; the change applies on the next publish.

### 9.3 `business_sources` (new)

One canonical business can be fed by many sources. `businesses.data_source` stays the origin; this table is the full contributor set and the audit trail for links.

| Column | Type | Notes |
|---|---|---|
| `business_id` | UUID FK → `businesses.id` ON DELETE CASCADE | |
| `source` | TEXT FK → `source_registry.source` | |
| `trust_rank_at_link` | INT NOT NULL | snapshot; lets you see why a value won |
| `link_method` | TEXT NOT NULL | `tin`, `phone`, `domain`, `name`, `claim`, `manual` |
| `confidence` | NUMERIC(4,3) | match score; null for exact/claim links |
| `first_linked_at`, `last_synced_at` | TIMESTAMPTZ | |
| `status` | TEXT NOT NULL | `active`, `rejected`, `merged` |

`PRIMARY KEY (business_id, source)`; index `(source, last_synced_at)`.

### 9.4 `business_phones` (new)

A listing can carry a mobile, an office line, and a fax. Flattening them into one column loses data and makes source refresh destructive.

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `business_id` | UUID FK → `businesses.id` ON DELETE CASCADE | |
| `source` | TEXT NOT NULL DEFAULT `'manual'` | `addisbiz`, `etrade`, or `manual` |
| `kind` | TEXT CHECK (`mobile`,`office`,`fax`,`other`) | |
| `number` | TEXT NOT NULL | as published |
| `normalized` | TEXT | E.164 where derivable (`+251...`), otherwise cleaned original |
| `is_primary` | BOOLEAN NOT NULL DEFAULT false | |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

Constraints:

- `UNIQUE (business_id, source, kind, normalized)` — one number per kind per source.
- `CREATE UNIQUE INDEX ... ON business_phones(business_id) WHERE is_primary` — at most one primary.
- Index `(business_id)`.

Source refresh deletes and reinserts only rows where `source = 'addisbiz'`. Phones added manually or by a claimed owner are untouched. `businesses.contact_phone` mirrors the primary phone for existing UI and search paths; it is derived, never the only copy.

### 9.5 `business_categories` (new)

Source category labels, kept separate from any future Hubel taxonomy.

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `business_id` | UUID FK → `businesses.id` ON DELETE CASCADE | |
| `source` | TEXT NOT NULL | |
| `sector_slug`, `category_slug` | TEXT NOT NULL | from the URL path |
| `sector_label`, `category_label` | TEXT NOT NULL | from breadcrumbs |
| `created_at` | TIMESTAMPTZ | |

`UNIQUE (business_id, source, category_slug)`. Source refresh replaces only rows for that source. No taxonomy mapping in v1.

### 9.6 `business_source_records` (new, generic provenance)

One row per extracted source object, for every source. It is the identity anchor: `(source, kind, external_key)` maps a source object to exactly one canonical business. The etrade design's separate `(tin, kind, external_key)` version is replaced by this table with `source='etrade'`.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `source` | TEXT NOT NULL FK → `source_registry.source` | `addisbiz`, `etrade` |
| `kind` | TEXT NOT NULL | `listing` for AddisBiz, `registration`/`license` for etrade |
| `external_key` | TEXT NOT NULL | AddisBiz numeric ID; etrade `RegNo`/`MainGuid` |
| `tin` | CHAR(10) NULL | populated for etrade; indexed for cross-source lookup |
| `business_id` | UUID NULL FK → `businesses.id` | null until linked/published |
| `source_url` | TEXT NOT NULL | |
| `payload` | JSONB NOT NULL | normalized `Record`, not full HTML |
| `payload_hash` | TEXT NOT NULL | SHA-256 of canonical JSON |
| `publish_status` | TEXT NOT NULL | `pending`, `linked`, `applied`, `updated`, `skipped_claimed`, `skipped_manual`, `skipped_deleted`, `invalid` |
| `conflict_note` | TEXT | why an update was skipped |
| `first_seen_at`, `last_seen_at` | TIMESTAMPTZ | |
| `applied_at` | TIMESTAMPTZ | last publish attempt |
| `indexed_at` | TIMESTAMPTZ | last successful Typesense upsert |

`UNIQUE (source, kind, external_key)`; indexes on `(business_id)`, `(source, tin)`, and `(source, indexed_at)`.

Storing the normalized extraction plus a hash, rather than the full HTML, keeps the table around 150–200 MB for 80k directory records plus the etrade payloads. Raw HTML on parse failure is capped at 32 KB and stored in `crawl_work.last_error` only for debugging.

### 9.7 `business_match_candidates` (new)

Every non-trivial identity decision, stored so it can be reviewed, reversed, or re-scored later.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `left_source`, `left_key` | TEXT | one source object |
| `right_source`, `right_key` | TEXT NULL | null when the candidate is an existing manual row |
| `business_id` | UUID NULL FK → `businesses.id` | the candidate target, once it exists |
| `score` | NUMERIC(4,3) NOT NULL | 0–1 |
| `features` | JSONB NOT NULL | phone/name/domain/address contributions |
| `status` | TEXT NOT NULL | `pending`, `auto_linked`, `confirmed`, `rejected` |
| `reviewed_by`, `reviewed_at` | TEXT, TIMESTAMPTZ | |
| `created_at`, `updated_at` | TIMESTAMPTZ | |

Index `(status, score DESC)` for the review queue; `UNIQUE (left_source, left_key, right_source, right_key)` with null handling via a coalesced key.

### 9.8 `business_field_provenance` (new)

Which source set the current value of a canonical field.

| Column | Type | Notes |
|---|---|---|
| `business_id` | UUID FK → `businesses.id` ON DELETE CASCADE | |
| `field` | TEXT NOT NULL | `registered_name`, `trade_name`, `address`, `website`, `operational_status`, `contact_phone`, ... |
| `source` | TEXT NOT NULL FK → `source_registry.source` | |
| `source_record_id` | BIGINT NULL FK → `business_source_records.id` | |
| `value_hash` | TEXT NOT NULL | hash of the chosen value |
| `chosen_at` | TIMESTAMPTZ NOT NULL | |

`PRIMARY KEY (business_id, field)`. Never store the value itself here; the source record and `businesses` row hold it. `value_hash` detects drift without duplicating data.

### 9.9 `business_conflicts` (new)

When two sources disagree on the same field, keep both values and the rule that resolved them.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `business_id` | UUID FK → `businesses.id` ON DELETE CASCADE | |
| `field` | TEXT NOT NULL | |
| `candidate_value` | JSONB | the losing value |
| `candidate_source` | TEXT NOT NULL | |
| `candidate_record_id` | BIGINT NULL | |
| `chosen_value` | JSONB | the winning value |
| `chosen_source` | TEXT NOT NULL | |
| `rule` | TEXT | e.g. `trust_rank`, `owner_override`, `recency_tiebreak` |
| `status` | TEXT NOT NULL | `open`, `accepted`, `dismissed` |
| `created_at`, `resolved_at` | TIMESTAMPTZ | |

Index `(business_id, field, status)` and partial index on `status='open'` for review.

### 9.10 `business_merges` (new)

Merging two canonical rows must leave a redirect; otherwise old URLs, claims, and source records break.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `from_business_id` | UUID NOT NULL | loser; its `merged_into` points at the survivor |
| `into_business_id` | UUID NOT NULL | survivor |
| `reason` | TEXT NOT NULL | `review_confirmed`, `owner_claim`, `admin` |
| `match_candidate_id` | BIGINT NULL | provenance of the decision |
| `merged_by` | TEXT | |
| `merged_at` | TIMESTAMPTZ NOT NULL | |

Merge procedure (one transaction): repoint `business_source_records`, `business_sources`, phones, categories, provenance, licences, and managers to the survivor; move claims/memberships only when the survivor has none; set `from.merged_into`; set source records on the loser to `status='merged'`; write the audit row. API reads of the loser return the survivor (301/200 with canonical ID). Never delete the loser row.

### 9.11 `crawl_runs` (new)

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `source` | TEXT NOT NULL | |
| `status` | TEXT | `running`, `paused`, `completed`, `failed`, `cancelled` |
| `started_at`, `finished_at`, `last_heartbeat_at` | TIMESTAMPTZ | |
| `index_pages_done`, `detail_pages_done` | BIGINT | |
| `records_new`, `records_updated`, `records_skipped`, `records_invalid` | BIGINT | |
| `http_requests`, `http_errors` | BIGINT | |
| `config` | JSONB | rate, limits, user agent |

One incomplete run per source is allowed. Starting a new run while one is incomplete requires `--new` or `--resume`.

### 9.12 `crawl_work` (new)

The persisted queue and cursor. Every page ever attempted has a row.

| Column | Type | Notes |
|---|---|---|
| `id` | BIGSERIAL PK | |
| `run_id` | UUID FK → `crawl_runs.id` ON DELETE CASCADE | |
| `source` | TEXT NOT NULL | |
| `kind` | TEXT | `index` or `detail` |
| `url` | TEXT NOT NULL | |
| `external_key` | TEXT NOT NULL | URL key for index pages, numeric ID for details |
| `depth` | INT NOT NULL | |
| `priority` | INT NOT NULL DEFAULT 100 | lower first |
| `status` | TEXT | `queued`, `running`, `done`, `failed`, `skipped` |
| `attempts` | INT NOT NULL DEFAULT 0 | |
| `last_http_status` | INT | |
| `last_error` | TEXT | |
| `next_attempt_at` | TIMESTAMPTZ NOT NULL DEFAULT `now()` | retry clock; NULL is never stored |
| `started_at`, `finished_at` | TIMESTAMPTZ | `started_at` doubles as the claim lease clock |

`UNIQUE (run_id, kind, external_key)`; index `(run_id, status, next_attempt_at, priority, id)`.

Claim query uses `FOR UPDATE SKIP LOCKED` and sets `status='running'`, `started_at=now()` in the same transaction, so a second process cannot take the same item even if the advisory lock is bypassed.

**Crash recovery.** A `SIGKILL`, OOM, or reboot leaves the claimed row `running`. On every `run`/`--resume` startup, before the loop, the engine resets `running` items whose `started_at` is older than `CRAWLER_LEASE_TIMEOUT` (default 15 minutes) back to `queued` with `next_attempt_at=now()`. A live item cannot be stolen because the worker updates its heartbeat and the lease is longer than any single request plus commit. This also guarantees the completion condition cannot hang on an orphaned `running` row.

### 9.13 `crawl_usage` (new)

Day-scoped request accounting. A 14–24 hour crawl crosses UTC midnight, so a per-run counter alone cannot enforce a daily budget.

| Column | Type | Notes |
|---|---|---|
| `day` | DATE | UTC calendar day |
| `source` | TEXT | |
| `http_requests` | BIGINT NOT NULL DEFAULT 0 | every attempt, including retries |
| `details` | JSONB NOT NULL DEFAULT `'{}'` | source-specific counters, e.g. `{"tin_lookups":10,"license_lookups":22}` |
| `updated_at` | TIMESTAMPTZ | |

`PRIMARY KEY (day, source)`. The engine increments this table in the same transaction as the work-item update and checks it before starting a request. The budget is per UTC day, shared across a resumed run. This table is deliberately generic so the etrade design can use it with `source='etrade'`.

### 9.14 Not adding

- No second database, no MongoDB, no Redis. Postgres holds the queue; Typesense is a derived index.
- No `is_claimed` flag. Claim state stays derived from `memberships` as in the existing design.
- No `business_licenses`-style table. AddisBiz has no licences; phones and categories have their own small tables.
- No HTML blob archive in v1. Payload + hash is enough for reproducibility; fixtures cover parser regressions.
- **No source-specific identity tables.** Etrade's `tin_probes`, `crawl_ranges`, and survey samples are source state; they live in the etrade package as `etrade_*` tables. Identity, provenance, matching, and merges are shared.
- **No name-only auto-merge.** A name is a matching signal, never an identifier.

---

## 10. Engine

### 10.1 Run loop

1. Parse flags and load config.
2. Acquire a Postgres advisory lock keyed by source (`pg_try_advisory_lock`); exit if another crawler holds it.
3. Resolve the source from the registry. For AddisBiz, `pagecrawl.New(addisbiz.New())`.
4. Create a run (or load `--resume`), reclaim stale `running` items per the lease rule in §9.12, then insert `pageSource.Seeds()` idempotently.
5. Loop:
   1. Claim the next `queued` item whose `next_attempt_at <= now()`, ordered by priority then id.
   2. If none, and the run has no `running` items, mark the run `completed` and stop.
   3. Check the kill switch and request budget; pause cleanly if either trips.
   4. Fetch the URL through the shared client.
   5. On HTTP success, call `pageSource.Parse`.
   6. In one transaction: mark the work item terminal, insert `Next` items, upsert the source record, and publish when there is a `Record`.
   7. After commit, index the business in Typesense (best effort) and update run counters.
   8. Write a heartbeat every 30 seconds and on every 100 items.
6. On `SIGINT`/`SIGTERM`: finish the current item, mark the run `paused`, release the lock, exit 0.
7. A fatal condition (bad config, migration mismatch, robots disallow for our UA) exits 1 without marking the run completed.

Etrade does not use this loop. Its `Source.Run` implements survey/range/TIN iteration and calls the same `Fetch` and `Publish`.

### 10.2 Fetch policy

| Concern | Rule |
|---|---|
| User agent | `HubelBot/1.0 (+<CRAWLER_CONTACT_URL>)` on every request. Never impersonate Chrome. |
| Robots | Fetch and cache `https://addisbiz.com/robots.txt` at startup. If our UA is disallowed for a path, skip it. If the whole site becomes disallowed for our UA, stop the run and alert. |
| Rate | One in-flight request per process; minimum start interval `1s` (`CRAWLER_MIN_INTERVAL`). No jitter needed at this rate. |
| Concurrency | `1` by default. `CRAWLER_MAX_CONCURRENCY` exists but may only be raised after a clean full run; AddisBiz sits behind Cloudflare. |
| Timeout | 30 s per request, 60 s total including body read. |
| Retryable | 429, 5xx, timeout, connection reset, malformed gzip. Backoff 1 min, 10 min, 1 h; max 3 attempts. |
| Permanent | 404/410 → `skipped`; 401/403 → pause the run (likely a block, not a missing page); 3xx to an off-site host → `skipped`. |
| Circuit breaker | 5 consecutive 403/429 responses, or >50% errors in the last 50 requests → pause the run for 1 hour, set a heartbeat note, log at warn. |
| Compression | Accept gzip; the site returns compressed HTML. |
| Content type | Require `text/html` for pages we parse. A JSON or challenge page is a parse failure, not a record. |
| Budget | `CRAWLER_DAILY_REQUEST_BUDGET` default 100,000 per UTC calendar day, tracked in `crawl_usage`. Count every HTTP attempt, including retries. A resumed run continues the same day's count rather than resetting it. |

Robots permits `*` but disallows AI-training crawlers by name. Hubel's use is directory search/reference, consistent with `search=yes`; identify honestly as `HubelBot` and do not send an AI-crawler UA.

### 10.3 Parsing and normalization

Adapter (PageSource) responsibilities, in order:

1. **Classify the URL.** Root/sector/subcategory/pagination are `index`; a `/{digits}-{slug}` path is `detail`.
2. **Index pages:** extract sector links from the directory root; subcategory links from a sector; listing links and pagination links from a subcategory. Enqueue only links that match the expected path shape, resolve them absolute, and derive keys.
3. **Detail pages:** prefer the `LocalBusiness` JSON-LD block; fill gaps from visible labels and breadcrumbs.
4. **Normalize** names (trim, collapse internal whitespace, preserve case) and phones (strip separators; `00251`/`251`/`0` prefixes → `+251` where the remainder is a valid Ethiopian number; keep the original string as `number`).
5. **Never parse card phones.** Listing cards truncate them (`+25111433...`).

Required record fields: `SourceKey`, `SourceURL`, `Name`. Everything else is optional and produces a flag when missing. A record with an empty name is `invalid`: keep the source record, do not publish, count it, and continue.

### 10.4 Publishing pipeline (shared by every source)

Publishing is the only place that writes `businesses`. Both AddisBiz and etrade call it.

1. **Canonicalize.** Build the `Record` JSON, compute `payload_hash`.
2. **Upsert the source record** by `(source, kind, external_key)`; set `first_seen_at` / `last_seen_at` and the `tin` column when present.
3. **Short-circuit.** If the hash is unchanged and the record is already linked/applied, update `last_seen_at`, mark the work item `done`, and write nothing else.
4. **Resolve identity.**
   - If `Record.TIN` is present, look for a business with that TIN or a source record with `(source='etrade', tin=...)`. An exact TIN match links immediately.
   - Otherwise generate candidates by blocking on normalized phone, website domain, and `pg_trgm` name similarity within the same city.
   - Score the candidates (§10.5).
   - `≥0.90` with a strong signal → link to the best candidate.
   - `0.70–0.90` → create a separate business and insert a `pending` match candidate for review.
   - Below `0.70` → create a new business.
   - Never auto-merge on name alone; never auto-link two government records.
5. **Create or link.**
   - No candidate: insert `businesses` with `data_source = source` and the initial mapping (§10.8); insert `business_sources`.
   - Linked: upsert `business_source_records.business_id`, upsert `business_sources`, and set `publish_status='linked'`.
6. **Apply fields by authority** (§10.6). For each field the source provides:
   - If the current provenance is `owner`, never change it; queue a suggestion in `business_conflicts` with `status='open'`.
   - If the source's rank is stronger than the current provenance rank, apply the value and update provenance.
   - If the source is weaker and the value differs, keep the current value and record the disagreement.
   - If ranks are equal and values differ, keep the current value and queue a review.
7. **Apply source-owned collections.** Upsert `business_phones` and `business_categories` rows for this source; never delete rows owned by another source. Recompute the primary phone across sources after the upsert.
8. **Soft-delete guard.** If `deleted_at` is not null, do not touch fields; set `publish_status='skipped_deleted'` and a note. Terminal for this source.
9. **Commit** the source record, business, phones, categories, provenance, conflicts, and `source_synced_at` / `applied_at` in one transaction.
10. **Index** the canonical business in Typesense after commit; failure never rolls back the database.

Everything for one source object happens in one transaction. A source never writes `businesses` directly.

**Validation split.** The publish path does not call `business.ValidateBusiness`. Those rules encode the manual/registry contract (TIN, legal form, registration date, contact method) and would reject every directory row. The publish path applies ingestion invariants instead: non-empty name, valid source key, at least one URL, normalized phones, at most one primary, and a resolvable source. API create and CSV import keep their existing strict validation unchanged.

### 10.5 Identity resolution

**Normalization.** Names: Unicode NFKC, casefold, collapse whitespace, strip punctuation, remove legal suffixes (`PLC`, `P.L.C.`, `Private Limited Company`, `Share Company`, `S.C.`, `ኃ/የተ/የግ/ማ`), and down-weight generic tokens (`hotel`, `trading`, `enterprise`) for matching only. Preserve the published casing for display. Phones: strip separators, normalize `00251`/`251`/`0` to `+251` where the remainder is valid; compare the last 9 digits. Domains: lowercase, strip `www.` and tracking query.

**Blocking.** Generate candidates from four keys, not a full scan:

- exact normalized phone (last 9)
- exact website domain
- `pg_trgm` similarity ≥0.45 on the normalized name, restricted to the same city
- exact TIN, when present

For 80k directory rows plus a bounded etrade sweep, this keeps comparisons in the tens per record. Use a GIN trigram index on a generated `normalized_name` column or an expression index.

**Scoring.**

| Signal | Contribution |
|---|---|
| TIN exact | hard match |
| TIN mismatch (both present, different) | hard reject |
| Phone exact | +0.45 (requires name similarity ≥0.60) |
| Website domain exact | +0.30 |
| Name similarity ≥0.85 | +0.25 |
| Name similarity 0.70–0.85 | +0.15 |
| Same city | +0.10 |
| Same source category | +0.05 |

Start with hand-tuned weights, store every scored pair in `business_match_candidates` with its feature breakdown, and calibrate on the first 500 real etrade pairs. The thresholds live in config (`MATCH_AUTO_LINK`, default `0.90`; `MATCH_REVIEW`, default `0.70`) so they can be tuned without a deploy.

**Review.** `pending` candidates are reviewed in an admin queue (side-by-side values, score, features). Confirming runs the merge procedure in §9.10; rejecting sets `status='rejected'` and prevents the pair from being re-proposed for 90 days. The review UI is out of scope for this feature; the table and CLI/database path are not.

**Owner claim is ground truth.** When a claim is approved and the owner supplies a TIN, that link is `link_method='claim'`, rank `owner`, and can merge their other listings. It is never overridden by a crawler.

### 10.6 Field authority

Every field has a source winner, chosen by provenance rank, with owner always first. The matrix is explicit because a single global rank is wrong for contact data:

| Field | Authority order (highest first) | Notes |
|---|---|---|
| `tin` | owner (verified) → etrade | Directory data never sets a TIN. |
| `registered_name` | etrade → owner → manual → addisbiz | Legal name when known. |
| `trade_name` | owner → addisbiz → etrade → manual | Display/trade name. |
| `registration_date`, `operational_status`, licence data | etrade → owner → manual | Directory listing is not evidence of operation. |
| `address` | owner → etrade → manual → addisbiz | Etrade address parts beat a city/country string. |
| `website` | owner → addisbiz → etrade → manual | Directory is often the only source. |
| `contact_phone` (primary) | owner → most recently observed → etrade → addisbiz | All numbers are kept in `business_phones`; this only picks the display number. |
| `business_type` | etrade → owner → manual → directory | Directory rows stay `other` unless a legal source says otherwise. |
| categories | all sources coexist | No conflict; no single winner. |

`business_field_provenance` stores the winner per field. A higher-ranked source applying a value writes a `business_conflicts` row when the old value differed. A lower-ranked source never silently replaces a higher-ranked value.

### 10.7 Conflicts and merges

- **Same field, clear winner:** apply the higher authority, write provenance, record the losing value in `business_conflicts` with `rule='trust_rank'`.
- **Same rank, different value:** keep the current value, queue `status='open'` for review.
- **Source self-refresh:** a source may be configured to replace a value whose
  provenance is itself (etrade enables this for mutable legal fields such as
  address and operational status). It writes provenance and no conflict;
  equal-rank review between *different* sources is unchanged.
- **Owner-verified field:** never change automatically; queue a suggestion the owner can accept.
- **Identity confidence in the middle band:** do not merge. Create a separate business and queue the candidate. Duplicate rows are visible but correctable; a wrong merge is much harder to undo.
- **Confirmed match:** run the merge transaction (§9.10), keep a redirect, and preserve both source records. The survivor keeps the best value per field, not the loser's row wholesale.

### 10.8 Initial publication mapping

| Business field | AddisBiz value |
|---|---|
| `id` | new UUID |
| `tin` | `NULL` |
| `registered_name` | `Name` (published name; not a legal-name claim) |
| `trade_name` | `Name` (display name; etrade legal name may later take `registered_name`) |
| `business_type` | `'other'` |
| `operational_status` | `'unknown'` |
| `registration_date` | `NULL` |
| `address` | `addressLocality`, `addressRegion`, `addressCountry`, deduplicated and joined with `, ` |
| `contact_phone` | primary phone: mobile, else office, else fax |
| `contact_email` | `NULL` |
| `website` | published website, if it is `http(s)` |
| `data_source` | `'addisbiz'` (origin) |
| `business_sources` | one row: `addisbiz`, rank 40, `link_method='manual'`/`name` |
| `quality_flags` | `{"unverified_directory":true,"missing_tin":true,...}` plus any missing-field flags |
| provenance | every applied field gets a `business_field_provenance` row pointing at the AddisBiz source record |

Phones: `Mobile` → `mobile`, `Telephone`/`Office` → `office`, `Fax` → `fax`. Deduplicate identical normalized numbers within a kind.

### 10.9 Idempotency and reruns

- The source record is the identity anchor: same AddisBiz ID → same business row, forever.
- Work items are unique per `(run, kind, key)`.
- An unchanged payload produces no business write, no phone/category replacement, and no reindex.
- A rerun creates a new `crawl_runs` row and new `crawl_work` rows. It re-fetches list pages and detail pages. That is acceptable at roughly one day per full pass; incremental/conditional fetching is deferred.
- If a detail page 404s on a rerun, the existing business and source record are left untouched; the work item is `skipped`. No deletion in v1.

### 10.10 Search indexing

- Reuse `business.TypesenseSearcher.Index`.
- Index after commit, per record. At ~80k records this is one local HTTP call per item and is comfortably within the run time.
- On failure: log, leave `business_source_records.indexed_at` unchanged, continue. `crawler reindex --source addisbiz` scans non-null `business_id` rows where `indexed_at IS NULL OR indexed_at < applied_at`, joined to `businesses` with `deleted_at IS NULL`.
- Typesense schema: make `tin` optional. `init-typesense` currently deletes and recreates the collection; in production, reindex after the schema change or use an alias swap. That choice is left to the builder.
- Unclaimed directory rows are searchable and labeled by `data_source`. Ranking policy beyond that is out of scope.

---

## 11. AddisBiz source (PageSource)

### 11.1 Discovery

```
https://addisbiz.com/business-directory/                    (seed: sectors)
  └── /business-directory/{sector}                          (subcategories)
        └── /business-directory/{sector}/{subcategory}      (page 1)
              └── ...?page=N                                (pagination)
                    └── /business-directory/{id}-{slug}     (detail)
```

- A sector page also lists businesses and featured listings. Only links matching `/business-directory/{sector}/{subcategory}` become subcategory items; deeper listing links are dropped at this depth.
- A subcategory page yields detail links matching `/business-directory/\d+-[a-z0-9-]+` plus pagination links matching `?page=\d+`. Ignore `?page=1` and links beyond the displayed max.
- Filter out non-directory paths: `/business-directory/`, `/register-your-business`, `/bannerclick/...`, and detail links already seen.
- The root also contains featured business detail links. They are valid details and will be picked up under their own category pages; enqueueing them from the root is harmless because of work dedupe. Keep the adapter simple: enqueue every valid detail link encountered.
- Keys: index key = path + query; detail key = the numeric prefix (`22378`).

### 11.2 Detail extraction

1. Parse the page with a DOM library.
2. Find `script[type="application/ld+json"]`; decode each block; accept the object whose `@type` matches `localBusiness` case-insensitively.
3. `name` from JSON-LD, falling back to the page heading.
4. Phones from JSON-LD `telephone`/`faxNumber`, plus visible labels `Mobile:`, `Telephone:`, `Office:`, `Fax:`. Deduplicate.
5. Address from JSON-LD `PostalAddress`.
6. Breadcrumb: last two non-root items → sector label + category label. Slugs come from the URL path and are authoritative for keys.
7. Website: an anchor whose text is `Website` or an external link in the contact block; accept only `http(s)`.
8. `Raw` map keeps the JSON-LD block, visible phone labels, breadcrumb names, and website href. This is the payload stored for provenance.

### 11.3 Known data dirt and handling

| Dirt | Handling |
|---|---|
| Restaurants/tour operators under Hotels | Publish under the source category as-is; no reclassification in v1. The source label is stored, so a later remap is possible. |
| Duplicate names with different IDs | Run the identity pipeline: exact phone/domain + name similarity auto-links; the middle band creates a separate row and queues a review candidate. Never silently merge. |
| Uppercase / irregular spacing | Trim and collapse whitespace; preserve the published casing. No title-casing. |
| No phone | Publish with `missing_phone`; `contact_phone` null. The row is still useful for discovery and claiming. |
| Missing JSON-LD | Fall back to visible labels; flag `jsonld_missing`; if no name can be found, mark invalid. |
| Truncated card phones | Never used. Only detail pages produce records. |
| Amharic / mixed-script names | Store as published. No transliteration. |

---

## 12. CLI and configuration

### 12.1 Commands

The binary has one grammar: a command, a source, and source-specific flags.

```bash
crawler run     --source addisbiz [--resume <run-id>] [--new] [--dry-run] [--max-details N] [--max-requests N]
crawler run     --source etrade  [--mode survey|sweep] [--resume] [--max-requests N]
crawler survey  --source etrade  [--seed] [--samples N]
crawler status  --source <name>  [--run <run-id>] [--json]
crawler retry   --source <name>  [--run <run-id>]
crawler reindex --source <name>
crawler revalidate --source etrade
```

- `run` starts a new run; if an incomplete run exists, it prints its ID and refuses unless `--resume` or `--new` is given.
- `--dry-run` fetches and parses, prints one JSON record per line, and writes nothing (no run, no work, no business).
- `--max-details` / `--max-requests` bound a smoke test.
- `status` prints run progress, counters, throughput, error breakdown, and ETA. It is safe to run while a crawl is active.
- `retry` resets `failed` work items to `queued` with `attempts=0`.
- `reindex` repairs Typesense from `business_source_records` for that source.
- `survey` and `revalidate` are etrade-specific commands exposed through the same grammar.

### 12.2 Configuration

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | required | Shared Hubel Postgres. |
| `TYPESENSE_URL`, `TYPESENSE_API_KEY` | required for indexing | Existing search. |
| `CRAWLER_CONTACT_URL` | required | Goes in the user agent; must be a real contact page. |
| `CRAWLER_MIN_INTERVAL` | `1s` | Politeness floor, per source. |
| `CRAWLER_MAX_CONCURRENCY` | `1` | Do not raise without evidence the site tolerates it. |
| `CRAWLER_HTTP_TIMEOUT` | `30s` | Per request. |
| `CRAWLER_MAX_ATTEMPTS` | `3` | Retry cap per work item. |
| `CRAWLER_LEASE_TIMEOUT` | `15m` | A `running` item older than this is reclaimed on resume. |
| `CRAWLER_MAX_DEPTH` | `6` | Page loop guard. |
| `CRAWLER_DAILY_REQUEST_BUDGET` | `100000` | Per UTC day **per source**, tracked in `crawl_usage`. |
| `CRAWLER_ENABLED` | `true` | Kill switch; when false, the run starts paused. |
| `CRAWLER_SEARCH_ENABLED` | `true` | Disable indexing for a data-only run. |
| `MATCH_AUTO_LINK` | `0.90` | Identity auto-link threshold. |
| `MATCH_REVIEW` | `0.70` | Below this, create a new business. Between this and auto-link, queue a review. |
| `MATCH_REJECT_MEMORY_DAYS` | `90` | Do not re-propose a rejected pair for this long. |

Source-specific etrade values (`ETRADE_BASE_URL`, `ETRADE_CA_FILE`, `ETRADE_MIN_INTERVAL`, etc.) are documented in the etrade spec and read by the etrade `Source` only.

Secrets stay in the environment. The crawler uses the same logger and config conventions as `cmd/api`.

---

## 13. API and model changes

| Area | Change |
|---|---|
| `business.Business` | `TIN *string`, `RegistrationDate *time.Time`, plus `Website *string`, `DataSource string`, `QualityFlags map[string]any`, `SourceSyncedAt *time.Time`. |
| `BusinessSearchResult` | `TIN *string`, `DataSource string`. |
| Create/CSV paths | Unchanged validation: TIN, type, date, and a contact method remain required for manual and CSV input. |
| `GET /businesses/{id}` and list | Persist and return `data_source` (origin), `sources` (contributing sources), `website`, and null `tin`/`registration_date`. Reads of a merged loser return the survivor. |
| `GET /businesses/tin/{tin}` | Unchanged; directory-only rows are not addressable by TIN. A TIN can belong to a business whose origin is `addisbiz` and whose legal fields came from etrade. |
| Typesense | `tin` optional; `data_source` optional (or facet for filtering); `sources` optional; reindex required. |
| OpenAPI | Document nullable `tin` and `registration_date`, `data_source`, `sources`, and the new fields. |
| Claim flow | No change. A directory row can be claimed by ID; after approval the owner rank stops source overwrites field by field. |
| Editing a claimed directory row | **Out of scope in v1.** `PUT /businesses/{id}` keeps manual validation and cannot accept a null TIN; profile endpoints remain `501` stubs. V1 mutations are crawler publish plus claim create/approve. |

The `data_source` field is the trust label the UI can surface ("Sourced from AddisBiz"). Showing it is a product choice, but the API must expose it.

---

## 14. Operations

### 14.1 First full run

1. Apply migrations; run the existing Typesense init (or alias migration).
2. Smoke test: `crawler run --source addisbiz --dry-run --max-details 20`. Inspect the JSON for names, phones, and categories.
3. Limited run into a dev database: `--max-details 200`. Verify search results, claim creation/approval, and API reads. Profile pages stay out of scope (stubs).
4. Full run in staging, unattended. Watch `crawler status` and logs for the first 30 minutes, then hourly.
5. Spot-check 100 random published records against the live pages.
6. Full production run. Keep the contact URL and `HubelBot` UA in place.

### 14.2 During a run

- `status` every few minutes shows percent complete, requests/second, error rate, and ETA.
- Pause: send `SIGINT`. Resume: `crawler run --source addisbiz --resume <run-id>`.
- If the run pauses on 403/429, do not lower the interval and retry immediately; wait at least an hour and check whether the site or Cloudflare changed.
- If parse errors spike, stop, add the failing URL/body as a fixture, fix the adapter, and resume. Do not bulk-skip pages.

### 14.3 After a run

- Compare `crawl_runs` counters with `business_source_records` counts.
- Run `crawler reindex --source addisbiz` if Typesense errors were logged.
- Keep the run row. It is the audit trail for what was fetched and when.
- Monthly rerun is manual. A rerun updates names/phones/websites and adds new listings; it does not remove missing ones.

### 14.4 Deployment

- Same repository and Docker image, second binary: `crawler` next to `api`. The builder adds the build target and (optionally) a compose service that is not started by default.
- One crawler process per source. The advisory lock enforces it.
- No cron in v1. An operator runs it; systemd or a one-off container is enough.

---

## 15. Testing

| Layer | Test |
|---|---|
| Adapter parsing | Table tests over saved fixtures: root, sector, subcategory page 1, last page, normal detail, detail without JSON-LD, detail with website, detail with no phone, malformed detail. Assert records and next items exactly. |
| Adapter normalization | Phone prefix cases (`+251`, `00251`, `0`, separators), whitespace collapse, address dedupe, website rejection. |
| Anchor extraction | A detail fixture with a truncated card phone must never yield a partial number. |
| Fetch client | Fake clock: minimum interval enforced; retry schedule; 404 permanent; 403 circuit breaker; robots disallow. |
| Engine | `httptest` server + testcontainers Postgres: seed → list → detail → publish; duplicate links deduped; restart resumes; a `running` item older than the lease is reclaimed; unchanged payload causes no write; daily budget stops at the cap and resumes the next UTC day. |
| Publishing | Idempotent rerun; manual row untouched; claimed row skipped with `skipped_claimed`; soft-deleted row skipped with `skipped_deleted` and never reindexed; nullable TIN; multiple phones; primary phone selection; source phone replacement leaves manual phone. |
| Identity | Exact TIN links; TIN mismatch hard-rejects; phone+domain+name auto-links; phone+name without a domain lands in the review band; name-only never auto-links; 0.70–0.90 creates a separate business and a `pending` candidate; owner-verified fields are never overwritten and produce a suggestion; two government records never auto-link. |
| Field authority | Etrade legal name replaces `registered_name` but keeps the directory `trade_name`; a weaker source does not replace a stronger value; a conflict row records both; equal-rank disagreement queues review. |
| Etrade contract | Fake etrade `Source` emits a record with TIN, legal name, trade name, address, phones, status, and licence data; the shared publisher links it to a seeded AddisBiz row and applies the matrix. This is the test that proves source #2 fits without changing the spine. |
| Merge | Confirmed merge moves source records, phones, categories, and provenance; leaves `merged_into`; API reads redirect; claims are not silently reassigned when both sides have one. |
| Migrations | Up/down on a clean database; existing rows survive; unique TIN index still rejects duplicate non-null TINs and allows many nulls. |
| Search | Index doc with nil TIN; reindex query picks stale/missing rows. |
| API | Business response with null TIN/date; `GET /businesses/tin/{tin}` still works; OpenAPI matches. |
| Live smoke (optional) | Build-tagged test that fetches three real URLs. Not in CI. |

All adapter tests run without network. The engine test uses a fake adapter so the suite does not depend on AddisBiz being up or unchanged.

---

## 16. Rollout

1. **Schema and model first.** Migration, nullable TIN/date, new phone/category/provenance/queue tables, API and Typesense changes, tests. This is safe to ship without the crawler; nothing publishes yet.
2. **Adapter and dry run.** Land the adapter with fixtures; run `--dry-run` against the live site and review 20 records.
3. **Limited publish.** 200 details into dev. Verify search results, claim, and profile pages.
4. **Staging full run.** Measure actual volume and error rate; confirm the 50k–80k estimate.
5. **Production full run.** After approval. No API deploy is required for the crawl itself.
6. **Monthly rerun** as an operational task, not a cron job.

The API contract change (nullable `tin`) ships in step 1, before any directory rows exist, so no client sees a surprise transition from string to null on an existing endpoint.

---

## 17. Risks and mitigations

| Risk | Mitigation |
|---|---|
| AddisBiz changes HTML | Fixture tests fail; adapter is one package; dry run before a full pass. |
| Cloudflare blocks the crawler | Honest UA, 1 req/s, circuit breaker pauses on 403/429, no evasion. |
| 80k rows of low-quality data pollute search | `data_source`, `operational_status='unknown'`, quality flags, and `registered_name` only. No fake verification signals. |
| Nullable TIN breaks API clients | Ship the contract change first, update OpenAPI, and keep `GetByTIN` behavior unchanged. |
| Claimed business overwritten | Field-level authority; owner rank 10; source records track `skipped_claimed` and `business_conflicts`. |
| Duplicate businesses from duplicate listings | High-confidence matches auto-link; middle-band matches create a separate row plus a review candidate; merges keep a redirect. Nothing is silently merged on name alone. |
| Crawler restarts lose progress | Work queue in Postgres; `--resume`; heartbeat; idempotent items. |
| Typesense drifts from Postgres | Best-effort indexing plus `reindex` from source records. |
| Site terms differ from robots.txt | We only read public pages, identify ourselves, and use the data for search/reference. If the operator objects, stop the run. |
| A day-long crawl competes with the API | Separate binary, separate process, shared Postgres only; 1 req/s outbound. |

---

## 18. Decisions made in this design (review these)

1. **The spine is multi-source from day one.** Shared fetcher, publisher, identity, provenance, conflicts, budgets, and source registry; AddisBiz is source #1 and etrade is source #2.
2. **Two adapter levels.** `Source` owns work discovery (pages vs TIN ranges); `PageSource` is the pure parser used by the generic page driver. Neither owns HTTP or the publisher.
3. **`tin` becomes nullable.** Directory rows must not carry a fake identity. Manual/CSV paths stay strict.
4. **Directory rows are published immediately and labeled.** `data_source='addisbiz'` is the origin; `operational_status='unknown'`, `business_type='other'`, `quality_flags` populated.
5. **Phone data gets its own table.** Mobile/office/fax are preserved per source; a source refresh touches only its own rows.
6. **Category labels are stored, not mapped.** No taxonomy or browse UI in v1.
7. **Field-level authority, not row-level ownership.** Trust ranks (owner 10, etrade 20, manual 30, addisbiz 40) plus an explicit field matrix; owner-verified fields never change automatically.
8. **Idempotent payloads.** Same hash → no business write, no phone/category replacement, no reindex.
9. **No deletion tracking.** Missing listings are not closed or removed in v1.
10. **Identity is linked, not guessed.** TIN/phone/domain can auto-link; name alone never does. Middle-band matches create a separate row and a review candidate. Confirmed merges keep a redirect.
11. **One request per second, one process per source.** Raised only after evidence; per-source advisory locks prevent duplicates.
12. **Full rerun is manual and re-fetches everything.** Incremental/ETag fetching is deferred.
13. **Typesense is best effort.** Database commit is the source of truth; `reindex` repairs.
14. **Raw HTML is not archived.** Normalized payload + hash; capped HTML only on failures for debugging.
15. **Crashes are recovered by lease.** `running` items older than `CRAWLER_LEASE_TIMEOUT` are requeued on the next start; `next_attempt_at` is never null.
16. **The request budget is per UTC day per source.** `crawl_usage(day, source)` is shared across resumes and between crawlers.
17. **Soft-deleted businesses are terminal for the source.** A rerun records `skipped_deleted` and never updates or reindexes them.
18. **Directory-row validation is separate.** Publishing does not call `ValidateBusiness`; manual create/CSV validation stays strict.
19. **Profile endpoints and directory-row editing are out of scope in v1.** Claim create/approve and read paths only.
20. **The etrade spec and plan are amended to this design.** They adopt the shared publisher, provenance, and CLI; their own probe/range tables stay source-specific.

---

## 19. Left to the builder

- Final goose migration SQL and sqlc query shapes; whether the crawler uses sqlc or hand-written pgx (sqlc preferred for consistency).
- Exact work-claim SQL, transaction boundaries, and counter-update strategy.
- HTML parser dependency choice (`goquery` suggested) and JSON-LD decoding edge cases.
- E.164 normalization details for Ethiopian numbers (mobile prefixes, landline area codes) and how to store an unparseable number.
- Pagination iteration: enqueue only `current+1` or all pages at once (both are correct because of work dedupe).
- `pg_trgm` indexing strategy for name blocking and the exact threshold calibration set.
- Review-queue surface: admin API now, UI later; how a reviewer confirms/rejects a candidate.
- Merge procedure edge cases: both sides have claims, profiles, or manual phones.
- Typesense schema/alias migration strategy and bulk index batch size.
- Docker build target and whether to add a non-default compose service.
- How to surface `data_source`/`sources` in the web UI and whether to add a "Sourced from AddisBiz" label.
- Whether to expose source categories in list filters before a taxonomy exists.

---

## 20. Decisions from review

Both open questions were answered on 2026-11-25:

1. **Relationship to etrade: option A.** This design is canonical for the shared spine. `business_source_records(source, kind, external_key)`, `crawl_usage(day, source)`, the source registry, identity, provenance, and the `--source` CLI are adopted now. The etrade spec and plan are amended to this design; etrade keeps only its own probe/range/survey tables and its portal client.
2. **Claimed directory rows: option A.** V1 is claim + read only. Editing a claimed directory row, including setting a first TIN, is the next onboarding feature, not part of this crawl.

The etrade documents are updated in place:
- `docs/superpowers/specs/2026-11-25-etrade-tin-ingestion-design.md`
- `docs/superpowers/plans/2026-11-25-etrade-tin-ingestion.md`

If those documents and this one disagree, this one wins for the shared spine.

---

## Appendix A — reproduction and measurements

```bash
# directory root (sectors + featured listings)
curl -sL -A 'HubelBot/1.0 (+https://hubel.example)' \
  'https://addisbiz.com/business-directory/' -o dir.html

# sector page (subcategories)
curl -sL -A 'HubelBot/1.0 (+https://hubel.example)' \
  'https://addisbiz.com/business-directory/hospitality' -o hospitality.html

# subcategory page (45 cards, pagination links)
curl -sL -A 'HubelBot/1.0 (+https://hubel.example)' \
  'https://addisbiz.com/business-directory/hospitality/hotels?page=2' -o hotels-2.html

# detail page (JSON-LD LocalBusiness)
curl -sL -A 'HubelBot/1.0 (+https://hubel.example)' \
  'https://addisbiz.com/business-directory/22378-aaran-hotel' -o detail.html

# robots policy
curl -sL 'https://addisbiz.com/robots.txt'
```

Observed on 2026-11-25:

- `https://addisbiz.com/business-directory/hospitality/hotels` → 45 cards, 22 pages.
- `.../hotels/page/2` → 404; the working form is `?page=2`.
- `/wp-json/wp/v2/types` → `post`, `page`, `attachment`, `nav_menu_item`, `wp_block`, `wp_template`, `wp_template_part`, `wp_navigation`, `wp_font_family`, `wp_font_face`, `project`. No directory type.
- Detail JSON-LD for AARAN HOTEL: name, `telephone: +251915741674`, `faxNumber: +251116392240`, `addressLocality: Addis Ababa`, `addressRegion: Addis Ababa`, `addressCountry: Ethiopia`.
- 80-subcategory sample: 2.44 mean pages, 1 median, 19 max (excluding Hotels' 22), 28.5 mean cards per page.
- Directory shape: 20 sectors, 738 subcategories.
- robots: `User-agent: *` allowed; `ClaudeBot`, `GPTBot`, `anthropic-ai`, `Claude-Web` disallowed; `Content-Signal: search=yes, ai-train=no, use=reference`.

## Appendix B — example published record

```json
{
  "source": "addisbiz",
  "external_key": "22378",
  "source_url": "https://addisbiz.com/business-directory/22378-aaran-hotel",
  "record": {
    "name": "AARAN HOTEL",
    "phones": [
      {"kind": "mobile", "number": "+251915741674"},
      {"kind": "office", "number": "+251116392240"},
      {"kind": "fax", "number": "+251116392240"}
    ],
    "website": null,
    "address": {"city": "Addis Ababa", "region": "Addis Ababa", "country": "Ethiopia"},
    "sector": "Hospitality",
    "category": "Hotels",
    "flags": ["unverified_directory", "missing_tin"]
  },
  "business": {
    "tin": null,
    "registered_name": "AARAN HOTEL",
    "business_type": "other",
    "operational_status": "unknown",
    "registration_date": null,
    "address": "Addis Ababa, Ethiopia",
    "contact_phone": "+251915741674",
    "data_source": "addisbiz",
    "quality_flags": {"unverified_directory": true, "missing_tin": true}
  }
}
```
