# Etrade TIN registry cache — runbook

The `crawler` binary fills Hubel's registry cache from `etrade.gov.et` and
serves it through the existing TIN lookup. The API never calls the portal; it
reads Postgres only.

Design: `docs/superpowers/specs/2026-11-25-etrade-tin-ingestion-design.md`.
Shared ingestion spine: `docs/superpowers/specs/2026-11-25-addisbiz-directory-ingestion-design.md`.

## Processes

| Command | Purpose |
|---|---|
| `crawler survey --source etrade [--seed] [--samples N]` | Probe anchors, print hit rates, seed dense ranges with `--seed`. One-off; takes the etrade lock, counts against the daily budget, and resumes recorded anchors. |
| `crawler run --source etrade` | Steady-state worker: priority jobs first, then ranges. It also enqueues due probes and reclaims stale running jobs every five minutes, so `revalidate` is optional. |
| `crawler status --source etrade [--json]` | Heartbeat, today's budget, probe totals, ranges, recent failures. |
| `crawler retry --source etrade` | Requeue every probe whose `next_attempt_at` is due. |
| `crawler revalidate --source etrade` | Nightly gap-filler; same queue as `retry`. |
| `crawler reindex --source etrade` | Repair Typesense from `business_source_records`. |

One process per source. The per-source advisory lock (`crawler:etrade`) makes a
second `run --source etrade` exit immediately; AddisBiz has its own lock.

## Politeness

- One request in flight, `ETRADE_MIN_INTERVAL=1s` between starts.
- `HubelBot/1.0` plus `ETRADE_USER_AGENT`; `x-clientid: hubel-crawler`;
  `referer: https://etrade.gov.et/business-license-checker`.
- `Lang=en` so dates are Gregorian.
- One `417` pauses and retries; five in a row sets the heartbeat note
  `paused_waf` and pauses the worker. Do not raise concurrency to work around
  it.

## Daily budget

`ETRADE_DAILY_REQUEST_BUDGET` (default `30000`) counts portal HTTP requests,
not TINs, and is stored in `crawl_usage(day, 'etrade')`. A TIN costs one
registration call plus one call per licence. `ETRADE_PRIORITY_RESERVE` (default
`4000`) lets cache-through jobs run above the background cap. The worker sleeps
until the next UTC midnight when the cap is reached.

Raise the budget only after a week with a near-zero `417` rate.

## TLS

The portal sends an incomplete chain. `deploy/certs/gsgccr3evtlsca2025.crt`
(the GlobalSign GCC R3 EV TLS CA 2025 intermediate) is appended to the system
roots. In containers it is at `/certs/gsgccr3evtlsca2025.crt`; outside, the
default is `deploy/certs/gsgccr3evtlsca2025.crt` relative to `server/`.

Rotate it when the chain changes:

```bash
cd server
./scripts/fetch-etrade-intermediate.sh   # downloads and converts DER to PEM
go test ./internal/ingest/sources/etrade -run TestBundledIntermediateParses
```

`ETRADE_INSECURE_SKIP_VERIFY=true` exists for local debugging only and is logged
loudly. Never ship it enabled; a TLS failure pauses the worker.

## Recheck policy

| Probe status | Next attempt |
|---|---|
| `fetched` | `RECHECK_FETCHED_DAYS` (90) |
| `partial` | 6 hours |
| `absent` | `RECHECK_ABSENT_DAYS` (180) |
| `failed` | backoff, then 6 hours |
| `skipped` | 30 days |
| claimed row | `CLAIMED_RECHECK_DAYS` (30) |

A range stops after `ETRADE_STOP_AFTER_ABSENT` (10000) consecutive misses and
resumes from its persisted `last_tin` on restart. Claim state is derived from
`memberships`/`profiles`; it is never a partition key.

## Cache-through

`GET /api/v1/businesses/tin/{tin}` stays `200`/`404`. A miss queues a priority
fetch when the worker heartbeat is fresh (`ETRADE_HEARTBEAT_TTL`, 2 minutes) and
returns `meta.cache="miss"` with `meta.fetch_queued`.

`?wait=true` polls Postgres (never the portal) for `LOOKUP_WAIT` (3s):

| Result | Response |
|---|---|
| filled | `200` with `data` + `meta` |
| still queued/running | `202` + `Retry-After: 2` |
| probe `failed`/`skipped` and not yet due | `422` + `meta.next_attempt_at` |
| worker unhealthy | `503` + `Retry-After` |

## Admin

Both routes require the TruAuth admin role:

- `GET /api/v1/admin/registry/status`
- `GET /api/v1/admin/registry/tin/{tin}/source` (raw payloads, photos stripped)

## Troubleshooting

- `417 Invalid referer headerr`: the referer header is missing or changed. It is
  set in `etrade.NewFetcher`; do not add request options elsewhere.
- TLS `unknown authority`: run the fetch script and re-check `ETRADE_CA_FILE`.
  Check the leaf expiry (the observed leaf expires 2026-12-09).
- `status` shows `paused_waf`: let the pause expire; investigate the 417 cause
  before restarting.
- No worker heartbeat: the process is not running, lost its lock, or migrations
  failed. Cache-through returns `503` in that state.
- Index drift after a crash: `crawler reindex --source etrade`.
