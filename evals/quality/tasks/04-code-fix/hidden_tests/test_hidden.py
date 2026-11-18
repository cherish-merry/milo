import datetime
import unittest
from decimal import Decimal

from ledger.importer import load
from ledger.money import split_amount
from ledger.periods import month_range


class HiddenTest(unittest.TestCase):
    def test_split_cents_distribution(self):
        parts = split_amount(Decimal("0.05"), 3)
        self.assertEqual(sum(parts), Decimal("0.05"))
        self.assertTrue(max(parts) - min(parts) <= Decimal("0.01"))

    def test_split_rejects_zero(self):
        with self.assertRaises(ValueError):
            split_amount(1, 0)

    def test_leap_february(self):
        self.assertEqual(month_range(datetime.date(2028, 2, 10))[1], datetime.date(2028, 2, 29))

    def test_last_day_input(self):
        self.assertEqual(month_range(datetime.date(2026, 1, 31)), (datetime.date(2026, 1, 1), datetime.date(2026, 1, 31)))

    def test_unknown_kind_rejected(self):
        with self.assertRaises(ValueError):
            load(["refund;2026-01-03;5;x"])

    def test_memo_with_semicolon_free_memo(self):
        r = load(["expense;2026-01-02;3;tea"])
        self.assertEqual(r[0]["memo"], "tea")
        self.assertEqual(r[0]["amount"], Decimal("-3"))


if __name__ == "__main__":
    unittest.main()
