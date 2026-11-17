#!/usr/bin/env python3
"""Build docs/perf/report.md and docs/perf/results.json from docs/perf/results/<stage>.json.

  python3 scripts/bench/report.py

Stages are applied cumulatively in STAGES order; each stage's delta is measured against the previous one.
Narrative text lives in docs/perf/notes.md (included verbatim) so the tables can be regenerated.
"""
import json, os

HERE = os.path.dirname(os.path.abspath(__file__))
PERF = os.path.join(HERE, '..', '..', 'docs', 'perf')
STAGES = [
    ('0-baseline', '基线（优化前）'),
    ('1-probe-cache', '① 运行时探测缓存 + 并行探测，移出任务锁'),
    ('2-slots', '② 工作目录互斥 + 全局并发上限（排队）'),
    ('3-acp-reuse', '③ ACP 运行器进程复用 + 空闲回收'),
    ('4-artifacts', '④ 产出副本移出 task.json + 元数据缓存'),
    ('5-io-locks', '⑤ I/O 移出锁（文档轮询、git 快照）'),
    ('6-sse', '⑥ 前端并行请求 + SSE 推送（轮询兜底）'),
    ('7-scheduler', '⑦ 调度/自动化增量扫描'),
]
NS = 1e-6  # ns -> ms

# (分组, 名称, 来源, 键, 指标, 换算, 单位, 越小越好, 目标优化)
METRICS = [
    ('启动', '任务启动（发消息→开始执行）', 'go', 'BenchmarkPerfTaskStartStub', 'start-ms', 1, 'ms', True, '1'),
    ('启动', '首轮耗时（stub ACP，启动 1s）', 'go', 'BenchmarkPerfTaskStartStub', 'first-turn-ms', 1, 'ms', True, '1'),
    ('启动', '后续轮次耗时（同一会话）', 'go', 'BenchmarkPerfTaskStartStub', 'next-turn-ms', 1, 'ms', True, '3'),
    ('启动', '平均每轮（4 轮）', 'go', 'BenchmarkPerfTaskStartStub', 'turn-ms', 1, 'ms', True, '1,3'),
    ('启动', '/api/runtimes（stub CLI，dsh 探测 0.82s）', 'go', 'BenchmarkPerfRuntimesStub', 'ns/op', NS, 'ms', True, '1'),
    ('启动', 'e2e 新建任务 POST', 'e2e', None, 'create_task_ms', 1, 'ms', True, '1'),
    ('启动', 'e2e 首轮完成', 'e2e', None, 'first_turn_ms', 1, 'ms', True, '1,3'),
    ('启动', 'e2e 后续轮次（中位数）', 'e2e', None, 'next_turn_ms_median', 1, 'ms', True, '3'),
    ('启动', 'e2e 真实 CLI /api/runtimes 首次', 'e2e', None, 'real_runtimes_ms_first', 1, 'ms', True, '1'),
    ('启动', 'e2e 真实 CLI /api/runtimes 之后（中位数）', 'e2e', None, 'real_runtimes_ms_median', 1, 'ms', True, '1'),
    ('写事件', 'TaskEvent 小任务', 'go', 'BenchmarkPerfTaskEventSmall', 'ns/op', NS, 'ms', True, '4'),
    ('写事件', 'TaskEvent 小任务（durable）', 'go', 'BenchmarkPerfTaskEventSmallDurable', 'ns/op', NS, 'ms', True, '4'),
    ('写事件', 'TaskEvent 带 2.2MB 产出', 'go', 'BenchmarkPerfTaskEventLargeArtifact', 'ns/op', NS, 'ms', True, '4'),
    ('写事件', 'TaskEvent 带 2.2MB 产出 内存分配', 'go', 'BenchmarkPerfTaskEventLargeArtifact', 'B/op', 1 / 1048576, 'MB', True, '4'),
    ('写事件', 'TaskEvent 带 2.2MB 产出（durable）', 'go', 'BenchmarkPerfTaskEventLargeDurable', 'ns/op', NS, 'ms', True, '4'),
    ('读取', '增量载入（1000 条事件）', 'go', 'BenchmarkPerfLoadTaskIncremental', 'ns/op', NS, 'ms', True, '4'),
    ('读取', '完整载入（带 2.2MB 产出）', 'go', 'BenchmarkPerfLoadTaskFullLarge', 'ns/op', NS, 'ms', True, '4'),
    ('读取', '任务摘要列表（15 个）', 'go', 'BenchmarkPerfListTaskSummaries', 'ns/op', NS, 'ms', True, '4'),
    ('读取', 'HTTP GET /api/tasks', 'go', 'BenchmarkPerfHTTPTaskListSummary', 'ns/op', NS, 'ms', True, '4'),
    ('读取', 'HTTP 增量 GET /api/tasks/{id}?since_seq', 'go', 'BenchmarkPerfHTTPTaskIncremental', 'ns/op', NS, 'ms', True, '4'),
    ('执行中', '远程设备一轮的 Milo 额外耗时', 'go', 'BenchmarkPerfTurnRemoteObserve', 'milo-overhead-ms/turn', 1, 'ms', True, '4,5'),
    ('执行中', '流式事件处理 p99（读输出被阻塞）', 'go', 'BenchmarkPerfTurnRemoteObserve', 'observe-p99-us', 1e-3, 'ms', True, '4,5'),
    ('执行中', '流式事件处理最大阻塞', 'go', 'BenchmarkPerfTurnRemoteObserve', 'observe-max-us', 1e-3, 'ms', True, '5'),
    ('并发', '同目录 2 任务并行：改动归属错误', 'go', 'BenchmarkPerfParallelSameWorkspace', 'misattributed-files/op', 1, '个', True, '2'),
    ('并发', '同目录 2 任务并行：总耗时', 'go', 'BenchmarkPerfParallelSameWorkspace', 'wall-ms/op', 1, 'ms', True, '2'),
    ('并发', '8 个任务（不同目录）总耗时', 'go', 'BenchmarkPerfParallelThroughput', 'wall-ms/op', 1, 'ms', True, '2'),
    ('前端', '空闲时请求数', 'e2e', None, 'frontend_idle_rps', 1, '次/秒', True, '6'),
    ('前端', '执行中请求数', 'e2e', None, 'frontend_running_rps', 1, '次/秒', True, '6'),
    ('前端', '流式文字上屏延迟 p50', 'e2e', None, 'frontend_mark_lag_ms_p50', 1, 'ms', True, '6'),
    ('前端', '流式文字上屏延迟 p95', 'e2e', None, 'frontend_mark_lag_ms_p95', 1, 'ms', True, '6'),
    ('后台', '定时计划扫描 15 个任务', 'go', 'BenchmarkPerfSchedulerScan/tasks=15', 'ns/op', NS, 'ms', True, '7'),
    ('后台', '定时计划扫描 500 个任务', 'go', 'BenchmarkPerfSchedulerScan/tasks=500', 'ns/op', NS, 'ms', True, '7'),
    ('后台', '定时计划扫描 2000 个任务', 'go', 'BenchmarkPerfSchedulerScan/tasks=2000', 'ns/op', NS, 'ms', True, '7'),
    ('后台', '自动化扫描（15 任务/2 个自动化）', 'go', 'BenchmarkPerfAutomationScan/tasks=15', 'ns/op', NS, 'ms', True, '7'),
    ('后台', '自动化扫描（500/51）', 'go', 'BenchmarkPerfAutomationScan/tasks=500', 'ns/op', NS, 'ms', True, '7'),
    ('后台', '自动化扫描（2000/201）', 'go', 'BenchmarkPerfAutomationScan/tasks=2000', 'ns/op', NS, 'ms', True, '7'),
]


