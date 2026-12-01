# Efoyta capture

One-off harvest of the Ethiopian/Eritrean business listings from
[efoyta.com/directory](https://efoyta.com/directory). This is not a registered
crawler source: the listing set is small (85 rows) and does not need scheduled
crawling, so it is captured locally and committed.

## What it produces

`data/efoyta_capture.jsonl` — one JSON envelope per listing:

```json
{
  "captured_at": "2026-12-01T00:00:00Z",
  "external_key": "co1",
  "kind": "business",
  "raw": { "...": "the efoyta row exactly as published" },
  "record": { "...": "ingest.Record shape, including Raw" },
  "source": "efoyta",
  "source_url": "https://efoyta.com/business/co1"
}
```

`record` uses the same field names and types as Go's `ingest.Record` JSON
(`SourceKey`, `Name`, `Phones`, `Website`, `Address`, `SectorSlug`,
`CategorySlug`, `Attributes`, `Descriptions`, `Extras`, `Raw`, ...), so a
future import can unmarshal a line and hand it straight to the publisher
without a second mapping pass. `Attributes[].Raw` is an object
(`{"value": ...}`) because the Go field is `map[string]any`. Empty optional
values are omitted, not written as `""` or `null`.

The Go test `server/internal/ingest/efoyta_capture_contract_test.go` decodes
every committed line into `ingest.Record` and fails if the artifact drifts
from the publisher's types.

`data/efoyta_capture.summary.json` — counts per category, per sector, and per
country, plus any rows skipped for missing ids or names.

## Re-running

```bash
cd server/scripts/efoyta
python3 capture.py                                  # fetch live, timestamp now
python3 capture.py --captured-at 2026-12-01T00:00:00Z
```

Re-running with the same `--captured-at` produces byte-identical files, so a
git diff only shows real source changes. `EFOYTA_SUPABASE_URL` and
`EFOYTA_SUPABASE_KEY` override the built-in public endpoint and key.

To re-map a saved dump without touching the network:

```bash
python3 capture.py --input rows.json --outdir /tmp/efoyta
```

## Tests

```bash
cd server/scripts/efoyta
python3 -m unittest discover -v
```

Python 3 standard library only.

## Import (not implemented here)

Uploading the capture to the cloud and creating companies needs:

1. A new migration adding `efoyta` to the `businesses.chk_data_source`
   constraint and to `source_registry` (`kind = 'api'`).
2. A replay command that reads each line, unmarshals `record` into
   `ingest.Record`, and calls the publisher with source `efoyta`.

Category mapping lives in `mapping.py`; an unmapped category aborts the run
rather than silently dropping a listing.
