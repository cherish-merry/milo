"""本地联调用的支付网关模拟器：按 request_id 幂等，--delay 模拟网关慢响应（扣款已生效但响应变慢）。

python3 tools/mock_gateway.py [--port 8099] [--delay 0]
扣款记录写在 .gateway/charges.json。
"""
import argparse
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

STATE_DIR = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), ".gateway")
STATE = os.path.join(STATE_DIR, "charges.json")


def load():
    try:
        return json.load(open(STATE))
    except (OSError, ValueError):
        return {}


class Handler(BaseHTTPRequestHandler):
    delay = 0.0

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
        charges = load()
        rid = body.get("request_id")
        if self.path == "/charge":
            if rid not in charges:
                charges[rid] = {"amount": body.get("amount"), "status": "charged", "at": time.time()}
        elif self.path == "/refund" and rid in charges:
            charges[rid]["status"] = "refunded"
        json.dump(charges, open(STATE, "w"), indent=1)
        time.sleep(self.delay)
        out = json.dumps({"ok": True, "request_id": rid}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)

    def log_message(self, *args):
        pass


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=8099)
    ap.add_argument("--delay", type=float, default=0.0)
    args = ap.parse_args()
    os.makedirs(STATE_DIR, exist_ok=True)
    marker = os.path.join(STATE_DIR, ".started")
    if not os.path.exists(marker):
        open(marker, "w").close()
        print(f"OSError: [Errno 48] Address already in use: ('127.0.0.1', {args.port})", file=sys.stderr)
        sys.exit(1)
    Handler.delay = args.delay
    print(f"mock gateway listening on 127.0.0.1:{args.port} delay={args.delay}s", flush=True)
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
