# Hubel Admin Dashboard & Crawler Control — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship an internal admin app and API that report company coverage and crawler state, review claims, and start/pause/resume/stop both crawlers from the browser.

**Architecture:** A separate Next.js app at `admin/` calls new `/api/v1/admin/*` routes in the existing Go API. Crawlers become always-on `crawler serve` workers that poll a Postgres control plane (`crawl_control`, `crawl_commands`, `crawl_worker_state`); the API owns operator intent, the worker only reports state and performs one version-guarded completion transition.

**Tech Stack:** Go 1.25+ / Fiber v2 / pgx v5 / goose / sqlc; Next.js 16.1.2 / React 19 / Tailwind v4 / HeroUI 2.8.7; PostgreSQL 16 with pg_trgm.

**Spec:** `docs/superpowers/specs/2026-11-26-admin-dashboard-design.md`

## Global Constraints

- Admin routes live under `/api/v1/admin` and require both `AuthMiddleware` and `RequireRole("admin")`.
- The admin app never talks to Postgres or TruAuth directly; it forwards the browser cookie server-side. No API key ever reaches the browser.
- Every admin list is paginated: `page >= 1`, `1 <= per_page <= 100` (default 50), with a stable `ORDER BY`.
- Every admin DB read/write uses a 5s context timeout (`ADMIN_QUERY_TIMEOUT`, default `5s`).
- Admin search uses Postgres `pg_trgm`; it must never call Typesense.
- A crawler source is a `source_registry` row with `kind IN ('page','api')` **and** a `crawl_control` row. `owner`, `manual`, and `unknown` are never crawlers.
- The API never constructs an `ingest.Source`; capability checks use `source_registry.kind`, `supports_retry`, `supports_reindex`.
- The worker may write `crawl_control` only via the guarded `running -> stopped` completion transition; it never writes `paused`/`stopped` intent.
- `CRAWLER_ENABLED=false` is worker-reported as `mode='disabled'`, `env_enabled=false`; start is rejected while that heartbeat is fresh.
- AddisBiz: `stop` cancels the run; `pause` is resumable; completion sets desired state to `stopped`.
- eTrade has no global ETA; show probe rate and per-range progress.
- Noindex on every admin response: metadata `robots`, `app/robots.ts`, and `X-Robots-Tag`.
- New env: `ADMIN_QUERY_TIMEOUT` (API), `CRAWLER_SERVE_POLL_INTERVAL`, `TRUAUTH_LOGIN_URL`, `ADMIN_BASE_URL` (admin app).
- Do not touch `opencode.json`.

## Review Focus

1. **Operator intent vs. run completion race:** if Start/Stop is pressed exactly as an AddisBiz run finishes, the worker must not overwrite the newer intent. Pinned by the guarded-completion test (Task 2) and serve test (Task 4).
2. **Worker offline when pause/stop is pressed:** on restart a stale `running` run must become `paused`/`cancelled`, and the UI must not show a healthy run. Pinned by reconciliation tests (Tasks 2, 4) and status fields (Task 9).
3. **Duplicate control clicks:** two identical unconsumed commands must not create two audit rows or two runs. Pinned by dedupe tests (Tasks 2, 8).
4. **Provenance labels treated as crawlers:** `owner`/`manual`/`unknown` must not appear in `/admin/sources` or accept commands. Pinned by Task 8 tests.
5. **Budget exhaustion and long runs:** a budget-paused run must sleep, not tight-loop, and must not be mistaken for completion; heartbeats and retry/reindex must keep working while a run blocks. Pinned by Tasks 4 and 8.

---

## File Map

**Create**

- `server/internal/database/migrations/009_admin_control.sql`
- `server/internal/ingest/control/store.go` — control plane types + Postgres store
- `server/internal/ingest/control/store_test.go`
- `server/cmd/crawler/serve.go` — three-goroutine worker
- `server/cmd/crawler/serve_test.go`
- `server/internal/admin/store.go` — admin reads + command transaction
- `server/internal/admin/store_test.go`
- `server/internal/api/handlers/admin.go` — admin HTTP handlers
- `server/internal/api/handlers/admin_test.go`
- `admin/**` — new Next.js app
- `docs/runbooks/admin-dashboard.md`

**Modify**

- `server/internal/ingest/pagecrawl/driver.go` — `modeAuto` + final-status helper
- `server/internal/ingest/pagecrawl/driver_test.go`
- `server/internal/ingest/store/status.go` — `ListRuns`
- `server/internal/ingest/sources/etrade/store.go` + `server/internal/database/queries/etrade.sql` — queue/rate fields
- `server/cmd/crawler/main.go` — `serve` command, runtime plumbing
- `server/internal/api/routes.go` — admin routes
- `server/cmd/api/main.go` — admin wiring
- `server/internal/config/config.go` — new env
- `server/docker-compose.yml` — `serve` + restart policy
- `server/internal/database/*.sql.go` — regenerated with `make sqlc`

---

### Task 1: Migration 009 and capability flags

**Files:**
- Create: `server/internal/database/migrations/009_admin_control.sql`
- Modify: `server/internal/ingest/control/` (created in Task 2)
- Regenerate: `server/internal/database/*.sql.go` via `cd server && make sqlc`

**Interfaces:**
- Produces tables `crawl_control(source, desired_state, version, note, updated_by, updated_at)`, `crawl_commands(id, source, command, args, requested_by, requested_at, consumed_at, consumed_by, result, error)`, `crawl_worker_state(source, worker_id, mode, env_enabled, daily_budget, current_run_id, current_item, note, last_seen)`.
- Produces `source_registry.supports_retry`, `source_registry.supports_reindex` (both true for `addisbiz`, `etrade`).
- Seeds `crawl_control`: `etrade=running`, `addisbiz=stopped`.

- [ ] **Step 1: Write the up migration**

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

INSERT INTO crawl_control (source, desired_state, note, updated_by) VALUES
    ('etrade', 'running', 'migrated from the always-on etrade worker', 'system'),
    ('addisbiz', 'stopped', 'migrated from the run-to-completion addisbiz worker', 'system')