def value(result, source, key, metric, scale):
    if result is None:
        return None
    if source == 'go':
        v = result.get('go', {}).get(key, {}).get(metric)
    else:
        v = result.get('e2e', {}).get(metric)
    return None if v is None else v * scale


def fmt(v, unit):
    if v is None:
        return '—'
    if unit in ('个',):
        return f'{v:g}'
    if abs(v) >= 100:
        return f'{v:,.0f}'
    if abs(v) >= 10:
        return f'{v:.1f}'
    if abs(v) >= 1:
        return f'{v:.2f}'
    return f'{v:.3f}'


def delta(before, after):
    if before is None or after is None:
        return '—'
    if before == 0:
        return '0' if after == 0 else f'+{after:g}'
    change = (after - before) / before * 100
    ratio = before / after if after else float('inf')
    text = f'{change:+.0f}%'
    if ratio >= 1.5:
        text += f'（{ratio:.1f}×）' if ratio != float('inf') else '（→0）'
    return text


def main():
    results = {}
    for label, _ in STAGES:
        path = os.path.join(PERF, 'results', label + '.json')
        if os.path.exists(path):
            with open(path) as f:
                results[label] = json.load(f)
    present = [(l, n) for l, n in STAGES if l in results]
    base, final = present[0][0], present[-1][0]
    combined = {'stages': [{'label': l, 'name': n} for l, n in present], 'metrics': []}
    lines = ['# Milo 并行与执行效率优化：性能报告', '',
             f'由 `scripts/bench/report.py` 从 `docs/perf/results/*.json` 生成；原始数据见 `docs/perf/results.json`。',
             f'测试机：{results[base].get("host", "")}（{results[base].get("machine", "")}）。所有数据目录都是临时目录，不涉及真实任务数据。', '']
    notes = os.path.join(PERF, 'notes.md')
    if os.path.exists(notes):
        with open(notes) as f:
            lines += [f.read().rstrip(), '']
    lines += ['## 一、基线 vs 最终', '', '| 分组 | 指标 | 基线 | 最终 | 变化 |', '|---|---|---:|---:|---:|']
    for group, name, source, key, metric, scale, unit, _, target in METRICS:
        b, a = value(results[base], source, key, metric, scale), value(results[final], source, key, metric, scale)
        lines.append(f'| {group} | {name}（{unit}） | {fmt(b, unit)} | {fmt(a, unit)} | {delta(b, a)} |')
        combined['metrics'].append({'group': group, 'name': name, 'unit': unit, 'target': target,
                                    'values': {l: value(results[l], source, key, metric, scale) for l, _ in present}})
    lines += ['', '## 二、各项优化带来的变化（相对上一阶段，累积应用）', '']
    for i, (label, title) in enumerate(present[1:], start=1):
        prev = present[i - 1][0]
        number = label.split('-')[0]
        lines += [f'### {title}', '', '| 指标 | 上一阶段 | 本阶段 | 变化 |', '|---|---:|---:|---:|']
        for group, name, source, key, metric, scale, unit, _, target in METRICS:
            if number not in target.split(','):
                continue
            b, a = value(results[prev], source, key, metric, scale), value(results[label], source, key, metric, scale)
            lines.append(f'| {name}（{unit}） | {fmt(b, unit)} | {fmt(a, unit)} | {delta(b, a)} |')
        lines.append('')
    lines += ['## 三、全部指标逐阶段', '', '| 指标 | ' + ' | '.join(l.split('-')[0] for l, _ in present) + ' |',
              '|---|' + '---:|' * len(present)]
    for group, name, source, key, metric, scale, unit, _, target in METRICS:
        lines.append(f'| {name}（{unit}） | ' + ' | '.join(fmt(value(results[l], source, key, metric, scale), unit) for l, _ in present) + ' |')
    lines += ['', '阶段编号：' + '；'.join(f'{l.split("-")[0]} = {n}' for l, n in present) + '。', '']
    with open(os.path.join(PERF, 'report.md'), 'w') as f:
        f.write('\n'.join(lines))
    combined['raw'] = results
    with open(os.path.join(PERF, 'results.json'), 'w') as f:
        json.dump(combined, f, ensure_ascii=False, indent=1)
    print('wrote', os.path.join(PERF, 'report.md'))


if __name__ == '__main__':
    main()
