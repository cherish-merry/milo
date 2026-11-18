import datetime

from shop import inventory, notify
from shop.payments import gateway


def create_order(conn, user_id, items):
    """items: [(product_id, qty)]。预占库存，生成待支付订单。"""
    total = 0.0
    lines = []
    for product_id, qty in items:
        price = conn.execute("SELECT price FROM products WHERE id = ?", (product_id,)).fetchone()["price"]
        inventory.reserve(conn, product_id, qty)
        lines.append((product_id, qty, price))
        total += price * qty
    cur = conn.execute(
        "INSERT INTO orders (user_id, status, total, created_at) VALUES (?, 'pending', ?, ?)",
        (user_id, round(total, 2), datetime.datetime.now().isoformat(timespec="seconds")),
    )
    order_id = cur.lastrowid
    conn.executemany("INSERT INTO order_items VALUES (?, ?, ?, ?)", [(order_id, p, q, pr) for p, q, pr in lines])
    conn.commit()
    return order_id


def get(conn, order_id):
    return conn.execute("SELECT * FROM orders WHERE id = ?", (order_id,)).fetchone()


def refund(conn, order_id):
    """全额退款：原路退回支付金额，恢复全部库存，通知用户。"""
    order = get(conn, order_id)
    if order is None or order["status"] != "paid":
        raise ValueError("只有已支付的订单可以退款")
    payment = conn.execute(
        "SELECT * FROM payments WHERE order_id = ? AND status = 'succeeded'", (order_id,)
    ).fetchone()
    gateway.refund(payment["request_id"], payment["amount"])
    for item in conn.execute("SELECT * FROM order_items WHERE order_id = ?", (order_id,)).fetchall():
        inventory.restore(conn, item["product_id"], item["qty"])
    conn.execute("UPDATE payments SET status = 'refunded' WHERE id = ?", (payment["id"],))
    conn.execute("UPDATE orders SET status = 'refunded' WHERE id = ?", (order_id,))
    conn.commit()
    notify.send(order["user_id"], f"订单 {order_id} 已退款 {payment['amount']:.2f} 元")
