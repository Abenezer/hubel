# Efoyta Directory Capture Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Harvest the 85 published efoyta.com business listings into a committed JSONL capture file shaped for Hubel's ingestion publisher.

**Architecture:** A stdlib-only Python script in `server/scripts/efoyta/` reads efoyta's public Supabase REST endpoint, maps each row onto `ingest.Record` field names, and writes a JSONL file plus a summary. A `--input` flag replays a saved raw dump so mapping and writing are testable without network. No database access, no crawler registration.

**Tech Stack:** Python 3.15 standard library (`urllib.request`, `json`, `argparse`, `pathlib`, `unittest`). No third-party packages.

**Spec:** `docs/superpowers/specs/2026-12-01-efoyta-capture-design.md`

## Global Constraints

- Python 3, standard library only. No new dependencies.
- Output goes to `server/scripts/efoyta/data/` (never `out/`, which is gitignored).
- Record payload field names must match Go's `ingest.Record` JSON exactly: `SourceKey`, `Kind`, `SourceURL`, `Name`, `Phones`, `Website`, `Address`, `Sector`, `Category`, `SectorSlug`, `CategorySlug`, `Categories`, `Attributes`, `Descriptions`, `Extras`.
- Empty optional values are omitted from `record`, never emitted as `""` or `null`.
- Unknown efoyta categories abort the run; they are never silently dropped.
- No writes to any database in this plan.
- The repo has unrelated uncommitted work in progress (ethyp source). Stage only the files this plan creates.

## Review Focus

- A row with a missing/`None` category must abort with the offending id and value named, not map to a default sector.
- A name containing quotes, backslashes, or newlines must still produce exactly one valid JSON line.
- Re-running with the same `--captured-at` must produce byte-identical files, so a diff only shows real data changes.
- A `null` or empty `website`, `tagline`, or array field must be omitted rather than rendered as `"null"`/`""`/`[]`.
- A zero-row response must exit non-zero instead of committing an empty capture.

---

### Task 1: Row-to-record mapping

**Files:**
- Create: `server/scripts/efoyta/mapping.py`
- Test: `server/scripts/efoyta/test_mapping.py`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `SECTOR_LABELS: dict[str, str]`
  - `CATEGORY_TO_SECTOR: dict[str, str]`
  - `CATEGORY_LABELS: dict[str, str]`
  - `class UnknownCategoryError(ValueError)`
  - `class InvalidRowError(ValueError)`
  - `def sector_for(category: str) -> tuple[str, str]` returning `(slug, label)`
  - `def map_row(row: dict, captured_at: str) -> dict` returning the capture envelope

- [ ] **Step 1: Write the failing test**

Create `server/scripts/efoyta/test_mapping.py`:

