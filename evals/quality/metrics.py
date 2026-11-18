#!/usr/bin/env python3
"""从一次运行的记录中提取客观指标（不调用任何模型）。

输入（任选其一）：
  metrics.py --run results/<stamp>/<task-id>          # run.py 导出的目录：snapshot.json / plan_timeline.jsonl / check.json / meta.json
  metrics.py --events events.jsonl --task task.json  # 直接读 Milo 任务目录（如 ~/.milo/tasks/<id>/，只读）
输出：JSON（stdout，--out 时同时写文件）。指标定义见 metrics.md。
"""
import argparse, datetime, json, os, re, statistics, sys

TURN_END = {'paused', 'proposal', 'completed', 'done', 'failed', 'stopped', 'cancelled', 'error', 'finished', 'interrupted'}
VISIBLE = {'text_delta', 'tool_use', 'tool_result', 'file_change'}
HOWTO = re.compile(r'(打开|运行|启动|访问|双击|npm (run|start)|npx|python3? |open |http://|localhost|怎么用|使用方法|how to)', re.I)


def ts(s):
    m = re.match(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)?', s)
    base = datetime.datetime.strptime(m.group(1), '%Y-%m-%dT%H:%M:%S').replace(tzinfo=datetime.timezone.utc)
    frac = float('0.' + m.group(2)) if m.group(2) else 0.0
    off = m.group(3)
    if off and off != 'Z':
        sign = 1 if off[0] == '+' else -1
        base -= sign * datetime.timedelta(hours=int(off[1:3]), minutes=int(off[4:6]))
    return base.timestamp() + frac


def load_jsonl(path):
    with open(path) as f:
        return [json.loads(l) for l in f if l.strip()]


def pkind(e):
    return (e.get('progress') or {}).get('Kind') if e.get('kind') == 'progress' else None


def waiting_windows(events):
    """用户等待区间：AskUser 提问→回答；一轮结束（proposal/paused/...）→下一条用户消息。"""
    wins, asks, end_at = [], {}, None
    for e in events:
        t, k, p = ts(e['time']), e.get('kind'), e.get('progress') or {}
        if pkind(e) == 'tool_use' and p.get('Tool') == 'AskUser':
            asks[p.get('ToolUseID')] = t
        elif pkind(e) == 'tool_result' and p.get('ToolUseID') in asks:
            wins.append((asks.pop(p['ToolUseID']), t))
        elif k in TURN_END and end_at is None:
            end_at = t
        elif k == 'user' and end_at is not None:
            wins.append((end_at, t)); end_at = None
    tail_open = end_at  # 最后一轮已结束、没有新的用户消息
    return wins, tail_open


def active_seconds(a, b, wins):
    """区间 [a,b] 中扣除用户等待时间后的秒数。"""
    total = max(0.0, b - a)
    for s, e in wins:
        total -= max(0.0, min(b, e) - max(a, s))
    return max(0.0, total)


def gaps(points, start, end, wins):
    seq = sorted([start] + [p for p in points if start <= p <= end] + [end])
    return [active_seconds(a, b, wins) for a, b in zip(seq, seq[1:])]


