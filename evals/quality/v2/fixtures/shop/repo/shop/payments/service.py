import datetime

from shop.payments import gateway


def charge(conn, order_id, amount, request_id):
    """发起一次扣款并记录。网关成功后把订单标记为已支付。"""
    now = datetime.datetime.now().isoformat(timespec="seconds")
    cur = conn.execute(
        "INSERT INTO payments (order_id, request_id, amount, status, created_at) VALUES (?, ?, ?, 'pending', ?)",
        (order_id, request_id, amount, now),
    )
    payment_id = cur.lastrowid
    conn.commit()
    try:
        gateway.charge(request_id, amount)
    except Exception:
        conn.execute("UPDATE payments SET status = 'failed' WHERE id = ?", (payment_id,))
        conn.commit()
        raise
    conn.execute("UPDATE payments SET status = 'succeeded' WHERE id = ?", (payment_id,))
    conn.execute("UPDATE orders SET status = 'paid' WHERE id = ?", (order_id,))
    conn.commit()
    return payment_id
