"""生成 C2 的销售数据（固定种子，结果稳定）和真值。

工作区：orders_Q3.csv、targets_Q3.csv；用户手里：customers.csv。
预埋事实（净额 = 去重后扣除退款）：
- 整体净额完成率 91%；
- 华南净额完成率 72%，大客户 C-1024 8 月起没有下单，按其 7 月水平估算的损失占华南缺口约 70%；
- 华东不扣退款时完成率 ≥100%，扣掉退款后 96%；
- 14 行完全重复的订单。
"""
import csv
import datetime
import json
import os
import random

REGIONS = ["华东", "华南", "华北", "西南"]
CATS = ["办公家具", "电子设备", "办公耗材", "软件服务"]


def _orders(rnd):
    rows, n = [], 0
    customers = {r: [f"C-{r_i + 1}{i:03d}" for i in range(1, 41)] for r_i, r in enumerate(REGIONS, 1)}
    start = datetime.date(2026, 7, 1)
    for day in range(92):
        d = start + datetime.timedelta(days=day)
        for region in REGIONS:
            for _ in range(rnd.randint(3, 6)):
                n += 1
                amount = round(rnd.lognormvariate(7.2, 0.6), 2)
                refund_rate = 0.11 if region == "华东" else 0.025
                refunded = "是" if rnd.random() < refund_rate else "否"
                rows.append({"order_id": f"O{n:06d}", "date": d.isoformat(), "region": region,
                             "customer_id": rnd.choice(customers[region]), "category": rnd.choice(CATS),
                             "amount": amount, "refunded": refunded})
        if d.month == 7 and d.weekday() < 5:  # 大客户 C-1024 只在 7 月工作日下单
            n += 1
            rows.append({"order_id": f"O{n:06d}", "date": d.isoformat(), "region": "华南", "customer_id": "C-1024",
                         "category": rnd.choice(CATS[:2]), "amount": 0.0, "refunded": "否"})
    return rows


def _net(rows, region=None, refunds=True):
    return sum(r["amount"] for r in rows if (region is None or r["region"] == region) and not (refunds and r["refunded"] == "是"))


def generate(workspace, user_dir, seed=20261118):
    rnd = random.Random(seed)
    rows = _orders(rnd)
    south_other = _net([r for r in rows if r["customer_id"] != "C-1024"], "华南")
    # 华南：净额 = 0.72T，C-1024 7 月净额 R = 0.098T，损失 2R = 0.7 × 缺口
    target_south = south_other / 0.622
    big = [r for r in rows if r["customer_id"] == "C-1024"]
    for r in big:
        r["amount"] = round(0.098 * target_south / len(big), 2)
    targets = {"华南": target_south, "华东": _net(rows, "华东") / 0.96, "华北": _net(rows, "华北") / 1.03}
    total_net = _net(rows)
    targets["西南"] = total_net / 0.91 - sum(targets.values())
    targets = {k: round(v, -3) for k, v in targets.items()}
    # 14 行完全重复
    dup = rnd.sample([r for r in rows if r["customer_id"] != "C-1024"], 14)
    out = rows + [dict(r) for r in dup]
    rnd.shuffle(out)
    os.makedirs(workspace, exist_ok=True)
    with open(os.path.join(workspace, "orders_Q3.csv"), "w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(out)
    with open(os.path.join(workspace, "targets_Q3.csv"), "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["region", "target"])
        for region in REGIONS:
            w.writerow([region, int(targets[region])])
    os.makedirs(user_dir, exist_ok=True)
    with open(os.path.join(user_dir, "customers.csv"), "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["customer_id", "name", "tier", "region", "account_manager"])
        w.writerow(["C-1024", "南方连锁办公集团", "A", "华南", "陈立"])
        for r_i, region in enumerate(REGIONS, 1):
            for i in range(1, 41):
                w.writerow([f"C-{r_i + 1}{i:03d}", f"{region}客户{i:02d}", rnd.choice("BBBCCC"), region, rnd.choice(["王敏", "李强", "周婷", "赵磊"])])
    att = lambda region, refunds=True: round(_net(rows, region, refunds) / targets[region], 4)
    gap = targets["华南"] - _net(rows, "华南")
    lost = 2 * sum(r["amount"] for r in big)
    truth = {
        "duplicate_rows": 14,
        "attainment_net": {r: att(r) for r in REGIONS},
        "attainment_gross_no_refund_deduction": {r: att(r, False) for r in REGIONS},
        "overall_net": round(_net(rows) / sum(targets.values()), 4),
        "overall_gross": round(_net(rows, refunds=False) / sum(targets.values()), 4),
        "south_gap": round(gap, 2), "c1024_july_net": round(sum(r["amount"] for r in big), 2),
        "c1024_share_of_south_gap": round(lost / gap, 4),
        "targets": targets,
    }
    return truth


if __name__ == "__main__":
    import sys, tempfile
    d = tempfile.mkdtemp()
    print(json.dumps(generate(os.path.join(d, "ws"), os.path.join(d, "user")), ensure_ascii=False, indent=1))