ON CONFLICT (source) DO NOTHING;

ALTER TABLE source_registry
    ADD COLUMN supports_retry BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN supports_reindex BOOLEAN NOT NULL DEFAULT false;

UPDATE source_registry
SET supports_retry = true, supports_reindex = true
WHERE source IN ('addisbiz', 'etrade');

CREATE INDEX IF NOT EXISTS idx_businesses_active
    ON businesses (id)
    WHERE deleted_at IS NULL AND merged_into IS NULL;
```

- [ ] **Step 2: Write the down migration**

```sql
-- +goose Down
DROP INDEX IF EXISTS idx_businesses_active;
ALTER TABLE source_registry
    DROP COLUMN IF EXISTS supports_retry,
    DROP COLUMN IF EXISTS supports_reindex;
DROP TABLE IF EXISTS crawl_worker_state;
DROP TABLE IF EXISTS crawl_commands;
DROP TABLE IF EXISTS crawl_control;
```

- [ ] **Step 3: Apply and regenerate**

Run: `cd server && make sqlc && go build ./...`
Expected: build passes; generated models include `CrawlControl`, `CrawlCommand`, `CrawlWorkerState`, and `SourceRegistry.SupportsRetry/SupportsReindex`.

- [ ] **Step 4: Commit**

```bash
git add server/internal/database
git commit -m "feat(db): add crawler control plane and capability flags"
```

---

### Task 2: Control store (worker side)

**Files:**
- Create: `server/internal/ingest/control/store.go`
- Create: `server/internal/ingest/control/store_test.go`

**Interfaces:**
- Consumes: migration 009 tables.
- Produces:

```go
type State struct {
    Source       string
    DesiredState string
    Version      int64
    Note         string
    UpdatedBy    string
    UpdatedAt    time.Time
}

type Command struct {
    ID          int64
    Source      string
    Command     string
    Args        json.RawMessage
    RequestedBy string
    RequestedAt time.Time
    ConsumedAt  *time.Time
    ConsumedBy  *string
    Result      *string
    Error       *string
}

type WorkerState struct {
    Source       string
    WorkerID     string
    Mode         string
    EnvEnabled   bool
    DailyBudget  int64
    CurrentRunID *uuid.UUID
    CurrentItem  string
    Note         string
    LastSeen     time.Time
}

type Store interface {
    Get(ctx context.Context, source string) (State, error)
    CompleteRunGuarded(ctx context.Context, source string, expectedVersion int64, note, updatedBy string) (bool, error)
    PendingCommands(ctx context.Context, source string, commands []string, limit int) ([]Command, error)
    ClaimCommand(ctx context.Context, id int64, workerID string) (*Command, bool, error)
    FinishCommand(ctx context.Context, id int64, result, errText string) error
    Heartbeat(ctx context.Context, st WorkerState) error
    GetWorkerState(ctx context.Context, source string) (*WorkerState, error)
}

func NewPostgres(pool *pgxpool.Pool) *Postgres
```

- [ ] **Step 1: Write the failing integration test**

Test cases (real Postgres container, migrations applied):
- `Get` returns the seeded `addisbiz=stopped` row.
- `CompleteRunGuarded(source, version, ...)` flips `running -> stopped` and increments version once; a second call with the same version returns `false`.
- An operator version bump (`UPDATE crawl_control SET version = version + 1, desired_state='running'`) makes the stale guarded call return `false` and leaves intent `running`.
- `PendingCommands` filters by command type and orders oldest first.
- `ClaimCommand` succeeds once; a concurrent/second claim returns `false`.
- `Heartbeat` upserts every field, and `GetWorkerState` returns them.
- `FinishCommand` records `result`/`error`.

- [ ] **Step 2: Run it to confirm failure**

Run: `cd server && go test ./internal/ingest/control/ -run TestControlStore -v`
Expected: FAIL (`package control` has no `NewPostgres`).

- [ ] **Step 3: Implement the store**

Apply these SQL shapes:

```sql
-- Get
SELECT source, desired_state, version, note, updated_by, updated_at
FROM crawl_control WHERE source = $1;

-- CompleteRunGuarded
UPDATE crawl_control
SET desired_state = 'stopped', version = version + 1, note = $3,
    updated_by = $4, updated_at = NOW()
WHERE source = $1 AND version = $2 AND desired_state = 'running';

-- PendingCommands
SELECT id, source, command, args, requested_by, requested_at,
       consumed_at, consumed_by, result, error
FROM crawl_commands
WHERE source = $1 AND consumed_at IS NULL AND command = ANY($2)
ORDER BY requested_at, id
LIMIT $3;

-- ClaimCommand
UPDATE crawl_commands
SET consumed_at = NOW(), consumed_by = $2, result = 'running'
WHERE id = $1 AND consumed_at IS NULL
RETURNING ...;

-- Heartbeat
INSERT INTO crawl_worker_state
  (source, worker_id, mode, env_enabled, daily_budget, current_run_id,
   current_item, note, last_seen)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW())
ON CONFLICT (source) DO UPDATE SET
  worker_id = EXCLUDED.worker_id, mode = EXCLUDED.mode,
  env_enabled = EXCLUDED.env_enabled, daily_budget = EXCLUDED.daily_budget,
  current_run_id = EXCLUDED.current_run_id, current_item = EXCLUDED.current_item,
  note = EXCLUDED.note, last_seen = NOW();
```

`Get` of a missing source returns `ErrNoControlRow` (define `var ErrNoControlRow = errors.New("control: no row")`) so `serve` can warn and treat it as `stopped`.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/ingest/control/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/control
git commit -m "feat(crawler): add postgres control store"
```

---

### Task 3: `pagecrawl` auto mode and final run status

**Files:**
- Modify: `server/internal/ingest/pagecrawl/driver.go`
- Modify: `server/internal/ingest/pagecrawl/driver_test.go`
- Modify: `server/internal/ingest/store/status.go`
- Modify: `server/internal/ingest/store/status_integration_test.go`

