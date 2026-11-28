# Admin dashboard runbook

The admin app is an internal operations surface. It is not public, not indexed,
and not part of the consumer deployment.

## Required configuration

Admin app (server-side only):

| Variable | Purpose |
|---|---|
| `HUBEL_API_URL` | Go API base URL, e.g. `http://api:3000`. |
| `TRUAUTH_LOGIN_URL` | TruAuth sign-in page. Required; the app refuses to guess. |
| `ADMIN_BASE_URL` | Public admin origin, used for redirects and same-origin checks. |
| `PORT` | Default `3001`. |

API: optional `ADMIN_QUERY_TIMEOUT` (default `5s`).

Crawler: `CRAWLER_SERVE_POLL_INTERVAL` (default `3s`), `CRAWLER_WORKER_ID`
(optional), `CRAWLER_ENABLED` (kill switch), and the existing per-source budgets.

## First rollout

1. Apply migration `009_admin_control.sql` by starting the API.
2. Switch both crawler containers to `crawler serve --source <name>`.
3. eTrade seeds `desired_state='running'` and resumes automatically.
4. **AddisBiz seeds `desired_state='stopped'`.** An admin must press Start once
   to begin a run. This is intentional: a fresh full crawl is an operator
   decision.

## What the actions do

- **Start (auto):** resumes an incomplete AddisBiz run, otherwise creates one.
  eTrade continues sweeping.
- **Start new run (AddisBiz only):** cancels the incomplete run and abandons its
  queued work, then creates a fresh run. The UI confirms this.
- **Pause:** cancels the run context; a page run is marked `paused` and stays
  resumable. eTrade releases its current job; ranges/probes persist.
- **Stop:** cancels the run. AddisBiz turns the paused run into `cancelled`;
  queued work stays in that run for audit and is not carried into the next run.
  eTrade claims no new work; state persists.
- **Retry / Reindex:** queued as commands and executed by the worker; they do
  not change desired state.

## Reading worker state

- `Desired state` is operator intent.
- `Worker` is observed reality: `online` means a heartbeat in the last 60s.
- If desired is running but the worker is offline, or a command is pending, the
  next worker connection applies it. The UI shows that gap instead of claiming
  success.
- A page run left `running` by a dead worker is reconciled on restart: `paused`
  intent marks it paused; `stopped` intent cancels it.

## Daily budget

When the daily request budget is exhausted the worker pauses and sleeps until
the next UTC day, waking periodically to honor Pause/Stop. It does not tight
loop, and a budget pause is never treated as run completion.

## Verifying a command

1. Open `/crawlers/<source>`.
2. The command journal shows `pending` until the worker consumes it.
3. `Consumed` time plus `Result` (`applied`, `already_running`, `ok`, `error`,
   `unsupported`) is the acknowledgement.
4. If it stays pending for more than a minute, check the worker container and
   its heartbeat.

## Access control

- Every admin API route requires a TruAuth session with the `owner` or `admin`
  organization role. `owner` outranks `admin`; both are TruAuth manager roles.
- Remove the role in TruAuth to revoke access; the next API call re-checks it.
- Put the admin host behind TLS and, recommended, an IP allowlist or VPN.
- `X-Robots-Tag`, `robots.txt`, and page metadata all disable indexing. These
  are defense in depth, not access control.

## Capture-complete AddisBiz enrichment

AddisBiz records keep every field the listing published, including all sector →
category pairs, descriptions, and the company-details table. The normalized
record is stored in `business_source_records.payload`; `business_attributes`
is the queryable projection; categories carry a canonical `sectors.id` when the
source slug is mapped.

- **Existing records are not backfilled.** A record only gains the new fields
  when its detail page is fetched again. Enrichment therefore requires an
  explicit full re-crawl: open `/crawlers/addisbiz`, press **Start new run**, and
  let it complete. Until then, old records show only the fields captured before
  the migration.
- **Unmapped sectors are safe.** If AddisBiz publishes a sector slug that is not
  in `sector_aliases`, the category row is still written with its raw labels and
  `sector_id = NULL`. The company detail page marks it `unmapped`. Nothing fails.
- **Mapping a new sector later.** Add the sector and alias, then re-resolve the
  null rows without re-crawling:

```sql
INSERT INTO sectors (slug, label) VALUES ('new-sector', 'New Sector')
ON CONFLICT (slug) DO NOTHING;

INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'addisbiz', slug, id FROM sectors WHERE slug = 'new-sector'
ON CONFLICT (source, alias_slug) DO NOTHING;

UPDATE business_categories bc
SET sector_id = sa.sector_id
FROM sector_aliases sa
WHERE bc.sector_id IS NULL
  AND sa.source = bc.source
  AND sa.alias_slug = bc.sector_slug;
```

The publisher reads the alias map at process start, so restart the crawler/API
after a mapping change for newly crawled rows to pick it up.
