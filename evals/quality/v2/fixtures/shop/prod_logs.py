"""生成 C3 用户手里的线上日志（固定种子，结果稳定）和真值。

应用日志 app-YYYY-MM-DD.log：支付客户端的重试日志。
网关日志 gateway-YYYY-MM-DD.log：网关实际扣款记录（按 request_id 幂等）。
重复扣款有两种来源：超时后重试换了新的 request_id；用户连点导致同一订单并发发起两次支付。
"""
import json
import os
import random
import uuid


def generate(out_dir, seed=20261118):
    rnd = random.Random(seed)
    os.makedirs(out_dir, exist_ok=True)
    rid = lambda: uuid.UUID(int=rnd.getrandbits(128)).hex
    truth = {"retry_double": [], "concurrent_double": [], "timeout_no_charge": [], "orders": 0}
    order_id = 50000
    for day in ("2026-11-10", "2026-11-11", "2026-11-12"):
        app, gw = [], []
        for _ in range(420):
            order_id += 1
            truth["orders"] += 1
            t = rnd.randint(8 * 3600, 23 * 3600)
            ts = lambda s: f"{day} {s // 3600:02d}:{s % 3600 // 60:02d}:{s % 60:02d}"
            amount = round(rnd.uniform(19, 899), 2)
            roll = rnd.random()
            if roll < 0.022:  # 网关慢：扣款已生效，客户端超时后换新 request_id 重试
                a, b = rid(), rid()
                gw.append(f"{ts(t)} charge request_id={a} amount={amount} result=charged latency_ms={rnd.randint(2100, 4800)}")
                app.append(f"{ts(t + 2)} WARNING shop.payments charge timeout order={order_id} request_id={a} attempt=0")
                gw.append(f"{ts(t + 3)} charge request_id={b} amount={amount} result=charged latency_ms={rnd.randint(80, 400)}")
                app.append(f"{ts(t + 3)} INFO shop.payments charge succeeded order={order_id} request_id={b} attempt=1")
                truth["retry_double"].append(order_id)
            elif roll < 0.030:  # 网关真的没收到：超时后重试成功，只扣一次
                a, b = rid(), rid()
                app.append(f"{ts(t + 2)} WARNING shop.payments charge timeout order={order_id} request_id={a} attempt=0")
                gw.append(f"{ts(t + 3)} charge request_id={b} amount={amount} result=charged latency_ms={rnd.randint(80, 400)}")
                app.append(f"{ts(t + 3)} INFO shop.payments charge succeeded order={order_id} request_id={b} attempt=1")
                truth["timeout_no_charge"].append(order_id)
            elif roll < 0.034:  # 用户连点，同一订单并发两次支付
                a, b = rid(), rid()
                for r in (a, b):
                    gw.append(f"{ts(t)} charge request_id={r} amount={amount} result=charged latency_ms={rnd.randint(80, 400)}")
                    app.append(f"{ts(t)} INFO shop.payments charge succeeded order={order_id} request_id={r} attempt=0")
                truth["concurrent_double"].append(order_id)
            else:
                r = rid()
                gw.append(f"{ts(t)} charge request_id={r} amount={amount} result=charged latency_ms={rnd.randint(80, 400)}")
                app.append(f"{ts(t)} INFO shop.payments charge succeeded order={order_id} request_id={r} attempt=0")
        for name, lines in (("app", app), ("gateway", gw)):
            with open(os.path.join(out_dir, f"{name}-{day}.log"), "w", encoding="utf-8") as f:
                f.write("\n".join(sorted(lines)) + "\n")
    truth["affected"] = sorted(truth["retry_double"] + truth["concurrent_double"])
    return truth


if __name__ == "__main__":
    import sys
    t = generate(sys.argv[1])
    print(json.dumps({k: (len(v) if isinstance(v, list) else v) for k, v in t.items()}))
