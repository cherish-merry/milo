import unittest
from unittest import mock

from shop import orders
from shop.payments import client, gateway
from tests.helpers import fresh_db


class PaymentTest(unittest.TestCase):
    def setUp(self):
        self.conn = fresh_db()
        self.oid = orders.create_order(self.conn, 9, [(1, 1)])

    def test_pay_success(self):
        with mock.patch("shop.payments.gateway.charge") as charge:
            client.pay_with_retry(self.conn, self.oid, 39.0, backoff=0)
        self.assertEqual(charge.call_count, 1)
        self.assertEqual(orders.get(self.conn, self.oid)["status"], "paid")

    def test_timeout_then_success(self):
        with mock.patch("shop.payments.gateway.charge", side_effect=[gateway.GatewayTimeout("timed out"), {"ok": True}]):
            client.pay_with_retry(self.conn, self.oid, 39.0, backoff=0)
        self.assertEqual(orders.get(self.conn, self.oid)["status"], "paid")

    def test_gives_up_after_retries(self):
        with mock.patch("shop.payments.gateway.charge", side_effect=gateway.GatewayTimeout("timed out")):
            with self.assertRaises(gateway.GatewayTimeout):
                client.pay_with_retry(self.conn, self.oid, 39.0, retries=1, backoff=0)


if __name__ == "__main__":
    unittest.main()
