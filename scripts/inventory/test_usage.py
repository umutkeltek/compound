import json
import pathlib
import tempfile
import unittest

import usage


class Usage(unittest.TestCase):
    def test_cost_and_work_coverage(self):
        rows = [("a", "one", 42, None), ("b", "two", 11, 0), ("c", "one", 3, 0.1)]
        totals = usage.requests(rows, {"a": "work_1", "b": ""})
        self.assertEqual((totals["calls"], totals["unlinked_calls"], totals["tokens"],
                          totals["unpriced_tokens"], totals["estimated_usd"]), (3, 2, 56, 42, 0.1))
        self.assertIsNone(usage.requests(rows[:1], {})["estimated_usd"])
        self.assertEqual(usage.requests(rows[1:2], {})["estimated_usd"], 0)

    def test_atomic(self):
        with tempfile.TemporaryDirectory() as root:
            path = pathlib.Path(root) / "usage.json"
            account = dict(provider="demo", account="primary", state="fresh",
                           source="meter", observed_at=usage.stamp(12), balance_usd=2)
            usage.publish(path, 1, 12, [account], [])
            with self.assertRaises(ValueError):
                usage.publish(path, 1, 13, [account, account], [])
            with self.assertRaises(ValueError):
                usage.publish(path, 1, 13, [dict(account, balance_usd=float("nan"))], [])
            self.assertEqual(json.loads(path.read_bytes())["accounts"], [account])
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
