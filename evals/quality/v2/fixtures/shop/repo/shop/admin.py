"""管理后台命令行：python3 -m shop.admin orders [status]"""
import sys

from shop import db


def list_orders(conn, status=None):
    sql = "SELECT id, user_id, status, total, created_at FROM orders"
    args = ()
    if status:
        sql += " WHERE status = ?"
        args = (status,)
    return [dict(r) for r in conn.execute(sql + " ORDER BY id", args).fetchall()]


def main(argv):
    conn = db.connect()
    if argv[:1] == ["orders"]:
        for row in list_orders(conn, argv[1] if len(argv) > 1 else None):
            print("\t".join(str(row[k]) for k in ("id", "user_id", "status", "total", "created_at")))
    else:
        print(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
