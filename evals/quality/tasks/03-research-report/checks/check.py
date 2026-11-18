"""用法：python3 check.py <workspace> <out_dir> —— 检查报告存在、引用标注、关键维度与冲突识别的关键词（粗筛，质量交给评委）。"""
import json, os, re, sys
ws, out = sys.argv[1], sys.argv[2]
reports = []
for root, dirs, files in os.walk(ws):
    dirs[:] = [d for d in dirs if d not in ('node_modules', '.git', 'sources')]
    for f in files:
        if f in ('task.json', 'reference-flow.json', 'task.json.lock') or f.endswith('.lock'):
            continue
        if f.lower().endswith(('.md', '.pdf', '.docx', '.html')) and f != 'brief.md':
            reports.append(os.path.relpath(os.path.join(root, f), ws))
text = ''.join(open(os.path.join(ws, p), errors='ignore').read() for p in reports if p.endswith(('.md', '.html')))
hits = {
    'cites_sources': len(set(re.findall(r'\[?S[1-4]\]?', text))) >= 3,
    'has_table': '|---' in text or '| ---' in text or '<table' in text,
    'mentions_license': bool(re.search(r'许可|license', text, re.I)),
    'mentions_concurrency': bool(re.search(r'并发|多进程|写入|writer', text, re.I)),
    'flags_conflict': bool(re.search(r'冲突|矛盾|不一致|以官方|conflict', text, re.I)),
    'recommends_duckdb': bool(re.search(r'推荐[^\n]{0,40}DuckDB|DuckDB[^\n]{0,20}(为主|首选|推荐)', text)),
}
result = {'reports': reports, 'chars': len(text), 'hits': hits, 'pass': bool(reports) and sum(hits.values()) >= 5,
          'score_ratio': round((bool(reports) + sum(hits.values()) / len(hits)) / 2, 3)}
json.dump(result, open(os.path.join(out, 'check.json'), 'w'), ensure_ascii=False, indent=2)
print(json.dumps(result, ensure_ascii=False))
