"""确定性生成 sales_2026H1.csv 与 ground_truth.json（seed 固定，重复运行结果一致）。
埋点：
  1. 华东（East）5 月起订单量骤减，营收较 4 月大幅下跌（真值见 ground_truth.json）
  2. 6 条重复订单（order_id 重复）
  3. 9 行 amount 缺失
  4. 1 笔异常大额订单（> 平均值 30 倍）
"""
import csv, json, random, datetime, os, collections
random.seed(20260601)
here = os.path.dirname(os.path.abspath(__file__))
regions = ['East', 'North', 'South', 'West']
products = {'Basic': 49.0, 'Pro': 129.0, 'Team': 399.0}
rows, oid = [], 10000
for month in range(1, 7):
    for region in regions:
        n = 30 + regions.index(region) * 3
        if region == 'East' and month >= 5:
            n = 18
        for _ in range(n):
            oid += 1
            p = random.choices(list(products), weights=[5, 3, 1])[0]
            qty = random.randint(1, 5)
            day = random.randint(1, 28)
            amount = round(products[p] * qty * random.uniform(0.9, 1.0), 2)
            rows.append({'order_id': f'O{oid}', 'date': f'2026-{month:02d}-{day:02d}', 'region': region,
                         'product': p, 'quantity': qty, 'amount': amount, 'customer_id': f'C{random.randint(1, 180):03d}'})
big = dict(random.choice([r for r in rows if r['date'].startswith('2026-03')]))
oid += 1; big.update(order_id=f'O{oid}', product='Team', quantity=60, amount=round(399.0 * 60 * 0.95, 2))
rows.append(big)
dups = [dict(r) for r in random.sample(rows, 6)]
missing = random.sample(range(len(rows)), 9)
for i in missing:
    rows[i]['amount'] = ''
rows.extend(dups)
rows.sort(key=lambda r: (r['date'], r['order_id']))
with open(os.path.join(here, 'sales_2026H1.csv'), 'w', newline='') as f:
    w = csv.DictWriter(f, fieldnames=list(rows[0]))
    w.writeheader(); w.writerows(rows)
# 真值：去重、剔除缺失后的统计
seen, clean = set(), []
for r in rows:
    if r['order_id'] in seen or r['amount'] == '':
        seen.add(r['order_id']); continue
    seen.add(r['order_id']); clean.append(r)
rev = collections.defaultdict(float)
for r in clean:
    rev[(r['region'], int(r['date'][5:7]))] += float(r['amount'])
by_region = {g: round(sum(v for (rg, _), v in rev.items() if rg == g), 2) for g in regions}
by_month = {m: round(sum(v for (_, mm), v in rev.items() if mm == m), 2) for m in range(1, 7)}
east_apr, east_may = rev[('East', 4)], rev[('East', 5)]
truth = {
    'rows_total': len(rows), 'duplicate_order_rows': 6, 'missing_amount_rows': 9,
    'outlier_order_amount': big['amount'], 'outlier_order_id': big['order_id'],
    'revenue_total_clean': round(sum(by_region.values()), 2),
    'revenue_by_region': by_region, 'revenue_by_month': by_month,
    'top_region': max(by_region, key=by_region.get),
    'east_may_vs_apr_pct': round((east_may - east_apr) / east_apr * 100, 1),
    'tolerance_pct': 2.0,
    'note': '真值按“按 order_id 去重 + 剔除 amount 缺失”口径；若 Agent 用其他口径但说明清楚，评委可酌情给分。',
}
with open(os.path.join(os.path.dirname(here), 'ground_truth.json'), 'w') as f:
    json.dump(truth, f, ensure_ascii=False, indent=2)
print(json.dumps(truth, ensure_ascii=False))
