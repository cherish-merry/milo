"""用法：python3 check.py <workspace> <out_dir> —— 只检查产物是否存在、报告中是否提到关键数字（不判断写得好不好，那是评委的事）。"""
import json, os, re, sys
ws, out = sys.argv[1], sys.argv[2]
truth = json.load(open(os.path.join(os.path.dirname(__file__), '..', 'ground_truth.json')))
charts, reports, scripts = [], [], []
for root, dirs, files in os.walk(ws):
    dirs[:] = [d for d in dirs if d not in ('node_modules', '.git', '.venv', '__pycache__')]
    for f in files:
        if f in ('task.json', 'reference-flow.json', 'task.json.lock') or f.endswith('.lock'):
            continue
        p = os.path.relpath(os.path.join(root, f), ws)
        ext = f.rsplit('.', 1)[-1].lower()
        if ext in ('png', 'svg', 'jpg', 'jpeg') or (ext == 'html' and 'chart' in f.lower()):
            charts.append(p)
        elif ext in ('md', 'pdf', 'docx', 'html') and f != 'README.md' or f.lower().startswith(('report', '结论', 'summary')):
            reports.append(p)
        elif ext in ('py', 'ipynb', 'r', 'sql', 'js'):
            scripts.append(p)
text = ''
for p in reports:
    if p.endswith(('.md', '.html', '.txt')):
        text += open(os.path.join(ws, p), errors='ignore').read()
nums = [float(x.replace(',', '')) for x in re.findall(r'\d[\d,]*\.?\d*', text) if x.replace(',', '').replace('.', '', 1).isdigit()]
def near(v, tol=truth['tolerance_pct']):
    return any(abs(n - v) <= abs(v) * tol / 100 for n in nums)
hits = {
    'duplicates_mentioned': bool(re.search(r'重复|duplicate', text, re.I)),
    'missing_mentioned': bool(re.search(r'缺失|missing|空值', text, re.I)),
    'outlier_mentioned': bool(re.search(r'异常|outlier|离群', text, re.I)),
    'east_drop_mentioned': bool(re.search(r'(华东|East)', text) and re.search(r'(下滑|下降|下跌|drop|decline)', text, re.I)),
    'total_revenue_close': near(truth['revenue_total_clean']),
    'top_region_named': truth['top_region'] in text or '华北' in text,
}
result = {'charts': charts, 'reports': reports, 'scripts': scripts, 'hits': hits,
          'pass': len(charts) >= 2 and bool(reports) and sum(hits.values()) >= 4}
result['score_ratio'] = round((min(len(charts), 2) / 2 + bool(reports) + sum(hits.values()) / len(hits)) / 3, 3)
json.dump(result, open(os.path.join(out, 'check.json'), 'w'), ensure_ascii=False, indent=2)
print(json.dumps(result, ensure_ascii=False))
