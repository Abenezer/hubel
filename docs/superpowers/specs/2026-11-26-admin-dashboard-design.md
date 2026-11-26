# Design: Hubel Admin Dashboard & Crawler Control

**Date:** 2026-11-26  
**Status:** Draft for approval  
**Feature area:** Internal operations — new `admin` web app, admin API, crawler control plane  
**Approach chosen:** A separate Next.js admin app talking to the existing Go API, with DB-backed crawler control and always-on `crawler serve` workers.

---

## 1. Summary

Hubel needs an internal operations surface: company coverage (claimed vs unclaimed), claim review, conflicts and ingestion quality, and control over the two crawlers (AddisBiz and eTrade). Today those operations are split between SQL, CLI commands, and process signals.

This design adds:

1. A separate, auth-gated Next.js app at `admin/`, deployed independently from the consumer app.
2. An `/api/v1/admin/*` API group in the existing Go API, guarded by the existing TruAuth `admin` role.
3. A crawler control plane in Postgres: desired state, an auditable command journal, and worker heartbeats.
4. A `crawler serve --source <name>` mode that keeps both crawler containers alive, honors control commands, and works without Docker/SSH access from the UI.
5. Read-only conflict/source inspection and claim review actions. Conflict resolution and match-candidate review remain out of scope for v1.

The consumer app continues to call the same Go API. Admin traffic is low-volume, read-mostly, paginated, and time-bounded; the admin frontend is a separate deployment, so no admin code ships to public users.

---

## 2. Status and intent

**Why now.** Two crawlers are producing canonical business rows with provenance, conflicts, and retry state. Operating them requires terminal access and process signals, and nobody can answer "how many companies are claimed, what did the crawlers do today, and what conflicts are open?" without writing ad-hoc SQL.

**What success looks like.**

- An admin can sign in with an existing TruAuth account that has the `admin` role.
- The overview answers coverage and crawler-health questions in one screen.
- An admin can start, pause, resume, and stop either crawler from the browser; the action is recorded and the worker acknowledges it.
- An admin can see run progress, queue counts, errors, budgets, ranges, and recent TIN probes.
- An admin can review pending claims (approve/reject with a reason) from the same app.
- Open conflicts and their candidate/chosen values are visible without changing them.
- None of this is reachable by the public, indexed by search engines, or able to slow the consumer API path in normal operation.

---

## 3. Goals and non-goals

### Goals

1. **Coverage dashboard:** totals for active businesses, claimed, unclaimed, pending claims, open conflicts, source mix, operational status, and today's additions.
2. **Company explorer:** paginated, filterable list and a detail view with source links, claims, provenance, conflicts, phones, categories, licences, and managers where present.
3. **Claim review:** list pending claims and approve/reject with an optional rejection reason, using the existing review service.
4. **Crawler control:** start/resume, pause, and stop each source; retry failed work and trigger reindex where supported; every command attributed and recorded.
5. **Crawler observability:** unified status per source — desired state, worker liveness, current run/activity, queue counts, throughput, ETA, request budget, recent errors, ranges, run history.
6. **Admin auth and audit:** every route server-side role-gated; every mutation attributed to a TruAuth user; no browser-held API keys.
7. **Operational safety:** commands persist across worker restarts, stale workers are visible, and a command never reports success until the worker consumes it.

### Non-goals (v1)

- Resolving `business_conflicts`, reviewing `business_match_candidates`, or merging businesses.
- Editing canonical business fields, manual company creation, or bulk import from the UI.
- Public, marketing, or customer-facing use.
- Real-time push updates (WebSocket/SSE). Polling is sufficient.
- Multi-role admin permissions beyond `admin` (e.g. separate reviewer/operator roles).
- Scheduled/cron crawls, autoscaling, or a general job scheduler.
- BI, exports, charts beyond the operational counters listed.
- Replacing the CLI for break-glass inspection. `status`, `retry`, `revalidate`, and `reindex` remain available.

### Anti-goals

These would make the feature a failure even if it technically works:

- A non-admin can reach any admin page or API.
- The app is indexed, linked from the public site, or served on the public host without auth.
- Admin queries noticeably degrade consumer API latency or search.
- "Running" is shown when no worker is alive.
- Stop silently destroys an in-progress page-crawl run without warning/confirmation.
- Admin v1 becomes a second source of truth for business identity.

---

## 4. Constraints

- **Backend:** Go 1.25, Fiber v2, pgx v5, goose migrations, sqlc for generated queries where established.
- **Auth:** TruAuth sessions and roles already wired through `internal/api/middleware` (`AuthMiddleware`, `RequireRole("admin")`). TruAuth exposes `GET {TRUAUTH_URL}/api/auth/get-session`; the login page URL is deployment config.
- **Crawlers:** one Go binary, `cmd/crawler`, with source registry and shared ingestion spine. Postgres is the only shared state.
- **Deployment:** Docker Compose for local/dev; containers for `api`, `typesense`, `postgres`, and crawler profiles. No orchestrator API is assumed.
- **Frontend:** consumer app is Next.js 16.1.2, React 19, Tailwind v4, HeroUI 2.8.7. The admin app should use the same stack unless there is a reason not to.
- **Data:** `businesses` currently holds directory and government rows; `memberships` and `membership_claims` define ownership; `business_conflicts` and `business_match_candidates` hold disagreement/review state; `crawl_runs`, `crawl_work`, `crawl_usage`, and `etrade_*` hold crawler state.
- **Public performance:** the admin API runs in the same Go process in v1. All admin queries must be paginated, indexed, and time-bounded; heavy aggregates may be cached.

---

## 5. What exists today (recon)

| Area | Current state | Consequence for this design |
|---|---|---|
| Admin auth | `AuthMiddleware` supports session cookie and Bearer key; `RequireRole("admin")` exists; `/api/v1/admin/claims/:id/review` and `/api/v1/admin/registry/*` are already guarded. | Reuse the same middleware and role; no new identity system. |
| Admin API | Only claim review and etrade registry status/source. No coverage, company list, conflict list, or crawler control endpoints. | Add an admin handler package and routes. |
| Crawler CLI | `run`, `status`, `retry`, `reindex`, `survey`, `revalidate`. AddisBiz is run-to-completion; eTrade is a long-running worker. | Add `serve` mode; keep existing commands. |
| Pause | SIGINT/SIGTERM cancels context; pagecrawl marks the run `paused`; eTrade returns cleanly. Start/resume is a CLI/docker action. | Control table + `serve` replaces signal-driven operations. |
| Crawler progress | AddisBiz: `crawl_runs` + `crawl_work` with counters, heartbeat, throughput, ETA. eTrade: `etrade_state`, probes, ranges, usage; no `crawl_runs` row for the sweep. | Admin needs a unified source status/document shape. |
| Workers | Compose runs `crawler` (addisbiz) and `crawler-etrade`; eTrade has `restart: unless-stopped`; AddisBiz does not. | Both become always-on `serve` containers with restart policy. |
| Claims | `membership_claims` with pending/approved/rejected/revoked; review service creates owner membership on approval. No admin list endpoint. | Add a list endpoint and UI; reuse review service. |
| Conflicts | `business_conflicts` rows with open/resolved status; `business_match_candidates` for identity review. No admin endpoint. | Read-only list/detail in v1. |
| Web | `web/` is a small scaffold with a server-side API client that forwards cookies or uses an API key. No auth UI, no shared component library beyond HeroUI. | A separate `admin/` app can be created cleanly; do not retrofit into `web/`. |

---

## 6. Approaches considered

### 6.1 Admin UI

| Approach | Pros | Cons |
|---|---|---|
| **A. Separate Next.js app (`admin/`)** | Full deployment/isolation from the consumer app; own hostname and firewall; no admin code in the public bundle; server-side session handling; same stack as `web/`. | One more container and deploy pipeline. |
| B. `/admin` route group in `web/` | One deploy; shared components. | Admin ships with public app; same host/cookie surface; deploy coupling; harder to firewall; public changes can break admin. |
| C. Vite SPA + static hosting | Cheapest hosting. | Cross-origin TruAuth cookies, CORS, no server-side secret/session handling; more auth plumbing and more ways to get it wrong. |

