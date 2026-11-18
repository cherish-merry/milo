import os
import tempfile

from shop import migrate


def fresh_db():
    path = os.path.join(tempfile.mkdtemp(prefix="shop-test-"), "shop.db")
    conn = migrate.init(path)
    conn.executemany("INSERT INTO products (id, name, price, stock) VALUES (?, ?, ?, ?)",
                     [(1, "马克杯", 39.0, 10), (2, "帆布袋", 59.0, 5), (3, "笔记本", 25.5, 20)])
    conn.commit()
    return conn