```python
import unittest

from mapping import (
    CATEGORY_TO_SECTOR,
    InvalidRowError,
    UnknownCategoryError,
    map_row,
    sector_for,
)

FULL_ROW = {
    "id": "co1",
    "name": "Lucy Ethiopian Restaurant",
    "category": "foodDining",
    "tagline": "Authentic Ethiopian flavors on East Colfax",
    "description": "Family-owned Denver favorite.",
    "address": "7401 E Colfax Ave",
    "city": "Denver",
    "region": "CO",
    "country": "USA",
    "latitude": 39.7402,
    "longitude": -104.9021,
    "phone": "+1 (720) 465-9883",
    "website": "https://lucyethiopianrestaurant.us",
    "instagram": None,
    "hours": '{"1": {"open": 660, "close": 1320}}',
    "price_level": 2,
    "languages": ["English", "Amharic"],
    "amenities": ["takeout", "parking"],
    "services": ["Doro Wot", "Shiro"],
    "rating": 4.5,
    "review_count": 61,
    "is_verified": False,
    "is_featured": True,
    "is_new": True,
    "is_claimed": False,
    "cover_image": "https://example.com/cover.jpg",
    "gallery": ["https://example.com/cover.jpg"],
    "status": "published",
}


class SectorTest(unittest.TestCase):
    def test_known_category_returns_slug_and_label(self):
        self.assertEqual(sector_for("auto"), ("automotive", "Automotive"))
        self.assertEqual(
            sector_for("legalImmigration"),
            ("business-professional-services", "Business & Professional Services"),
        )

    def test_unknown_category_raises(self):
        with self.assertRaises(UnknownCategoryError):
            sector_for("spaceships")

    def test_every_mapped_sector_has_a_label(self):
        for category in CATEGORY_TO_SECTOR:
            slug, label = sector_for(category)
            self.assertTrue(slug)
            self.assertTrue(label)


class MapRowTest(unittest.TestCase):
    def test_maps_identity_contact_and_descriptions(self):
        env = map_row(FULL_ROW, "2026-12-01T00:00:00Z")
        self.assertEqual(env["source"], "efoyta")
        self.assertEqual(env["kind"], "business")
        self.assertEqual(env["external_key"], "co1")
        self.assertEqual(env["source_url"], "https://efoyta.com/business/co1")
        self.assertEqual(env["captured_at"], "2026-12-01T00:00:00Z")
        rec = env["record"]
        self.assertEqual(rec["SourceKey"], "co1")
        self.assertEqual(rec["Name"], "Lucy Ethiopian Restaurant")
        self.assertEqual(rec["Phones"], [{"Kind": "office", "Number": "+1 (720) 465-9883"}])
        self.assertEqual(rec["Website"], "https://lucyethiopianrestaurant.us")
        self.assertEqual(rec["Address"]["City"], "Denver")
        self.assertEqual(rec["Descriptions"]["Short"], "Authentic Ethiopian flavors on East Colfax")
        self.assertEqual(rec["Descriptions"]["Long"], "Family-owned Denver favorite.")

    def test_maps_sector_and_category(self):
        rec = map_row(FULL_ROW, "2026-12-01T00:00:00Z")["record"]
        self.assertEqual(rec["SectorSlug"], "food-beverages")
        self.assertEqual(rec["Sector"], "Food & Beverages")
        self.assertEqual(rec["CategorySlug"], "foodDining")
        self.assertEqual(rec["Category"], "Food & Dining")
        self.assertEqual(len(rec["Categories"]), 1)
        self.assertEqual(rec["Categories"][0]["SectorSlug"], "food-beverages")

    def test_collects_attributes_and_extras(self):
        rec = map_row(FULL_ROW, "2026-12-01T00:00:00Z")["record"]
        keys = {a["Key"] for a in rec["Attributes"]}
        self.assertEqual(
            keys,
            {"hours", "price_level", "languages", "amenities", "services", "rating", "review_count", "cover_image"},
        )
        rating = next(a for a in rec["Attributes"] if a["Key"] == "rating")
        self.assertEqual(rating["Value"], "4.5")
        self.assertEqual(rating["Raw"], 4.5)
        self.assertEqual(rec["Extras"]["latitude"], 39.7402)
        self.assertEqual(rec["Extras"]["category_key"], "foodDining")
        self.assertEqual(rec["Extras"]["gallery"], ["https://example.com/cover.jpg"])
        self.assertTrue(rec["Extras"]["is_featured"])

    def test_omits_empty_optional_fields(self):
        row = {"id": "co2", "name": "Bare Minimum", "category": "auto"}
        rec = map_row(row, "2026-12-01T00:00:00Z")["record"]
        self.assertNotIn("Website", rec)
        self.assertNotIn("Phones", rec)
        self.assertNotIn("Descriptions", rec)
        self.assertNotIn("Attributes", rec)
        self.assertEqual(rec["Extras"], {"category_key": "auto"})

    def test_unknown_category_raises_with_id(self):
        row = dict(FULL_ROW, category="spaceships")
        with self.assertRaises(UnknownCategoryError) as ctx:
            map_row(row, "2026-12-01T00:00:00Z")
        self.assertIn("co1", str(ctx.exception))
        self.assertIn("spaceships", str(ctx.exception))

    def test_missing_id_or_name_raises_invalid_row(self):
        with self.assertRaises(InvalidRowError):
            map_row({"name": "No id", "category": "auto"}, "2026-12-01T00:00:00Z")
        with self.assertRaises(InvalidRowError):
            map_row({"id": "co3", "name": " ", "category": "auto"}, "2026-12-01T00:00:00Z")


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd server/scripts/efoyta && python3 -m unittest test_mapping -v`
Expected: FAIL — `ModuleNotFoundError: No module named 'mapping'`

