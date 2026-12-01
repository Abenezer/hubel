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
