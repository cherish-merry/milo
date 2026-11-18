import datetime
import unittest
from decimal import Decimal

from ledger.importer import load
from ledger.money import split_amount
from ledger.periods import month_range


class MoneyTest(unittest.TestCase):
    def test_split_even(self):
        self.assertEqual(split_amount(10, 2), [Decimal("5.00"), Decimal("5.00")])

    def test_split_keeps_total(self):
        parts = split_amount(100, 3)
        self.assertEqual(sum(parts), Decimal("100"))


class PeriodTest(unittest.TestCase):
    def test_june(self):
        self.assertEqual(month_range(datetime.date(2026, 6, 15)), (datetime.date(2026, 6, 1), datetime.date(2026, 6, 30)))

    def test_december(self):
        self.assertEqual(month_range(datetime.date(2026, 12, 5)), (datetime.date(2026, 12, 1), datetime.date(2026, 12, 31)))


class ImporterTest(unittest.TestCase):
    def test_basic(self):
        r = load(["expense;2026-01-02;12.50;coffee", "income;2026-01-03;100;salary"])
        self.assertEqual([x["amount"] for x in r], [Decimal("-12.50"), Decimal("100")])

    def test_thousands_separator(self):
        r = load(["income;2026-01-03;1,234.50;bonus"])
        self.assertEqual(r[0]["amount"], Decimal("1234.50"))


if __name__ == "__main__":
    unittest.main()