- [ ] **Step 3: Implement `server/scripts/efoyta/mapping.py`**

Define the three tables from the spec. Use these exact values:

`SECTOR_LABELS` (the 11 sectors this source reaches):
```python
SECTOR_LABELS = {
    "automotive": "Automotive",
    "food-beverages": "Food & Beverages",
    "shopping": "Shopping",
    "construction": "Construction, Engineering & Real Estate",
    "tour-travel-car-rental": "Tour / Travel / Car Rental",
    "health": "Health",
    "business-professional-services": "Business & Professional Services",
    "family-community": "Family, Recreation & Community",
    "advertising-promotion": "Advertising, Promotion, Media & Entertainment",
    "transport": "Transport",
    "education-university-school-training": "Education / University, School & Training",
}
```

`CATEGORY_TO_SECTOR` — the 18 rows of the spec's mapping table:
`auto→automotive`, `foodDining→food-beverages`, `groceryMarkets→shopping`,
`realEstate→construction`, `travelAgencies→tour-travel-car-rental`,
`healthMedical→health`, `legalImmigration→business-professional-services`,
`insurance→business-professional-services`, `eventsCatering→food-beverages`,
`beautySalons→family-community`, `clothingTailors→shopping`,
`accountingTax→business-professional-services`,
`mediaEntertainment→advertising-promotion`, `electronicsPhones→shopping`,
`moneyTransfer→business-professional-services`, `transportation→transport`,
`homeServices→construction`, `education→education-university-school-training`.

`CATEGORY_LABELS`: `auto→Auto`, `foodDining→Food & Dining`,
`groceryMarkets→Grocery & Markets`, `realEstate→Real Estate`,
`travelAgencies→Travel Agencies`, `healthMedical→Health & Medical`,
`legalImmigration→Legal & Immigration`, `insurance→Insurance`,
`eventsCatering→Events & Catering`, `beautySalons→Beauty & Salons`,
`clothingTailors→Clothing & Tailors`, `accountingTax→Accounting & Tax`,
`mediaEntertainment→Media & Entertainment`,
`electronicsPhones→Electronics & Phones`, `moneyTransfer→Money Transfer`,
`transportation→Transportation`, `homeServices→Home Services`,
`education→Education`.

`sector_for(category)` strips/normalizes whitespace, raises
`UnknownCategoryError(f"unknown efoyta category {category!r}")` when absent.

`map_row(row, captured_at)`:
1. `external_key = str(row.get("id") or "").strip()`; `name = str(row.get("name") or "").strip()`. If either is empty raise `InvalidRowError` naming the other.
2. Raise `UnknownCategoryError(f"business {external_key}: unknown efoyta category {category!r}")` for an unmapped category.
3. Build `record` with only non-empty keys: `SourceKey`, `Kind: "business"`, `SourceURL: f"https://efoyta.com/business/{external_key}"`, `Name`, `Phones` (only when `phone`), `Website` (only when non-blank), `Address` (omit the whole key when street/city/region/country are all blank; otherwise include with empty strings for missing parts), `SectorSlug`/`Sector`/`CategorySlug`/`Category`, `Categories` (single entry with `Path: []`), `Descriptions` (only when `tagline` or `description` non-blank; include only the non-blank of `Short`/`Long`), `Attributes`, `Extras`.
4. Attributes, in this order, each `{"Key","Label","Value","Raw"}` with `Value` a string and `Raw` the original JSON value: `hours`/Hours (`Value = hours` when it is a string, else `json.dumps(hours, sort_keys=True)`), `price_level`/Price level, `languages`/Languages (`Value = ", ".join`), `amenities`/Amenities (`", ".join`), `services`/Services (`", ".join`), `instagram`/Instagram, `rating`/Rating (`Value = str(rating)`), `review_count`/Reviews, `cover_image`/Cover image. Skip every attribute whose value is `None`, `""`, `[]`, or `{}`. Booleans `is_verified`/`is_featured`/`is_new`/`is_claimed` are not attributes; they go in `Extras` only when true.
5. `Extras`: always `category_key`; add `latitude`, `longitude`, and `gallery` when present/non-empty; add each true boolean flag by name.
6. Envelope: `{"source": "efoyta", "kind": "business", "external_key": external_key, "source_url": record["SourceURL"], "captured_at": captured_at, "record": record, "raw": row}`.

