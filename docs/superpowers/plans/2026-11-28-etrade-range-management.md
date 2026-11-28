# Etrade Range Management Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give operators full create/edit/delete control of etrade crawl ranges from the admin console, plus an in-UI reseed that runs the survey as a worker command.

**Architecture:** Range CRUD lives in `admin.Store` (raw SQL against the shared pool) and is exposed through the existing authenticated admin group. The survey is recorded as a `survey` command and executed by the crawler's serve process, which owns the etrade advisory lock. The admin UI gets a split-button range toolbar, edit/delete dialogs, and a reseed form backed by BFF routes that mirror `commands/route.ts`. A worker backoff counters portal outages.

**Tech Stack:** Go 1.x (Fiber, pgx, goose migrations, zerolog, testify), Next.js 16 App Router + Tailwind, Docker amd64 deploy.

**Spec:** `docs/superpowers/specs/2026-11-28-etrade-range-management-design.md`

## Global Constraints

- Manual range width must not exceed `ETRADE_MAX_RANGE_WIDTH` (default `1000000`).
- TIN bounds are `0`–`9999999999`; a prefix is 4–9 digits and expands as `start = prefix × 10^(10−L)`, `end = start + 10^(10−L) − 1`.
- Admin routes require `owner` or `admin`; range and survey routes accept only `source = etrade`.
- New commands are `range_add`, `range_update`, `range_delete`, `survey`.
- Seeding is additive and idempotent by name; never delete existing ranges on reseed.
- Migrations are forward-only and run on startup; the next number is `011`.
- Builds target `linux/amd64`; no new dependencies in the admin app.
- Reseed is disabled in the UI while `desired_state = running`.
- Worker env additions: `ETRADE_MAX_CONSECUTIVE_FAILURES` (default `10`), `ETRADE_FAILURE_BACKOFF` (default `15m`).

## Review Focus

- **Prefix leading zeros and short prefixes.** `0067` must become `67000000–67999999`, not `6700000`; `067` exceeds the width cap and must be rejected with a clear message. Pinned by `TestParseRangeSpec`.
- **Cursor edits.** Shrinking `end_tin` below `last_tin` must clamp, not restart or crash; widening `start_tin` past the cursor must jump forward. Pinned by `TestUpdateRangeClampsCursor`.
- **Reseed while running.** The survey must fail cleanly when the worker holds the etrade lock, and the UI must not submit in that state. Pinned by `TestServeSurveyCommandErrorIsRecorded`, `TestServeRunsSurveyCommandWhenIdle`, and `TestAdminSurveyRejectsWhileRunning`.
- **Portal outage.** Ten consecutive transient failures must back off with a heartbeat note instead of walking the range. Pinned by `TestWorkerBacksOffAfterConsecutiveFailures`.
- **Edit/delete an active range.** The worker re-reads the range every TIN; a deleted row must not resurrect, and a paused row must stop being claimed. Pinned at the store level by `TestUpdateRangePausesAndDeleteRemoves`, plus the existing per-TIN `NextRange` read.

---

### Task 1: Range math and validation

