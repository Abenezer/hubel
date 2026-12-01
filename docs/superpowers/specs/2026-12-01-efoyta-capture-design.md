# Efoyta directory capture (one-off harvest)

Date: 2026-12-01
Status: approved

## Intent

Import the Ethiopian/Eritrean business listings from https://efoyta.com/directory
into Hubel. The listing set is small (85 published rows), so this is a one-off
local harvest to a file, not a crawler source registered in `source_registry`.

The user runs the script locally, commits the capture file, and a later task
uploads it to the cloud and creates companies through the shared publisher.

## Facts established during recon

- efoyta.com is a React SPA backed by Supabase. Directory rows are publicly
  readable through the project's REST API, so no HTML parsing is needed.
- 85 published rows, 85 unique ids, all with phone, address, latitude,
  longitude, description and rating; 32 have a website.
- 84 rows are `country = 'USA'`, 1 is `Ethiopia` (Addis Ababa).
- `business_photos` is empty; `cover_image`/`gallery` live on the row itself.
- robots.txt allows everything (not needed for the API path, but noted).
- Detail URL pattern is `https://efoyta.com/business/{id}`.
- Hubel stores the publisher payload as `json.Marshal(ingest.Record)`, so a
  capture file holding that shape can be replayed through `Publisher.Publish`
  later without a second mapping pass.

## Goals

- A reproducible stdlib-only script that writes the full capture to a file.
- One JSONL record per efoyta listing, in the `business_source_records`
  envelope plus the normalized `ingest.Record` payload.
- Category mapped onto one of Hubel's 20 seeded sector slugs.
- Nothing written to any database in this task.

Non-goals: crawler adapter, `source_registry` row, migration, cloud upload,
scheduled refresh, photo download.

## Approach

`server/scripts/efoyta/capture.py` (Python 3, stdlib `urllib`/`json` only):

1. `GET {SUPABASE}/rest/v1/businesses?select=*&status=eq.published&order=id`
   with the public publishable key as `apikey` (override via env).
2. Map each row to the envelope + `Record` shape (table below).
3. Write `server/scripts/efoyta/data/efoyta_capture.jsonl`, one object per
   line: `{source, kind, external_key, source_url, captured_at, record, raw}`.
   `data/` is used instead of `out/` because the repo's `.gitignore` ignores
   `out/` and the capture must be committed.
4. Write `.../data/efoyta_capture.summary.json` with counts, per-category and
   per-sector tallies, and rows skipped for missing required fields.
5. Print the summary; exit non-zero if zero rows were captured.

Empty values are omitted rather than emitted as empty strings, matching the
source records the crawlers produce.

## Field mapping

| efoyta column | Record field |
|---|---|
| `id` | `SourceKey`, `external_key`; `source_url = https://efoyta.com/business/{id}` |
| `kind` | literal `business` |
| `name` | `Name` |
| `phone` | `Phones[0] = {Kind: office}` |
| `website` | `Website` (blank when null) |
| `address`/`city`/`region`/`country` | `Address` |
| `category` | `CategorySlug`, `Category` label via map |
| mapped sector | `SectorSlug`, `Sector` |
| `tagline` | `Descriptions.Short` |
| `description` | `Descriptions.Long` |
| `hours`, `price_level`, `languages`, `amenities`, `services`, `instagram`, `is_verified`, `is_featured`, `is_new`, `is_claimed`, `rating`, `review_count`, `cover_image`, `gallery`, `latitude`, `longitude` | `Attributes` (stable keys) and/or `Extras` |
| whole row | `Raw`, and the envelope `raw` |

## Category → sector map

| efoyta | Hubel sector |
|---|---|
| auto | automotive |
| foodDining | food-beverages |
| groceryMarkets | shopping |
| realEstate | construction |
| travelAgencies | tour-travel-car-rental |
| healthMedical | health |
| legalImmigration | business-professional-services |
| insurance | business-professional-services |
| eventsCatering | food-beverages |
| beautySalons | family-community |
| clothingTailors | shopping |
| accountingTax | business-professional-services |
| mediaEntertainment | advertising-promotion |
| electronicsPhones | shopping |
| moneyTransfer | business-professional-services |
| transportation | transport |
| homeServices | construction |
| education | education-university-school-training |

An unknown efoyta category aborts the run with the offending value, rather than
silently dropping rows.

## Later import (out of scope here)

Requires a new migration (the next free number; `014` is taken by the
in-progress ethyp work) adding `efoyta` to the `chk_data_source` constraint
and `source_registry` (`kind = 'api'`), then a small replay command that
unmarshals each line's `record` and calls the publisher with the `efoyta`
source.

## Trade-offs

- Chosen over a crawler adapter: 85 rows, no pagination, no anti-bot work; a
  registered source would add registry, budget, and admin surface for a set
  that will not be re-crawled soon.
- Chosen over a flat JSON/CSV: raw payload plus provenance is what the
  publisher needs, so import is a replay rather than a re-scrape.
- Capture is a committed artifact. If efoyta changes, re-run and diff.