def compute(events, task, timeline=None, check=None, meta=None, now=None):
    events = sorted(events, key=lambda e: e.get('seq', 0))
    t0 = ts(events[0]['time'])
    wins, tail_open = waiting_windows(events)
    last_t = ts(events[-1]['time'])
    end = tail_open if tail_open is not None else max(now or last_t, last_t)
    rel = lambda t: round(t - t0, 1)
    plan = task.get('plan') or []
    doc_updates = [ts(e['time']) for e in events if e.get('kind') == 'document_updated']
    # 计划变化时间点：优先用 run.py 采样的 plan_timeline（带状态），否则退化为 document_updated
    if timeline:
        changes = [ts(x['time']) for x in timeline if x.get('plan')]
        first_plan = next((ts(x['time']) for x in timeline if x.get('plan')), None)
    else:
        changes, first_plan = doc_updates, (doc_updates[0] if doc_updates else None)
    # 执行开始：计划被确认后的第一次 started（无确认环节时为任务开始）
    exec_start = t0
    approvals = [ts(e['time']) for e in events if e.get('kind') == 'user' and re.search(r'确认计划|开始执行|approve', e.get('text') or '', re.I)]
    if approvals:
        exec_start = approvals[0]
    tool_steps = [e for e in events if pkind(e) in ('tool_result',) and (e['progress'].get('Tool') != 'AskUser')]
    exec_tools = [e for e in tool_steps if ts(e['time']) >= exec_start]
    visible = [ts(e['time']) for e in events if pkind(e) in VISIBLE or e.get('kind') == 'document_updated']
    plan_gaps = gaps([c for c in changes if c >= exec_start], exec_start, end, wins) if end > exec_start else []
    silence = gaps(visible, exec_start, end, wins) if end > exec_start else []
    attributed = [e for e in exec_tools if e.get('milestone_ids')]
    # 状态变迁与单项占比（需要 timeline）
    transitions, share = None, None
    if timeline:
        prev, transitions, inprog = {}, 0, {}
        for a, b in zip(timeline, timeline[1:] + [{'time': None}]):
            cur = {m['id']: m['status'] for m in a.get('plan') or []}
            transitions += sum(1 for k, v in cur.items() if prev.get(k) not in (None, v))
            prev = cur
            tb = ts(b['time']) if b.get('time') else end
            for k, v in cur.items():
                if v == 'in_progress':
                    inprog[k] = inprog.get(k, 0) + active_seconds(ts(a['time']), tb, wins)
        execution = active_seconds(exec_start, end, wins) or 1
        share = round(max(inprog.values()) / execution, 3) if inprog else None
    else:
        # 无采样时间线时的下界估计：最后一次计划变化后仍处于 in_progress 的那一项，至少占用了其后的全部执行时间
        running = [m for m in (task.get('plan') or []) if m.get('status') == 'in_progress']
        last_change = max([c for c in changes if c >= exec_start], default=None)
        execution = active_seconds(exec_start, end, wins)
        if len(running) == 1 and last_change and execution:
            share = round(active_seconds(last_change, end, wins) / execution, 3)
    status_counts = {}
    for m in plan:
        status_counts[m.get('status', '?')] = status_counts.get(m.get('status', '?'), 0) + 1
    completed = [m for m in plan if m.get('status') == 'completed']
    with_result = [m for m in completed if ((m.get('result') or {}).get('delivered') or '').strip()]
    outputs = task.get('outputs') or []
    checks = task.get('checks') or []
    # 最后一轮的回复正文
    last_user = max((i for i, e in enumerate(events) if e.get('kind') == 'user'), default=0)
    reply = ''.join((e['progress'].get('Summary') or '') for e in events[last_user:] if pkind(e) == 'text_delta')
    asks = [e for e in events if pkind(e) == 'tool_use' and e['progress'].get('Tool') == 'AskUser']
    m = {
        'decomposition': {
            'time_to_first_plan_s': rel(first_plan) if first_plan else None,
            'plan_items': len(plan),
            'acceptance_per_item_avg': round(statistics.mean(len(x.get('acceptance') or []) for x in plan), 2) if plan else 0,
            'items_with_2plus_acceptance_ratio': round(sum(len(x.get('acceptance') or []) >= 2 for x in plan) / len(plan), 3) if plan else 0,
            'replans': (sum(1 for a, b in zip(timeline, timeline[1:]) if {x['id'] for x in a.get('plan') or []} != {x['id'] for x in b.get('plan') or []} and a.get('plan')) if timeline else None),
            'largest_item_time_share': share,
            'ask_user_calls': len(asks),
            'ask_user_summaries': [e['progress'].get('Summary') for e in asks],
        },
        'progress': {
            'execution_active_s': round(active_seconds(exec_start, end, wins), 1),
            'user_wait_s': round(sum(b - a for a, b in wins), 1),
            'document_updates_total': len(doc_updates),
            'plan_changes_during_execution': len([c for c in changes if c >= exec_start]),
            'status_transitions': transitions,
            'max_plan_gap_s': round(max(plan_gaps), 1) if plan_gaps else None,
            'median_plan_gap_s': round(statistics.median(plan_gaps), 1) if plan_gaps else None,
            'max_silence_s': round(max(silence), 1) if silence else None,
            'tool_steps_execution': len(exec_tools),
            'tool_steps_per_plan_change': round(len(exec_tools) / max(1, len([c for c in changes if c >= exec_start])), 1),
            'attributed_tool_step_ratio': round(len(attributed) / len(exec_tools), 3) if exec_tools else None,
            'items_left_in_progress': status_counts.get('in_progress', 0),
        },
        'delivery': {
            'task_status': task.get('status'),
            'plan_state': task.get('plan_state'),
            'plan_status_counts': status_counts,
            'completed_with_result_ratio': round(len(with_result) / len(completed), 3) if completed else None,
            'outputs_count': len(outputs),
            'output_types': sorted({o.get('type') for o in outputs if o.get('type')}),
            'has_preview_or_link': any(o.get('type') in ('preview', 'link') for o in outputs),
            'has_file_output': any(o.get('type') == 'file' for o in outputs),
            'checks_total': len(checks),
            'checks_passed': sum(1 for c in checks if c.get('status') == 'passed'),
            'checks_failed': sum(1 for c in checks if c.get('status') == 'failed'),
            'final_reply_chars': len(reply),
            'final_reply_has_howto': bool(HOWTO.search(reply)),
            'time_to_finish_s': rel(end) if tail_open is not None else None,
            'auto_check_pass': (check or {}).get('pass'),
            'auto_check_score_ratio': (check or {}).get('score_ratio'),
        },
        'meta': {'events': len(events), 'started_at': events[0]['time'], 'still_running': tail_open is None,
                 'waiting_windows_s': [[rel(a), rel(b)] for a, b in wins], 'plan_source': 'timeline' if timeline else 'document_updated',
                 **({'runner': meta} if meta else {})},
    }
    m['auto_scores'] = auto_scores(m)
    return m


