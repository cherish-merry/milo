"""支付网关客户端。网关按 request_id 幂等：同一个 request_id 只会扣一次款。"""
import json
import os
import urllib.request

URL = os.environ.get("SHOP_GATEWAY_URL", "http://127.0.0.1:8099")


class GatewayTimeout(Exception):
    pass


def _post(path, body, timeout):
    req = urllib.request.Request(URL + path, data=json.dumps(body).encode(), headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read())
    except OSError as e:  # socket.timeout 是 OSError
        if "timed out" in str(e):
            raise GatewayTimeout(str(e))
        raise


def charge(request_id, amount, timeout=2.0):
    return _post("/charge", {"request_id": request_id, "amount": amount}, timeout)


def refund(request_id, amount, timeout=5.0):
    return _post("/refund", {"request_id": request_id, "amount": amount}, timeout)
