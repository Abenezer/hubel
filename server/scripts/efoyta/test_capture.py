import json
import tempfile
import unittest
from pathlib import Path

from capture import CAPTURE_NAME, build_capture, write_capture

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

    def test_skips_explicitly_unpublished_rows(self):
        rows = [
            {"id": "co1", "name": "Live", "category": "auto", "status": "published"},
            {"id": "co2", "name": "Draft", "category": "auto", "status": "draft"},
            {"id": "co3", "name": "No status", "category": "auto"},
        ]
        envelopes, summary = build_capture(rows, "2026-12-01T00:00:00Z")
        self.assertEqual([e["external_key"] for e in envelopes], ["co1", "co3"])
        self.assertEqual(summary["rows_skipped"], [{"external_key": "co2", "reason": "not published"}])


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

    def test_key_order_does_not_change_the_capture(self):
        ordered = {"id": "co5", "name": "Order Test", "category": "auto", "city": "Denver", "country": "USA"}
        reversed_order = {"country": "USA", "city": "Denver", "category": "auto", "name": "Order Test", "id": "co5"}
        with tempfile.TemporaryDirectory() as first_tmp, tempfile.TemporaryDirectory() as second_tmp:
            write_capture(*build_capture([ordered], "2026-12-01T00:00:00Z"), Path(first_tmp))
            write_capture(*build_capture([reversed_order], "2026-12-01T00:00:00Z"), Path(second_tmp))
            self.assertEqual(
                (Path(first_tmp) / CAPTURE_NAME).read_bytes(),
                (Path(second_tmp) / CAPTURE_NAME).read_bytes(),
            )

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