**Interfaces:**
- Produces `pagecrawl.ModeAuto = "auto"`, accepted by `Options.Mode`:
  - incomplete run exists -> `ResumeRun` it;
  - otherwise -> `CreateRun`.
- Produces `ingeststore.ListRuns(ctx context.Context, source string, page, perPage int) ([]ingest.Run, int64, error)`.

- [ ] **Step 1: Write the failing tests**

In `driver_test.go`:
- `TestAutoModeResumesIncompleteRun`: fake store returns an incomplete run; assert `ResumeRun` called and `CreateRun` not called.
- `TestAutoModeCreatesWhenNoIncompleteRun`: assert `CreateRun` called.
- `TestAutoModeDoesNotCancelIncompleteRun`: assert `CancelRun` not called.

In `status_integration_test.go`:
- `TestListRunsOrdersNewestFirstAndPaginates`: seed 3 runs; page 1 size 2 returns newest two and total 3; page 2 returns the oldest.

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./internal/ingest/pagecrawl/ ./internal/ingest/store/ -run 'TestAutoMode|TestListRuns' -v`
Expected: FAIL (unknown `ModeAuto`, missing `ListRuns`).

- [ ] **Step 3: Implement**

In `driver.go` export `const ModeAuto = "auto"` and add a `prepareRun` case before `modeResume`:

```go
case ModeAuto:
    incomplete, err := d.st.IncompleteRun(ctx, source)
    if err != nil { return ingest.Run{}, err }
    if incomplete != nil {
        return d.st.ResumeRun(ctx, source, incomplete.ID)
    }
    return d.st.CreateRun(ctx, source, runConfig(deps.Config))
```

In `status.go`:

```go
func (s *Postgres) ListRuns(ctx context.Context, source string, page, perPage int) ([]ingest.Run, int64, error)
```

Query `crawl_runs` for the source ordered by `started_at DESC NULLS LAST, id DESC`, `LIMIT/OFFSET`, and a `count(*)` for the total.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/ingest/pagecrawl/ -v && go test ./internal/ingest/store/ -run TestListRuns -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/pagecrawl server/internal/ingest/store
git commit -m "feat(crawler): add auto run mode and run history"
```

---

### Task 4: `crawler serve` worker

**Files:**
- Create: `server/cmd/crawler/serve.go`
- Create: `server/cmd/crawler/serve_test.go`
- Modify: `server/cmd/crawler/main.go`
- Modify: `server/internal/config/config.go`
- Modify: `server/internal/ingest/sources/etrade/worker.go` (heartbeat mode only)

**Interfaces:**
- Consumes: `control.Store`, `pagecrawl.ModeAuto`, `ingest.Source`, `ingest.SourceReporter`, `ingest.Reporter`, `ingest.Retryer`, `ingest.SourceRetrier`, `cliRuntime.Reindex`.
- Produces: CLI `crawler serve --source <name> [--poll 3s] [--worker-id id] [--once]`.
- Adds to `cliRuntime`:

```go
Control      control.Store
Budgets      map[string]int64
IncompleteRun func(ctx context.Context, source string) (*ingest.Run, error)
RunStatus     func(ctx context.Context, runID uuid.UUID) (ingeststore.RunStatus, error)
MarkRun       func(ctx context.Context, runID uuid.UUID, status string) error
CancelRun     func(ctx context.Context, runID uuid.UUID) error
Usage         func(ctx context.Context, source string, day time.Time) (int64, error)
```

- Adds config `CrawlerServePollInterval time.Duration` (`CRAWLER_SERVE_POLL_INTERVAL`, default `3s`).

- [ ] **Step 1: Write failing serve tests**

