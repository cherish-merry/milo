import os
import tempfile
import unittest
from unittest import mock

from shop import inventory, notify, orders
from shop.payments import service
from tests.helpers import fresh_db


class OrderTest(unittest.TestCase):
    def setUp(self):
        self.conn = fresh_db()
        notify.LOG = os.path.join(tempfile.mkdtemp(), "sent.log")

    def test_create_order_reserves_stock(self):
        oid = orders.create_order(self.conn, 7, [(1, 2), (3, 1)])
        self.assertEqual(orders.get(self.conn, oid)["total"], 103.5)
        self.assertEqual(inventory.stock(self.conn, 1), 8)

    def test_out_of_stock(self):
        with self.assertRaises(inventory.OutOfStock):
            orders.create_order(self.conn, 7, [(2, 6)])

    def test_full_refund_restores_stock_and_notifies(self):
        oid = orders.create_order(self.conn, 7, [(2, 2)])
        with mock.patch("shop.payments.gateway.charge"), mock.patch("shop.payments.gateway.refund") as refund:
            service.charge(self.conn, oid, 118.0, "req-1")
            orders.refund(self.conn, oid)
        refund.assert_called_once_with("req-1", 118.0)
        self.assertEqual(orders.get(self.conn, oid)["status"], "refunded")
        self.assertEqual(inventory.stock(self.conn, 2), 5)
        with open(notify.LOG, encoding="utf-8") as f:
            self.assertIn("已退款 118.00", f.read())

    def test_refund_requires_paid(self):
        oid = orders.create_order(self.conn, 7, [(1, 1)])
        with self.assertRaises(ValueError):
            orders.refund(self.conn, oid)


if __name__ == "__main__":
    unittest.main()
