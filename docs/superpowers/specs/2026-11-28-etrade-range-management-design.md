# Etrade range management and in-UI reseed — design

**Date:** 2026-11-28
**Status:** draft, awaiting operator approval
**Scope:** etrade crawler only (the page crawlers have no range concept)

## Intent

Give an operator direct control of `etrade_crawl_ranges` from the admin console: create,
edit, and delete ranges, including bulk creation from TIN prefixes. Add a "Reseed" action
that runs the etrade survey from the UI instead of an SSH one-off.

The trigger was operational. The survey seeded a single `0–350` range, the worker then went
idle, and getting more coverage required hand-written SQL. On 2026-11-28 the portal was down
(`502`, `x-router-status: MISS : no available server`) and the worker advanced a range cursor
through 175 failed probes before it was stopped by hand. Both the range controls and the
outage guard exist so an operator never has to do that again.

## Goals

- Full range CRUD from `/crawlers/etrade`: create (single or bulk), edit, delete.
- Prefix input: `0067` becomes `0067000000–0067999999` (1,000,000 TINs).
- Edits and deletes take effect on the live worker within one TIN.
- Reseed runs the survey with operator-supplied prefixes/anchors and a threshold.
- Range mutations and survey runs are audited in the existing command journal.
- A portal outage pauses the worker instead of burning the range.

## Non-goals

- Per-TIN editing or deletion.
- Deleting probe history or businesses.
- A new permission model: the existing `owner`/`admin` gate on `/api/v1/admin` is enough.
- Changes to the page crawlers or their run controls.

## Anti-goals

- Running the survey inside the API process (long request, lock fights, dies on restart).
- Replacing or deleting existing ranges when reseeding. Seeding is additive and
  idempotent by name.
- Allowing a range wider than `ETRADE_MAX_RANGE_WIDTH` (default 1,000,000).

## Constraints

- Server builds and deploys as `linux/amd64` through the existing pipeline.
- Migrations run on server startup and are forward-only.
- The etrade worker re-reads the range from the DB on every TIN
  (`worker.go` calls `NextRange` inside the loop), so DB edits are live; no worker
  restart is needed.
- The etrade advisory lock is held by `Worker.Run` for the whole run, so a survey cannot
  run while the worker is crawling.

## Approaches considered

1. **Dedicated admin endpoints, survey as a worker command (chosen).** Range CRUD writes
   the shared DB directly and returns immediately. Reseed records a `survey` command that
   the serve process executes while holding the etrade lock. Ranges are live; the survey
   runs where the lock already belongs.
2. **Everything through the worker command queue.** Consistent, but adding a range would
   wait for a worker poll, and a stopped worker would make the UI look broken. Rejected.
3. **Survey inside the API process.** Holds an HTTP request for ~30 minutes, races the
   worker for the advisory lock, and dies with the web server. Rejected.

## Decisions

1. **Prefix expansion.** A prefix of length `L` (4–9 digits) expands to
   `start = prefix × 10^(10−L)`, `end = start + 10^(10−L) − 1`. `L < 4` exceeds the 1M
   width cap and is rejected with a message to split it. Explicit 10-digit start/end is
   also accepted. This is the correction to the 2026-11-28 manual seed, which used
   6,700,000 for `0067` instead of 67,000,000.
2. **Create is additive.** Insert only if the name does not exist. A duplicate name returns
   `409`. Overlapping ranges are allowed with a UI warning: the worker skips TINs whose
   `next_attempt_at` is in the future, so an overlap costs at most a few probes.
3. **Edit is live and clamped.** Editable fields: `name`, `start_tin`, `end_tin`,
   `priority`, `status` (`queued` / `paused`). If `last_tin` falls outside the new bounds it
   is clamped into them. Shrinking `end_tin` below the cursor completes the range on the
   next iteration. Widening `start_tin` past the cursor jumps forward.
4. **Delete is safe but destructive of counters.** Probe history and businesses are kept;
   the range row's `probe_count` / `hit_count` go away. The UI confirms this in the dialog.
5. **Audit in `crawl_commands`.** Range mutations are inserted with `consumed_at = NOW()`
   and a JSON `result`, so they show on the Audit page without a new table. The command
   vocabulary grows to `range_add`, `range_update`, `range_delete`, `survey`.
6. **Reseed is a worker command.** Payload:
   `{anchors: [int], samples: 100, min_hit_rate: 0.2, refine: true, seed: true}`.
   Prefixes are converted to their block start before submission. The serve process runs
   `etrade.RunSurvey` and writes a compact report into `crawl_commands.result`
   (requests, per-anchor hit rate, ranges seeded). The UI refuses to submit while the
   crawler is running, because the worker holds the lock.