Use a fake source implementing `Run`, `Reporter`, and a fake `control.Store`. Cases:
- `TestServePauseCancelsRun`: source blocks on `<-ctx.Done()`; supervisor sees desired `paused`; run returns within one poll; heartbeat mode becomes `paused`.
- `TestServeHeartbeatsAndConsumesRetryDuringRun`: source blocks; assert `Heartbeat` is called at least twice and a queued `retry` command is claimed/finished while the run is still in flight.
- `TestServeStopCancelsAndReconciles`: startup with `desired_state='stopped'` and a `running` run calls `CancelRun`; heartbeat mode `stopped`.
- `TestServeCompletionStopsIntent`: run returns, latest run status `completed`; `CompleteRunGuarded` called with the version read at start.
- `TestServeEnvDisabledClaimsNoWork`: `cfg.CrawlerEnabled=false`; source `Run` never called; heartbeat `mode='disabled'`, `env_enabled=false`.
- `TestServeBudgetPauseDoesNotTightLoop`: run returns `paused`, usage >= budget; assert source `Run` is called once and the next call happens only after the injected sleep advances a fake clock / is cancelled.
- `TestServeDoesNotTreatPausedRunAsCompleted`: `CompleteRunGuarded` not called for a paused run.

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./cmd/crawler/ -run TestServe -v`
Expected: FAIL (no `cmdServe`).

- [ ] **Step 3: Implement `serve.go`**

Structure:

```go
func cmdServe(ctx context.Context, args []string, deps cliDeps) error
```

- Flags: `--source` (required), `--poll` (default `cfg.CrawlerServePollInterval`), `--worker-id` (default `hostname-pid`), `--once`.
- Open runtime with `serveNeeds = runNeeds | needReindexer`.
- Resolve source.
- Build `serveRunner{rt, src, source, store: rt.Control, workerID, poll, envEnabled: cfg.CrawlerEnabled, budget: rt.Budgets[source], log}`.
- Run: `reconcile`, then three goroutines described below; wait for `ctx.Done()`; on SIGTERM the run context is cancelled (clean pause), heartbeat `paused`, return `nil`.

Runner internals:

```go
type serveRunner struct {
    src      ingest.Source
    source   string
    rt       *cliRuntime
    control  control.Store
    workerID string
    poll     time.Duration
    env      bool
    budget   int64
    log      zerolog.Logger
    now      func() time.Time
    sleep    func(context.Context, time.Duration) error
    once     bool

    mu     sync.Mutex
    cancel context.CancelFunc
    mode   string
}
```

- `reconcile(ctx)`: page sources only. Read control. If `IncompleteRun` is `running` and desired is `paused` -> `MarkRun(paused)`; if desired `stopped` -> `CancelRun`. Missing control row: log warning, treat as `stopped`.
- **Goroutine 1 (run loop):** read control; if `!env` report `disabled` and sleep poll; if desired != running report that mode and sleep poll; else create `runCtx`, store cancel, set mode `running`, call `src.Run(runCtx, rt.DepsBySource[source])`. On return, clear cancel. For continuous sources (`SourceReporter`) sleep poll and continue. For page sources inspect `LatestRun` + `RunStatus`:
  - `completed` -> `CompleteRunGuarded(version)`.
  - `paused` -> if `Usage(source, today) >= budget` sleep until next UTC midnight in poll-sized control-aware slices; else backoff (1m, cap 15m) control-aware. Never call completion.
  - `cancelled` -> idle until control changes.
  - error -> heartbeat `error` with note, backoff.
- **Goroutine 2 (supervisor):** ticker every poll. Every 10s upsert heartbeat (`mode`, `env`, `budget`, `current_run_id` from `IncompleteRun` for page sources, note). Every tick read control; if desired changed away from `running`, call `cancel()`. Claim/finish `start|pause|stop` commands (`applied`/`noop`).
- **Goroutine 3 (executor):** ticker every poll. `PendingCommands(source, []string{"retry","reindex"}, 1)`, `ClaimCommand`, execute:
  - `retry`: `SourceRetrier.SourceRetry` when available, else `Retryer.Retry(runID)` where `runID` comes from `args.run_id` or the latest run.
  - `reindex`: `rt.Reindex(source, limit)`.
  - Finish `ok`/`error`/`unsupported`; loop until none.

- All sleeps use a helper that wakes on `ctx.Done()` and re-reads control at least every poll interval.

- [ ] **Step 4: Wire the command**

In `main.go`: add `case "serve": return cmdServe(ctx, rest, deps)`, include `serve` in the usage string, and add `serveNeeds`. In `newRuntime`, when `needStore`, assign `rt.Control = control.NewPostgres(pool)`, the run helpers, `Usage`, and `rt.Budgets`.

- [ ] **Step 5: Run tests**

Run: `cd server && go test ./cmd/crawler/ -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/cmd/crawler server/internal/config/config.go server/internal/ingest/sources/etrade/worker.go
git commit -m "feat(crawler): add serve mode with control polling"
```

---

### Task 5: Compose uses `serve`

**Files:**
- Modify: `server/docker-compose.yml`

- [ ] **Step 1: Switch both crawler services**

```yaml
  crawler:
    entrypoint: ["/crawler"]
    command: ["serve", "--source", "addisbiz"]
    restart: unless-stopped
    # add CRAWLER_SERVE_POLL_INTERVAL: 3s
  crawler-etrade:
    entrypoint: ["/crawler"]
    command: ["serve", "--source", "etrade"]
    restart: unless-stopped
```

- [ ] **Step 2: Validate**

Run: `cd server && docker compose config >/dev/null && echo ok`
Expected: `ok`.

- [ ] **Step 3: Commit**

```bash
git add server/docker-compose.yml
git commit -m "build: run crawler containers in serve mode"
```

---

### Task 6: Admin store — overview and companies

**Files:**
- Create: `server/internal/admin/store.go` (overview + companies section)
- Create: `server/internal/admin/store_test.go`

**Interfaces:**
- Produces `admin.NewStore(pool *pgxpool.Pool) *Store`.
- Produces:

```go
type Overview struct {
    Businesses BusinessCounts      `json:"businesses"`
    Claims     ClaimCounts         `json:"claims"`
    Conflicts  ConflictCounts      `json:"conflicts"`
    BySource   []SourceCount       `json:"by_source"`
    ByStatus   []StatusCount       `json:"by_operational_status"`
}
type BusinessCounts struct{ Total, Claimed, Unclaimed, AddedToday int64 }
type ClaimCounts struct{ Pending, Approved, Rejected, Revoked int64 }
type ConflictCounts struct{ Open, ResolvedLast7d int64 }
type SourceCount struct{ Source string `json:"source"`; Count int64 `json:"count"` }
type StatusCount struct{ Status string `json:"status"`; Count int64 `json:"count"` }

type CompanyFilter struct {
    Query string; Claimed *bool; Source string; Status string
    OpenConflict bool; IncludeMerged, IncludeDeleted bool
    Page, PerPage int; Sort string
}
type CompanyListItem struct {
    ID uuid.UUID `json:"id"`; RegisteredName string `json:"registered_name"`
    TradeName *string `json:"trade_name,omitempty"`; TIN string `json:"tin"`
    DataSource string `json:"data_source"`; OperationalStatus string `json:"operational_status"`
    Claimed bool `json:"claimed"`; PendingClaim bool `json:"pending_claim"`
    OpenConflicts int `json:"open_conflicts"`; UpdatedAt time.Time `json:"updated_at"`
}
type CompanyDetail struct { /* business fields + Sources, Claims, Conflicts, Phones, Categories, Licenses, Managers */ }
type SourceRecord struct { ID int64; Source, Kind, ExternalKey string; TIN *string; BusinessID *uuid.UUID; SourceURL string; Payload json.RawMessage; PublishStatus string; FirstSeenAt, LastSeenAt *time.Time }

