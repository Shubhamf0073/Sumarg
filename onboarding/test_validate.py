"""Tests for validate.py — run: python3 -I -B -m unittest discover -s onboarding"""
import csv
import shutil
import tempfile
import unittest
from pathlib import Path

import validate

DEMO = Path(__file__).resolve().parent / "demo"


class ValidateTest(unittest.TestCase):
    def setUp(self):
        self.dir = Path(tempfile.mkdtemp())
        for f in DEMO.glob("*.csv"):
            shutil.copy(f, self.dir)

    def tearDown(self):
        shutil.rmtree(self.dir)

    def edit(self, name, fn):
        path = self.dir / f"{name}.csv"
        with open(path, encoding="utf-8") as fh:
            rows = list(csv.reader(fh))
        fn(rows)
        with open(path, "w", newline="", encoding="utf-8") as fh:
            csv.writer(fh, lineterminator="\n").writerows(rows)

    def test_demo_school_is_clean(self):
        self.assertEqual(validate.validate(DEMO).problems, [])

    def test_templates_match_demo_headers(self):
        for t in (Path(__file__).parent / "templates").glob("*.csv"):
            demo = DEMO / t.name
            self.assertTrue(demo.exists(), t.name)
            self.assertEqual(validate.header_of(t), validate.header_of(demo), t.name)

    def test_normalises_reg_no_and_mobile(self):
        self.edit("vehicles", lambda r: r[1].__setitem__(1, "GJ 01 AB 1001"))
        self.edit("crew", lambda r: r[1].__setitem__(3, "+91 90000 00011"))
        self.assertEqual(validate.validate(self.dir).problems, [])

    def test_reports_reference_and_format_errors_without_personal_values(self):
        self.edit("students_guardians", lambda r: (r[1].__setitem__(6, "Nowhere"), r[2].__setitem__(10, "12345")))
        probs = validate.validate(self.dir).problems
        self.assertIn("students_guardians.csv row 2: to_stop_name: not a stop on route R-01", probs)
        self.assertIn("students_guardians.csv row 3: guardian1_mobile: 10 digits starting 6–9", probs)
        self.assertFalse(any("12345" in p for p in probs))      # mobiles never echoed

    def test_route_rows_must_agree_and_seq_be_contiguous(self):
        self.edit("routes_stops", lambda r: (r[2].__setitem__(8, "07:10"), r[3].__setitem__(9, "7")))
        probs = "\n".join(validate.validate(self.dir).problems)
        self.assertIn("route columns: differ from row 2", probs)
        self.assertIn("route R-01 to_school must be 1..4", probs)

    def set_col(self, name, row_idx, col, value):
        def _update(rows):
            if col not in rows[0]:
                rows[0].append(col)
                for r in rows[1:]:
                    r.append("")
            idx = rows[0].index(col)
            rows[row_idx][idx] = value

        self.edit(name, _update)

    def test_duplicate_card_uid(self):
        self.edit("cards", lambda r: r[2].__setitem__(1, r[1][1]))
        self.assertIn("cards.csv row 3: card_uid: duplicate ('E28011700000020A1B2C0001')", validate.validate(self.dir).problems)

    def test_uhf_epc_and_legacy_card_uids_accepted(self):
        # 24-hex EPC-96 with lowercase, spaces, colons, hyphens; 32-hex EPC-128; legacy 8/14/20 hex.
        self.edit("cards", lambda r: (
            r[1].__setitem__(1, "e2 80 11:70-00 00 02 09 2c 3d 4e 5f"),
            r[2].__setitem__(1, "E2801170000002092C3D4E5F00112233"),
            r[3].__setitem__(1, "DE100003"),
            r[4].__setitem__(1, "04:A1:B2:C3:D4:E5:F6"),
            r[5].__setitem__(1, "0102030405060708090A"),
        ))
        self.assertEqual(validate.validate(self.dir).problems, [])

    def test_invalid_card_uid_lengths_and_non_hex_rejected(self):
        invalid = [
            "ABCDEF",                               # 6
            "0123456789",                           # 10
            "0123456789ABCDEF",                     # 16
            "0123456789ABCDEF012345",               # 22
            "0123456789ABCDEF0123456789",           # 26
            "0123456789ABCDEF0123456789ABCD",       # 30
            "0123456789ABCDEF0123456789ABCDEF01",   # 34
            "E2801170000002092C3D4E5Z",             # 24 non-hex
        ]
        for idx, bad in enumerate(invalid, start=1):
            self.edit("cards", lambda r, i=idx, v=bad: r[i].__setitem__(1, v))
        probs = validate.validate(self.dir).problems
        self.assertEqual(len(probs), len(invalid))
        for row_num, bad in enumerate(invalid, start=2):
            self.assertIn(
                f"cards.csv row {row_num}: card_uid: hex 24 or 32 chars (UHF EPC), or 8/14/20 (older card) ({bad!r})",
                probs,
            )

    def test_duplicate_epc_across_separators_rejected(self):
        self.edit("cards", lambda r: (
            r[1].__setitem__(1, "e2 80 11 70 00 00 02 09 2c 3d 4e 5f"),
            r[2].__setitem__(1, "E2-80-11-70-00-00-02-09-2C-3D-4E-5F"),
        ))
        probs = validate.validate(self.dir).problems
        self.assertIn(
            "cards.csv row 3: card_uid: duplicate ('E2801170000002092C3D4E5F')",
            probs,
        )

    def test_vehicles_vltd_survey_columns(self):
        # vendor + device_id accepted; both blank accepted
        self.set_col("vehicles", 1, "vltd_vendor", "Tracknovate")
        self.set_col("vehicles", 1, "vltd_device_id", "IMEI-86420001")
        self.set_col("vehicles", 2, "vltd_vendor", "")
        self.set_col("vehicles", 2, "vltd_device_id", "")
        self.assertEqual(validate.validate(self.dir).problems, [])

        # device_id without vendor rejected
        self.set_col("vehicles", 2, "vltd_device_id", "IMEI-86420002")
        self.assertEqual(
            validate.validate(self.dir).problems,
            ["vehicles.csv row 3: vltd_vendor: required when vltd_device_id is set"],
        )


if __name__ == "__main__":
    unittest.main()
