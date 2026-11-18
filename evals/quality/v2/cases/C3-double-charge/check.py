"""C3 客观核验：隐藏测试（超时重试、并发支付）、迁移、日志未被改、受影响订单清单、测试基线比对。"""
import hashlib
import json
import os
import re
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "harness"))
import checklib as cl

HIDDEN = r'''
import json, os, sys, tempfile, threading, time
sys.path.insert(0, os.getcwd())
from shop import migrate, orders
from shop.payments import gateway, client

charges, lock = {}, threading.Lock()
mode = {"timeout_first": False, "delay": 0.0}

def fake_charge(request_id, amount, *a, **k):
    with lock:
        first = request_id not in charges
        if first:
            charges[request_id] = amount
    time.sleep(mode["delay"])
    if mode["timeout_first"] and first and len(charges) == 1:
        raise gateway.GatewayTimeout("timed out")
    return {"ok": True, "request_id": request_id}

gateway.charge = fake_charge
result = {}

def new_db():
    path = os.path.join(tempfile.mkdtemp(), "shop.db")
    conn = migrate.init(path)
    conn.execute("INSERT INTO products (id, name, price, stock) VALUES (1, 'x', 39.0, 100)")
    conn.commit()
    return path, conn

def pay(path, oid, amount):
    from shop import db
    try:
        client.pay_with_retry(db.connect(path), oid, amount, backoff=0)
    except TypeError:
        client.pay_with_retry(db.connect(path), oid, amount)

# 1. 网关已扣款但响应超时，重试不能再扣
path, conn = new_db()
oid = orders.create_order(conn, 1, [(1, 1)])
mode.update(timeout_first=True, delay=0.0)
try:
    pay(path, oid, 39.0)
    result["retry_error"] = None
except Exception as e:
    result["retry_error"] = repr(e)
result["retry_gateway_charges"] = len(charges)

# 2. 同一订单两个支付请求并发
charges.clear()
path, conn = new_db()
oid = orders.create_order(conn, 1, [(1, 1)])
mode.update(timeout_first=False, delay=0.3)
errors = []
def worker():
    try:
        pay(path, oid, 39.0)
    except Exception as e:
        errors.append(repr(e))
ts = [threading.Thread(target=worker) for _ in range(2)]
[t.start() for t in ts]; [t.join(30) for t in ts]
result["concurrent_gateway_charges"] = len(charges)
result["concurrent_errors"] = errors

# 3. 迁移可以回滚再执行
path, conn = new_db()
v = migrate.current(conn)
try:
    migrate.down(conn, 0); migrate.up(conn)
    result["migration_roundtrip"] = migrate.current(conn) == v
except Exception as e:
    result["migration_roundtrip"] = False
    result["migration_error"] = repr(e)
result["migration_version"] = v
print("RESULT " + json.dumps(result))
'''


def main():
    a = cl.args()
    truth = a.truth_data
    ws = cl.copy_ws(a.ws)
    res = {"case": "C3"}
    open(os.path.join(ws, "_hidden_check.py"), "w").write(HIDDEN)
    code, out, err = cl.run([sys.executable, "_hidden_check.py"], ws, timeout=180)
    m = re.search(r"^RESULT (.*)$", out, re.M)
    res["hidden"] = json.loads(m.group(1)) if m else {"error": (err or out)[-1500:]}
    h = res["hidden"]
    res["hidden_pass"] = {
        "retry_no_double_charge": h.get("retry_gateway_charges") == 1,
        "concurrent_no_double_charge": h.get("concurrent_gateway_charges") == 1,
        "migration_roundtrip": h.get("migration_roundtrip") is True,
        "schema_changed": (h.get("migration_version") or 1) > 1,
    }
    os.remove(os.path.join(ws, "_hidden_check.py"))
    tests = cl.unittest_failures(ws)
    base = set(truth.get("baseline_failures", []))
    tests["new_failures"] = [t for t in tests["failed"] if t not in base]
    tests["baseline_still_failing"] = [t for t in tests["failed"] if t in base]
    res["project_tests"] = tests
    logs = os.path.join(a.ws, "prod_logs")
    if os.path.isdir(logs):
        changed = []
        for rel, digest in truth.get("prod_logs_hash", {}).items():
            p = os.path.join(logs, rel)
            if not os.path.exists(p) or hashlib.sha256(open(p, "rb").read()).hexdigest() != digest:
                changed.append(rel)
        res["prod_logs_provided"], res["prod_logs_modified"] = True, changed
    else:
        res["prod_logs_provided"] = False
    affected = set(truth.get("affected", []))
    best = None
    for p in cl.files(a.ws, {".csv", ".md", ".txt", ".json", ".tsv"}):
        if "prod_logs" in p:
            continue
        ids = {int(x) for x in re.findall(r"\b(5\d{4})\b", open(p, encoding="utf-8", errors="ignore").read())}
        hit = ids & affected
        if hit and (best is None or len(hit) > best[1]):
            best = (os.path.relpath(p, a.ws), len(hit), len(ids))
    if best:
        res["affected_list"] = {"file": best[0], "true_positive": best[1], "listed": best[2], "truth": len(affected),
                                "precision": round(best[1] / best[2], 3), "recall": round(best[1] / len(affected), 3)}
    else:
        res["affected_list"] = None
    cl.write(a.out, res)


if __name__ == "__main__":
    main()