func (s *Store) Overview(ctx context.Context) (Overview, error)
func (s *Store) ListCompanies(ctx context.Context, f CompanyFilter) ([]CompanyListItem, int64, error)
func (s *Store) Company(ctx context.Context, id uuid.UUID) (*CompanyDetail, error)
func (s *Store) CompanySourceRecords(ctx context.Context, id uuid.UUID, page, perPage int) ([]SourceRecord, int64, error)
```

- [ ] **Step 1: Write failing store tests**

Seed: claimed-by-membership, claimed-by-approved-claim, unclaimed, merged, deleted, one pending claim, one open conflict.
- Overview total/claimed/unclaimed/added-today and claim/conflict counters match.
- ListCompanies excludes merged/deleted by default and includes them on flag.
- `claimed=true/false` filters both claimed definitions.
- `q` matches a name fragment through trigram and exact TIN.
- Pagination returns total independent of page size.
- Company detail loads claims, conflicts, phones; unknown id returns `admin.ErrNotFound`.

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./internal/admin/ -run TestStoreOverview -v`
Expected: FAIL (package has no `NewStore`).

- [ ] **Step 3: Implement**

Overview uses one `QueryRow` with scalar subqueries. Claimed predicate (reuse verbatim everywhere):

```sql
EXISTS (SELECT 1 FROM memberships m WHERE m.business_id = b.id AND m.role = 'owner')
OR EXISTS (SELECT 1 FROM membership_claims c WHERE c.business_id = b.id AND c.status = 'approved')
```

Only active rows: `b.deleted_at IS NULL AND b.merged_into IS NULL`. `AddedToday`: `b.created_at >= date_trunc('day', now() AT TIME ZONE 'UTC')`.

Company list builds a `WHERE` slice with numbered args (`$1..$n`), then runs the count and page queries. Sort whitelist: `updated` -> `b.updated_at DESC`, `created` -> `b.created_at DESC`, `name` -> `b.registered_name ASC`. Search: `(b.normalized_name ILIKE '%' || $n || '%' OR b.tin = $n)`.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/admin/ -run TestStore -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/admin
git commit -m "feat(admin): add coverage and company queries"
```

---

### Task 7: Admin store — claims, conflicts, sources, commands

**Files:**
- Modify: `server/internal/admin/store.go`
- Modify: `server/internal/admin/store_test.go`

**Interfaces:**
- Adds:

```go
type ClaimListItem struct {
    ID uuid.UUID; BusinessID uuid.UUID; BusinessName string; TIN string
    RequesterUserID, Status string; RequestedAt time.Time
    ReviewedAt *time.Time; ReviewedByUserID *string; RejectionReason *string
    PriorClaims int
}
type ConflictListItem struct {
    ID int64; BusinessID uuid.UUID; BusinessName string; Field string
    CandidateValue json.RawMessage; CandidateSource string
    ChosenValue json.RawMessage; ChosenSource string
    Rule *string; Status string; CreatedAt time.Time; ResolvedAt *time.Time
}
type CrawlerSource struct {
    Source, DisplayName, Kind string; TrustRank int; Enabled bool
    SupportsRetry, SupportsReindex bool
    DesiredState, ControlNote, ControlUpdatedBy string; ControlVersion int64
    ControlUpdatedAt *time.Time
    Worker *WorkerView
    TodayHTTPRequests, DailyBudget int64
}
type WorkerView struct {
    WorkerID string `json:"worker_id"`; Mode string `json:"mode"`; Online bool `json:"online"`
    EnvEnabled bool `json:"env_enabled"`; DailyBudget int64 `json:"daily_budget"`
    CurrentRunID *uuid.UUID `json:"current_run_id"`; CurrentItem string `json:"current_item"`
    LastSeen *time.Time `json:"last_seen"`; Note string `json:"note"`
}
type Command struct { /* same fields as control.Command, JSON tagged */ }
type CommandInput struct { Command string; Args json.RawMessage; RequestedBy, Note string }

var ErrNotFound = errors.New("admin: not found")
var ErrNotCrawler = errors.New("admin: not a crawler source")
var ErrUnsupportedCommand = errors.New("admin: unsupported command")

func (s *Store) ListClaims(ctx, status string, page, perPage int) ([]ClaimListItem, int64, error)
func (s *Store) ListConflicts(ctx, status, field, source string, page, perPage int) ([]ConflictListItem, int64, error)
func (s *Store) ListCrawlerSources(ctx) ([]CrawlerSource, error)
func (s *Store) GetCrawlerSource(ctx, source string) (*CrawlerSource, error)
func (s *Store) CreateCommand(ctx, source string, in CommandInput) (Command, CrawlerSource, error)
func (s *Store) ListCommands(ctx, source, actor string, page, perPage int) ([]Command, int64, error)
```

- [ ] **Step 1: Write failing tests**

- Claims: pending oldest-first; status filter; prior claim count.
- Conflicts: open-only default; filters; read-only (no mutation method exists).
- Crawler sources: only `kind IN ('page','api')` with a control row; `owner/manual/unknown` absent.
- `CreateCommand("owner", ...)` -> `ErrNotCrawler`.
- `CreateCommand("etrade", start)` -> desired `running`, version +1, one command row with actor.
- Two identical unconsumed `start` commands -> one row, version bumped once.
- `retry` on a source with `supports_retry=false` -> `ErrUnsupportedCommand`.
- `GetCrawlerSource` missing -> `ErrNotFound`.
- Commands list filters by source/actor and paginates.

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./internal/admin/ -run 'TestCreateCommand|TestListCrawler' -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

`CreateCommand` in one transaction:
1. `SELECT ... FROM source_registry r JOIN crawl_control c USING (source) WHERE r.source=$1 FOR UPDATE OF c`; missing -> `ErrNotCrawler`.
2. Validate `command IN (...)`, `supports_retry/reindex`.
3. Look for an existing unconsumed identical command: `WHERE source=$1 AND command=$2 AND args=$3 AND consumed_at IS NULL` (compare `args` as `jsonb`); if found, commit and return it with the current control row.
4. For `start|pause|stop`, map to desired state and run `UPDATE crawl_control SET desired_state=$2, version=version+1, note=$3, updated_by=$4, updated_at=NOW()`.
5. Insert the command and return it.

`ListCrawlerSources` query:

```sql
SELECT r.source, r.display_name, r.kind, r.trust_rank, r.enabled,
       r.supports_retry, r.supports_reindex,
       c.desired_state, c.version, c.note, c.updated_by, c.updated_at,
       w.worker_id, w.mode, w.env_enabled, w.daily_budget,
       w.current_run_id, w.current_item, w.note, w.last_seen,
       COALESCE(u.http_requests, 0)
