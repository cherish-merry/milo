"""下单页调用的支付入口：网关超时会自动重试。"""
import logging
import time
import uuid

from shop.payments import gateway, service

log = logging.getLogger("shop.payments")


def pay_with_retry(conn, order_id, amount, retries=2, backoff=0.2):
    last = None
    for attempt in range(retries + 1):
        request_id = uuid.uuid4().hex
        try:
            payment_id = service.charge(conn, order_id, amount, request_id)
            log.info("charge succeeded order=%s request_id=%s attempt=%s", order_id, request_id, attempt)
            return payment_id
        except gateway.GatewayTimeout as e:
            log.warning("charge timeout order=%s request_id=%s attempt=%s", order_id, request_id, attempt)
            last = e
            time.sleep(backoff)
    raise last