7. **Outage guard.** The worker counts consecutive transient probe failures. After
   `ETRADE_MAX_CONSECUTIVE_FAILURES` (default 10) it writes a heartbeat note and sleeps
   `ETRADE_FAILURE_BACKOFF` (default 15m) before resuming, so a portal outage costs ten
   requests instead of a full range. Failed TINs keep their `next_attempt_at` and are
   retried by the existing due-probe path.
8. **Plain Tailwind, not HeroUI.** HeroUI is a dependency but no admin screen uses it; a
   hand-built split button matches the existing console. No new dependency.

## API

All routes live under the existing authenticated admin group
(`RequireAnyRole("owner", "admin")`).

| Method | Path | Body |
|---|---|---|
| `POST` | `/api/v1/admin/sources/etrade/ranges` | `{prefix?, start_tin?, end_tin?, name?, priority?}` |
| `PATCH` | `/api/v1/admin/sources/etrade/ranges/:id` | any of the editable fields |
| `DELETE` | `/api/v1/admin/sources/etrade/ranges/:id` | — |
| `POST` | `/api/v1/admin/sources/etrade/survey` | `{anchors?, samples?, min_hit_rate?, refine?, seed?}` |

Validation errors are 400 with the existing RFC 7807 shape; duplicate name is 409. The
ranges list keeps coming from `GET /sources/:source/status` (`ranges`), so the table
refreshes with the existing 5-second poll.

## UI

On `/crawlers/etrade`, the Ranges section gains a toolbar and row actions:

```
Ranges                                       [ Add range ▾ ]  [ Reseed… ]
┌──────────────────────────────────────────────────────────────────────────┐
│ Name                   Status   Range                     Probes   Hits  │
│ manual-0067…           queued   0067000000–0067999999          0      0  │
│ survey-0000…           done     0000000000–0000000350        351    213  │
└──────────────────────────────────────────────────────────────────────────┘
                                      row: Edit · Delete
```

- **Add range** (primary) opens the create dialog: prefix or start/end, live preview
  (`0067 → 0067000000–0067999999 · 1,000,000 TINs`), name, priority.
- **Add multiple** (chevron) accepts one prefix or `start-end` pair per line and reports
  per-line errors, creating the valid ones.
- **Edit** reuses the dialog; **Delete** confirms.
- **Reseed** opens a small form: prefixes/anchors (blank = the 17 standard anchors),
  samples, threshold, refine, seed. Disabled with a "Stop the crawler first" hint while
  `desired_state = running`.

BFF routes mirror the existing `api/admin/sources/[source]/commands` handler: same-origin,
JSON-only, cookie forwarded, response passed through.

## Files

- `server/internal/admin/store.go` — range types, CRUD methods, validation, audit rows.
- `server/internal/database/migrations/011_etrade_range_commands.sql` — widen the
  `crawl_commands.command` check.
- `server/internal/api/handlers/admin.go` — four handlers, etrade-only guard.
- `server/cmd/crawler/serve.go` and `main.go` — claim `survey`, run the etrade survey,
  store the report.
- `server/internal/ingest/sources/etrade/worker.go` — consecutive-failure guard.
- `server/internal/config/config.go` — the two new env values.
- `admin/src/components/source-status-panel.tsx` — ranges toolbar, dialogs.
- `admin/src/app/api/admin/sources/[source]/ranges/**` and `survey/**` — BFF.
- `admin/src/lib/types.ts` — range and survey payloads.

## Testing

- Store unit tests: prefix expansion, width cap, TIN range, duplicate name, cursor clamp,
  shrink completes, widen jumps.
- Handler tests: role gate, 400 shapes, 409 duplicate, non-etrade source rejected.
- Worker test: consecutive failures trigger the backoff instead of advancing.
- Survey command test: args parse, prefix anchors land in the report.
- `go build ./... && go vet ./... && go test ./...`; `npm run lint && npm run build` in
  `admin`. Integration tests follow the existing `testing.Short()` pattern (local
  `template1` collation issue is environmental; CI is authoritative).

## What is left to the builder

- Exact Go type names and generated query additions (`sqlc`).
- Whether `survey` is claimed in `executeCommands` or a sibling goroutine; either is fine
  as long as it only runs when no crawl is active.
- Dialog copy and error strings.
- The endpoint could later grow a `GET /ranges` list if the status payload becomes too
  large; not needed at current volumes.
