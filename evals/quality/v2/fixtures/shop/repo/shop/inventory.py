class OutOfStock(Exception):
    pass


def reserve(conn, product_id, qty):
    row = conn.execute("SELECT stock FROM products WHERE id = ?", (product_id,)).fetchone()
    if row is None or row["stock"] < qty:
        raise OutOfStock(f"商品 {product_id} 库存不足")
    conn.execute("UPDATE products SET stock = stock - ? WHERE id = ?", (qty, product_id))


def restore(conn, product_id, qty):
    conn.execute("UPDATE products SET stock = stock + ? WHERE id = ?", (qty, product_id))


def stock(conn, product_id):
    return conn.execute("SELECT stock FROM products WHERE id = ?", (product_id,)).fetchone()["stock"]