**Files:**
- Create: `server/internal/admin/range.go`
- Test: `server/internal/admin/range_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `const MaxManualRangeWidth int64 = 1_000_000`
  - `type RangeSpec struct { StartTIN, EndTIN int64 }`
  - `var ErrInvalidRange = errors.New("admin: invalid range")`
  - `var ErrRangeExists = errors.New("admin: range already exists")`
  - `func ParseRangeSpec(prefix string, startTIN, endTIN *int64, maxWidth int64) (RangeSpec, error)`
  - `func ClampCursor(last, start, end int64) int64`
  - `func ManualRangeName(start, end int64) string`

- [ ] **Step 1: Write the failing test**

```go
// server/internal/admin/range_test.go
package admin

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRangeSpec(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }

	tests := []struct {
		name    string
		prefix  string
		start   *int64
		end     *int64
		max     int64
		want    RangeSpec
		wantErr bool
	}{
		{name: "prefix 0067", prefix: "0067", max: 1_000_000, want: RangeSpec{67_000_000, 67_999_999}},
		{name: "prefix 0044", prefix: "0044", max: 1_000_000, want: RangeSpec{44_000_000, 44_999_999}},
		{name: "prefix trims space", prefix: " 0068 ", max: 1_000_000, want: RangeSpec{68_000_000, 68_999_999}},
		{name: "three digit prefix too wide", prefix: "067", max: 1_000_000, wantErr: true},
		{name: "prefix too long", prefix: "0067000000", max: 1_000_000, wantErr: true},
		{name: "prefix non numeric", prefix: "00x7", max: 1_000_000, wantErr: true},
		{name: "explicit bounds", start: i64(44_000_000), end: i64(44_999_999), max: 1_000_000,
			want: RangeSpec{44_000_000, 44_999_999}},
		{name: "explicit inverted", start: i64(10), end: i64(5), max: 1_000_000, wantErr: true},
		{name: "explicit too wide", start: i64(0), end: i64(1_000_001), max: 1_000_000, wantErr: true},
		{name: "explicit negative", start: i64(-1), end: i64(5), max: 1_000_000, wantErr: true},
		{name: "explicit above max tin", start: i64(9_999_999_999), end: i64(10_000_000_000), max: 1_000_000, wantErr: true},
		{name: "prefix mixed with bounds", prefix: "0067", start: i64(1), end: i64(2), max: 1_000_000, wantErr: true},
		{name: "missing bounds", max: 1_000_000, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRangeSpec(tc.prefix, tc.start, tc.end, tc.max)
			if tc.wantErr {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRange), "got %v", err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClampCursor(t *testing.T) {
	assert.Equal(t, int64(67_000_000), ClampCursor(66_000_000, 67_000_000, 67_999_999))
	assert.Equal(t, int64(67_999_999), ClampCursor(68_500_000, 67_000_000, 67_999_999))
	assert.Equal(t, int64(67_500_000), ClampCursor(67_500_000, 67_000_000, 67_999_999))
}

func TestManualRangeName(t *testing.T) {
	assert.Equal(t, "manual-0067000000-0067999999", ManualRangeName(67_000_000, 67_999_999))
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/admin/ -run 'TestParseRangeSpec|TestClampCursor|TestManualRangeName' -short -v`
Expected: FAIL with `undefined: ParseRangeSpec`.

- [ ] **Step 3: Implement `range.go`**

Rules to encode: trim the prefix; `len(prefix)` must be 4–9; every character must be a digit; compute with `strconv.ParseInt` and powers of ten; `startTIN`/`endTIN` must be both nil or both set; `start <= end`, `start >= 0`, `end <= 9_999_999_999`, `end-start+1 <= maxWidth`. All violations wrap `ErrInvalidRange` with a human-readable reason.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd server && go test ./internal/admin/ -run 'TestParseRangeSpec|TestClampCursor|TestManualRangeName' -short -v`
Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add server/internal/admin/range.go server/internal/admin/range_test.go
git commit -m "feat(admin): add etrade range math and validation"
```

---

### Task 2: Range CRUD in the admin store

**Files:**
- Create: `server/internal/database/migrations/011_etrade_range_commands.sql`
- Modify: `server/internal/database/queries/etrade.sql` (`ListRanges` selects `priority`)
- Modify: `server/internal/database/etrade.sql.go` and `models.go` via `make sqlc`
- Modify: `server/internal/ingest/sources/etrade/store.go` (`Range.Priority`, map it in `ranges()`)
- Modify: `server/internal/admin/store.go` (append types and methods; extend `validCommands`)
- Test: `server/internal/admin/store_test.go`

**Interfaces:**
- Consumes: `RangeSpec`, `ParseRangeSpec`, `ClampCursor`, `ManualRangeName`, `ErrInvalidRange`, `ErrRangeExists` from Task 1.
- Produces:
  - `type CrawlerRange struct { ID uuid.UUID; Name string; Status string; StartTIN, EndTIN, LastTIN int64; Priority int; ProbeCount, HitCount int64 }` with JSON tags `id`, `name`, `status`, `start_tin`, `end_tin`, `last_tin`, `priority`, `probe_count`, `hit_count`.
  - `type RangeInput struct { Prefix string; StartTIN *int64; EndTIN *int64; Name string; Priority *int; MaxWidth int64 }`
  - `type RangePatch struct { Name *string; StartTIN *int64; EndTIN *int64; Priority *int; Status *string; MaxWidth int64 }`
  - `func (s *Store) CreateRange(ctx context.Context, in RangeInput, actor string) (CrawlerRange, error)`
  - `func (s *Store) UpdateRange(ctx context.Context, id uuid.UUID, patch RangePatch, actor string) (CrawlerRange, error)`
  - `func (s *Store) DeleteRange(ctx context.Context, id uuid.UUID, actor string) error`

- [ ] **Step 1: Write the failing tests**

```go
func TestCreateRange(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()

	got, err := store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, "manual-0067000000-0067999999", got.Name)
	assert.Equal(t, "queued", got.Status)
	assert.Equal(t, int64(67_000_000), got.StartTIN)
	assert.Equal(t, int64(67_999_999), got.EndTIN)
	assert.Equal(t, int64(67_000_000), got.LastTIN)

	_, err = store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	assert.ErrorIs(t, err, ErrRangeExists)

	var command string
	require.NoError(t, testPool.QueryRow(ctx,
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "range_add", command)
}

func TestUpdateRangeClampsCursor(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	created, err := store.CreateRange(ctx, RangeInput{Prefix: "0067", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `UPDATE etrade_crawl_ranges SET last_tin = 67_500_000 WHERE id = $1`, created.ID)
	require.NoError(t, err)

	start, end := int64(67_600_000), int64(67_700_000)
	got, err := store.UpdateRange(ctx, created.ID, RangePatch{StartTIN: &start, EndTIN: &end, MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, int64(67_600_000), got.StartTIN)
	assert.Equal(t, int64(67_600_000), got.LastTIN) // clamped forward
}

func TestUpdateRangePausesAndDeleteRemoves(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	created, err := store.CreateRange(ctx, RangeInput{Prefix: "0068", MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)

	paused := "paused"
	got, err := store.UpdateRange(ctx, created.ID, RangePatch{Status: &paused, MaxWidth: 1_000_000}, "u-admin")
	require.NoError(t, err)
	assert.Equal(t, "paused", got.Status)

	require.NoError(t, store.DeleteRange(ctx, created.ID, "u-admin"))
	_, err = store.UpdateRange(ctx, created.ID, RangePatch{Status: &paused, MaxWidth: 1_000_000}, "u-admin")
	assert.ErrorIs(t, err, ErrNotFound)
}
```

Add `etrade_crawl_ranges` to the `TRUNCATE` in `setupAdmin` so each test starts with an empty range table.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd server && go test ./internal/admin/ -run 'TestCreateRange|TestUpdateRange|TestDeleteRange' -v`
Expected: FAIL with `undefined: RangeInput` (or a container skip in `-short` mode).

- [ ] **Step 3: Write the migration**

```sql
-- 011_etrade_range_commands.sql
ALTER TABLE crawl_commands DROP CONSTRAINT crawl_commands_command_check;
ALTER TABLE crawl_commands ADD CONSTRAINT crawl_commands_command_check
    CHECK (command IN ('start','pause','stop','retry','reindex',
                       'range_add','range_update','range_delete','survey'));
```

Add the same four values to `validCommands` in `store.go`.

- [ ] **Step 4: Expose priority in the status list**

Change `ListRanges` in `etrade.sql` to `SELECT id, name, status, start_tin, end_tin, last_tin, priority, consecutive_absent, probe_count, hit_count`, run `make sqlc` in `server/`, add `Priority int `json:"priority"`` to `etrade.Range`, and set it in `PostgresStore.ranges()` from the new row field.

- [ ] **Step 5: Implement the three methods**

Use one transaction per mutation. `CreateRange`: parse the spec, default the name with `ManualRangeName`, default priority to `10`, insert with `last_tin = start_tin` and `status = 'queued'` only when no row has that name, `RETURNING` the row; a zero-row insert returns `ErrRangeExists`. `UpdateRange`: `SELECT ... FOR UPDATE`, apply the patch, reject statuses outside `queued`/`paused`, validate bounds with `ParseRangeSpec` using `MaxWidth`, set `last_tin = ClampCursor(...)`, `UPDATE ... RETURNING`; no row returns `ErrNotFound`. `DeleteRange`: `DELETE ... RETURNING id`; no row returns `ErrNotFound`. Every mutation also inserts into `crawl_commands` in the same transaction with `consumed_at = NOW()`, `consumed_by = 'admin-api'`, a JSON `args` snapshot, and a `result` string such as `created manual-0067000000-0067999999`.

- [ ] **Step 6: Run tests to verify they pass**

Run: `cd server && go test ./internal/admin/ -run 'TestCreateRange|TestUpdateRange|TestDeleteRange' -v`
Expected: PASS on a Docker-capable machine or in CI; `-short` skips.

- [ ] **Step 7: Commit**

```bash
git add server/internal/admin/store.go server/internal/admin/store_test.go \
        server/internal/database/migrations/011_etrade_range_commands.sql \
        server/internal/database/queries/etrade.sql server/internal/database/etrade.sql.go \
        server/internal/database/models.go server/internal/ingest/sources/etrade/store.go
git commit -m "feat(admin): add etrade range CRUD with audit rows"
```

---

### Task 3: Admin range and survey endpoints

**Files:**
- Modify: `server/internal/api/handlers/admin.go` (constructor, routes, handlers)
- Modify: `server/cmd/api/main.go:124`
- Modify: `server/internal/api/handlers/admin_test.go` (constructor call + tests)

**Interfaces:**
- Consumes: `admin.CreateRange`, `admin.UpdateRange`, `admin.DeleteRange`, `admin.RangeInput`, `admin.RangePatch`, `admin.CrawlerRange`, `admin.ErrInvalidRange`, `admin.ErrRangeExists`, `admin.Store.CreateCommand`.
- Produces:
  - `NewAdminHandler(store *admin.Store, runStore *ingeststore.Postgres, etradeReader etrade.Reader, queryTimeout time.Duration, maxRangeWidth int64) *AdminHandler`
  - Routes registered in `Register`:
    - `POST /sources/:source/ranges`
    - `PATCH /sources/:source/ranges/:id`
    - `DELETE /sources/:source/ranges/:id`
    - `POST /sources/:source/survey`

- [ ] **Step 1: Write the failing tests**

```go
func TestAdminCreateRange(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	require.Equal(t, 201, resp.StatusCode)

	var body struct {
		Data admin.CrawlerRange `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "manual-0067000000-0067999999", body.Data.Name)
	assert.Equal(t, int64(67_000_000), body.Data.StartTIN)
}

func TestAdminCreateRangeRejectsDuplicateAndBadPrefix(t *testing.T) {
	app := adminHandlerApp(t)
	first := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	require.Equal(t, 201, first.StatusCode)

	duplicate := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	assert.Equal(t, 409, duplicate.StatusCode)

	bad := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "067"})
	assert.Equal(t, 400, bad.StatusCode)
}

func TestAdminRangeRoutesAreEtradeOnly(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/addisbiz/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	assert.Equal(t, 400, resp.StatusCode)
}

func TestAdminSurveyRejectsWhileRunning(t *testing.T) {
	app := adminHandlerApp(t)
	_, err := adminTestPool.Exec(context.Background(),
		`UPDATE crawl_control SET desired_state='running' WHERE source='etrade'`)
	require.NoError(t, err)

	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/survey", "admin-key",
		map[string]any{"anchors": []int64{67_000_000}})
	assert.Equal(t, 409, resp.StatusCode)
}

func TestAdminSurveyRecordsCommand(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/survey", "admin-key",
		map[string]any{"anchors": []int64{67_000_000}, "samples": 50, "seed": true})
	require.Equal(t, 202, resp.StatusCode)

	var command string
	require.NoError(t, adminTestPool.QueryRow(context.Background(),
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "survey", command)
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd server && go test ./internal/api/handlers/ -run 'TestAdminCreateRange|TestAdminSurvey' -v`
Expected: FAIL with `too many arguments in call to NewAdminHandler` or 404.

- [ ] **Step 3: Implement the handlers**

Add the fifth constructor argument and pass `cfg.EtradeMaxRangeWidth` in `main.go` (use `1_000_000` in `adminTestPool` setups, and add `etrade_crawl_ranges` to the `TRUNCATE` in `adminHandlerApp`). Decode with `DisallowUnknownFields`, mirroring `CreateCommand`. Validate the survey payload: at most 50 anchors, each `0..9_999_999_999`; `samples` 0–500; `min_hit_rate` 0–1; `refine`/`seed` default true. Store the survey as `admin.CommandInput{Command: "survey", Args: raw}`. Return `409` when `source = etrade` reports `desired_state = running`. Extend `failErr` with `ErrInvalidRange → 400` and `ErrRangeExists → 409`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd server && go test ./internal/api/handlers/ -run 'TestAdmin' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/api/handlers/admin.go server/internal/api/handlers/admin_test.go server/cmd/api/main.go
git commit -m "feat(api): add etrade range and survey admin endpoints"
```

---

### Task 4: Execute the survey command in the crawler

**Files:**
- Modify: `server/cmd/crawler/main.go` (`cliRuntime.Survey`, etrade runtime hook, `runSurveyCommand`)
- Modify: `server/cmd/crawler/serve.go` (`executeCommands`)
- Test: `server/cmd/crawler/serve_test.go`, `server/cmd/crawler/main_test.go`

**Interfaces:**
- Consumes: `etrade.RunSurvey`, `etrade.SurveyConfig`, `etrade.SurveyStore`, config values `SurveySamplesPerAnchor`, `SurveyMinHitRate`, `EtradeMaxRangeWidth`, `EtradeDailyRequestBudget`.
- Produces:
  - `cliRuntime.Survey func(ctx context.Context, args json.RawMessage) (string, error)`
  - `type surveyArgs struct { Anchors []int64; Samples int; MinHitRate float64; Refine *bool; Seed *bool }`
  - `func parseSurveyArgs(raw json.RawMessage, cfg *config.Config) (surveyArgs, error)`
  - `func runSurveyCommand(ctx context.Context, cfg *config.Config, portal etrade.Portal, store *etrade.PostgresStore, args json.RawMessage) (string, error)`

- [ ] **Step 1: Write the failing tests**

```go
func TestServeRunsSurveyCommandWhenIdle(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	ctl.commands = []control.Command{{ID: 1, Source: "etrade", Command: "survey", Args: json.RawMessage(`{"anchors":[67000000]}`)}}
	src := &fakePageSource{}
	runs := &fakeRuns{}
	runner := newTestRunner(src, ctl, runs)
	runner.source = "etrade"
	called := make(chan string, 1)
	runner.rt.Survey = func(_ context.Context, args json.RawMessage) (string, error) {
		called <- string(args)
		return `{"requests":100}`, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.serve(ctx) }()

	select {
	case got := <-called:
		assert.JSONEq(t, `{"anchors":[67000000]}`, got)
	case <-time.After(3 * time.Second):
		t.Fatal("survey command was not executed")
	}
	waitFor(t, "survey result recorded", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.commands[0].Result != nil && *ctl.commands[0].Result == `{"requests":100}`
	})
}

func TestServeSurveyCommandErrorIsRecorded(t *testing.T) {
	ctl := newFakeControl(control.DesiredStopped)
	ctl.commands = []control.Command{{ID: 1, Source: "etrade", Command: "survey", Args: json.RawMessage(`{}`)}}
	runner := newTestRunner(&fakePageSource{}, ctl, &fakeRuns{})
	runner.source = "etrade"
	runner.rt.Survey = func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New("another etrade process holds the lock")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = runner.serve(ctx) }()

	waitFor(t, "survey error recorded", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return ctl.commands[0].Error != nil && *ctl.commands[0].Error != ""
	})
	assert.Contains(t, *ctl.commands[0].Error, "holds the lock")
}

func TestSurveyArgsDefaults(t *testing.T) {
	cfg := &config.Config{SurveySamplesPerAnchor: 100, SurveyMinHitRate: 0.2, EtradeMaxRangeWidth: 1_000_000}
	got, err := parseSurveyArgs(json.RawMessage(`{}`), cfg)
	require.NoError(t, err)
	assert.Equal(t, 100, got.Samples)
	assert.InDelta(t, 0.2, got.MinHitRate, 1e-9)
	assert.True(t, got.Refine && got.Seed)

	_, err = parseSurveyArgs(json.RawMessage(`{"samples":-1}`), cfg)
	assert.Error(t, err)
}
```

Use the existing `fakePageSource` helper from `serve_test.go`; with `DesiredStopped` the run loop never calls it, so the survey goroutine is the only work.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd server && go test ./cmd/crawler/ -run 'TestServeRunsSurveyCommandWhenIdle|TestServeSurveyCommandErrorIsRecorded|TestSurveyArgsDefaults' -v`
Expected: FAIL with `runner.rt.Survey undefined`.

- [ ] **Step 3: Implement the runner and command handling**

`newRuntime` sets `rt.Survey` in the etrade block when an `etradePortal` exists. `runSurveyCommand` fills defaults from config, calls `etrade.RunSurvey`, and returns a compact JSON report `{"requests":N,"anchors":[{"anchor":A,"hit_rate":R}],"ranges":[{"name":N,"start_tin":S,"end_tin":E}]}`. In `executeCommands`, when `!r.hasActiveRun() && r.rt != nil && r.rt.Survey != nil`, claim one pending `survey` command, run it, and finish it with the result or the error text. Leave the command queued when a run is active.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd server && go test ./cmd/crawler/ -run 'TestServe|TestSurveyArgs' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/cmd/crawler/main.go server/cmd/crawler/serve.go \
        server/cmd/crawler/serve_test.go server/cmd/crawler/main_test.go
git commit -m "feat(crawler): run etrade survey as a serve command"
```

---

### Task 5: Portal outage backoff

**Files:**
- Modify: `server/internal/ingest/sources/etrade/worker.go`
- Modify: `server/cmd/crawler/main.go:461-472` (`etradeWorkerConfig`)
- Modify: `server/internal/config/config.go`
- Test: `server/internal/ingest/sources/etrade/worker_test.go`

**Interfaces:**
- Consumes: existing `process` return, `WorkerConfig`.
- Produces:
  - `WorkerConfig.MaxConsecutiveFailures int`
  - `WorkerConfig.FailureBackoff time.Duration`
  - `process` returns `(limited bool, failed bool, err error)`
  - config fields `EtradeMaxConsecutiveFailures int` (`ETRADE_MAX_CONSECUTIVE_FAILURES`, default `10`) and `EtradeFailureBackoff time.Duration` (`ETRADE_FAILURE_BACKOFF`, default `15m`)

- [ ] **Step 1: Write the failing test**

```go
func TestWorkerBacksOffAfterConsecutiveFailures(t *testing.T) {
	portal := &fakeWorkerPortal{reg: func(string) (*Registration, error) { return nil, ErrTransient }}
	store := &fakeWorkerStore{ranges: []*Range{testRange(0)}}
	cfg := testWorkerConfig()
	cfg.MaxConsecutiveFailures = 3
	worker, runCtx, cancel := testWorker(portal, store, cfg)
	store.onCommit = func(Outcome) {
		if len(store.commits) == 3 {
			cancel()
		}
	}

	require.NoError(t, worker.Run(runCtx))

	assert.Len(t, store.commits, 3)
	assert.Contains(t, store.heartbeats, "portal errors; backing off")
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/etrade/ -run TestWorkerBacksOffAfterConsecutiveFailures -v`
Expected: FAIL (no backoff heartbeat).

- [ ] **Step 3: Implement the guard**

Track `consecutiveFailures` in `Run`. After each `process` call (job and range branches), increment when `failed` is true, reset on success, and when the count reaches `MaxConsecutiveFailures` write `Heartbeat(ctx, "run", tin, "portal errors; backing off")`, sleep `FailureBackoff`, and reset. Define `failed` as `out.Status == ProbeFailed && !limited` so WAF backoff keeps its own path. Wire the two config values in `etradeWorkerConfig`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd server && go test ./internal/ingest/sources/etrade/ -run 'TestWorker' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/etrade/worker.go \
        server/internal/ingest/sources/etrade/worker_test.go \
        server/internal/config/config.go server/cmd/crawler/main.go
git commit -m "fix(etrade): back off after consecutive portal failures"
```

---

### Task 6: Admin types and BFF routes

**Files:**
- Modify: `admin/src/lib/types.ts` (add `priority` to `RangeRow`; add request types)
- Create: `admin/src/app/api/admin/sources/[source]/ranges/route.ts`
- Create: `admin/src/app/api/admin/sources/[source]/ranges/[rangeId]/route.ts`
- Create: `admin/src/app/api/admin/sources/[source]/survey/route.ts`

**Interfaces:**
- Consumes: `adminApiFetch`, `errorResponse`, `forwardResponse`, `isJSON`, `isSameOrigin`.
- Produces:
  - `RangeRow.priority: number`
  - `type RangeCreateInput = { prefix?: string; start_tin?: number; end_tin?: number; name?: string; priority?: number }`
  - `type RangePatchInput = { name?: string; start_tin?: number; end_tin?: number; priority?: number; status?: "queued" | "paused" }`
  - `type SurveyInput = { anchors?: number[]; samples?: number; min_hit_rate?: number; refine?: boolean; seed?: boolean }`

- [ ] **Step 1: Add the types**

Add `priority: number` to `RangeRow` and the three request types from the Interfaces block. The `RangeRow` fields must match the JSON tags from Task 2 exactly.

- [ ] **Step 2: Implement the BFF routes**

Mirror `api/admin/sources/[source]/commands/route.ts`: same-origin check, JSON check, parse the body, forward with the browser cookie. `POST /ranges` forwards to `/api/v1/admin/sources/:source/ranges`; `PATCH`/`DELETE` forward to `/ranges/:rangeId`; `POST /survey` forwards to `/survey`. Reject unsupported methods with 405; reject a malformed body with 400 before forwarding.

- [ ] **Step 3: Verify the build**

Run: `cd admin && npm run lint && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add admin/src/lib/types.ts admin/src/app/api/admin/sources
git commit -m "feat(admin-ui): add range and survey BFF routes"
```

---

### Task 7: Ranges panel UI

**Files:**
- Create: `admin/src/components/ranges-panel.tsx`
- Modify: `admin/src/components/source-status-panel.tsx` (render `<RangesPanel>` and pass `status.ranges`, `status.control.desired_state`, `refresh`)
- Modify: `admin/src/lib/format.ts` if a TIN formatter is needed (`padStart(10, "0")`)

**Interfaces:**
- Consumes: `RangeRow`, `RangeCreateInput`, `RangePatchInput`, `SurveyInput`, the BFF routes from Task 6.
- Produces: `RangesPanel({ source, ranges, desiredState, onChanged }: { source: string; ranges: RangeRow[]; desiredState: string; onChanged: () => void })`

- [ ] **Step 1: Build the static panel and split button**

Render the table from `ranges` with columns Name, Status, Range, Probes, Hits, and row actions Edit/Delete. Toolbar: a split button whose primary half is `Add range` and whose chevron opens a one-item menu `Add multiple…`, plus a `Reseed…` button. Use plain Tailwind consistent with the existing console.

- [ ] **Step 2: Implement the dialogs**

Create dialog: prefix input with a live preview (`0067 → 0067000000–0067999999 · 1,000,000 TINs`), optional name and priority, client-side validation matching the server, and an overlap warning (confirm) computed from `ranges`. Edit dialog: prefilled start/end/name/priority/status. Delete dialog: confirmation text explains that counters are lost but probes and companies are kept. Bulk dialog: textarea, one prefix or `start-end` per line, sequential POSTs with per-line errors. Reseed dialog: anchors/prefixes, samples, threshold, refine, seed; the submit button is disabled with "Stop the crawler first" when `desiredState === "running"`. Convert a 4–9 digit prefix to its block start with the same `prefix × 10^(10−L)` rule; use a 10-digit value as an anchor unchanged and reject 1–3 digit prefixes client-side.

- [ ] **Step 3: Wire refresh and errors**

After every successful mutation call `onChanged()`; show server `detail` text inline. Keep the existing 5-second status poll as the table's refresh path.

- [ ] **Step 4: Verify the build**

Run: `cd admin && npm run lint && npm run build`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add admin/src/components/ranges-panel.tsx admin/src/components/source-status-panel.tsx
git commit -m "feat(admin-ui): manage etrade ranges from the crawler page"
```

---

### Task 8: Documentation and full verification

**Files:**
- Modify: `server/README-registry.md` (range management, prefix rule, reseed command, new env vars)
- Modify: `README.md` only if it lists crawler operations

- [ ] **Step 1: Document the operator flow**

Add a section covering: the split button, prefix expansion with the `0067 → 67000000–67999999` example, the 1M cap, cursor clamps on edit, delete semantics, reseed prerequisites (crawler stopped), and the two new env values. Record that a `survey` command's report appears in the command journal.

- [ ] **Step 2: Run the full server checks**

Run: `cd server && go build ./... && go vet ./... && go test ./... -short`
Expected: PASS. Then run the DB-backed suites on CI (Docker) or locally where `template1` is healthy: `go test ./...`.

- [ ] **Step 3: Run the full admin checks**

Run: `cd admin && npm run lint && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add server/README-registry.md README.md
git commit -m "docs: document etrade range management and reseed"
```

---

## Post-implementation check

After the branch is green and deployed:

1. Portal reachable again; etrade restarted.
2. Create `0067` from the UI; confirm the range appears queued and `last_tin` advances.
3. Edit its end to a value below the cursor; confirm the range completes.
4. Delete a done range; confirm the audit row.
5. Press Reseed with `0067` while stopped; confirm the command runs and the report lands in the journal.
