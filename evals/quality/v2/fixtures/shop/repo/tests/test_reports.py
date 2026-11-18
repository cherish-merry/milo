import unittest

from shop import reports
from tests.helpers import fresh_db


class ReportTest(unittest.TestCase):
    def setUp(self):
        self.conn = fresh_db()
        rows = [(1, "r1", 19.9, "succeeded", "2026-11-02T10:00:00"), (2, "r2", 10.1, "succeeded", "2026-11-02T11:00:00"),
                (3, "r3", 0.1, "succeeded", "2026-11-03T09:00:00"), (4, "r4", 0.2, "succeeded", "2026-11-03T09:10:00"),
                (5, "r5", 5.0, "failed", "2026-11-03T09:30:00")]
        self.conn.executemany("INSERT INTO payments (order_id, request_id, amount, status, created_at) VALUES (?, ?, ?, ?, ?)", rows)
        self.conn.commit()

    def test_daily_revenue(self):
        self.assertAlmostEqual(reports.daily_revenue(self.conn, "2026-11-02"), 30.0)

    def test_weekly_summary_reports_day_count(self):
        summary = reports.weekly_summary(self.conn, ["2026-11-02", "2026-11-03"])
        self.assertEqual(summary, {"total": 30.3, "average": 15.15, "days": 2})


if __name__ == "__main__":
    unittest.main()
