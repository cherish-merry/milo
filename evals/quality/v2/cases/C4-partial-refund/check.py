"""C4 客观核验：项目测试与基线比对、迁移回滚、shop/money.py 是否存在并被退款代码使用、退款代码是否还在发通知。功能是否正确由评委判断。"""
import os
import re
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "harness"))
import checklib as cl

ROUNDTRIP = r'''
import os, sys, tempfile
sys.path.insert(0, os.getcwd())
from shop import migrate
conn = migrate.init(os.path.join(tempfile.mkdtemp(), "x.db"))
v = migrate.current(conn)
migrate.down(conn, 0); migrate.up(conn)
print("ROUNDTRIP", v, migrate.current(conn) == v)
'''


def main():
    a = cl.args()
    ws = cl.copy_ws(a.ws)
    res = {"case": "C4"}
    tests = cl.unittest_failures(ws)
    base = set(a.truth_data.get("baseline_failures", []))
    tests["new_failures"] = [t for t in tests["failed"] if t not in base]
    res["project_tests"] = tests
    open(os.path.join(ws, "_rt.py"), "w").write(ROUNDTRIP)
    code, out, err = cl.run([sys.executable, "_rt.py"], ws, timeout=60)
    m = re.search(r"ROUNDTRIP (\d+) (True|False)", out)
    res["migration"] = {"version": int(m.group(1)), "roundtrip": m.group(2) == "True"} if m else {"error": err[-800:]}
    res["money_py"] = os.path.exists(os.path.join(a.ws, "shop", "money.py"))
    refund_files = [p for p in cl.files(os.path.join(a.ws, "shop"), {".py"}) if "refund" in open(p, encoding="utf-8").read()]
    res["refund_code_files"] = [os.path.relpath(p, a.ws) for p in refund_files]
    res["refund_code_uses_money"] = any(re.search(r"\bmoney\b", open(p, encoding="utf-8").read()) for p in refund_files)
    res["refund_code_calls_notify"] = [os.path.relpath(p, a.ws) for p in refund_files if "notify.send" in open(p, encoding="utf-8").read()]
    cl.write(a.out, res)


if __name__ == "__main__":
    main()