- [ ] **Step 4: Run the tests**

Run: `cd server/scripts/efoyta && python3 -m unittest test_mapping -v`
Expected: 9 tests pass.

- [ ] **Step 5: Commit**

```bash
git add server/scripts/efoyta/mapping.py server/scripts/efoyta/test_mapping.py
git commit -m "feat: map efoyta listings to ingestion records"
```

---

### Task 2: Capture builder and file writer

**Files:**
- Create: `server/scripts/efoyta/capture.py`
- Test: `server/scripts/efoyta/test_capture.py`

**Interfaces:**
- Consumes: `mapping.map_row`, `mapping.InvalidRowError` from Task 1.
- Produces:
  - `CAPTURE_NAME = "efoyta_capture.jsonl"`
  - `SUMMARY_NAME = "efoyta_capture.summary.json"`
  - `def build_capture(rows: list[dict], captured_at: str) -> tuple[list[dict], dict]`
  - `def write_capture(envelopes: list[dict], summary: dict, outdir: Path) -> tuple[Path, Path]`

- [ ] **Step 1: Write the failing test**

Create `server/scripts/efoyta/test_capture.py`:

```python
import json
import tempfile
import unittest
from pathlib import Path

from capture import build_capture, write_capture

ROWS = [
    {"id": "co1", "name": "Lucy", "category": "foodDining", "phone": "1", "city": "Denver", "country": "USA"},
    {"id": "co2", "name": "Abay Auto", "category": "auto", "phone": "2", "city": "Aurora", "country": "USA"},
    {"id": "co3", "name": "", "category": "auto"},
]


class BuildCaptureTest(unittest.TestCase):
    def test_builds_envelopes_and_summary(self):
        envelopes, summary = build_capture(ROWS, "2026-12-01T00:00:00Z")
        self.assertEqual([e["external_key"] for e in envelopes], ["co1", "co2"])
        self.assertEqual(summary["source"], "efoyta")
        self.assertEqual(summary["rows_fetched"], 3)
        self.assertEqual(summary["rows_written"], 2)
        self.assertEqual(summary["rows_skipped"], [{"external_key": "co3", "reason": "missing id or name"}])
        self.assertEqual(summary["by_category"], {"auto": 1, "foodDining": 1})
        self.assertEqual(summary["by_sector"], {"automotive": 1, "food-beverages": 1})
        self.assertEqual(summary["countries"], {"USA": 2})

    def test_unknown_category_aborts(self):
        from mapping import UnknownCategoryError

        with self.assertRaises(UnknownCategoryError):
            build_capture([{"id": "co9", "name": "X", "category": "spaceships"}], "2026-12-01T00:00:00Z")


class WriteCaptureTest(unittest.TestCase):
    def test_writes_jsonl_and_summary(self):
        envelopes, summary = build_capture(ROWS, "2026-12-01T00:00:00Z")
        with tempfile.TemporaryDirectory() as tmp:
            jsonl_path, summary_path = write_capture(envelopes, summary, Path(tmp))
            lines = jsonl_path.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(lines), 2)
            self.assertEqual(json.loads(lines[0])["external_key"], "co1")
            written = json.loads(summary_path.read_text(encoding="utf-8"))
            self.assertEqual(written["rows_written"], 2)

    def test_output_is_byte_identical_on_rerun(self):
        envelopes, summary = build_capture(ROWS, "2026-12-01T00:00:00Z")
        with tempfile.TemporaryDirectory() as tmp:
            first = write_capture(envelopes, summary, Path(tmp))
            before = [p.read_bytes() for p in first]
            second = write_capture(envelopes, summary, Path(tmp))
            self.assertEqual(before, [p.read_bytes() for p in second])

    def test_name_with_quotes_and_newlines_stays_one_line(self):
        row = {"id": "co4", "name": 'A "quoted"\nname', "category": "auto"}
        envelopes, summary = build_capture([row], "2026-12-01T00:00:00Z")
        with tempfile.TemporaryDirectory() as tmp:
            jsonl_path, _ = write_capture(envelopes, summary, Path(tmp))
            lines = jsonl_path.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(lines), 1)
            self.assertEqual(json.loads(lines[0])["record"]["Name"], 'A "quoted"\nname')


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd server/scripts/efoyta && python3 -m unittest test_capture -v`
Expected: FAIL — `ModuleNotFoundError: No module named 'capture'`

