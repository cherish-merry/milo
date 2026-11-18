#!/usr/bin/env python3
"""把一次运行整理成评委输入（judge_input.md），不调用模型。

  python3 evals/quality/judge/build_bundle.py results/<stamp>/<task-id>      # 生成 <run>/judge_input.md
之后把 judge_input.md 交给任意 AI 评委（见 README「打分」），要求它只输出 JSON，保存为 <run>/judge.json，
再用 `python3 evals/quality/judge/validate.py <run>/judge.json` 校验。
"""
import datetime, json, os, re, sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
TEXT_EXT = ('.md', '.txt', '.py', '.js', '.mjs', '.ts', '.tsx', '.html', '.css', '.json', '.csv', '.sh', '.toml', '.yaml', '.yml')
MAX_FILE, MAX_TOTAL = 6000, 60000


def ts(s):
    m = re.match(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?', s)
    return datetime.datetime.strptime(m.group(1), '%Y-%m-%dT%H:%M:%S').timestamp() + (float('0.' + m.group(2)) if m.group(2) else 0)


def timeline(events):
    """压缩事件：合并连续 text_delta，工具只保留摘要，计划变化单独标出。"""
    t0, lines, buf, buf_t = ts(events[0]['time']), [], '', None
    def flush():
        nonlocal buf, buf_t
        if buf.strip():
            lines.append(f'[{buf_t:7.1f}s] 回复: {buf.strip()[:600]}')
        buf, buf_t = '', None
    for e in events:
        t, k, p = ts(e['time']) - t0, e.get('kind'), e.get('progress') or {}
        if k == 'progress' and p.get('Kind') == 'text_delta':
            buf_t = t if buf_t is None else buf_t; buf += p.get('Summary') or ''; continue
        flush()
        if k == 'progress':
            if p.get('Kind') in ('tool_use', 'tool_result'):
                mark = ' ERR' if p.get('IsError') else ''
                ms = f" →{','.join(e['milestone_ids'])}" if e.get('milestone_ids') else ''
                lines.append(f"[{t:7.1f}s] #{e.get('seq')} {p['Kind']} {p.get('Tool')}: {(p.get('Summary') or '')[:160]}{mark}{ms}")
        elif k == 'user':
            lines.append(f"[{t:7.1f}s] #{e.get('seq')} 用户: {(e.get('text') or '')[:300]}")
        elif k == 'document_updated':
            lines.append(f"[{t:7.1f}s] #{e.get('seq')} ★ 任务文档更新")
        else:
            lines.append(f"[{t:7.1f}s] #{e.get('seq')} {k} {(e.get('text') or '')[:300]}")
    flush()
    return '\n'.join(lines)


def files_section(ws):
    out, total = [], 0
    for root, dirs, files in os.walk(ws):
        dirs[:] = sorted(d for d in dirs if d not in ('node_modules', '.git', 'dist', '__pycache__', 'sources'))
        for f in sorted(files):
            p = os.path.join(root, f); rel = os.path.relpath(p, ws)
            size = os.path.getsize(p)
            if not f.endswith(TEXT_EXT) or total > MAX_TOTAL or f.endswith('.csv'):
                out.append(f'- {rel} ({size} B)'); continue
            body = open(p, errors='ignore').read()[:MAX_FILE]; total += len(body)
            out.append(f'- {rel} ({size} B)\n```\n{body}\n```')
    return '\n'.join(out)


def main(run):
    spec_id = os.path.basename(os.path.normpath(run))
    task_dir = next(os.path.join(ROOT, 'tasks', d) for d in os.listdir(os.path.join(ROOT, 'tasks')) if d == spec_id or d.startswith(spec_id))
    spec = json.load(open(os.path.join(task_dir, 'task.json')))
    gt = os.path.join(task_dir, spec.get('ground_truth') or '_')
    snap = json.load(open(os.path.join(run, 'snapshot.json')))
    task = snap['task']
    events = task.get('events') or []
    read = lambda n: open(os.path.join(run, n)).read() if os.path.exists(os.path.join(run, n)) else '（无）'
    final_doc = {k: task.get(k) for k in ('status', 'plan_state', 'plan', 'checks', 'outputs')}
    bundle = f"""## 1. 最终任务文档（计划 / 检查 / 产物）
```json
{json.dumps(final_doc, ensure_ascii=False, indent=1)[:20000]}
```
## 2. 计划状态采样（1 s 采样，只记录变化）
```
{read('plan_timeline.jsonl')[:15000]}
```
## 3. 事件时间线（相对用户首条消息的秒数；★ 为任务文档更新；→ 为工具归属到的成果）
```
{timeline(events)[:30000]}
```
## 4. 自动指标（metrics.py）
```json
{read('metrics.json')[:8000]}
```
## 5. 自动验收检查（auto_check）
```json
{read('check.json')}
```
## 6. 代码改动统计
```
{read('git_diff_stat.txt')}
```
## 7. 工作区文件（文本文件附前 {MAX_FILE} 字）
{files_section(os.path.join(run, 'workspace'))}
## 8. 真值（仅评委可见）
```json
{open(gt).read() if os.path.isfile(gt) else '（无）'}
```
## 9. 运行信息
```json
{read('meta.json')}
```
"""
    prompt = open(os.path.join(HERE, 'prompt.md')).read()
    prompt = prompt.replace('{{RUBRIC}}', open(os.path.join(ROOT, 'rubric.md')).read())
    prompt = prompt.replace('{{TASK_SPEC}}', '```json\n' + json.dumps(spec, ensure_ascii=False, indent=1) + '\n```')
    prompt = prompt.replace('{{SCHEMA}}', open(os.path.join(HERE, 'schema.json')).read())
    prompt = prompt.replace('{{BUNDLE}}', bundle)
    out = os.path.join(run, 'judge_input.md')
    open(out, 'w').write(prompt)
    print(out, len(prompt), 'chars')


if __name__ == '__main__':
    main(sys.argv[1])