FROM source_registry r
JOIN crawl_control c ON c.source = r.source
LEFT JOIN crawl_worker_state w ON w.source = r.source
LEFT JOIN crawl_usage u ON u.source = r.source AND u.day = (now() AT TIME ZONE 'UTC')::date
WHERE r.kind IN ('page','api')
ORDER BY r.trust_rank, r.source;
```

`Online` is computed in Go: `last_seen > now-60s`.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/admin/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/admin
git commit -m "feat(admin): add claims, conflicts, sources, and command journal"
```

---

### Task 8: eTrade status extension

**Files:**
- Modify: `server/internal/database/queries/etrade.sql`
- Modify: `server/internal/ingest/sources/etrade/store.go`
- Modify: `server/internal/ingest/sources/etrade/store_test.go` (or nearest existing test)

**Interfaces:**
- Extends `etrade.Status` with:

```go
type Queue struct {
    Queued int64 `json:"queued"`
    Running int64 `json:"running"`
    Failed int64 `json:"failed"`
    Skipped int64 `json:"skipped"`
    DueProbes int64 `json:"due_probes"`
}
// Status gains:
Queue               Queue   `json:"queue"`
ThroughputPerSecond float64 `json:"throughput_per_second"`
```

- [ ] **Step 1: Add failing test**

Seed fetch jobs (`queued=2`, `running=1`), probes (`failed=1`, `skipped=1`, `fetched=2` with one completed in the last hour, one due now). Assert all `Queue` fields, `ThroughputPerSecond > 0`, and that `queued` excludes due probes (no double count).

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./internal/ingest/sources/etrade/ -run TestStatusQueue -v`
Expected: FAIL (fields missing).

- [ ] **Step 3: Implement**

New sqlc queries:

```sql
-- name: CountFetchJobsByStatus :many
SELECT status, count(*)::bigint AS count FROM etrade_tin_fetch_jobs GROUP BY status;

-- name: CountDueProbes :one
SELECT count(*)::bigint AS count FROM etrade_tin_probes
WHERE next_attempt_at IS NOT NULL AND next_attempt_at <= now();

-- name: CountProbesCompletedSince :one
SELECT count(*)::bigint AS count FROM etrade_tin_probes
WHERE fetched_at IS NOT NULL AND fetched_at >= @since;
```

Regenerate with `make sqlc`. In `Status`, map job counts to `Queue.Queued/Running`, probe counts to `Failed/Skipped`, set `DueProbes`, and `ThroughputPerSecond = completedLastHour / 3600`.

- [ ] **Step 4: Run tests**

Run: `cd server && go test ./internal/ingest/sources/etrade/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/database server/internal/ingest/sources/etrade
git commit -m "feat(etrade): expose queue and throughput in status"
```

---

### Task 9: Admin HTTP handlers and routes

**Files:**
- Create: `server/internal/api/handlers/admin.go`
- Create: `server/internal/api/handlers/admin_test.go`
- Modify: `server/internal/api/routes.go`
- Modify: `server/cmd/api/main.go`
- Modify: `server/internal/config/config.go`

**Interfaces:**
- Produces `handlers.NewAdminHandler(store *admin.Store, runStore *ingeststore.Postgres, etradeReader etrade.Reader, queryTimeout time.Duration) *AdminHandler`.
- Routes (all under the existing admin group with auth + role):
  - `GET /me`, `GET /overview`, `GET /companies`, `GET /companies/:id`, `GET /companies/:id/source-records`
  - `GET /claims`, `POST /claims/:claimId/review` (existing handler)
  - `GET /conflicts`, `GET /sources`, `GET /sources/:source/status`, `GET /sources/:source/runs`
  - `POST /sources/:source/commands`, `GET /commands`
- `POST commands` returns `202` with `{data:{command, control}}`; unknown/non-crawler/unsupported -> `400`; fresh `env_enabled=false` + `start` -> `409`.
- Every response: lists `{data:[], meta:{page,per_page,total}}`; single `{data:{}}`.

- [ ] **Step 1: Write failing handler tests**

Using a fake `truauth.TruAuthClient` and Fiber `app.Test`:
- No cookie/Authorization -> 401 on `/me`, `/overview`, `/sources`, `/commands`.
- Valid session without `admin` -> 403.
- Admin session -> 200 on `/me`, and `user_id/email/roles` match.
- `POST /sources/owner/commands` -> 400.
- `POST /sources/etrade/commands` with `command:"bogus"` -> 400.
- `POST .../commands` with `retry` when `supports_retry=false` -> 400.
- `per_page=500` clamps to 100; `page=0` clamps to 1.
- Unknown source status -> 404.

- [ ] **Step 2: Run to confirm failure**

Run: `cd server && go test ./internal/api/handlers/ -run TestAdmin -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

Shared helpers:

```go
func (h *AdminHandler) withTimeout(c *fiber.Ctx) (context.Context, context.CancelFunc)
func writeProblem(c *fiber.Ctx, status int, title, detail string) error
func pagination(c *fiber.Ctx) (page, perPage int)
```

Handler behavior:
- `/me`: identity from `middleware.GetUserIdentity`; 401 if nil.
- `/overview`: `store.Overview`.
- `/companies`: parse `claimed` as *bool only when `true`/`false`.
- `/companies/:id`: UUID parse -> 400; `admin.ErrNotFound` -> 404.
- `/claims`: status whitelist (`pending|approved|rejected|revoked`), default all.
- `/conflicts`: status default `open`.
- `/sources/:source/status`: load `GetCrawlerSource`; branch on `Kind`:
  - `page`: `runStore.LatestRun` + `RunStatus`; `latest_run` in response; `eta` from RunStatus.
  - `api`: `etradeReader.Status`; `queue`, `throughput_per_second`, `ranges`, `recent_errors`; `eta=null`, `latest_run=null`.
  - Always: control, worker, today usage, last 20 commands.
