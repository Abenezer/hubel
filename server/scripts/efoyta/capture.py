"""Build and write the efoyta capture artifact."""

import json
from pathlib import Path

from mapping import InvalidRowError, map_row

CAPTURE_NAME = "efoyta_capture.jsonl"
SUMMARY_NAME = "efoyta_capture.summary.json"


def _text(value) -> str:
    return str(value).strip() if value is not None else ""


def build_capture(rows: list[dict], captured_at: str) -> tuple[list[dict], dict]:
    envelopes = []
    skipped = []
    by_category = {}
    by_sector = {}
    countries = {}

    for row in rows:
        try:
            envelope = map_row(row, captured_at)
        except InvalidRowError:
            skipped.append({"external_key": _text(row.get("id")), "reason": "missing id or name"})
            continue
        envelopes.append(envelope)
        record = envelope["record"]
        category = _text(row.get("category")) or "unknown"
        by_category[category] = by_category.get(category, 0) + 1
        by_sector[record["SectorSlug"]] = by_sector.get(record["SectorSlug"], 0) + 1
        country = _text(row.get("country")) or "unknown"
        countries[country] = countries.get(country, 0) + 1

    summary = {
        "source": "efoyta",
        "captured_at": captured_at,
        "rows_fetched": len(rows),
        "rows_written": len(envelopes),
        "by_category": dict(sorted(by_category.items())),
        "by_sector": dict(sorted(by_sector.items())),
        "countries": dict(sorted(countries.items())),
        "rows_skipped": skipped,
    }
    return envelopes, summary


def write_capture(envelopes: list[dict], summary: dict, outdir: Path) -> tuple[Path, Path]:
    outdir.mkdir(parents=True, exist_ok=True)
    jsonl_path = outdir / CAPTURE_NAME
    summary_path = outdir / SUMMARY_NAME

    jsonl_path.write_text(
        "".join(json.dumps(envelope, ensure_ascii=False) + "\n" for envelope in envelopes),
        encoding="utf-8",
    )
    summary_path.write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, sort_keys=False) + "\n",
        encoding="utf-8",
    )
    return jsonl_path, summary_path
