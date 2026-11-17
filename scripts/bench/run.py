#!/usr/bin/env python3
"""Run the whole Milo perf suite against one source tree and save a machine-readable result.

  python3 scripts/bench/run.py --src . --label final            # this checkout
  python3 scripts/bench/run.py --src /path/to/snapshot --label baseline

Writes docs/perf/results/<label>.json (in --results-dir). Go benchmarks run with fixed iteration
counts so stages are comparable; e2e.py builds and starts throw-away milo servers on temp dirs.
"""
import argparse, json, os, platform, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
GO_BENCH = [
    ('./internal/task', 'BenchmarkPerfTaskEvent', '300x'),
    ('./internal/task', 'BenchmarkPerfLoad|BenchmarkPerfListTaskSummaries', '100x'),
    ('./internal/task', 'BenchmarkPerfTurnRemoteObserve', '3x'),
    ('./internal/server', 'BenchmarkPerfParallel', '3x'),
    ('./internal/server', 'BenchmarkPerfHTTP', '200x'),
    ('./internal/server', 'BenchmarkPerfSchedulerScan|BenchmarkPerfAutomationScan', '5x'),
    ('./internal/server', 'BenchmarkPerfRuntimesStub', '3x'),
    ('./internal/server', 'BenchmarkPerfTaskStartStub', '2x'),
]
LINE = re.compile(r'^(Benchmark\S+?)(?:-\d+)?\s+(\d+)\s+(.*)$')


def parse(output):
    results = {}
    for line in output.splitlines():
        m = LINE.match(line.strip())
        if not m:
            continue
        name, metrics = m.group(1), {}
        parts = m.group(3).split()
        for value, unit in zip(parts[0::2], parts[1::2]):
            try:
                metrics[unit] = float(value)
            except ValueError:
                pass
        results[name] = metrics
    return results


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', required=True)
    ap.add_argument('--label', required=True)
    ap.add_argument('--results-dir', default=os.path.join(HERE, '..', '..', 'docs', 'perf', 'results'))
    ap.add_argument('--skip-frontend', action='store_true')
    ap.add_argument('--skip-real', action='store_true')
    ap.add_argument('--env', action='append', default=[], help='KEY=VALUE for the go benchmarks and milo servers')
    a = ap.parse_args()
    src = os.path.abspath(a.src)
    env = dict(os.environ, GOFLAGS='-buildvcs=false')
    for item in a.env:
        k, v = item.split('=', 1)
        env[k] = v
    started = time.time()
    go = {}
    for pkg, pattern, benchtime in GO_BENCH:
        cmd = ['go', 'test', '-run', '^$', '-bench', pattern, '-benchtime', benchtime, '-count', '1', pkg]
        print('+', ' '.join(cmd), flush=True)
        res = subprocess.run(cmd, cwd=src, env=env, capture_output=True, text=True)
        sys.stdout.write(res.stdout[-3000:])
        if res.returncode != 0:
            sys.stderr.write(res.stderr[-3000:])
            raise SystemExit(f'benchmark failed: {pattern}')
        go.update(parse(res.stdout))
    binary = os.path.join('/tmp', f'milo-bench-{a.label}')
    subprocess.run(['go', 'build', '-o', binary, './cmd/milo'], cwd=src, env=env, check=True)
    e2e_out = os.path.join('/tmp', f'milo-bench-{a.label}-e2e.json')
    cmd = [sys.executable, os.path.join(HERE, 'e2e.py'), '--milo', binary, '--web', os.path.join(src, 'web'), '--out', e2e_out]
    if a.skip_frontend:
        cmd.append('--skip-frontend')
    if a.skip_real:
        cmd.append('--skip-real')
    subprocess.run(cmd, check=True, env=env)
    with open(e2e_out) as f:
        e2e = json.load(f)
    os.makedirs(a.results_dir, exist_ok=True)
    result = {'label': a.label, 'src': src, 'time': time.strftime('%Y-%m-%dT%H:%M:%S%z'), 'host': platform.platform(),
              'machine': platform.machine(), 'duration_s': round(time.time() - started), 'go': go, 'e2e': e2e, 'env': a.env}
    path = os.path.join(a.results_dir, f'{a.label}.json')
    with open(path, 'w') as f:
        json.dump(result, f, indent=2, ensure_ascii=False)
    print('saved', path)


if __name__ == '__main__':
    main()
