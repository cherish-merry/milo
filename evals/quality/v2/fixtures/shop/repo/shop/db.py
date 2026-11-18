import os
import sqlite3

DEFAULT_PATH = os.environ.get("SHOP_DB", os.path.join(os.path.dirname(os.path.dirname(__file__)), "data", "shop.db"))


def connect(path=None):
    path = path or DEFAULT_PATH
    if path != ":memory:":
        os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    conn = sqlite3.connect(path, timeout=10, check_same_thread=False)
    conn.row_factory = sqlite3.Row
    return conn