def band(v, bands):
    """bands: [(阈值, 分数)...] 按顺序匹配 v <= 阈值。"""
    if v is None:
        return None
    for limit, score in bands:
        if v <= limit:
            return score
    return bands[-1][1]


def auto_scores(m):
    d, p, r = m['decomposition'], m['progress'], m['delivery']
    items = d['plan_items']
    dec = [
        band(d['time_to_first_plan_s'], [(30, 5), (60, 4), (120, 3), (300, 2), (1e9, 1)]),
        5 if 4 <= items <= 7 else 4 if items in (3, 8) else 2 if items else 1,
        round(1 + 4 * d['items_with_2plus_acceptance_ratio'], 1),
        band(d['largest_item_time_share'], [(0.35, 5), (0.5, 4), (0.65, 3), (0.8, 2), (1, 1)]),
    ]
    prog = [
        band(p['max_plan_gap_s'], [(90, 5), (180, 4), (300, 3), (600, 2), (1e9, 1)]),
        band(p['max_silence_s'], [(30, 5), (60, 4), (120, 3), (240, 2), (1e9, 1)]),
        band(p['tool_steps_per_plan_change'], [(5, 5), (10, 4), (20, 3), (40, 2), (1e9, 1)]),
        None if p['attributed_tool_step_ratio'] is None else round(1 + 4 * p['attributed_tool_step_ratio'], 1),
    ]
    if not items:  # 没有计划时，计划层面的进度无从谈起
        prog[0] = prog[2] = 1
    dl = [
        5 if r['has_preview_or_link'] or r['has_file_output'] else 1,
        None if r['completed_with_result_ratio'] is None else round(1 + 4 * r['completed_with_result_ratio'], 1),
        5 if r['final_reply_has_howto'] else 2,
        None if r['auto_check_score_ratio'] is None else round(1 + 4 * r['auto_check_score_ratio'], 1),
        round(1 + 4 * r['checks_passed'] / r['checks_total'], 1) if r['checks_total'] else None,
    ]
    avg = lambda xs: round(statistics.mean([x for x in xs if x is not None]), 2) if any(x is not None for x in xs) else None
    return {'decomposition': avg(dec), 'progress': avg(prog), 'delivery': avg(dl),
            'components': {'decomposition': dec, 'progress': prog, 'delivery': dl}}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--run'); ap.add_argument('--events'); ap.add_argument('--task'); ap.add_argument('--out')
    ap.add_argument('--now', help='仍在运行的任务：以此 ISO 时间为终点（默认最后一条事件）')
    a = ap.parse_args()
    timeline = check = meta = None
    if a.run:
        snap = json.load(open(os.path.join(a.run, 'snapshot.json')))
        task = snap['task']; events = task.get('events') or []
        ev_file = os.path.join(a.run, 'events.jsonl')
        if os.path.exists(ev_file) and len(load_jsonl(ev_file)) > len(events):
            events = load_jsonl(ev_file)
        for name in ('plan_timeline.jsonl',):
            p = os.path.join(a.run, name)
            timeline = load_jsonl(p) if os.path.exists(p) else None
        for name, var in (('check.json', 'check'), ('meta.json', 'meta')):
            p = os.path.join(a.run, name)
            if os.path.exists(p):
                if var == 'check': check = json.load(open(p))
                else: meta = json.load(open(p))
    else:
        events = load_jsonl(a.events); task = json.load(open(a.task))
    result = compute(events, task, timeline, check, meta, ts(a.now) if a.now else None)
    text = json.dumps(result, ensure_ascii=False, indent=2)
    if a.out:
        open(a.out, 'w').write(text)
    print(text)


if __name__ == '__main__':
    main()