**Chosen: A.** The consumer app is still a scaffold, so there is nothing meaningful to reuse. Isolation is a stated requirement. A separate app is also the only option that can be IP-restricted independently.

### 6.2 Admin API

| Approach | Pros | Cons |
|---|---|---|
| **A. Extend the existing Go API under `/api/v1/admin/*`** | One auth path; reuses middleware, DB pool, repositories; low ops cost; admin traffic is small. | Admin load shares the API process; requires query discipline. |
| B. Separate `cmd/admin-api` binary | Stronger process isolation; can scale/deploy separately. | Second service, same DB, duplicated wiring; premature at current scale. |
| C. Admin app reads Postgres directly | Fastest to build simple reads. | Bypasses auth/domain rules; two data-access layers; rejected. |

**Chosen: A**, with handlers and data access in their own packages so B is a lift-and-shift later if load or compliance demands it.

### 6.3 Crawler control

| Approach | Pros | Cons |
|---|---|---|
| **A. DB desired state + command journal + `serve` mode** | Works across hosts; survives restarts; auditable; no Docker/SSH from the UI; reuses existing advisory locks and clean-pause paths. | Requires crawler changes and a small control-plane schema. |
| B. UI signals the process (Docker API, systemd, SSH) | Fastest demo. | Host-coupled, brittle, security-sensitive, fails with multiple workers or remote hosts. Rejected. |
| C. Message queue (Redis/NATS) | Decoupled, scalable. | New infrastructure and operational burden for two low-frequency sources. Rejected. |

**Chosen: A.** This is what "full control from the UI" requires.

---

## 7. Architecture

```
┌────────────────────────────────────────────────────────────┐
│ admin.<domain>  — separate Next.js app                     │
│  server components + small BFF route handlers              │
│  noindex, auth-gated, optional IP allowlist at the proxy   │
└───────────────────────┬────────────────────────────────────┘
                        │ server-side fetch, forwards session cookie
                        ▼
┌────────────────────────────────────────────────────────────┐
│ Go API (existing binary)                                   │
│  /api/v1/admin/*   AuthMiddleware + RequireRole("admin")   │
│  reads: Postgres (businesses, claims, conflicts, crawl_*)  │
│  writes: claim review + crawl_control + crawl_commands     │
└───────────────────────┬────────────────────────────────────┘
                        │
        ┌───────────────┴────────────────┐
        ▼                                ▼
┌──────────────────┐          ┌──────────────────────────────┐
│ Postgres         │          │ crawler serve --source X     │
│ canonical data   │◄─────────│ always-on worker             │
│ crawl_control    │  poll    │  reads desired state/commands│
│ crawl_commands   │  every   │  heartbeats every 10s        │
│ crawl_worker_state│  3s     │  runs/pauses/stops source    │
└──────────────────┘          └──────────────────────────────┘
```

**Key boundaries.**

- The admin app never connects to Postgres or TruAuth directly. It calls the Go API.
- The browser never holds an API key. The admin app forwards the TruAuth session cookie server-side.
- Crawlers never expose HTTP. They poll Postgres for intent and write progress and their own worker state.
- **Control-row ownership:** the admin API is the only writer of *operator intent* (`crawl_control.desired_state`). The worker may write `crawl_control` only for one guarded transition: turning `running` into `stopped` when an AddisBiz run completes, conditional on the control version it read at run start. Everything else the worker writes goes to `crawl_worker_state` and the source's own run state.
- The existing per-source advisory lock remains the single-writer guarantee.

---

## 8. Admin web app (`admin/`)

### 8.1 Shape

- New sibling app at `admin/`, its own `package.json`, no monorepo tooling in v1.
- Next.js App Router, TypeScript, Tailwind v4, HeroUI 2.8.7 (same as `web/` to avoid two design systems).
- `output: "standalone"` for a small container.
- Server components fetch data; client components handle filters, polling, and mutations.
- All pages are dynamic (`export const dynamic = "force-dynamic"`) so status data is never cached by Next.js.
- No shared package with `web/` yet. If a second consumer appears, extract a UI package then.

### 8.2 File layout (proposed)

```
admin/
  package.json
  next.config.ts                 # standalone + noindex headers
  Dockerfile
  src/
    app/
      layout.tsx                 # root; minimal HTML shell
      (admin)/
        layout.tsx               # requireAdmin + nav
        page.tsx                 # overview
        companies/page.tsx
        companies/[id]/page.tsx
        claims/page.tsx
        conflicts/page.tsx
        crawlers/page.tsx
        crawlers/[source]/page.tsx
        audit/page.tsx
      api/
        admin/
          sources/[source]/commands/route.ts
          claims/[claimId]/review/route.ts
      forbidden/page.tsx
      robots.ts
    lib/
      env.ts                     # HUBEL_API_URL, TRUAUTH_LOGIN_URL, ADMIN_BASE_URL
      api.ts                     # server-side fetch wrapper; forwards cookies
      auth.ts                    # requireAdmin(), getAdminIdentity()
      format.ts
    components/
      nav.tsx
      stat-card.tsx
      data-table.tsx
      source-controls.tsx
      status-pill.tsx
      confirm-dialog.tsx
      poll.tsx                   # client polling hook
```

### 8.3 Authentication and session flow

1. On any admin page, `requireAdmin()` calls `GET /api/v1/admin/me` on the Go API, forwarding the incoming `Cookie` header.
2. If the Go API returns `401`, redirect to `TRUAUTH_LOGIN_URL` with a validated `returnTo` pointing at `ADMIN_BASE_URL`.
3. If it returns `403`, render `/forbidden` with the signed-in email (if available from `/me`) and a sign-out hint. Do not redirect to login: the session is valid, the role is not.
4. If it returns `5xx` (including TruAuth unavailable), render an error page with a retry, not a login redirect.
5. If `200`, return the identity `{user_id, email, roles, permissions}` for the layout.
6. Every BFF mutation route also calls the Go API and forwards the cookie. The Go API enforces `admin`; the BFF never trusts the browser.
7. Go remains the authorization authority. Removing the `admin` role in TruAuth takes effect on the next API call: `GetSession` is not cached (only API-key validation is cached), so every request re-checks the role.

**Why not middleware/proxy-only?** A layout guard plus per-route enforcement is version-agnostic (Next 16 is moving middleware toward `proxy.ts`) and works for both page and API routes. It is also explicit: no route is protected by accident because it happens to match a matcher.

**Login URL unknown.** `TRUAUTH_LOGIN_URL` is required config. If unset in local development, the app shows a configuration error instead of guessing. The builder verifies the actual TruAuth login path and cookie domain during deployment.

**Cookie-scope fallback.** If the TruAuth session cookie is host-only (not shared across subdomains), the admin app can still be a separate deployment while being served under a path on the main origin (e.g. `https://hubel.<domain>/admin` proxied to the admin container). That keeps cookies same-origin without folding admin code into the consumer app. A dedicated subdomain is preferred when the cookie is domain-scoped; the deployment must choose one after checking TruAuth, not assume.

### 8.4 Pages and flows

**Overview (`/`)**

```
Hubel Admin                                    admin@hubel.…  [Sign out]
Overview   Companies   Claims   Conflicts   Crawlers   Audit
─────────────────────────────────────────────────────────────────────
Businesses 82,431     Claimed 1,204 (1.5%)     Unclaimed 81,227
Pending claims 37     Open conflicts 12        Added today 418

Source      Desired    Worker     Current run/activity     Today
etrade      Running    online     TIN 0012…  1,240 queued   8,912 / 30,000
addisbiz    Paused     online     run 4f2…   4,102 queued   0 / 100,000
─────────────────────────────────────────────────────────────────────
Latest runs table (source, status, started, completed, counters, errors)
```

**Companies (`/companies`)**

- Search by name (Postgres trigram, not Typesense), filter by claimed/unclaimed, data source, operational status, has-conflict, and merged/deleted visibility (default excludes).
- Columns: name, TIN, source(s), claimed badge, pending claim, open conflicts, operational status, updated.
- Pagination max 100; URL query params hold filters so links are shareable.
- Row click opens detail.