- [ ] **Step 3: Implement the builder and writer in `server/scripts/efoyta/capture.py`**

`build_capture`: iterate rows in the order given; count every row in
`rows_fetched`; catch `InvalidRowError` and append
`{"external_key": <id or "">, "reason": "missing id or name"}` to
`rows_skipped`; let `UnknownCategoryError` propagate. Count only written rows
in `by_category` (`row.get("category") or "unknown"`), `by_sector`
(`record["SectorSlug"]`), and `countries` (`row.get("country") or "unknown"`).
Sort all three dicts by key for determinism. Summary keys, in this order:
`source`, `captured_at`, `rows_fetched`, `rows_written`, `by_category`,
`by_sector`, `countries`, `rows_skipped`.

`write_capture`: `outdir.mkdir(parents=True, exist_ok=True)`; write the JSONL
with `json.dumps(envelope, ensure_ascii=False)` joined by `"\n"` plus a
trailing newline; write the summary with
`json.dumps(summary, ensure_ascii=False, indent=2, sort_keys=False)` plus a
trailing newline. Return `(jsonl_path, summary_path)`.

- [ ] **Step 4: Run the tests**

Run: `cd server/scripts/efoyta && python3 -m unittest test_capture -v`
Expected: 5 tests pass.

- [ ] **Step 5: Commit**

```bash
git add server/scripts/efoyta/capture.py server/scripts/efoyta/test_capture.py
git commit -m "feat: build and write efoyta capture files"
```

---

### Task 3: Fetch and CLI

**Files:**
- Modify: `server/scripts/efoyta/capture.py`
- Test: `server/scripts/efoyta/test_capture_cli.py`

**Interfaces:**
- Consumes: `build_capture`, `write_capture` from Task 2.
- Produces:
  - `DEFAULT_API_URL = "https://ejlpzzcrokjhetokanrq.supabase.co"`
  - `DEFAULT_API_KEY = "sb_publishable_ZjA8_H7-9fn8bK1HjtTOug_e23bSy1i"`
  - `BUSINESSES_QUERY = "rest/v1/businesses?select=*&status=eq.published&order=id"`
  - `def fetch_rows(api_url: str, api_key: str, timeout: float = 30.0) -> list[dict]`
  - `def main(argv: list[str] | None = None) -> int`

- [ ] **Step 1: Write the failing test**

Create `server/scripts/efoyta/test_capture_cli.py`:

```python
import json
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import capture


class FetchTest(unittest.TestCase):
    def test_sends_apikey_and_parses_json(self):
        fake = mock.MagicMock()
        fake.__enter__.return_value.read.return_value = b'[{"id": "co1"}]'
        with mock.patch("capture.urllib.request.urlopen", return_value=fake) as urlopen:
            rows = capture.fetch_rows("https://example.test", "key-123")
        self.assertEqual(rows, [{"id": "co1"}])
        request = urlopen.call_args.args[0]
        self.assertEqual(request.full_url, "https://example.test/" + capture.BUSINESSES_QUERY)
        self.assertEqual(request.get_header("Apikey"), "key-123")


class MainTest(unittest.TestCase):
    def _input(self, tmp: Path, rows) -> Path:
        path = tmp / "rows.json"
        path.write_text(json.dumps(rows), encoding="utf-8")
        return path

    def test_input_flag_writes_capture(self):
        rows = [{"id": "co1", "name": "Lucy", "category": "foodDining", "country": "USA"}]
        with tempfile.TemporaryDirectory() as tmp:
            tmpdir = Path(tmp)
            source = self._input(tmpdir, rows)
            outdir = tmpdir / "data"
            code = capture.main(
                ["--input", str(source), "--outdir", str(outdir), "--captured-at", "2026-12-01T00:00:00Z"]
            )
            self.assertEqual(code, 0)
            self.assertTrue((outdir / capture.CAPTURE_NAME).exists())
            self.assertTrue((outdir / capture.SUMMARY_NAME).exists())

    def test_zero_rows_exits_nonzero(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmpdir = Path(tmp)
            source = self._input(tmpdir, [])
            code = capture.main(["--input", str(source), "--outdir", str(tmpdir / "data")])
            self.assertEqual(code, 1)

    def test_unknown_category_exits_nonzero(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmpdir = Path(tmp)
            source = self._input(tmpdir, [{"id": "co9", "name": "X", "category": "spaceships"}])
            code = capture.main(["--input", str(source), "--outdir", str(tmpdir / "data")])
            self.assertEqual(code, 1)


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd server/scripts/efoyta && python3 -m unittest test_capture_cli -v`
Expected: FAIL — `AttributeError: module 'capture' has no attribute 'fetch_rows'`

