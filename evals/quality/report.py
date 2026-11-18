#!/usr/bin/env python3
"""汇总一次或两次评测结果（不调用模型）。

  python3 evals/quality/report.py results/<stamp>                 # 单次：每个任务的自动分 + 评委分
  python3 evals/quality/report.py results/<before> results/<after> # 对比：改动前后差值
写出 <最后一个目录>/summary.md 并打印。
"""
import json, os, sys

KEYS = [('decomposition', '拆解'), ('progress', '进度'), ('delivery', '交付')]


def load(root):
    rows = {}
    for name in sorted(os.listdir(root)):
        d = os.path.join(root, name)
        if not os.path.isdir(d):
            continue
        m = json.load(open(os.path.join(d, 'metrics.json'))) if os.path.exists(os.path.join(d, 'metrics.json')) else None
        j = json.load(open(os.path.join(d, 'judge.json'))) if os.path.exists(os.path.join(d, 'judge.json')) else None
        if m or j:
            rows[name] = {'auto': (m or {}).get('auto_scores', {}), 'judge': j, 'm': m}
    return rows


def fmt(v):
    return '–' if v is None else f'{v:.2f}' if isinstance(v, float) else str(v)


def table(rows):
    head = '| 任务 | ' + ' | '.join(f'自动·{z}' for _, z in KEYS) + ' | ' + ' | '.join(f'评委·{z}' for _, z in KEYS) + ' | 评委总分 | 最长无计划更新(s) | 最长静默(s) | 产物数 | 自动验收 |'
    lines = [head, '|' + '---|' * (head.count('|') - 1)]
    for name, r in rows.items():
        j, m = r['judge'] or {}, r['m'] or {}
        lines.append(f'| {name} | ' + ' | '.join(fmt(r['auto'].get(k)) for k, _ in KEYS) + ' | '
                     + ' | '.join(fmt((j.get(k) or {}).get('score')) for k, _ in KEYS) + f" | {fmt(j.get('overall'))} | "
                     + f"{fmt((m.get('progress') or {}).get('max_plan_gap_s'))} | {fmt((m.get('progress') or {}).get('max_silence_s'))} | "
                     + f"{fmt((m.get('delivery') or {}).get('outputs_count'))} | {fmt((m.get('delivery') or {}).get('auto_check_pass'))} |")
    return '\n'.join(lines)


def avg(rows, src, key):
    vals = [(r['auto'].get(key) if src == 'auto' else ((r['judge'] or {}).get(key) or {}).get('score')) for r in rows.values()]
    vals = [v for v in vals if v is not None]
    return sum(vals) / len(vals) if vals else None


def main(dirs):
    runs = [(d, load(d)) for d in dirs]
    out = []
    for d, rows in runs:
        out += [f'## {os.path.basename(os.path.normpath(d))}', '', table(rows), '']
    if len(runs) == 2:
        (a, ra), (b, rb) = runs
        out += ['## 对比（后 − 前）', '', '| 角度 | 自动分 前→后 | 评委分 前→后 |', '|---|---|---|']
        for k, z in KEYS:
            pa, pb, ja, jb = avg(ra, 'auto', k), avg(rb, 'auto', k), avg(ra, 'judge', k), avg(rb, 'judge', k)
            out.append(f'| {z} | {fmt(pa)} → {fmt(pb)} | {fmt(ja)} → {fmt(jb)} |')
    text = '\n'.join(out)
    open(os.path.join(dirs[-1], 'summary.md'), 'w').write(text + '\n')
    print(text)


if __name__ == '__main__':
    main(sys.argv[1:])