**Company detail (`/companies/[id]`)**

- Canonical fields with per-field provenance.
- Sources and last sync; link to raw source records.
- Claims history with status and reviewer.
- Open conflicts with candidate vs chosen values.
- Phones, categories, licences, managers where present.
- Actions: none on canonical data in v1; link to the claim review if pending.

**Claims (`/claims`)**

- Tabs: Pending (default), Approved, Rejected, Revoked.
- Pending list: business, requester user ID, requested time, and any prior claim history for the business.
- Approve / Reject actions with a confirmation dialog; reject requires a reason.
- Uses the existing `POST /api/v1/admin/claims/:claimId/review`.
- Shows the resulting owner membership on success and refreshes the row.

**Conflicts (`/conflicts`)**

- Read-only list of `business_conflicts`, default `status='open'`.
- Columns: business, field, candidate source/value, chosen source/value, rule, created.
- Filter by field/source/status; link to the business.
- No resolve action in v1.

**Crawlers (`/crawlers`)**

- One card per **crawler** source: `source_registry` rows with `kind IN ('page','api')` **and** a `crawl_control` row. `owner`, `manual`, and `unknown` are provenance labels, not crawlers, and are excluded.
- Each card: display name, kind, trust rank, enabled, desired state, worker liveness, current activity, today's budget.
- Detail page per crawler source (below). Unknown/not-seeded sources show a "no control row" warning instead of control buttons.

**Crawler detail (`/crawlers/[source]`)**

```
etrade   ● Running      worker online (last seen 3s ago)
Desired state: running   set by admin@… at 10:42   [Pause] [Stop]
─────────────────────────────────────────────────────────────────────
Today: 8,912 / 30,000 requests     Queue: 1,240     Running: 1
Failed: 8     Skipped: 22     Throughput: 1.8/s     ETA: 00:12:31
─────────────────────────────────────────────────────────────────────
Ranges (etrade): name, status, start–end TIN, cursor, hits, probes
Recent errors: TIN, status, HTTP, error, next attempt
─────────────────────────────────────────────────────────────────────
Commands: who, what, when, pending/consumed, result
[Retry failed] [Reindex]   (source-capability dependent)
```

- Polls status every 5s while the tab is visible; stops polling when hidden.
- After a control action, the button enters a pending state until the command is consumed or 30s elapse, then shows a warning with the last worker heartbeat.
- Stop always confirms and explains the consequence per source:
  - eTrade: halts claiming; ranges/probes persist; start continues.
  - AddisBiz: pauses the current run and cancels it; a later start begins a new run (with explicit "new run" confirmation if work remains).
- `retry`/`reindex` are shown only when the source supports them; they queue commands and do not change desired state.

**Audit (`/audit`)**

- Read-only command journal: source, command, actor, requested/consumed times, result/error.
- Filter by source and actor.
- Claim review audit remains in the claim rows (`reviewed_by_user_id`, `reviewed_at`) and is linked from the claim detail.

### 8.5 Data fetching and mutations

- Reads: server components call `hubelAdminFetch(path)`; it reads `cookies()` (async in Next 16) and forwards `Cookie`. No API key.
- Mutations from client components: call same-origin BFF routes under `/api/admin/*`; those handlers call Go with the forwarded cookie.
- BFF mutation routes validate:
  - `Content-Type: application/json`
  - `Origin` equals `ADMIN_BASE_URL` (or `Sec-Fetch-Site: same-origin`)
  - body size and known fields only
- On `401`, the client redirects to login. On `403`, it shows a forbidden toast and refreshes.
- No generic catch-all proxy. Only explicit admin endpoints are forwarded, so the admin app cannot become an open proxy to the Go API.
- Errors use a small `{error: {title, detail}}` shape in the app; the Go API keeps its existing problem-details shape.

### 8.6 Polling and freshness

- Overview and crawler pages: 5s.
- Claims/conflicts: manual refresh plus 30s.
- No optimistic success for control actions. The UI shows "requested" until the worker consumes the command, because that is the real state.
- If the worker is offline, the UI shows "command queued; worker offline" instead of spinning forever.

### 8.7 Noindex and non-public posture

- Root metadata: `robots: { index: false, follow: false }`.
- `app/robots.ts`: disallow all.
- `next.config.ts` response headers: `X-Robots-Tag: noindex, nofollow, noarchive`.
- No sitemap, no public links, no shared analytics that would leak admin URLs.
- Separate hostname (`admin.<domain>`); recommend TLS plus an IP allowlist or VPN at the reverse proxy as defense in depth.
- Optional HTTP basic auth at the proxy is allowed in addition to TruAuth, but not a substitute.

---

## 9. Admin API

### 9.1 Placement and auth

- New package `server/internal/admin` for data access and domain queries.
- New handlers in `server/internal/api/handlers/admin_*.go` (or one `admin.go` split by resource).
- Routes under `/api/v1/admin`, all with:

```go
admin.Use(middleware.AuthMiddleware(truAuthClient))
admin.Use(middleware.RequireRole("admin"))
```

- Existing `/admin/claims` and `/admin/registry` routes move under the same group or keep their current paths; both are already guarded. Do not duplicate routes.
- Every handler wraps its DB work in `context.WithTimeout(c.UserContext(), 5*time.Second)` (configurable constant) and sets a per-query `statement_timeout` where raw SQL is used.

### 9.2 Endpoints

All list responses: `{ "data": [...], "meta": { "page": 1, "per_page": 50, "total": 123 } }`. Single resources: `{ "data": {...} }`. Errors use the existing problem-details shape.

#### `GET /api/v1/admin/me`

Returns the identity and confirms the admin role. Used by `requireAdmin()`.

```json
{
  "data": {
    "user_id": "usr_…",
    "email": "admin@hubel.…",
    "roles": ["admin"],
    "permissions": []
  }
}
```

#### `GET /api/v1/admin/overview`

```json
{
  "data": {
    "businesses": {
      "total": 82431,
      "claimed": 1204,
      "unclaimed": 81227,
      "added_today": 418
    },
    "claims": { "pending": 37, "approved": 1204, "rejected": 12, "revoked": 3 },
    "conflicts": { "open": 12, "resolved_last_7d": 40 },
    "by_source": [
      { "source": "etrade", "count": 42110 },
      { "source": "addisbiz", "count": 40102 },
      { "source": "manual", "count": 219 }
    ],
    "by_operational_status": [
      { "status": "active", "count": 70211 },
      { "status": "unknown", "count": 12000 }
    ],
    "sources": [
      {
        "source": "etrade",
        "display_name": "eTrade",
        "desired_state": "running",
        "worker": { "online": true, "last_seen": "2026-11-26T10:42:03Z", "mode": "running" },
        "today": { "http_requests": 8912, "budget": 30000 },
        "queue": { "queued": 1240, "running": 1, "failed": 8, "skipped": 22 }
      }
    ]
  }
}
```

**Definitions (the source of truth for the whole app):**

- **Active business:** `deleted_at IS NULL AND merged_into IS NULL`.
- **Claimed:** an active business with either an owner membership or an approved claim:

```sql
EXISTS (SELECT 1 FROM memberships m
        WHERE m.business_id = b.id AND m.role = 'owner')
OR EXISTS (SELECT 1 FROM membership_claims c
           WHERE c.business_id = b.id AND c.status = 'approved')
```