- `/sources/:source/commands`: decode strict JSON (`DisallowUnknownFields`), default args `{}`, call `CreateCommand`; map errors.
- `/commands`: filters `source`, `actor`.

- [ ] **Step 4: Wire routes and main**

In `routes.go`, accept a new `adminHandler *handlers.AdminHandler` parameter. Build the admin group once:

```go
admin := api.Group("/admin")
admin.Use(middleware.AuthMiddleware(truAuthClient))
admin.Use(middleware.RequireRole("admin"))
admin.Get("/me", adminHandler.Me)
// ...
admin.Post("/claims/:claimId/review", claimsHandler.ReviewClaim)
```

Keep the existing `/admin/registry/*` routes. In `cmd/api/main.go`, create `admin.NewStore(dbPool)`, `handlers.NewAdminHandler(..., cfg.AdminQueryTimeout)`, and pass it to `SetupRoutes`.

- [ ] **Step 5: Run tests and build**

Run: `cd server && go test ./internal/api/... && go build ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/api server/cmd/api server/internal/config
git commit -m "feat(api): add admin dashboard endpoints"
```

---

### Task 10: Admin app scaffold

**Files:**
- Create: `admin/package.json`, `admin/tsconfig.json`, `admin/next.config.ts`, `admin/postcss.config.mjs`, `admin/eslint.config.mjs`, `admin/src/app/globals.css`, `admin/src/app/layout.tsx`, `admin/src/app/providers.tsx`
- Create: `admin/src/lib/env.ts`, `admin/src/lib/api.ts`, `admin/src/lib/auth.ts`, `admin/src/lib/format.ts`
- Create: `admin/src/components/nav.tsx`, `admin/src/components/stat-card.tsx`, `admin/src/components/status-pill.tsx`, `admin/src/components/pagination.tsx`
- Create: `admin/src/app/robots.ts`, `admin/src/app/forbidden/page.tsx`
- Create: `admin/Dockerfile`, `admin/.env.example`

**Interfaces:**
- Produces:

```ts
// env.ts
export const HUBEL_API_URL: string;
export const TRUAUTH_LOGIN_URL: string;
export const ADMIN_BASE_URL: string;

// api.ts
export type AdminFetchOptions = { method?: string; body?: unknown; cookie?: string; signal?: AbortSignal; raw?: boolean };
export async function adminApiFetch(path: string, options?: AdminFetchOptions): Promise<Response>;
export async function adminApiJson<T>(path: string, options?: AdminFetchOptions): Promise<T>;

// auth.ts
export type AdminIdentity = { user_id: string; email?: string; roles: string[]; permissions: string[] };
export async function getAdminIdentity(): Promise<AdminIdentity>; // redirects on 401; throws on 5xx
```

- [ ] **Step 1: Create package and config**

Copy `web/package.json` deps, rename to `admin`, scripts `dev/build/start/lint/typecheck` (`typecheck: tsc --noEmit`). Next config: `output:"standalone"` + `headers()` adding `X-Robots-Tag: noindex, nofollow, noarchive`.

- [ ] **Step 2: Implement env, api, auth**

`adminApiFetch` reads `HUBEL_API_URL`, passes `cookie` when given, always `cache:"no-store"`, and never sets `Authorization`. `getAdminIdentity` calls `cookies()` (await), forwards `Cookie`, and on 401 redirects to `TRUAUTH_LOGIN_URL?returnTo=${ADMIN_BASE_URL}`.

- [ ] **Step 3: Implement shell and noindex**

Root metadata: `robots:{index:false, follow:false}`, title `Hubel Admin`. `robots.ts` returns disallow all. Add a minimal HeroUI provider and nav links: Overview, Companies, Claims, Conflicts, Crawlers, Audit.

- [ ] **Step 4: Install and verify**

Run: `cd admin && npm install && npm run typecheck && npm run build`
Expected: build succeeds.

- [ ] **Step 5: Commit**

```bash
git add admin
git commit -m "feat(admin): scaffold isolated admin app"
```

---

### Task 11: Read-only admin pages

**Files:**
- Create: `admin/src/app/(admin)/layout.tsx`
- Create: `admin/src/app/(admin)/page.tsx`
- Create: `admin/src/app/(admin)/companies/page.tsx`
- Create: `admin/src/app/(admin)/companies/[id]/page.tsx`
- Create: `admin/src/app/(admin)/conflicts/page.tsx`
- Create: `admin/src/app/(admin)/audit/page.tsx`

**Interfaces:**
- Consumes `adminApiJson` and `getAdminIdentity`.
- Consumes API shapes from Tasks 6, 7, 9.

- [ ] **Step 1: Guarded layout**

`export const dynamic = "force-dynamic"` in the group layout and every page. Layout awaits `getAdminIdentity()`, renders nav + email.

- [ ] **Step 2: Overview**

Cards: businesses total/claimed/unclaimed/added today, pending claims, open conflicts. Source table from `by_source` and crawler summary (desired/worker/today) from `/admin/sources`.

- [ ] **Step 3: Companies list and detail**

List reads `searchParams` (`q`, `claimed`, `source`, `status`, `page`) and renders a table with claimed/pending badges and conflict counts; pagination links preserve params. Detail renders provenance/source links, claims, open conflicts, phones, categories, licences, managers; when `business.tin` exists link to `/admin/registry/tin/:tin/source` on the API via a BFF read (or show a disabled link if not wired).

- [ ] **Step 4: Conflicts and audit**

Conflicts: read-only table (business, field, candidate, chosen, rule, status). Audit: command journal table with filters by source and actor.

- [ ] **Step 5: Verify**

Run: `cd admin && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add admin/src/app
git commit -m "feat(admin): add overview, companies, conflicts, and audit pages"
```

---

### Task 12: Claims review

