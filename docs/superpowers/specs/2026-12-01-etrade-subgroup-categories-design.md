# eTrade subgroup categories and one-time backfill

Date: 2026-12-01

## Intent

The eTrade crawler currently stores each licence's `SubGroups[]` in
`business_licenses.activity_groups` but never turns them into categories.
Operators want every etrade business categorised from the subgroup
descriptions, both for new crawls and for companies already ingested. A later
graph feature will consume the category values, so each business should also
carry its broad ESIC sector as a second category value.

## Decisions

- **Category source.** `SubGroups[].Description` from every licence, not just
  the primary one. Deduplicate by slug.
- **Label cleanup.** Trim whitespace and strip a leading `(12345)` code prefix.
  Descriptions arrive both as `"(71113) Land transport and related services"`
  and `"Road works contractor"`.
- **Broad sector.** The activity `Code` is an ESIC code; its first digit is the
  ESIC major division. Add that division title as a second category value.
  This is deterministic, so no keyword guessing and no canonical-sector
  mapping is needed yet.
- **Sector field.** Every written pair uses `sector_slug = "other"`,
  `sector_label = "Other"`, `sector_id = NULL`. The admin already labels a null
  sector as "unmapped", which is accurate.
- **Backfill method.** Rebuild directly from `business_licenses`, not by
  replaying publisher payloads or re-fetching the portal. No HTTP, no budget,
  no identity/conflict/provenance churn.
- **Trigger.** A new `backfill_categories` crawler command, consumed by the
  etrade worker, plus an "Update data" button on the etrade crawler page. The
  same function is exposed as `crawler backfill-categories --source etrade`
  for ops use.

## Category rules

For each distinct activity group across a business's licences:

1. `group_label` = trimmed description with a leading `\(\s*\d+\s*\)\s*`
   prefix removed. Skip when empty.
2. Emit pair `(other, group_label)` with slug = ASCII slug of `group_label`.
3. When `Code` names an ESIC major division, emit pair
   `(other, division_label)` with slug = ASCII slug of `division_label`.
4. Deduplicate pairs by `(sector_slug, category_slug)`.

ESIC major-division labels (concise forms of the official titles):

| Prefix | Label |
|---|---|
| 1 | Agriculture, Hunting, Forestry & Fishing |
| 2 | Mining & Quarrying |
| 3 | Manufacturing |
| 4 | Electricity, Gas & Water Supply |
| 5 | Construction |
| 6 | Trade, Hotels & Restaurants, Import & Export |
| 7 | Transport, Storage & Communication |
| 8 | Finance, Insurance, Real Estate & Business Services |
| 9 | Community, Social & Personal Services |
| 10 | NGOs, Foreign Representatives & Other |

Prefix rule: a five-digit code beginning with `10` is division 10; otherwise
the first digit is the division. A missing/zero/unrecognised code yields only
the subgroup pair. If a label slugs to empty (non-ASCII text), use
`esic-<code>` as the slug and keep the label.

The first pair also populates the legacy `Record.Sector/Category/SectorSlug/
CategorySlug` fields so any older consumer sees a consistent value.

## Parts

### Mapper (`server/internal/ingest/sources/etrade/mapper.go`)

- Collect activity groups across all licences and build `[]ingest.Category`.
- Set `Record.Categories` and the legacy single-category fields.
- Keep the existing persistence of `activity_groups` unchanged.

### Backfill (`server/internal/ingest/sources/etrade/backfill.go`)

- `BackfillCategories(ctx, pool, chunkSize) (Report, error)`.
- Read `(business_id, activity_groups)` from `business_licenses`, group by
  business, and compute pairs with the same rules as the mapper.
- Process business IDs in chunks (default 500). Each chunk is one transaction:
  delete `source='etrade'` category rows for those businesses, insert the new
  pairs, commit.
- Idempotent and safe to re-run. Returns businesses scanned, pairs written, and
  businesses skipped (no activity groups).
- No source-local advisory lock is taken; the command path only runs it while
  no crawl run is active.

### Command and UI

- Add `control.CommandBackfillCategories = "backfill_categories"`.
- `admin.validCommands` accepts it; reject it for any source other than
  `etrade`.
- Admin BFF command allowlist accepts it.
- Worker polls the command alongside `retry`/`reindex` but only claims it when
  `!hasActiveRun()`, matching the survey gate.
- Runtime gets `BackfillCategories func(ctx, args) (string, error)`, wired in
  `server/cmd/crawler/main.go` for etrade only.
- `SourceStatusPanel` shows an "Update data" button when the status source is
  `etrade`; the existing command/result line reports progress.
- `crawler backfill-categories --source etrade` calls the same function.

## Goals

- New and existing etrade businesses get subgroup + broad-sector category
  values.
- Re-running the update is safe and does not touch other sources.
- No portal requests, no budget use, no identity re-resolution.

## Non-goals

- Mapping ESIC divisions onto Hubel's 20 canonical sectors.
- Building the category graph itself.
- Changing how other sources derive categories.
- Re-fetching licences or rewriting `business_licenses`.

## Anti-goals

- Guessing a canonical sector from keywords or code prefixes beyond the ESIC
  major division.
- Deleting or replacing categories for any source other than `etrade`.
- Running the backfill concurrently with a live crawl.

## Constraints

- Unique key is `(business_id, source, sector_slug, category_slug)`.
- `business_categories.sector_label` is `NOT NULL`; use `"Other"`.
- Descriptions are usually English but may be blank or non-ASCII.
- The etrade worker is a single process; the crawl loop and command loop run
  concurrently, so the idle gate is required.

## Considered and rejected

- **Replay stored payloads through the publisher.** Reuses upstream logic but
  also re-runs identity, field authority, provenance, conflicts, and indexing
  for every business — too much blast radius for a category-only change.
- **Re-fetch from the portal.** Correct but burns the request budget and is
  unnecessary because the subgroups are already persisted.
- **Canonical 20-sector mapping now.** The ten ESIC divisions do not divide
  cleanly into twenty sectors; defer until the graph shows the needed
  precision.

## Verification

- Mapper tests: prefix stripping, multiple licences, dedupe, divisions 1-10,
  missing code, empty/non-ASCII description, legacy fields.
- Backfill integration test: seeds two etrade businesses plus another source,
  asserts etrade rows, untouched other-source rows, and idempotent re-run.
- Command tests: accepted for etrade, rejected elsewhere, consumed only when
  idle.
- Admin UI build and a manual smoke test against a dev database.