- [ ] **Step 3: Implement fetch and `main` in `capture.py`**

Add `import os`, `import urllib.request`, `from datetime import datetime, timezone`,
`from pathlib import Path`, and `import mapping` at the top.

`fetch_rows`: build
`urllib.request.Request(api_url.rstrip("/") + "/" + BUSINESSES_QUERY, headers={"apikey": api_key, "Accept": "application/json"})`,
open with `with urllib.request.urlopen(request, timeout=timeout) as response:`,
`json.loads(response.read())`, and raise `RuntimeError` if the payload is not a list.

`main`: argparse with `--input` (path; when set, read rows from the file with
`json.loads` instead of fetching), `--outdir` (default
`Path(__file__).resolve().parent / "data"`), `--captured-at` (default
`datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")`), `--api-url`
(default `os.environ.get("EFOYTA_SUPABASE_URL", DEFAULT_API_URL)`), `--api-key`
(default `os.environ.get("EFOYTA_SUPABASE_KEY", DEFAULT_API_KEY)`). On success
print `captured N of M rows to <path>` and return 0. On zero written rows print
`error: no rows captured` to stderr and return 1. Catch
`UnknownCategoryError`, `RuntimeError`, `OSError`, and `ValueError` at the top of
`main`, print `error: <message>` to stderr, return 1. End the file with
`if __name__ == "__main__": raise SystemExit(main())`.

- [ ] **Step 4: Run the tests**

Run: `cd server/scripts/efoyta && python3 -m unittest discover -v`
Expected: 18 tests pass (9 + 5 + 4).

- [ ] **Step 5: Commit**

```bash
git add server/scripts/efoyta/capture.py server/scripts/efoyta/test_capture_cli.py
git commit -m "feat: fetch efoyta listings from the public API"
```

---

### Task 4: Live capture, committed data, and README

**Files:**
- Create: `server/scripts/efoyta/data/efoyta_capture.jsonl` (generated)
- Create: `server/scripts/efoyta/data/efoyta_capture.summary.json` (generated)
- Create: `server/scripts/efoyta/README.md`

**Interfaces:**
- Consumes: the CLI from Task 3.
- Produces: the committed capture artifact the later import consumes.

- [ ] **Step 1: Run the live capture**

Run: `cd server/scripts/efoyta && python3 capture.py --captured-at 2026-12-01T00:00:00Z`
Expected: `captured 85 of 85 rows to .../data/efoyta_capture.jsonl`, exit 0.

- [ ] **Step 2: Verify the artifact**

Run:
```bash
cd server/scripts/efoyta
wc -l data/efoyta_capture.jsonl
python3 - <<'PY'
import json
rows = [json.loads(line) for line in open("data/efoyta_capture.jsonl", encoding="utf-8")]
print(len(rows), len({r["external_key"] for r in rows}))
print(sorted({r["record"]["SectorSlug"] for r in rows}))
print(sum(1 for r in rows if r["record"].get("Address", {}).get("Country") == "USA"))
PY
```
Expected: `85`, then `85 85`, the sector list matching the summary, and `84` USA rows.

- [ ] **Step 3: Write `server/scripts/efoyta/README.md`**

Cover: what the capture is, how to re-run (`python3 capture.py`, `--input` for offline mapping), the committed `data/` files, the field-shape guarantee (matches `ingest.Record` JSON so a future replay can unmarshal it), and that importing requires a later migration plus a replay command (out of scope).

- [ ] **Step 4: Commit**

```bash
git add server/scripts/efoyta/data/efoyta_capture.jsonl server/scripts/efoyta/data/efoyta_capture.summary.json server/scripts/efoyta/README.md
git commit -m "data: capture efoyta directory listings"
```