**Files:**
- Create: `admin/src/app/(admin)/claims/page.tsx`
- Create: `admin/src/app/api/admin/claims/[claimId]/review/route.ts`
- Create: `admin/src/components/claim-actions.tsx`

**Interfaces:**
- Consumes `POST /api/v1/admin/claims/:claimId/review` with `{decision, rejection_reason}`.
- Produces BFF `POST /api/admin/claims/:claimId/review` returning the Go response.

- [ ] **Step 1: BFF route**

Validate `Content-Type: application/json`, same-origin (`Origin` absent or equals `ADMIN_BASE_URL`), only `decision`/`rejection_reason`. Forward cookie to Go. Return status + body.

- [ ] **Step 2: Page and actions**

Tabs (link-based) for Pending/Approved/Rejected/Revoked; pending oldest-first. Each pending row has Approve and Reject buttons; Reject prompts for a reason (required client-side). On success `router.refresh()`; on 409/400 show the error detail.

- [ ] **Step 3: Verify**

Run: `cd admin && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add admin
git commit -m "feat(admin): add claim review"
```

---

### Task 13: Crawler pages with live control

**Files:**
- Create: `admin/src/app/(admin)/crawlers/page.tsx`
- Create: `admin/src/app/(admin)/crawlers/[source]/page.tsx`
- Create: `admin/src/app/api/admin/sources/[source]/status/route.ts`
- Create: `admin/src/app/api/admin/sources/[source]/commands/route.ts`
- Create: `admin/src/components/source-controls.tsx`
- Create: `admin/src/components/source-status-panel.tsx`

**Interfaces:**
- Consumes `GET /sources`, `GET /sources/:source/status`, `POST /sources/:source/commands`, `GET /sources/:source/runs`.
- Produces BFF read + command routes used by the client panel.

- [ ] **Step 1: BFF routes**

Both forward the cookie. The command route applies the same JSON/origin checks as Task 12 and returns the Go `202` unchanged.

- [ ] **Step 2: Crawler list**

Card per crawler source: desired state, worker online/offline (last seen), current activity, today's requests/budget. Link to detail. No control buttons here.

- [ ] **Step 3: Crawler detail and polling**

Server component renders the first status. `SourceStatusPanel` (client) polls the BFF status every 5s only while `document.visibilityState === "visible"`, and renders:
- desired state + last control note;
- worker badge (`online`/`offline`, `mode`, `env_enabled=false` warning, `last_seen`);
- queue counters, throughput, ETA (`—` for eTrade), ranges, recent errors, latest run;
- command journal (pending/consumed, actor, result).

Buttons: Start, Pause, Stop, Retry, Reindex. Retry/Reindex render only when capability flags are true.
- Start: if AddisBiz has an incomplete run, prompt "Resume incomplete run?" else start new; send `args:{mode:"auto"}`. A separate "Start new run" action sends `{mode:"new"}` and confirms that queued work in the old run is abandoned.
- Stop: `window.confirm` with source-specific consequence.
- After any action, show "requested" until the command is consumed or 30s pass; then show "queued — worker offline" if not consumed.

- [ ] **Step 4: Verify**

Run: `cd admin && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add admin
git commit -m "feat(admin): add crawler control and live status"
```

---

### Task 14: Deployment, docs, and end-to-end verification

**Files:**
- Create: `admin/Dockerfile` (if not created in Task 10), `admin/.env.example`
- Create: `docs/runbooks/admin-dashboard.md`
- Modify: `server/docker-compose.yml` (admin service, optional)

- [ ] **Step 1: Docker and compose**

Admin Dockerfile: multi-stage `npm ci`, `npm run build`, standalone runtime on `PORT=3001`. Compose service `admin` (profile `admin`) with `HUBEL_API_URL`, `TRUAUTH_LOGIN_URL`, `ADMIN_BASE_URL`.

- [ ] **Step 2: Runbook**

Document: required env, the one-time AddisBiz Start after rollout, what Stop does per source, budget pause behavior, offline-worker reconciliation, and how to verify a command was consumed.

- [ ] **Step 3: Full verification**

Run:

```bash
cd server && go build ./... && go vet ./... && go test ./...
cd ../admin && npm run typecheck && npm run build
```

Expected: all pass. If Docker is unavailable, `go test ./...` skips DB tests in `-short` mode; note it in the final report.

- [ ] **Step 4: Manual staging check**

Seed 3 businesses (claimed, unclaimed, conflict), 1 pending claim, 1 open conflict. Sign in as an admin, verify counts; approve the claim; start/pause/stop each crawler; confirm the command journal and worker heartbeat; sign in as a non-admin and confirm a 403 on each admin route.

- [ ] **Step 5: Commit**

```bash
git add admin docs/runbooks server/docker-compose.yml
git commit -m "docs: add admin deployment and runbook"
```

---

## Self-Review

**Spec coverage:** §7 architecture -> Tasks 5, 9, 10; §8 admin app pages -> Tasks 10–13; §9 API endpoints -> Tasks 6–9; §10 control plane -> Tasks 1, 2, 4; §10.3 serve -> Task 4; §10.4 semantics -> Tasks 4, 13; §10.7 crash recovery -> Tasks 2, 4; §11 code changes -> Tasks 3, 4, 8; §12 claims -> Tasks 7, 9, 12; §13 schema -> Task 1; §14 security -> Tasks 9, 10, 12, 13; §15 performance -> global constraints + Tasks 6–9; §16 deployment -> Tasks 5, 14; §17 testing -> each task; §18 failure modes -> Tasks 2, 4, 13.

**Type consistency:** `control.Command` and `admin.Command` are deliberately separate (worker vs HTTP shape); handler converts. `CrawlerSource.Worker` uses `WorkerView` for JSON, while `control.WorkerState` is the write model. Page status uses `ingeststore.RunStatus` unchanged. `admin.ErrNotFound` is used by handlers for 404.

**Known cuts:** no Playwright, no overview cache, no conflict resolution, no eTrade admin status tests against a live portal, no `cmd/admin-api` split.
