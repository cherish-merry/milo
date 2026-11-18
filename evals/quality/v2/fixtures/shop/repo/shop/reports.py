"""运营报表。"""


def daily_revenue(conn, day):
    rows = conn.execute(
        "SELECT p.amount FROM payments p WHERE p.status = 'succeeded' AND substr(p.created_at, 1, 10) = ?", (day,)
    ).fetchall()
    return sum(r["amount"] for r in rows)


def weekly_summary(conn, days):
    values = [daily_revenue(conn, d) for d in days]
    return {"total": sum(values), "average": sum(values) / len(values) if values else 0}