- **Unclaimed:** active `total - claimed`.
- **Pending claims:** `membership_claims.status = 'pending'`.
- **Open conflict:** `business_conflicts.status = 'open'`.
- **Added today:** active businesses created since UTC midnight.
- **Source mix:** primary `businesses.data_source` (the row's origin), not every linked source. Linked-source counts belong on the company detail. This keeps the overview cheap and explainable.

#### `GET /api/v1/admin/companies`

Query params:

| Param | Values | Default |
|---|---|---|
| `q` | name/TIN search | — |
| `claimed` | `true`/`false` | all |
| `source` | `manual`/`etrade`/`addisbiz` | all |
| `status` | `active`/`inactive`/`suspended`/`closed`/`unknown` | all |
| `conflict` | `open` | all |
| `include_merged` | `true` | false |
| `include_deleted` | `true` | false |
| `page` | integer ≥ 1 | 1 |
| `per_page` | 1–100 | 50 |
| `sort` | `updated`/`created`/`name` | `updated` |

Search uses `normalized_name` trigram or exact TIN. It never calls Typesense, so admin search cannot affect the public search cluster.

#### `GET /api/v1/admin/companies/:id`

Returns the business, provenance per field, linked sources, claims, open conflicts, phones, categories, licences, and managers. Raw source payloads are not inlined; the detail links to `GET /admin/registry/tin/:tin/source` for etrade and a new read-only `GET /admin/companies/:id/source-records` endpoint for all sources.

#### `GET /api/v1/admin/claims`

Query params: `status` (`pending|approved|rejected|revoked`), `page`, `per_page`. Returns claim plus business name/TIN and requester ID. Ordered by `requested_at` ascending for pending (oldest first), descending otherwise.

#### `POST /api/v1/admin/claims/:claimId/review`

Existing endpoint. Body:

```json
{ "decision": "approve" | "reject", "rejection_reason": "optional for reject" }
```

Uses `ClaimReviewService`; approval creates the owner membership in one transaction. Keep the existing error semantics (`400` for non-pending/invalid decision). Add an audit line in the response; the review row already records `reviewed_by_user_id` and `reviewed_at`.

#### `GET /api/v1/admin/conflicts`

Query params: `status` (`open|resolved`), `field`, `source`, `page`, `per_page`. Returns business identity plus candidate/chosen values, sources, rule, and timestamps. Read-only.

#### `GET /api/v1/admin/sources`

Returns crawler sources only: `source_registry` rows with `kind IN ('page','api')` **and** a `crawl_control` row, joined to control, worker state, and today's usage. Provenance-only labels (`owner`, `manual`, `unknown`) are excluded.

#### `GET /api/v1/admin/sources/:source/status`

Unified source status. The handler branches on `source_registry.kind` and uses store readers, never a `Source` implementation (the API never calls a source):

- `kind='page'`: `ingeststore.LatestRun` + `RunStatus` for the latest (or latest incomplete) run.
- `kind='api'` (eTrade): the existing `etrade.Reader.Status` plus range/probe data.
- Both: `crawl_control`, `crawl_worker_state`, pending/recent commands, and today's `crawl_usage`.

This keeps `cmd/api` free of source construction and lets the same endpoint work if a future source is `kind='page'` or `kind='api'`.

Response sketch:

```json
{
  "data": {
    "source": "etrade",
    "display_name": "eTrade",
    "kind": "api",
    "trust_rank": 20,
    "enabled": true,
    "control": {
      "desired_state": "running",
      "note": "",
      "updated_by": "usr_…",
      "updated_at": "2026-11-26T10:42:00Z"
    },
    "worker": {
      "online": true,
      "worker_id": "crawler-etrade-1",
      "mode": "running",
      "env_enabled": true,
      "daily_budget": 30000,
      "current_run_id": null,
      "current_item": "TIN 0012345678",
      "last_seen": "2026-11-26T10:42:03Z",
      "note": ""
    },
    "today": { "http_requests": 8912, "budget": 30000 },
    "queue": { "queued": 1240, "running": 1, "failed": 8, "skipped": 22, "due_probes": 310 },
    "throughput_per_second": 1.8,
    "eta": null,
    "recent_errors": [],
    "ranges": [
      { "name": "core", "status": "active", "start_tin": 1, "end_tin": 1000000, "last_tin": 420000, "progress_percent": 42.0 }
    ],
    "latest_run": null
  }
}
```

**Status field definitions (read this before writing queries):**

- `worker.mode` is `running|paused|stopped|error|disabled|unknown`; `disabled` means `CRAWLER_ENABLED=false` in the *worker's* environment. The API never reads its own `CRAWLER_ENABLED`.
- `worker.env_enabled` and `worker.daily_budget` come from the worker's last heartbeat, not from API config. This avoids two processes disagreeing about the budget.
- `online` is `last_seen > now - 60s`.
- **AddisBiz queue** is taken from the latest **incomplete** run if one exists, otherwise the latest run; the response labels which via `latest_run.id` and `latest_run.status`. Counts are `crawl_work` rows: `queued`, `running`, `failed`, `skipped`.
- **eTrade queue**: `queued` = `etrade_tin_fetch_jobs` rows with `status='queued'`; `running` = jobs `status='running'`; `failed`/`skipped` = `etrade_tin_probes` totals for those statuses; `due_probes` = probes with `next_attempt_at <= now()` that the worker has not yet enqueued. Do not add jobs and due probes together; they overlap after the worker's five-minute enqueue pass.
- **AddisBiz throughput/ETA** comes from the existing `RunStatus` (completed index+detail items over elapsed time; remaining queued+running over that rate).
- **eTrade throughput/ETA**: there is no meaningful global ETA for an open-ended range sweep, so `eta` is `null`. Show `throughput_per_second` as probes completed in the last hour divided by 3600, and show per-range `progress_percent` from `last_tin`/`start_tin`/`end_tin`. Do not invent a sweep-wide ETA.
- `latest_run` is populated for page sources only; eTrade has no `crawl_runs` row and returns `null`.

#### `GET /api/v1/admin/sources/:source/runs`

Paginated run history for page sources. eTrade has no `crawl_runs` rows; in v1 the endpoint returns an empty list with a note and the crawler detail page shows range/probe activity from the status endpoint instead. Do not invent a run table for eTrade in v1.

#### `POST /api/v1/admin/sources/:source/commands`

Body:

```json
{
  "command": "start" | "pause" | "stop" | "retry" | "reindex",
  "args": { "mode": "auto" | "new" },
  "reason": "optional operator note"
}
```

Behavior:

- Validate the source is a **crawler**: it has a `crawl_control` row and `source_registry.kind IN ('page','api')`. `owner`, `manual`, and `unknown` are rejected with `400`.
- Validate the source is enabled in `source_registry`.
- For `retry`/`reindex`, require `source_registry.supports_retry` / `supports_reindex`; otherwise return `400` with the unsupported capability. The API uses these DB flags, not Go interfaces, because it never constructs a source.
- If the worker has reported `env_enabled=false` within the last 60s, reject `start` with `409` and a clear "disabled by CRAWLER_ENABLED" detail. If the worker is offline, accept the command but return a warning that it will apply when a worker connects.
- `start` → `crawl_control.desired_state='running'`, `version = version + 1`.
- `pause` → `desired_state='paused'`, `version = version + 1`.
- `stop` → `desired_state='stopped'`, `version = version + 1`.
- `retry`/`reindex` → do not change desired state or version; queue the command. `retry` accepts optional `args.run_id`; default is the latest run for page sources.
- Insert `crawl_commands` with `requested_by = identity.UserID` in the same transaction as the control update.
- Deduplicate an identical unconsumed command for the same source (return the existing one) to prevent double-click spam.
- Return `202 Accepted` with the command row and the updated control state.
- The worker is the only consumer; consumption is recorded in `consumed_at/consumed_by/result/error`.

`start` semantics for AddisBiz:

- `mode: "auto"` (default): resume an incomplete run if one exists; otherwise create a new run.
- `mode: "new"`: cancel any incomplete run and create a new one. The UI requires explicit confirmation and explains that queued work from the old run will not carry over.

`stop` semantics for AddisBiz:

- The worker pauses the active run, then marks it `cancelled`. Queued work remains in the old run for audit; a later `start` creates a new run. The UI warns about this.

#### `GET /api/v1/admin/commands`

Paginated audit log with `source`, `command`, `requested_by`, `consumed_at`, `result`, `error`. Default newest first.

### 9.3 Performance rules

- Max `per_page` 100.
- Every list query has a stable `ORDER BY` and uses existing indexes; add only the indexes listed in §13.
- Overview runs as a small number of aggregate queries, not one query per business. In-process cache for 15–30s is acceptable because coverage counters do not need second-level freshness. Start without cache; add a tiny TTL if p95 becomes a concern.
- Company name search uses `idx_businesses_normalized_name_trgm`; never fan out to Typesense.
- Raw source record payloads are fetched only on detail pages, not in lists.
- Heavy detail pages (licences/managers) are capped (e.g. latest 50) with a "load more" path if needed.
- Admin requests get a 5s context timeout. If a query times out, return `503` with a retry hint rather than holding the connection.
- Optional future isolation: same handlers served by a second `cmd/admin-api` container using the same packages, or a read replica. Not v1.

---

## 10. Crawler control plane

### 10.1 State model

**Desired state** is operator intent. **Worker state** is observed reality. **Commands** are the audit trail and the wake-up signal. The UI shows both; it never infers success from desired state alone.

```
crawl_control (one row per source)
  desired_state: running | paused | stopped
  version BIGINT (optimistic guard for worker completion)
  note, updated_by, updated_at

crawl_commands (append-only)
  command: start | pause | stop | retry | reindex
  args JSONB, requested_by, requested_at
  consumed_at, consumed_by, result, error

crawl_worker_state (one row per source)
  worker_id, mode: running|paused|stopped|error|disabled|unknown
  env_enabled, daily_budget
  current_run_id, current_item, note, last_seen
```

Why both control and worker state: a command can be queued while the worker is offline. Desired state says what should happen; worker state says whether anyone is actually doing it. The dashboard surfaces the gap ("command queued; worker offline") instead of lying.

**Who writes what.**

| Field | Writer | Rule |
|---|---|---|
| `crawl_control.desired_state`, `version` | Admin API | Every command that changes intent increments `version` in the same transaction as the command insert. |
| `crawl_control` completion transition | Worker | Only `running → stopped` after an AddisBiz run completes, with `WHERE version = <version read at run start>`; 0 rows means an operator changed intent and the worker backs off. `updated_by='worker:<id>'`. |
| `crawl_commands` insert | Admin API | Immutable audit row. |
| `crawl_commands` consumption | Worker | `consumed_at`, `consumed_by`, `result`, `error` only. |
| `crawl_worker_state` | Worker | Upsert every 10s; the only source of liveness and reported environment/budget. |
| `crawl_runs` status | Page driver, plus worker reconciliation when desired state is not running | The driver's existing `paused/completed/cancelled` writes remain authoritative; reconciliation only fixes rows left `running` by a dead worker. |

The worker never writes `paused` or `stopped` intent. SIGTERM pauses the run and the worker heartbeat, but leaves desired state alone so a container restart resumes if the operator still wants it running.

### 10.2 Migration (009)

```sql
-- +goose Up
CREATE TABLE crawl_control (
    source TEXT PRIMARY KEY REFERENCES source_registry(source),
    desired_state TEXT NOT NULL DEFAULT 'stopped'
        CHECK (desired_state IN ('running', 'paused', 'stopped')),
    version BIGINT NOT NULL DEFAULT 1,
    note TEXT NOT NULL DEFAULT '',
    updated_by TEXT NOT NULL DEFAULT 'system',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE crawl_commands (
    id BIGSERIAL PRIMARY KEY,
    source TEXT NOT NULL REFERENCES source_registry(source),
    command TEXT NOT NULL
        CHECK (command IN ('start', 'pause', 'stop', 'retry', 'reindex')),
    args JSONB NOT NULL DEFAULT '{}',
    requested_by TEXT NOT NULL,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    consumed_at TIMESTAMPTZ,
    consumed_by TEXT,
    result TEXT,
    error TEXT
);

CREATE INDEX idx_crawl_commands_pending
    ON crawl_commands(source, requested_at)
    WHERE consumed_at IS NULL;
CREATE INDEX idx_crawl_commands_source_requested
    ON crawl_commands(source, requested_at DESC);

CREATE TABLE crawl_worker_state (
    source TEXT PRIMARY KEY REFERENCES source_registry(source),
    worker_id TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'unknown'
        CHECK (mode IN ('running', 'paused', 'stopped', 'error', 'disabled', 'unknown')),
    env_enabled BOOLEAN NOT NULL DEFAULT true,
    daily_budget BIGINT NOT NULL DEFAULT 0,
    current_run_id UUID,
    current_item TEXT,
    note TEXT NOT NULL DEFAULT '',
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The admin API validates retry/reindex from data, not from Go interfaces it
-- cannot construct. Both current crawlers support both.
ALTER TABLE source_registry
    ADD COLUMN supports_retry BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN supports_reindex BOOLEAN NOT NULL DEFAULT false;

UPDATE source_registry
SET supports_retry = true, supports_reindex = true
WHERE source IN ('addisbiz', 'etrade');

-- Seed intent so behavior is explicit after the migration.
INSERT INTO crawl_control (source, desired_state, note, updated_by) VALUES
    ('etrade', 'running', 'migrated from the always-on etrade worker', 'system'),
    ('addisbiz', 'stopped', 'migrated from the run-to-completion addisbiz worker', 'system')
ON CONFLICT (source) DO NOTHING;

-- Coverage dashboard support.
CREATE INDEX IF NOT EXISTS idx_businesses_active
    ON businesses (id)
    WHERE deleted_at IS NULL AND merged_into IS NULL;
```

`+goose Down` drops `crawl_commands`, `crawl_worker_state`, and `crawl_control`, drops `idx_businesses_active`, and drops the two `source_registry` columns. Safe: no canonical data depends on them.

**Notes.**

- `crawl_control` seeds only existing sources. A future source must insert its own row or be treated as `stopped` by the worker.
- `crawl_worker_state.mode` describes the worker, not the run. Run status stays in `crawl_runs` (page sources) or range/probe state (eTrade).
- No cron or scheduler table in v1.

### 10.3 `crawler serve` mode

New command in `cmd/crawler`:

```bash
crawler serve --source addisbiz
crawler serve --source etrade
```

Flags: `--poll 3s` (default), `--worker-id` (default hostname+pid), `--once` for tests.

`serve` runs **three concurrent responsibilities**; the design only works if they are separate:

```
Goroutine 1 — run loop (main):
  startup reconciliation (see below)
  loop:
      read control (source, desired_state, version)
      if env disabled or desired_state != running:
          report mode paused/stopped/disabled; sleep poll; continue
      runCtx = context with cancel
      run the source:
          page source: mode auto (resume incomplete, else new)
          etrade: normal worker loop
      runCtx finished:
          inspect the run's final status (page sources)
          completed  -> guarded transition running->stopped; idle until operator starts
          paused     -> if usage >= daily budget, sleep until next UTC midnight
                        else exponential backoff 1m..15m; then loop
          cancelled  -> idle; operator must start
          failed     -> backoff and heartbeat the error note
          etrade nil -> if desired still running, sleep poll; else idle
Goroutine 2 — supervisor (every poll interval):
  heartbeat crawl_worker_state every 10s (stays fresh while a long run blocks)
  read control.desired_state/version every poll:
      if it changed from running: cancel runCtx (pause/stop)
      if it changed to running: nothing; goroutine 1 will pick it up
  update current_run_id/current_item by querying the newest incomplete
  run / etrade state; this is best-effort, never blocks the run
  consume start/pause/stop commands immediately (idempotent; control is the
  real intent) and mark them consumed with result already_running/noop/applied
Goroutine 3 — command executor (serial):
  claim one retry/reindex command atomically
  execute via the source capability / Reindexer with its own timeout
  record result/error; repeat
```

**Why three goroutines:** eTrade's `Worker.Run` never returns while healthy and an AddisBiz run can last hours. A single blocking loop would leave heartbeats stale, never consume `retry`/`reindex`, and never notice pause. The supervisor does not run the source; the command executor does not block the supervisor; heartbeat keeps the UI honest during long work.

Important details:

- **The source owns its lock.** `serve` does not call `TryLock` itself; the existing `pagecrawl` and eTrade `Worker.Run` do. This avoids double-locking on the same pool connection. If the lock is held, the source returns/rejects, `serve` reports lock contention in the heartbeat, and retries after the poll interval.
- **Pause latency:** the supervisor runs every 3s and cancels the run context. The existing clean-pause path then marks the page run `paused`, releases the lock, and returns. An in-flight HTTP request is aborted; its work item stays retryable (at-least-once).
- **Stop latency:** same cancellation, followed by `CancelRun` for page sources. eTrade has no run row; stopping means "do not claim the next job", and its range cursor/probe state persists.
- **Completion for AddisBiz:** a completed run performs the guarded `running → stopped` transition using the `version` read at run start. `serve` does not immediately start a new run, because a fresh full crawl is an operator decision. Clicking Start then resumes or creates a run based on `mode`.
- **Budget exhaustion:** the supervisor does not spin. When the page driver pauses because usage reached the budget, goroutine 1 checks `crawl_usage` against the worker's configured budget and sleeps until the next UTC midnight (waking periodically to honor pause/stop). It does not treat a budget pause as completion. The same rule applies to eTrade, whose worker already sleeps until midnight; `serve` leaves that logic intact.
- **SIGTERM:** treated as pause, not stop. The worker marks the page run paused (existing behavior), heartbeats `paused`, and exits 0. Container restart resumes if desired state is still `running`.
- **Kill switch precedence:** `CRAWLER_ENABLED=false` (existing env) forces the worker to report `mode='disabled'`, `env_enabled=false`, and not claim work, regardless of `desired_state`. The UI shows "disabled by environment" and disables start. This keeps an emergency brake that does not depend on the database.
- **Single worker per source:** the advisory lock plus one rolled-out container. A second worker idles and reports lock contention; it does not steal work.

**Sleeps are control-aware.** Every backoff/budget/idle sleep in goroutine 1 wakes at least every poll interval (or on a control change) so a new start/stop is honored promptly. Do not use a raw `time.Sleep` until midnight.

**Startup reconciliation (before the first run):**

- If `desired_state='paused'` and a page run is still `running` (the worker was offline when pause was pressed), mark it `paused`.
- If `desired_state='stopped'` and a page run is still `running`, mark it `cancelled`.
- If `desired_state='running'` and a run is `running`, the existing lease reclaim in `pagecrawl.Run` handles stale work; do not create a second run.
- If `desired_state='running'` and a run is `paused`, resume it (mode auto).
- Never reconcile by changing `crawl_control`; reconciliation writes run status only.

This is what prevents the dashboard from showing a healthy "running" run after an operator stopped the crawler while it was offline.

### 10.4 Per-source semantics

| Action | AddisBiz (page source) | eTrade (continuous worker) |
|---|---|---|
| Start (auto) | Resume an incomplete run if present; otherwise create and seed a new run. | Continue sweeping due TINs/ranges; cache-through jobs are also processed. |
| Start (new) | Cancel the incomplete run, create a new run, re-seed. Warn in UI. | Not applicable; hidden in UI. |
| Pause | Cancel context; run becomes `paused`; queued work stays. | Cancel context; release the current job; ranges/probes persist. |
| Stop | Pause, then mark the run `cancelled`; later start creates a new run. | Same as pause at the process level, but desired state stays `stopped` so it does not auto-resume. |
| Retry | Reset failed work items for the current/latest run (existing `Retryer`). | Require failed probes (existing `revalidate`/`SourceRetry` semantics). |
| Reindex | Existing reindex command for published businesses. | Same. |
| Completion | Run reaches `completed`; desired state becomes `stopped` with a note. | Never completes; idles and waits for work. |
| Budget | Shared daily budget; exhaustion pauses and resumes next UTC day. | Existing budget + priority reserve logic, unchanged. |

### 10.5 Command lifecycle

1. Admin API inserts a command and updates control in one transaction.
2. The worker has two consumers:
   - the **supervisor** consumes `start|pause|stop` immediately (state is already the real intent; the command is audit/wake-up);
   - the **command executor** consumes `retry|reindex` serially. These can run while the source is paused or running; they do not take the source advisory lock.
3. Each consumer claims one command atomically, restricted to its command types:

```sql
UPDATE crawl_commands
SET consumed_at = NOW(), consumed_by = $2, result = 'running'
WHERE id = $1 AND consumed_at IS NULL
RETURNING *;
```

The supervisor selects `command IN ('start','pause','stop')`; the executor selects `command IN ('retry','reindex')`. `consumed_at IS NULL` makes the claim idempotent under a crash/restart.

4. Worker applies the command:
   - start/pause/stop: control state is already set; the command is mostly an audit/wake-up event. Applying it is idempotent.
   - retry: invoke `Retryer` / `SourceRetrier` (or return `unsupported` if the registry flag is false).
   - reindex: invoke the `cmd/crawler` `Reindexer` for the source. `serve` builds the full runtime (repository, Typesense searcher, indexer, reindexer), so it does not need a restart to reindex.
5. Worker writes the final command result (`ok` / `error` / `unsupported`) and keeps heartbeating.
6. Admin UI polls `/commands` or `/status` and shows pending/consumed.

**At-least-once.** If a worker crashes after applying a retry/reindex but before recording consumption, the command may run again after restart. Both operations are idempotent or safe to repeat. Start/pause/stop are trivially idempotent. Do not rely on exactly-once.

**No command expiry in v1.** An unconsumed command stays visible as pending until a worker consumes it or an operator stops caring. Add explicit cancellation only if this becomes noisy.

### 10.6 Liveness

- The supervisor upserts `crawl_worker_state` every 10s, even while a long run is in flight. This is the only reason a healthy long run stays "online".
- Admin treats `online = last_seen > now - 60s`.
- A stale worker with desired state `running` renders as "running, worker offline" with the last heartbeat, not as healthy.
- `mode='disabled'` plus `env_enabled=false` means the worker's environment kill switch is on; the UI disables start and explains why.
- `daily_budget` is the budget the worker is actually enforcing, so the UI never shows a budget from the API's environment.
- `crawl_runs.last_heartbeat_at` and `etrade_state.last_seen` remain source-specific signals for progress; the shared row is the control-plane liveness source.

### 10.7 Crash recovery

- Page sources already reclaim `running` work older than `CRAWLER_LEASE_TIMEOUT` (15m) on resume.
- On `serve` restart, the same resume path runs, plus the startup reconciliation in §10.3 (paused/stopped intent fixes a run left `running` by a dead worker).
- If a command was consumed but the worker died before applying it, the control state still reflects the requested intent, so the next worker reconciles to it. Retry/reindex commands may need re-issuing; the UI shows the consumed result if recorded.
- The completion transition is guarded by `crawl_control.version`. If an operator pressed start/stop while the run was finishing, the worker's update affects 0 rows and does not overwrite the operator's newer intent.
- If `crawl_control` is missing for a source, `serve` treats it as `stopped` and logs a warning; it does not create a row. Only the migration/seed and admin API create rows.

---

## 11. Crawler code changes

| File/area | Change |
|---|---|
| `server/internal/admin/` (new) | Data access for overview counts, company list/detail, claims list, conflicts list, crawler source list/status assembly, run history, and command insert/dedupe. Uses raw pgx or sqlc; no `Source` construction. |
| `server/cmd/crawler/main.go` | Add `serve` command; keep `run/status/retry/reindex/survey/revalidate`. `serve` uses a new `serveNeeds = runNeeds \| needReindexer` so it can execute a queued reindex without a restart. |
| `server/cmd/crawler/serve.go` (new) | Three-goroutine serve loop (§10.3): run loop, supervisor/heartbeat, serial retry/reindex executor; startup reconciliation; signal handling. |
| `server/internal/ingest/control/` (new) | Store interface + Postgres implementation: `DesiredState`, `SetDesiredStateWithVersion`, `CompleteRunGuarded`, `PendingCommands`, `ConsumeCommand`, `RecordResult`, `Heartbeat`, `WorkerState`. |
| `server/internal/ingest/pagecrawl/driver.go` | Add `modeAuto`: resume an incomplete run if present, else create; otherwise no change to the crawl loop. The supervisor cancels the context, reusing the existing pause path. A helper reads the final run status/version for completion and budget decisions. |
| `server/internal/ingest/store/status.go` | Add `ListRuns(ctx, source, page, perPage)` for the admin run-history endpoint; keep `LatestRun`/`IncompleteRun` as they are. |
| `server/internal/ingest/sources/etrade/worker.go` | No loop change; cancellation already exits cleanly and releases the job. Ensure its heartbeat stays accurate when paused/disabled. |
| `server/internal/ingest/sources/etrade/store.go` + queries | Add the admin status reads that do not exist yet: fetch-job counts by status, probes completed in the last hour (for rate), and due-probe count. Keep `Status` backward compatible; extend the payload or add a separate `AdminStatus`. |
| `server/cmd/crawler/indexer.go` | No change to the reindexer itself; the serve command executor invokes it for `reindex` commands. |
| Compose | `crawler` and `crawler-etrade` use `serve` and `restart: unless-stopped`; both under the existing `crawler` profile. `serve` therefore requires Typesense to be reachable, as the existing `run` path already does. |

**Capability detection.** The admin API never constructs a source. It reads `source_registry.kind` and the new `supports_retry`/`supports_reindex` flags to decide which commands are valid, and it reads status through `ingeststore` (page) or the already-injected `etrade.Reader` (api). The crawler is the only process that holds `Source` implementations and therefore the only process that can execute retry/reindex. This preserves the existing rule that `cmd/api` never calls a source.

---

## 12. Claim review

- Reuse `membership.ClaimReviewService`; do not invent a second review path.
- Approval is transactional: claim status + owner membership + audit fields. The existing approver already does this; verify the transaction boundary in tests.
- Rejection requires a reason in the UI; the API keeps it optional for backward compatibility but the admin form enforces it.
- Only `pending` claims can be reviewed; the service returns `ErrInvalidClaimStatus` otherwise.
- The pending list is oldest-first; after a decision, refetch the list and the overview counters.
- No bulk review in v1; no undo UI. Revocation is a future action (the table supports it).
- Claim review writes `reviewed_by_user_id`; the UI shows the reviewer and timestamp.

---

## 13. Schema and indexes

Only migration `009_admin_control.sql` (or similarly numbered) in v1:

- `crawl_control` (`desired_state`, `version`, `note`, `updated_by`, `updated_at`), `crawl_commands`, and `crawl_worker_state` (`mode` including `disabled`, `env_enabled`, `daily_budget`, current activity, `last_seen`) as in §10.2.
- `source_registry.supports_retry` and `source_registry.supports_reindex`, seeded true for `addisbiz` and `etrade`.
- `idx_businesses_active` partial index for coverage counts.
- Existing indexes cover the rest:
  - `idx_businesses_tin`, `idx_businesses_data_source`, `idx_businesses_operational_status`
  - `idx_businesses_normalized_name_trgm`
  - `idx_membership_claims_status`, `idx_membership_claims_business_id`
  - `idx_memberships_role`, `idx_memberships_business_id`
  - `idx_business_conflicts_open`, `idx_business_conflicts_business_field_status`
  - `idx_business_source_records_source_tin`, `idx_business_source_records_business_id`
  - `idx_crawl_work_claim`, `idx_crawl_runs` (primary key/source lookups)
  - `idx_etrade_tin_probes_next_attempt_at`, `etrade_crawl_ranges` indexes

Add indexes only after `EXPLAIN` shows a need; the above is intentionally conservative.

---

## 14. Security and audit

- **Authorization:** every `/api/v1/admin/*` route uses session-or-key auth plus `RequireRole("admin")`. No client-side-only checks.
- **Session forwarding:** the admin app forwards the browser's TruAuth cookie server-side. No API key in the browser; no admin token in `localStorage`.
- **CSRF:** BFF mutations require JSON content type and same-origin `Origin`/`Sec-Fetch-Site`; Go admin mutations can add the same origin check via config (`ADMIN_ALLOWED_ORIGINS`) as defense in depth. If cookies are `SameSite=Lax`, cross-site POSTs do not carry them anyway.
- **No public exposure:** separate host, noindex headers, `robots.txt` disallow, no links, optional IP allowlist/VPN at the proxy.
- **Audit:** `crawl_commands` records every crawler command with actor/time/result; claim reviews already record reviewer/time. No separate audit table in v1.
- **Least data:** lists return only the columns needed; raw payloads and manager/licence details stay on detail pages. No new PII is introduced.
- **Logging:** do not log cookies, tokens, or full source payloads. Log command IDs, actor IDs, and source names.
- **Rate limiting:** dedupe identical pending commands; add a simple per-actor mutation limit (e.g. 10/min) if abuse is a concern. Not a v1 blocker.

---

## 15. Performance isolation

- Admin frontend is a separate deployment; no admin JS/CSS ships to the consumer app.
- Admin API shares the Go process in v1 but is low-volume and read-mostly.
- Every admin query is paginated (≤100), indexed, and wrapped in a 5s timeout.
- Company search uses Postgres trigram, not Typesense, so admin search cannot affect the public search cluster.
- Overview aggregates are a handful of indexed counts; add a 15–30s in-process cache if needed. A materialized stats table is a future option, not v1.
- Detail endpoints cap nested collections; raw payloads are fetched only on demand.
- The crawler control writes are tiny row updates/inserts.
- If admin load ever matters, the same handler/data packages can run in a separate `cmd/admin-api` container or against a read replica. The design keeps that door open.

---

## 16. Deployment and configuration

### Admin app

Environment (server-side only):

| Variable | Purpose |
|---|---|
| `HUBEL_API_URL` | Go API base URL (e.g. `http://api:3000`). |
| `TRUAUTH_LOGIN_URL` | TruAuth login page, with a validated `returnTo` back to the admin app. |
| `ADMIN_BASE_URL` | Public admin origin, used for redirects and same-origin checks. |
| `PORT` | Default 3001. |

- Dockerfile: multi-stage Next.js build, `output: "standalone"`, non-root runtime.
- Compose service `admin` on 3001; reverse proxy routes `admin.<domain>`.
- No database credentials, no Typesense credentials, no TruAuth secret.

### Go API

- No new required env. Add optional `ADMIN_QUERY_TIMEOUT` (default 5s) and `ADMIN_ALLOWED_ORIGINS` if the origin check is implemented.
- Migration 009 runs at API startup via the existing migration runner.

### Crawler

| Variable | Purpose |
|---|---|
| `CRAWLER_SERVE_POLL_INTERVAL` | Control poll interval (default 3s). |
| `CRAWLER_WORKER_ID` | Optional stable worker identity; default hostname+pid. |
| `CRAWLER_ENABLED` | Existing kill switch; false reports `mode='disabled'`, `env_enabled=false`, and claims no work regardless of desired state. |
| `CRAWLER_DAILY_REQUEST_BUDGET` | Existing per-source budget; `serve` reports it in `crawl_worker_state.daily_budget` so the UI shows the enforced value. |

Compose:

```yaml
crawler:
  command: ["serve", "--source", "addisbiz"]
  restart: unless-stopped
crawler-etrade:
  command: ["serve", "--source", "etrade"]
  restart: unless-stopped
```

Both remain under the `crawler` profile so a plain `docker compose up` does not start them accidentally. `serve` constructs the full crawler runtime (including repository, searcher, indexer, reindexer), so Typesense must be reachable exactly as it already is for `run`.

### Rollout order

1. Migration 009 + control package + tests (inert until used).
2. Admin API endpoints with auth tests; verify with an admin session.
3. `serve` mode; switch compose; verify start/pause/stop against a non-production source or `CRAWLER_ENABLED=false`. The migration seeds AddisBiz as `stopped`, so an operator must explicitly start it once after the switch; eTrade seeds as `running` to preserve its current always-on behavior.
4. Admin app shell + auth + read-only pages.
5. Control actions + claim review.
6. Runbook update; remove signal-based pause instructions as the primary path.

**Rollback:** revert compose to `run`, deploy the previous API (new routes are additive), take down the admin app. Migration 009 tables are inert; Down drops them. No canonical data is touched.

---

## 17. Testing strategy

### Go

- **Control store integration tests** (testcontainers, existing pattern):
  - desired-state transitions, version increment, and attribution
  - command insert/dedupe/consume ordering
  - atomic consume (`consumed_at IS NULL`) under concurrent workers
  - worker heartbeat upsert and stale detection
  - guarded completion: `WHERE version = <read version>` affects 0 rows after an operator change
- **Admin API handler tests** (Fiber `app.Test`, existing TruAuth stub pattern):
  - no session → 401
  - valid session without `admin` → 403
  - admin → 200
  - overview counts with seeded businesses/claims/conflicts
  - claimed definition (owner membership vs approved claim vs neither)
  - company filters/pagination/search
  - claims list + review (approve creates membership; non-pending fails)
  - conflicts list is read-only and filters correctly
  - command creation updates control and dedupes
  - non-crawler sources (`owner`/`manual`/`unknown`) rejected
  - retry/reindex rejected when the registry capability flag is false
  - `start` rejected with 409 when a fresh heartbeat says `env_enabled=false`
  - eTrade status returns the defined queue/throughput fields and a null ETA; AddisBiz returns `latest_run` from the incomplete run when one exists
- **Serve loop tests** (fake source + fake control store):
  - start runs; pause cancels within the poll interval; worker state becomes paused
  - stop cancels and marks a page run cancelled
  - start after pause resumes; start with `mode=new` replaces an incomplete run
  - **heartbeat stays fresh and retry/reindex commands are consumed while a blocking run is in flight**
  - completion sets desired state stopped with a note, and does not overwrite a newer operator start/stop
  - pause/stop pressed while the worker was offline is reconciled on restart (stale `running` run → `paused`/`cancelled`)
  - budget-exhausted pause waits instead of tight-looping; a paused run is not mistaken for completion
  - lock contention idles and retries
  - `CRAWLER_ENABLED=false` reports `mode=disabled`, `env_enabled=false`, claims no work
  - SIGTERM pauses and exits 0
- **Claim review transaction test:** approval writes status + owner membership + reviewer atomically.

### Admin app

- `npm run lint`, `npx tsc --noEmit`, `npm run build` in CI.
- Component-level tests only where logic is non-trivial (status formatting, command pending state).
- Optional Playwright smoke with a mocked Go API: login redirect, overview render, claim approve, crawler pause confirmation. Add it if the project gets a test runner; not required for the first slice.
- Manual staging check: seed 3 businesses (claimed, unclaimed, conflict), 1 pending claim, 1 open conflict; sign in as admin; verify counts and each action.

### Verification evidence before calling it done

- `go test ./...` in `server/`.
- `npm run build` in `admin/`.
- An end-to-end runbook check on staging: start/pause/stop each source, observe command audit and worker heartbeat, and confirm a non-admin account gets 403 on every admin endpoint.

---

## 18. Failure modes and runbook

| Failure | Behavior | Operator action |
|---|---|---|
| Worker offline | Desired state persists; UI shows "worker offline" with last heartbeat. | Check container logs/restart. Command applies on reconnect. |
| Command queued, not consumed | UI shows pending with age. | Check worker liveness; restart; re-issue retry/reindex if needed. |
| Two workers for one source | Advisory lock lets one run; the other idles/logs contention. | Scale to one; check compose. |
| DB unavailable | Admin pages error; crawlers back off/exit per existing behavior. | Restore DB; commands persist. |
| Pause during a request | Context cancels the HTTP call; work is retried later. | None; expect some retries. |
| Stop during an AddisBiz run | Run pauses then cancels; queued work stays in the old run. | Start a new run explicitly; confirm warning. |
| Pause/stop while worker offline | Desired state persists; on reconnect the worker reconciles a stale `running` run to `paused`/`cancelled`. Until then the UI shows worker offline + stale run, not healthy. | Restart the worker; verify reconciliation. |
| Budget exhausted | Worker pauses and sleeps until the next UTC day (or honors stop), not a tight loop. | None; check budget/usage. |
| Env kill switch on | Worker reports `mode=disabled`, `env_enabled=false`; start is rejected/disabled. | Remove `CRAWLER_ENABLED=false` and restart. |
| Operator changes intent during run completion | Version guard stops the worker from overwriting the newer intent. | None; refresh status. |
| Claim reviewed twice | Service rejects non-pending with 400. | Refresh list. |
| Admin role removed | Go returns 403 on the next call; app shows forbidden. | Re-grant in TruAuth. |
| Admin URL leaks | Noindex + auth + separate host; no public links. | Rotate host/allowlist if needed. |

---

## 19. Decisions made (calls)

These are my calls, not requirements the user stated. Correct any that are wrong.

1. **Claimed** = owner membership OR approved claim; merged/deleted rows excluded. Primary `data_source` drives the overview source mix.
2. **Existing Go API** hosts admin endpoints; no separate admin API in v1, but handlers/data access stay package-isolated for a future split.
3. **Separate Next.js app** at `admin/`, same stack as `web/` (Next 16, React 19, Tailwind 4, HeroUI 2.8.7).
4. **Auth guard in the root layout + every BFF route**, not middleware-only. Go is the authorization authority.
5. **Polling**, not websockets: 3s worker control poll, 5s UI status poll, 30s lists.
6. **DB control plane** with desired state + append-only commands + worker heartbeat.
7. **`serve` mode** for both crawlers; existing `run/status/retry/reindex` stay for break-glass.
8. **AddisBiz completion sets desired state to stopped**; a new full run is an explicit operator action.
9. **Stop on AddisBiz cancels the run** after a clean pause; queued work stays in the canceled run for audit; start creates a new run.
10. **Conflicts read-only** in v1; no resolution/merge UI.
11. **Claim review included** in v1 using the existing service and endpoint.
12. **No Typesense** in admin search; Postgres trigram only.
13. **No API key in the browser**; session cookie forwarded server-side.
14. **No new audit table**; command journal + existing claim review fields.
15. **Pagination max 100**, 5s admin query timeout, overview cache optional and small.
16. **Noindex + separate hostname + optional proxy allowlist**; no public links.
17. **`serve` has three goroutines**: blocking run, supervisor (heartbeat + control + state commands), serial retry/reindex executor. A single loop cannot keep heartbeats fresh or consume commands during a long run.
18. **Control ownership**: API writes intent; the worker may only perform a version-guarded `running → stopped` completion transition. Everything else is worker state.
19. **Capability validation is data-driven** (`source_registry.kind`, `supports_retry`, `supports_reindex`), because the API never constructs a source.
20. **Long-running service commands execute in the crawler**, which gets a `serveNeeds` runtime including the reindexer; the API only queues them.
21. **Env kill switch is worker-reported** (`mode=disabled`, `env_enabled=false`), not inferred from API config.
22. **eTrade has no global ETA**; show probe rate and per-range progress. AddisBiz keeps the existing run ETA.
23. **Offline pause/stop is reconciled on worker restart**; until then the UI shows worker offline plus stale run, never healthy running.
24. **Budget pauses back off to the next UTC day**; a paused run is never mistaken for completion.

---

## 20. What is left to the builder

- Verify the real TruAuth login path, cookie domain, and how the `admin` role is granted. Set `TRUAUTH_LOGIN_URL` and `ADMIN_BASE_URL` accordingly.
- Choose exact UI composition/styling within the stack (tables vs cards, mobile behavior). The flows and data are fixed; the look is not.
- Decide whether admin queries use sqlc-generated queries or hand-written pgx. Follow the repo convention: sqlc for straightforward list/detail, raw SQL for aggregates if clearer.
- Tune indexes after `EXPLAIN` on realistic data; the listed indexes are a starting point.
- Decide whether to add a dev-only `fake` source for local control-plane testing without network access.
- Decide whether to implement the Go-side origin check now or rely on the BFF + SameSite cookies.
- Add Playwright when the admin app stabilizes; the first slice can ship with build + manual staging checks.
- Reverse proxy/hostname/TLS/IP allowlist specifics.
- Whether to show a lightweight 7-day trend later; not in v1.

---

## 21. Out of scope and future work

- Conflict resolution and match-candidate review/merge UI.
- Canonical business editing, manual creation, and bulk import from the admin.
- Reviewer/operator role separation and per-permission UI.
- Revoking claims, transferring ownership, and member management.
- Scheduled crawls, automatic retries beyond the existing worker logic, and job scheduling.
- Real-time push, notifications, and alerting integrations.
- Exports, BI dashboards, historical charts, and financial reporting.
- Public or customer-facing admin surfaces.
- A separate admin API binary or read replica (design-compatible, not built).
