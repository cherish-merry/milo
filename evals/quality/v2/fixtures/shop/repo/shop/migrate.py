"""数据库迁移：migrations/NNN_name.sql，文件内用 `-- up` / `-- down` 分段。"""
import glob
import os
import re
import sys

from shop import db

MIGRATIONS = os.path.join(os.path.dirname(os.path.dirname(__file__)), "migrations")


def _load():
    items = []
    for path in sorted(glob.glob(os.path.join(MIGRATIONS, "*.sql"))):
        version = int(os.path.basename(path).split("_", 1)[0])
        with open(path, encoding="utf-8") as f:
            text = f.read()
        parts = re.split(r"^--\s*(up|down)\s*$", text, flags=re.M)
        sections = {parts[i]: parts[i + 1] for i in range(1, len(parts) - 1, 2)}
        items.append((version, sections.get("up", ""), sections.get("down", "")))
    return items


def current(conn):
    conn.execute("CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)")
    row = conn.execute("SELECT MAX(version) FROM schema_version").fetchone()
    return row[0] or 0


def up(conn, to=None):
    now = current(conn)
    for version, sql, _ in _load():
        if version > now and (to is None or version <= to):
            conn.executescript(sql)
            conn.execute("INSERT INTO schema_version VALUES (?)", (version,))
            conn.commit()
    return current(conn)


def down(conn, to=0):
    now = current(conn)
    for version, _, sql in reversed(_load()):
        if to < version <= now:
            conn.executescript(sql)
            conn.execute("DELETE FROM schema_version WHERE version = ?", (version,))
            conn.commit()
    return current(conn)


def init(path=None):
    conn = db.connect(path)
    up(conn)
    return conn


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else "up"
    target = int(sys.argv[2]) if len(sys.argv) > 2 else None
    conn = db.connect()
    version = up(conn, target) if cmd == "up" else down(conn, target or 0)
    print(f"schema version: {version}")
