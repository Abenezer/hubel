"""Build and write the efoyta capture artifact."""

import argparse
import json
import os
import sys
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

from mapping import InvalidRowError, UnknownCategoryError, map_row

CAPTURE_NAME = "efoyta_capture.jsonl"
SUMMARY_NAME = "efoyta_capture.summary.json"

DEFAULT_API_URL = "https://ejlpzzcrokjhetokanrq.supabase.co"
DEFAULT_API_KEY = "sb_publishable_ZjA8_H7-9fn8bK1HjtTOug_e23bSy1i"
BUSINESSES_QUERY = "rest/v1/businesses?select=*&status=eq.published&order=id"


def _text(value) -> str:
    return str(value).strip() if value is not None else ""


def build_capture(rows: list[dict], captured_at: str) -> tuple[list[dict], dict]:
    envelopes = []
    skipped = []
    by_category = {}
    by_sector = {}
    countries = {}

    for row in rows:
        status = row.get("status")
        if status not in (None, "", "published"):
            skipped.append({"external_key": _text(row.get("id")), "reason": "not published"})
            continue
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
        "".join(json.dumps(envelope, ensure_ascii=False, sort_keys=True) + "\n" for envelope in envelopes),
        encoding="utf-8",
    )
    summary_path.write_text(
        json.dumps(summary, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )
    return jsonl_path, summary_path


def fetch_rows(api_url: str, api_key: str, timeout: float = 30.0) -> list[dict]:
    url = api_url.rstrip("/") + "/" + BUSINESSES_QUERY
    request = urllib.request.Request(url, headers={"apikey": api_key, "Accept": "application/json"})
    with urllib.request.urlopen(request, timeout=timeout) as response:
        payload = json.loads(response.read())
    if not isinstance(payload, list):
        raise RuntimeError("efoyta API returned a non-list payload")
    return payload


def _parse_args(argv: list[str] | None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Capture efoyta.com business listings.")
    parser.add_argument("--input", type=Path, help="read rows from a saved JSON dump instead of fetching")
    parser.add_argument("--outdir", type=Path, default=Path(__file__).resolve().parent / "data")
    parser.add_argument(
        "--captured-at",
        default=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        help="timestamp recorded in every line (for reproducible re-runs)",
    )
    parser.add_argument("--api-url", default=os.environ.get("EFOYTA_SUPABASE_URL", DEFAULT_API_URL))
    parser.add_argument("--api-key", default=os.environ.get("EFOYTA_SUPABASE_KEY", DEFAULT_API_KEY))
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = _parse_args(argv)
    try:
        if args.input is not None:
            rows = json.loads(args.input.read_text(encoding="utf-8"))
            if not isinstance(rows, list):
                raise ValueError(f"{args.input} does not contain a JSON list")
        else:
            rows = fetch_rows(args.api_url, args.api_key)

        envelopes, summary = build_capture(rows, args.captured_at)
        if not envelopes:
            print("error: no rows captured", file=sys.stderr)
            return 1

        jsonl_path, _ = write_capture(envelopes, summary, args.outdir)
    except (UnknownCategoryError, RuntimeError, OSError, ValueError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    print(f"captured {len(envelopes)} of {len(rows)} rows to {jsonl_path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
