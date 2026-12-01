# Hubel

**A trusted B2B business identity and discovery platform for Ethiopia.**

Hubel turns fragmented, unverified company information into one structured business
record that can be discovered, verified, claimed by its owner, and used for
confident business interactions.

> **Project status:** early-stage platform. The registry, search, data ingestion,
> claims, admin operations, and production deployment pipeline are live. The
> consumer onboarding experience and public business profiles are in progress.

---

## Contents

1. [The concept](#1-the-concept)
2. [Why Hubel](#2-why-hubel)
3. [Product surfaces and status](#3-product-surfaces-and-status)
4. [Architecture](#4-architecture)
5. [Repository layout](#5-repository-layout)
6. [External dependencies](#6-external-dependencies)
7. [Technology stack](#7-technology-stack)
8. [Local development](#8-local-development)
9. [Configuration](#9-configuration)
10. [API overview](#10-api-overview)
11. [Ingestion and operations](#11-ingestion-and-operations)
12. [Testing](#12-testing)
13. [Deployment](#13-deployment)
14. [Observability and failure behaviour](#14-observability-and-failure-behaviour)
15. [Documentation map](#15-documentation-map)

---

## 1. The concept

Every business on Hubel gets three things:

- **One public, professional profile** that signals credibility.
- **One trusted inbox** for real business requests and submissions.
- **One structured way to engage** with partners, suppliers, and institutions.

Those three capabilities rest on a layer most directories skip: **identity**.
Before a business can be discovered or contacted, Hubel must know that it exists,
what it is called, where it operates, and whether the person acting on its behalf
is authorized to do so.

Hubel therefore works in three layers:

| Layer | Question answered | Core primitives |
|---|---|---|
| **Identity** | Does this business exist, and what do we know about it? | Business records, TIN, licences, phones, categories, provenance |
| **Ownership** | Who is allowed to represent it? | Claims, memberships, roles, admin review |
| **Engagement** | How do businesses interact? | Structured requests, published profiles, auditable interactions |

Every interaction on Hubel is designed to be verifiable and traceable — before,
during, and after businesses work together.

---

## 2. Why Hubel

### The problem

Business information in Ethiopia is abundant but hard to use:

- Company data is scattered across public directories, government portals,
  spreadsheets, and informal channels.
- A name and phone number in a directory are not proof that a company exists or
  that the person behind the listing represents it.
- Social platforms optimize for reach, not trust. A direct message or a social
  post leaves no verified identity, no structured record, and no audit trail.
- Business owners have no reliable way to claim, correct, or enrich their own
  public data.
- B2B requests arrive through chat and email, where they are lost, duplicated, or
  impossible to audit.

### The approach

Hubel builds a **local, authoritative copy of available business data**, preserves
where every field came from, and then layers verified ownership on top.

- Public data is **acquired politely and continuously** from sources such as the
  AddisBiz directory and the eTrade government portal.
- Every record keeps its **raw source payload**, so published data is traceable.
- Conflicting values are not silently overwritten; they are tracked as
  **conflicts** and resolved by field authority.
- The public API reads **only from Hubel's own database**, never from a source at
  request time, so lookups stay fast when the source is slow or unavailable.
- Ownership is established through a **claim-and-review** flow rather than
  self-assertion.

### Design principles

1. **Identity first.** TIN is the authoritative key when it is known; otherwise the
   record is explicitly labelled by source and verification state.
2. **Provenance over overwrite.** Raw source records and field-level provenance are
   retained; owner-verified data outranks scraped data.
3. **Fast reads, decoupled writes.** The API never calls a crawler or a portal on
   the hot path.
4. **Human judgement where it matters.** Claims, match candidates, and conflicts
   are reviewable by an operator.
5. **Polite, auditable acquisition.** One request at a time, robots.txt respected,
   daily budgets, kill switches, and persisted crawl state.
6. **Structured interactions.** Requests are data, not chat noise, so they can be
   routed, tracked, and audited.

### What Hubel is not

- Not a social network or a feed.
- Not a general-purpose chat or marketplace application.
- Not a government system and not a replacement for the registrar's legal authority.
- Not a real-time mirror of its sources; coverage and freshness are explicit,
  bounded, and rechecked on a schedule.

---

## 3. Product surfaces and status

| Surface | Location | Responsibility | Status |
|---|---|---|---|
| **Business Registry API** | `server/` | TIN lookup, name search, business CRUD, bulk import, claims, admin API | Live |
| **Ingestion workers** | `server/cmd/crawler` | AddisBiz directory crawl and eTrade TIN/registry cache | Live |
| **Admin console** | `admin/` | Coverage, companies, claim review, conflicts, crawler control | Live |
| **Consumer web app** | `web/` | Onboarding wizard and owner dashboard, plus a server-side BFF | Scaffolded |
| **Profiles and publishing** | `server/internal/profile` | Profile completion scoring, publish gating | In progress |
| **Public business pages** | — | Browse and view published profiles | Not started |

The Go API is the single source of truth and the authorization authority. The web
and admin apps are server-rendered Next.js clients; browsers never receive an API
key and never call the Go API directly in production. Both apps proxy requests
through their own server-side route handlers.

---

## 4. Architecture

### 4.1 System context

```text
                        ┌──────────────────────────────┐
  Browser ─────────────▶│ web/  (Next.js + BFF)        │──┐
  (business owner)      │  /onboarding, /dashboard     │  │
                        └──────────────────────────────┘  │
                                                          │  same-origin,
                        ┌──────────────────────────────┐  │  cookie-forwarding
  Browser ─────────────▶│ admin/ (Next.js + BFF)       │──┤
  (operator)            │  coverage, claims, crawlers  │  │
                        └──────────────────────────────┘  │
                                                          ▼
  Scripts / services ──────────────────────────────▶┌───────────────┐
                                                     │ hubel-api     │
                                                     │ Go + Fiber    │
                                                     │ /api/v1       │
                                                     └──┬─────────┬──┘
                                                        │         │
                                          ┌─────────────▼──┐   ┌──▼────────────┐
                                          │ PostgreSQL 16  │   │ Typesense 26  │
                                          │ source of truth│   │ search index  │
                                          └───────▲────────┘   └──────▲────────┘
                                                  │                   │
                                          ┌───────┴───────────────────┴────┐
                                          │ crawler (single binary)        │
                                          │  addisbiz adapter | etrade     │
                                          │  shared fetch/publish spine    │
                                          └───────┬─────────────────┬──────┘
                                                  ▼                 ▼
                                          addisbiz.com      etrade.gov.et
                                          (public HTML)     (public API)
```

### 4.2 Runtime components

| Component | Technology | Responsibility |
|---|---|---|
| **hubel-api** | Go 1.25, Fiber v2 | HTTP API, validation, auth middleware, read/write paths, admin API |
| **hubel-postgres** | PostgreSQL 16 | System of record: businesses, ownership, provenance, crawl state |
| **hubel-typesense** | Typesense 26 | Derived search index for fuzzy name search; rebuildable from Postgres |
| **hubel-crawler-addisbiz** | Go binary, `addisbiz` source | Walks the AddisBiz directory, extracts listings, publishes records |
| **hubel-crawler-etrade** | Go binary, `etrade` source | Builds a TIN registry cache by probing and rechecking the eTrade portal |
| **hubel-crawler-reporterjobs** | Go binary, `reporterjobs` source | Walks employer sitemaps, publishes employer profiles |
| **hubel-crawler-ethiojobs** | Go binary, `ethiojobs` source | Walks the company sitemap, publishes employer profiles |
| **hubel-crawler-ethyp** | Go binary, `ethyp` source | Walks the Ethiopia YP category tree, publishes company profiles |
| **hubel-crawler-hulunem** | Go binary, `hulunem` source | Walks the Hulunem category index and listing pages, publishes company profiles |
| **hubel-crawler-shegergebeta** | Go binary, `shegergebeta` source | Reads the Sheger Gebeta place API, publishes restaurant, cafe, and hotel profiles |
| **hubel-web** | Next.js 16, React 19 | Consumer UI and BFF proxy (session cookie forwarding) |
| **hubel-admin** | Next.js 16, React 19 | Internal operations console and BFF proxy |
| **hubel-postgres / typesense volumes** | Docker volumes | Durable state; Typesense can be rebuilt from Postgres |

### 4.3 Key request flows

**TIN lookup (authoritative, cache-first).**

1. `GET /api/v1/businesses/tin/{tin}` reads PostgreSQL only.
2. On a hit, the cached record is returned immediately (`200`).
3. On a miss, the API returns `404` by default and may enqueue a priority fetch if
   the eTrade worker heartbeat is fresh. The response includes
   `meta.cache = "miss"` and `meta.fetch_queued`.
4. `?wait=true` opts into waiting up to `LOOKUP_WAIT` (default 3 s), polling
   Postgres — never the portal:
   - filled → `200` with data,
   - still queued/running → `202` + `Retry-After`,
   - probe failed or skipped and not yet due → `422` + `next_attempt_at`,
   - worker unhealthy → `503` + `Retry-After`.

**Name search (eventually consistent).**

1. `GET /api/v1/businesses/search?q=...` queries Typesense.
2. Writes go to PostgreSQL first and are indexed into Typesense asynchronously.
3. If the index is unavailable, TIN lookup and direct reads continue to work;
   search degrades.

**Claim and ownership.**

1. An authenticated user calls `POST /api/v1/businesses/{id}/claim`.
2. A `pending` claim is created; a business cannot have two active claims.
3. An admin approves or rejects via `POST /api/v1/admin/claims/{id}/review`.
4. Approval creates a membership that links the user to the business.
5. Ownership state is derived from `memberships` and `membership_claims`; it is
   never inferred from scraped data.

**Ingestion and publishing.**

1. The crawler fetches a source page or portal response under its rate limit,
   robots policy, and daily budget.
2. The raw payload is stored in `business_source_records` with a content hash.
3. Source-specific extraction produces a normalized record.
4. Identity matching compares it to existing businesses and can auto-link,
   queue for review, or create a new record.
5. Field authority decides whether a value may be applied; disagreements become
   `business_conflicts` instead of silent overwrites.
6. The canonical `businesses` row is written, then indexed into Typesense.
7. A source-owned business is never allowed to overwrite owner-verified data.

### 4.4 Data model

The schema is applied by embedded goose migrations at API and crawler boot, and is
grouped into four domains:

| Domain | Tables |
|---|---|
| **Registry** | `businesses`, `business_phones`, `business_categories`, `business_licenses`, `business_managers`, `legal_conditions` |
| **Ownership** | `membership_claims`, `memberships`, `profiles` |
| **Ingestion and provenance** | `source_registry`, `business_sources`, `business_source_records`, `business_field_provenance`, `business_match_candidates`, `business_conflicts`, `business_merges`, `crawl_runs`, `crawl_work`, `crawl_usage`, `crawl_control`, `crawl_commands`, `crawl_worker_state`, `etrade_tin_probes`, `etrade_crawl_ranges`, `etrade_tin_fetch_jobs`, `etrade_crawl_state`, `etrade_survey_samples` |
| **Search** | Typesense collection `businesses` (derived; not a system of record) |

Important invariants:

- A TIN is unique and immutable once present.
- Writes are transactional in PostgreSQL; the search index is updated afterwards.
- Raw source payloads are retained for audit and repair.
- Migrations are forward-only; rollback is a deliberate schema operation, not part
  of an image rollback.

### 4.5 Ingestion spine

One binary, `cmd/crawler`, contains a shared ingestion spine and per-source
adapters:

- **Fetch policy** — rate limiting, robots.txt, retries, budgets, TLS roots,
  backoff, and a kill switch.
- **Work queue** — persisted runs, work items, leases, and crash recovery using
  PostgreSQL advisory locks (one process per source).
- **Publisher** — raw record → identity match → field authority → canonical
  business row → search index.
- **Adapters** — the page sources `addisbiz` (directory tree), `reporterjobs`
  and `ethiojobs` (sitemaps), `ethyp` (category tree), `hulunem` (category
  index), and `shegergebeta` (public GraphQL place API), plus `etrade`
  (survey → ranges → TINs, plus cache-through jobs).

A new directory source means a new adapter package and one registry entry; the
fetch policy, queue, provenance, and publishing logic are reused unchanged.

---

## 5. Repository layout

```text
.
├── server/                      Go backend, crawler, and schema
│   ├── cmd/
│   │   ├── api/                 API entry point
│   │   ├── crawler/             Ingestion CLI and `serve` worker
│   │   └── tools/               init-typesense, seed
│   ├── internal/
│   │   ├── api/                 Routes, handlers, middleware, errors
│   │   ├── business/            Registry domain and Typesense search
│   │   ├── membership/          Claims, memberships, review service
│   │   ├── profile/             Profile model and completion scoring
│   │   ├── admin/               Admin API query layer
│   │   ├── ingest/              Shared spine: fetch, identity, publish, store
│   │   ├── database/            pgx, sqlc output, goose migrations
│   │   └── config/              Environment configuration
│   ├── pkg/truauth/             TruAuth client
│   ├── tests/                   Contract, integration, benchmark, live helpers
│   ├── deploy/certs/            eTrade intermediate CA
│   ├── Dockerfile               Multi-binary distroless image
│   └── Makefile                 Developer commands
├── web/                         Consumer Next.js app and BFF
├── admin/                       Internal Next.js admin console
├── specs/                       Feature specifications and API contracts
├── docs/
│   ├── runbooks/                Deployment and admin runbooks
│   └── superpowers/             Design documents and implementation plans
├── .github/workflows/ci-cd.yml  CI, image build, and deployment
└── docker-compose.prod.yml      Production runtime contract
```

---

## 6. External dependencies

| Dependency | Type | Required | Used for | Behaviour if unavailable |
|---|---|---|---|---|
| **TruAuth** (`iam.truwrk.com`) | External SaaS | Yes | Sessions, user identity, roles (`owner`, `admin`), sign-in page | Authenticated routes return `503`; public reads continue |
| **etrade.gov.et** public API | External government portal | No (optional coverage) | TIN registration and licence data | Cache serves known TINs; misses queue; worker pauses |
| **AddisBiz** (`addisbiz.com`) | External public website | No (optional coverage) | Business directory listings | Existing records remain; crawl pauses |
| **Reporter Jobs** (`ethiopianreporterjobs.com`) | External public website | No (optional coverage) | Employer profiles | Existing records remain; crawl pauses |
| **Ethiojobs** (`ethiojobs.net`) | External public website | No (optional coverage) | Employer profiles | Existing records remain; crawl pauses |
| **Ethiopia YP** (`ethyp.com`) | External public website | No (optional coverage) | Company directory listings | Existing records remain; crawl pauses |
| **Hulunem** (`hulunem.com`) | External public website | No (optional coverage) | Business directory listings | Existing records remain; crawl pauses |
| **Sheger Gebeta** (`shegergebeta.com`) | External public website | No (optional coverage) | Restaurant, cafe, and hotel listings | Existing records remain; crawl pauses |
| **PostgreSQL 16** | Self-hosted container | Yes | System of record | API health degrades; no reads or writes |
| **Typesense 26** | Self-hosted container | Yes for search | Fuzzy name search index | TIN lookup and direct reads continue; search fails |
| **GHCR** (`ghcr.io`) | External registry | Yes for deployment | Immutable commit-SHA images | Deploys and rollbacks cannot pull images |
| **GitHub Actions** | External CI/CD | Yes for deployment | Test, build amd64 images, deploy over SSH | Code ships manually only |
| **Target VPS + Caddy** | Self-managed host | Yes | Containers, TLS termination, reverse proxy | Service unavailable |
| **DNS** (`truwrk.com`) | External | Yes | Public hostnames | Origins unreachable |

### Dependency notes

**TruAuth** is the only identity provider. The API accepts either a forwarded
session cookie (browser flows) or a Bearer API key (server-to-server and scripts).
Admin routes additionally require the `admin` role, enforced in Go on every
request. The admin app forwards the browser cookie and never holds an API key.

**eTrade** has no "list all businesses" endpoint, only lookup by TIN or licence
number. The portal is slow, rate-limits aggressively (`417`), and sends an
incomplete TLS chain; the missing GlobalSign intermediate is bundled in
`server/deploy/certs/gsccr3evtlsca2025.crt`. The crawler runs at one request per
second by default, with a daily request budget and a persisted cursor.

**AddisBiz** is a WordPress directory that must be parsed as HTML. robots.txt
permits search/reference crawling but explicitly disallows AI-training agents, so
the crawler identifies as `HubelBot/1.0` and never impersonates a browser.
Coverage is roughly 50k–80k listings; a full pass takes 14–24 hours at the
default polite rate.

Detail ingestion is **capture-complete**: every published sector → subcategory
pair, the short and long descriptions, the logo, and every row of the company
details table (trade name, business name, business type, contact rows, address,
employees, establishment year, manager, verified date, and unknown custom
labels) are stored. The normalized record in `business_source_records.payload`
is the source of truth; `business_attributes` is the queryable projection, and
unrecognized labels survive under an `addisbiz.*` key. Categories also carry a
canonical `sector_id` from the seeded `sectors` dimension; a sector the source
has not been mapped to stays `NULL` and never blocks the publish. Cleaning,
taxonomy mapping, and public exposure are deliberately deferred.

**Typesense is never authoritative.** The `businesses` collection can be deleted
and rebuilt from PostgreSQL with the `init-typesense` tool. The API does not create
the collection automatically.

---

## 7. Technology stack

| Layer | Choices |
|---|---|
| **Backend** | Go 1.25.5, Fiber v2, pgx v5, goose migrations, sqlc, zerolog, `caarlos0/env`, validator v10, goquery |
| **Search** | Typesense 26, `typesense-go` |
| **Database** | PostgreSQL 16 |
| **Auth** | TruAuth HTTP client and Fiber middleware |
| **Frontend** | Next.js 16.1.2 (App Router), React 19.2.3, Tailwind CSS v4, HeroUI 2.8.7, Framer Motion |
| **Runtime** | Node.js 22 (Alpine), distroless static for Go |
| **CI/CD** | GitHub Actions, Docker Buildx (amd64), GHCR, SSH deploy |
| **Production host** | Single amd64 Ubuntu VPS, Docker Engine + Compose v2, Caddy for TLS |

Both web apps use the Next.js standalone output; the Go image contains three
binaries (`/api`, `/crawler`, `/init-typesense`) and runs as a non-root user.

---

## 8. Local development

### Prerequisites

- Go 1.25+
- Node.js 22+ and npm
- Docker Engine with Compose v2
- A reachable TruAuth instance (the dev Compose file assumes `http://localhost:8080`)

### 8.1 Start infrastructure

```bash
cd server
docker compose up -d postgres typesense
```

This exposes PostgreSQL on `5432` and Typesense on `8108` with development
credentials.

### 8.2 Run the API

The API applies pending migrations at startup. Initialize the search collection
once after the first migration:

```bash
cd server

export DATABASE_URL="postgres://hubel:dev-only-password@localhost:5432/hubel?sslmode=disable"
export TYPESENSE_URL="http://localhost:8108"
export TYPESENSE_API_KEY="dev-xyz123"
export TRUAUTH_URL="http://localhost:8080"

make typesense-init
go run ./cmd/api
```

The API listens on `http://localhost:3000` and serves `/api/v1`.

For hot reload, install [Air](https://github.com/cosmtrek/air) and run `air` from
`server/`.

### 8.3 Run the consumer web app

```bash
cd web
cp .env.example .env.local
npm install
npm run dev
```

Open `http://localhost:3000` (Next.js moves to `3001` if the port is taken). The
app proxies server-side to `HUBEL_API_URL`; point that at the Go API.

### 8.4 Run the admin console

```bash
cd admin
cp .env.example .env.local
npm install
npm run dev
```

Open `http://localhost:3001`. `TRUAUTH_LOGIN_URL` is required; the app refuses to
guess a sign-in page. Your TruAuth account needs the `owner` or `admin` role.

### 8.5 Run a crawler

Always start with a dry run, which fetches and parses pages but writes nothing:

```bash
cd server
export CRAWLER_CONTACT_URL="https://hubel.example/bot"
go run ./cmd/crawler run --source addisbiz --dry-run --max-details 20
```

A limited real run:

```bash
go run ./cmd/crawler run --source addisbiz --max-details 200
go run ./cmd/crawler status --source addisbiz --json
```

For the eTrade worker, see `server/README-registry.md`. In Docker:

```bash
docker compose --profile crawler up crawler
```

### 8.6 Common commands

From `server/`:

```bash
make build             # Build the API binary
make build-crawler     # Build the crawler binary
make run               # Run the API with go run
make test              # Unit tests
make test-integration  # Integration tests (Postgres + Typesense)
make test-contract     # API contract tests
make bench             # Benchmarks
make migrate-up        # Apply migrations manually
make typesense-init    # Recreate and populate the search index
make seed              # Seed sample businesses
make lint              # golangci-lint
make docker-up         # Start Postgres + Typesense
```

> `make typesense-init` **deletes and recreates** the `businesses` collection. On a
> live system that is a deliberate, disruptive rebuild.

---

## 9. Configuration

All backend configuration is environment-based and parsed in
`server/internal/config/config.go`. `server/.env.development` is loaded
automatically when present.

### API

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `3000` | HTTP listen port |
| `DATABASE_URL` | — | PostgreSQL connection string |
| `TYPESENSE_URL` | — | Typesense base URL |
| `TYPESENSE_API_KEY` | — | Typesense API key |
| `TRUAUTH_URL` | — | TruAuth base URL |
| `TRUAUTH_CACHE_TTL` | `5m` | Session/identity cache lifetime |
| `DB_MAX_OPEN_CONNS` | `25` | Connection pool size |
| `DB_MAX_IDLE_CONNS` | `5` | Idle connections |
| `DB_CONN_MAX_LIFETIME` | `5m` | Connection lifetime |
| `BULK_IMPORT_BATCH_SIZE` | `250` | CSV import batch size |
| `ADMIN_QUERY_TIMEOUT` | `5s` | Time bound for admin queries |
| `LOOKUP_WAIT` | `3s` | Max wait for `?wait=true` TIN fills |

### Crawler

| Variable | Default | Purpose |
|---|---|---|
| `CRAWLER_ENABLED` | `true` | Global kill switch |
| `CRAWLER_CONTACT_URL` | — | Contact URL appended to `HubelBot/1.0`; required for live runs |
| `CRAWLER_MIN_INTERVAL` | `1s` | Minimum time between request starts |
| `CRAWLER_MAX_CONCURRENCY` | `1` | In-flight requests per process |
| `CRAWLER_MAX_ATTEMPTS` | `3` | Work-item retry limit |
| `CRAWLER_LEASE_TIMEOUT` | `15m` | Reclaim window for stale work items |
| `CRAWLER_DAILY_REQUEST_BUDGET` | `100000` | Shared AddisBiz request budget per UTC day |
| `CRAWLER_SERVE_POLL_INTERVAL` | `3s` | Control-plane poll interval |
| `ETRADE_DAILY_REQUEST_BUDGET` | `30000` | eTrade request budget per UTC day |
| `ETRADE_PRIORITY_RESERVE` | `4000` | Requests reserved for cache-through jobs |
| `REPORTERJOBS_DAILY_REQUEST_BUDGET` | `10000` | Reporter Jobs request budget per UTC day |
| `ETHIOJOBS_DAILY_REQUEST_BUDGET` | `10000` | Ethiojobs request budget per UTC day |
| `ETHYP_DAILY_REQUEST_BUDGET` | `10000` | Ethiopia YP request budget per UTC day |
| `HULUNEM_DAILY_REQUEST_BUDGET` | `10000` | Hulunem request budget per UTC day |
| `SHEGERGEBETA_DAILY_REQUEST_BUDGET` | `10000` | Sheger Gebeta request budget per UTC day |
| `ETRADE_CA_FILE` | `deploy/certs/gsccr3evtlsca2025.crt` | Bundled intermediate CA |
| `MATCH_AUTO_LINK` | `0.90` | Identity auto-link threshold |
| `MATCH_REVIEW` | `0.70` | Identity review threshold |
| `RECHECK_FETCHED_DAYS` | `90` | Recheck interval for fetched TINs |
| `RECHECK_ABSENT_DAYS` | `180` | Recheck interval for absent TINs |
| `CLAIMED_RECHECK_DAYS` | `30` | Recheck interval for claimed businesses |

### Web (`web/`)

| Variable | Default | Purpose |
|---|---|---|
| `HUBEL_API_URL` | `http://localhost:3000` | Go API base URL used by the BFF |
| `HUBEL_AUTH_MODE` | `session` | `session` forwards the browser cookie; `api-key` uses a Bearer token |
| `HUBEL_API_KEY` | — | Optional server-only API key; never exposed to the browser |
| `PORT` | `3000` | Next.js listen port |

### Admin (`admin/`)

| Variable | Default | Purpose |
|---|---|---|
| `HUBEL_API_URL` | `http://localhost:3000` | Go API base URL used by the BFF |
| `TRUAUTH_LOGIN_URL` | — | Sign-in page; required |
| `ADMIN_BASE_URL` | `http://localhost:3001` | Public admin origin for redirects and same-origin checks |
| `PORT` | `3001` | Next.js listen port |

---

## 10. API overview

All routes are prefixed with `/api/v1`. Errors use RFC 7807 problem+json.

| Method | Path | Auth | Purpose |
|---|---|---|---|
| `GET` | `/health` | Public | Liveness/health of API and database |
| `GET` | `/businesses/tin/{tin}` | Public | Authoritative TIN lookup (cache-through optional) |
| `GET` | `/businesses/search?q=` | Public | Fuzzy name search via Typesense |
| `GET` | `/businesses` | Public | Paginated list |
| `GET` | `/businesses/{id}` | Public | Fetch one business |
| `POST` | `/businesses` | Authenticated | Create a business |
| `PUT` | `/businesses/{id}` | Authenticated | Update a business (TIN immutable) |
| `DELETE` | `/businesses/{id}` | Authenticated | Soft delete |
| `POST` | `/businesses/bulk-import` | Authenticated | CSV bulk import |
| `POST` | `/businesses/{id}/claim` | Authenticated | Request ownership |
| `GET` | `/claims/me` | Authenticated | List the caller's claims |
| `GET` | `/businesses/{id}/profile` | Authenticated | Read profile (scaffolded; currently `501`) |
| `PATCH` | `/businesses/{id}/profile` | Authenticated | Update profile (scaffolded; currently `501`) |
| `GET` | `/businesses/{id}/profile/completion` | Authenticated | Completion score (scaffolded; currently `501`) |
| `POST` | `/businesses/{id}/profile/publish` | Authenticated | Publish a ≥50% complete profile (scaffolded) |
| `GET` | `/admin/me` | Admin | Current admin identity |
| `GET` | `/admin/overview` | Admin | Coverage and health counters |
| `GET` | `/admin/companies` | Admin | Filterable company explorer |
| `GET` | `/admin/companies/{id}` | Admin | Company detail with provenance |
| `GET` | `/admin/claims` | Admin | Pending/all claims |
| `POST` | `/admin/claims/{id}/review` | Admin | Approve or reject a claim |
| `GET` | `/admin/conflicts` | Admin | Open source conflicts |
| `GET` | `/admin/sources` | Admin | Crawler source summary |
| `GET` | `/admin/sources/{source}/status` | Admin | Unified crawler status |
| `GET` | `/admin/sources/{source}/runs` | Admin | Run history |
| `POST` | `/admin/sources/{source}/commands` | Admin | Start, pause, stop, retry, reindex, backfill_categories |
| `GET` | `/admin/registry/status` | Admin | eTrade registry status |
| `GET` | `/admin/registry/tin/{tin}/source` | Admin | Raw official payloads |

Example:

```bash
curl "http://localhost:3000/api/v1/businesses/search?q=coffee"
curl "http://localhost:3000/api/v1/businesses/tin/0000000201?wait=true"
```

The full contract is in
`specs/001-business-registry-backend/contracts/openapi.yaml`.

---

## 11. Ingestion and operations

### Sources

| Source | Command | Behaviour |
|---|---|---|
| `addisbiz` | `crawler serve --source addisbiz` | Page crawl across a large public directory; a run completes, then waits for the next start command |
| `etrade` | `crawler serve --source etrade` | Continuous sweep of surveyed TIN ranges, rechecks, and priority cache-through jobs |

### Politeness and safety

- `HubelBot/1.0 (+CRAWLER_CONTACT_URL)` on every request; never impersonate a
  browser or an AI-training agent.
- One in-flight request per process by default, with a minimum start interval.
- robots.txt is fetched and cached per host; disallowed paths are skipped.
- Daily request budgets are stored in `crawl_usage` per UTC day and survive
  restarts. Reaching the cap pauses the worker until the next UTC day.
- `CRAWLER_ENABLED=false` is a kill switch: no fetches, run stays paused.
- Rate limiting (`417` on eTrade) pauses the worker instead of triggering retries.
- A `SIGINT`/`SIGTERM` pauses cleanly; `SIGKILL` leaves a lease that is reclaimed
  after `CRAWLER_LEASE_TIMEOUT`.
- One process per source, enforced by a PostgreSQL advisory lock.

### Control plane

Operators drive crawlers from the admin console rather than SSH:

- **Desired state** (`running` / `paused` / `stopped`) is operator intent.
- **Worker heartbeat** is observed reality; the UI never claims success while no
  worker is alive.
- Commands are persisted in `crawl_commands` and acknowledged by the worker with
  `applied`, `already_running`, `ok`, `error`, or `unsupported`.
- Directory sources (AddisBiz, Reporter Jobs, Ethiojobs, Ethiopia YP, Hulunem,
  Sheger Gebeta) seed as
  `stopped`: a fresh full crawl is an explicit operator decision. eTrade seeds
  as `running` and resumes automatically.

CLI equivalents remain available for break-glass use: `run`, `serve`, `status`,
`retry`, `reindex`, `revalidate`, `survey`, `backfill-categories`.

The eTrade crawler derives each business's category values from licence
`SubGroups` descriptions plus the broad ESIC major division. `backfill_categories`
(and `crawler backfill-categories --source etrade`) rebuilds those rows from the
licences already stored, without portal requests. The admin crawler page exposes
it as **Update data**.

### Runbooks

- [`docs/runbooks/deployment.md`](docs/runbooks/deployment.md) — rollout,
  verification, rollback, backups, troubleshooting.
- [`docs/runbooks/admin-dashboard.md`](docs/runbooks/admin-dashboard.md) — admin
  operations and crawler commands.
- [`server/README-registry.md`](server/README-registry.md) — eTrade registry
  cache runbook.
- [`server/README.md`](server/README.md) — detailed backend and crawler reference.

---

## 12. Testing

| Suite | Command | Scope |
|---|---|---|
| Backend unit | `go test ./...` | Validation, repository logic, adapters, publisher, policy |
| Integration | `go test -tags=integration ./tests/integration/...` | Postgres and Typesense via testcontainers |
| Contract | `go test ./tests/contract/...` | API behaviour against the OpenAPI contract |
| Benchmark | `go test -bench=. ./tests/benchmark/...` | Bulk import and lookup throughput |
| Web/admin | `npm run lint`, `npm run typecheck`, `npm run build` | Next.js apps |

The CI pipeline runs `go build`, `go vet`, and `go test` for the server, and lint,
typecheck, and build for both Next.js apps. A golangci-lint gate is intentionally
deferred until the existing v1 configuration is migrated to v2 and the pre-existing
baseline is addressed.

---

## 13. Deployment

Production runs on a **single amd64 Ubuntu VPS**. GitHub Actions builds
`linux/amd64` images, pushes them to GHCR tagged with the full commit SHA, and
deploys over SSH. Caddy terminates TLS; every application port is bound to
loopback. PostgreSQL and Typesense publish no host ports.

### 13.1 Topology

```text
                          Internet
                             │
                             ▼
                    ┌─────────────────┐
                    │ Caddy (TLS)     │
                    └───┬────┬────┬───┘
       hubel.truwrk.com │    │    │apis2.truwrk.com/hubel
                        │    │    │
              ┌─────────▼─┐ ┌▼──────────┐ ┌▼──────────────┐
              │ hubel-web │ │hubel-admin│ │ hubel-api     │
              │  :3200    │ │  :3201    │ │  :3202        │
              └───────────┘ └───────────┘ └───────┬───────┘
                                                  │
                                  Docker network "truwrk"
                 ┌────────────────────────────────┼─────────────────────────┐
                 │                                │                         │
        hubel-postgres:5432             hubel-typesense:8108      hubel-crawler-*
        (no host port)                  (no host port)            (no host port)
```

### 13.2 Hostnames and services

| Public origin | Service | Internal port | Purpose |
|---|---|---|---|
| `https://hubel.truwrk.com` | `hubel-web` | `3000` (host `3200`) | Consumer app and browser BFF at `/api` |
| `https://hubco.truwrk.com` | `hubel-admin` | `3001` (host `3201`) | Admin console |
| `https://apis2.truwrk.com/hubel` | `hubel-api` | `3000` (host `3202`) | Go API for scripts and non-browser clients |

The browser-facing API is the web BFF at `hubel.truwrk.com/api`, an explicit
allowlist of eight onboarding routes. It is not a catch-all proxy. Browsers must
not call the Go API directly.

The Compose project is named `hubel`, the network `truwrk` is external and shared,
and all services are prefixed `hubel-` to avoid collisions with other stacks on the
host.

### 13.3 Pipeline

| Trigger | Result |
|---|---|
| Push to `main` | Test/build all apps → build and push amd64 images → deploy the commit SHA |
| Pull request to `main` | Test/build only; no push, no deploy |
| Manual dispatch on `main`, empty `deploy_tag` | Build and push current `main`, then deploy its SHA |
| Manual dispatch on `main`, set `deploy_tag` | Pull and deploy an existing SHA; no rebuild |
| Dispatch from any other branch | No deploy |

Deploy steps: copy `docker-compose.prod.yml` to `/opt/hubel/`, save a release
snapshot under `/opt/hubel/releases/<sha>.yml`, log in to GHCR with the run's
ephemeral token, `pull` + `up -d --no-build`, wait for the API health endpoint,
assert all twelve `hubel-*` services are running, check the web and admin origins,
then log out of GHCR.

### 13.4 Required GitHub secrets

| Secret | Purpose |
|---|---|
| `SSH_HOST` | Target server address |
| `SSH_USERNAME` | Deploy user that owns `/opt/hubel` |
| `SSH_KEY` | Private key for the deploy user |
| `SSH_FINGERPRINT` | Pinned SHA256 host-key fingerprint; deploy refuses to run without it |
| `POSTGRES_PASSWORD` | Hex string (`openssl rand -hex 24`) |
| `TYPESENSE_API_KEY` | Hex string (`openssl rand -hex 24`) |
| `HUBEL_API_KEY` | Optional; only for the web BFF in `api-key` mode |

There is no server-side `.env`. Secrets are passed per deploy; keep a copy in a
password manager because it is the only way to run one-off maintenance or disaster
recovery.

### 13.5 First rollout checklist

1. Create DNS records for the web and admin origins.
2. Create the shared `truwrk` network and `/opt/hubel` on the host.
3. Add the Caddy site blocks and the `/hubel/*` route, then reload Caddy.
4. Add the secrets, push to `main`, and watch the `CI/CD` run.
5. Wait for `hubel-typesense` to become healthy.
6. Run the one-time `/init-typesense` bootstrap in the API image.
7. Verify the public health endpoint, all twelve services, the BFF, and the TruAuth
   cookie domain for the admin origin.

### 13.6 Rollback and data

- **Rollback** = redeploy a previously built SHA via *Actions → CI/CD → Run
  workflow* with `deploy_tag`, or use the manual GHCR fallback. There is no rebuild.
- **Migrations are forward-only.** An older API image does not undo schema changes
  and may not be compatible with a newer schema.
- **Backups:** `pg_dump -Fc` of PostgreSQL is the durable backup. Typesense is
  derived and can be rebuilt from PostgreSQL.
- Release snapshots in `/opt/hubel/releases` are not pruned automatically; keep at
  least the current release and your rollback target.

The full procedure, including troubleshooting and expected failure modes, is in
[`docs/runbooks/deployment.md`](docs/runbooks/deployment.md).

---

## 14. Observability and failure behaviour

- **Logging:** structured JSON via zerolog, written to stdout. Request-scoped
  middleware attaches request IDs and identity context. Forward container logs to
  the host's chosen aggregation system.
- **Health:** `GET /api/v1/health` reports database status and a version. The deploy
  job gates on it.
- **Admin visibility:** coverage counters, crawler heartbeats, command journal,
  queue counts, budgets, recent errors, and run history are available in the admin
  console.

| Failure | Effect |
|---|---|
| PostgreSQL unavailable | Health degrades; reads and writes fail |
| Typesense unavailable | Name search fails; TIN lookup and direct reads continue |
| TruAuth unavailable | Authenticated routes return `503`; public reads continue |
| eTrade portal unavailable | Known TINs still served; misses queue; worker pauses |
| AddisBiz unavailable | Existing records remain; crawl pauses |
| Crawler stopped | Registry keeps serving; new coverage and fills stop |
| Admin queries slow | Queries are paginated and time-bounded to protect the public path |

---

## 15. Documentation map

| Document | Contents |
|---|---|
| [`server/README.md`](server/README.md) | Backend structure, API examples, local workflow, crawler detail |
| [`server/README-registry.md`](server/README-registry.md) | eTrade cache runbook: processes, budgets, TLS, recheck policy |
| [`web/README.md`](web/README.md) | Consumer app setup and structure |
| [`specs/001-business-registry-backend/`](specs/001-business-registry-backend/) | Registry specification, plan, and OpenAPI contract |
| [`specs/002-business-onboarding/`](specs/002-business-onboarding/) | Claim, profile, completion, and publish specification |
| [`docs/superpowers/specs/`](docs/superpowers/specs/) | Design documents for ingestion, eTrade, admin, and deployment |
| [`docs/superpowers/plans/`](docs/superpowers/plans/) | Implementation plans |
| [`docs/runbooks/`](docs/runbooks/) | Deployment and admin operations |

---

## Contributing

- Backend changes: run `go build ./...`, `go vet ./...`, and `go test ./...` from
  `server/`.
- Frontend changes: run `npm run lint`, `npm run typecheck`, and `npm run build`
  from the relevant app directory.
- Schema changes: add a new goose migration; never edit an applied migration.
- New ingestion sources: implement an adapter under `server/internal/ingest/sources`
  and register it; reuse the shared spine rather than adding a new process model.
- Keep the public API contract in `specs/001-business-registry-backend/contracts/`
  in sync with handler changes.
