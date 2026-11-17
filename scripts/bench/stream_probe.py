#!/usr/bin/env python3
"""Streaming latency probe: how long a chunk produced by the runtime takes to reach the screen.

  python3 scripts/bench/stream_probe.py --milo /tmp/milo-bin --web web [--label x] [--out file.json]

A stub ACP runtime (grok) streams ONE assistant message of STUB_CHUNKS chunks every STUB_CHUNK_MS ms
(like a real model emitting tokens under one messageId). Each chunk carries MARK<epoch-ms>. Measured:
  * sse_*: a direct /api/stream client (no browser, no proxy): when the chunk's text first appears in
    any pushed SSE event (delta text, or a 'task' push whose follow-up incremental GET contains it);
  * browser_*: Chrome through a vite dev proxy (same as the real UI): when it first appears in the DOM;
  * browser_updates_per_s: how often the visible text grows while streaming (chunky vs smooth).
Isolated temp data dir; no model calls.
"""
import argparse, json, os, re, subprocess, sys, tempfile, threading, time, urllib.request, signal, statistics
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from e2e import Server, free_port, HEADERS  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
MARK = re.compile(r'MARK(\d{13})')


def q(values, p):
    values = sorted(values)
    return values[min(len(values) - 1, int(p * (len(values) - 1)))] if values else None


def sse_client(srv, tid, seen, stop, since):
    req = urllib.request.Request(srv.base + '/api/stream', headers=dict(HEADERS, Host=f'127.0.0.1:{srv.port}'))
    resp = urllib.request.urlopen(req, timeout=120)
    event = ''
    while not stop.is_set():
        line = resp.readline().decode()
        if not line:
            break
        line = line.rstrip('\n')
        if line.startswith('event:'):
            event = line[6:].strip()
        elif line.startswith('data:'):
            now = time.time() * 1000
            data = json.loads(line[5:])
            text = ''
            if event == 'delta' and data.get('id') == tid:
                text = data.get('text', '')
            elif event == 'task' and data.get('id') == tid:
                try:
                    text = json.dumps(srv.get(f'/api/tasks/{tid}'))
                except Exception:
                    text = ''
                now = time.time() * 1000
            for m in MARK.findall(text):
                if int(m) >= since[0]:
                    seen.setdefault(m, now - int(m))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--milo', required=True)
    ap.add_argument('--web', required=True)
    ap.add_argument('--out')
    ap.add_argument('--chunks', default='120')
    ap.add_argument('--chunk-ms', default='40')
    a = ap.parse_args()
    srv = Server(a.milo, {'STUB_CHUNKS': a.chunks, 'STUB_CHUNK_MS': a.chunk_ms, 'STUB_CHUNKS_PER_MESSAGE': a.chunks, 'STUB_STARTUP_MS': '200'})
    vite = None
    out = {}
    try:
        work = os.path.realpath(tempfile.mkdtemp(prefix='milo-bench-ws-'))
        ws = srv.call('POST', '/api/workspaces', {'path': work, 'name': 'bench'})
        tid = srv.call('POST', '/api/tasks', {'goal': 'stream bench', 'runtime': 'grok', 'workspace_id': ws['id']})['task']['id']
        srv.wait_idle(tid)
        # 1) 后端直连：SSE 推送到达时间。
        seen, stop, since = {}, threading.Event(), [time.time() * 1000 + 10**9]
        t = threading.Thread(target=sse_client, args=(srv, tid, seen, stop, since), daemon=True); t.start()
        time.sleep(0.5)
        since[0] = time.time() * 1000
        srv.call('POST', f'/api/tasks/{tid}/messages', {'message': 'stream please'})
        srv.wait_idle(tid)
        time.sleep(0.5); stop.set()
        lags = list(seen.values())
        out.update({'sse_lag_ms_p50': q(lags, .5), 'sse_lag_ms_p95': q(lags, .95), 'sse_marks': len(lags)})
        # 2) 浏览器经 vite 代理（与真实界面相同的路径）。
        port = free_port()
        vite = subprocess.Popen(['npx', 'vite', '--host', '127.0.0.1', '--port', str(port), '--strictPort'], cwd=a.web,
                                env=dict(os.environ, MILO_API_TARGET=srv.base), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        for _ in range(200):
            try:
                urllib.request.urlopen(f'http://127.0.0.1:{port}/', timeout=1).read(); break
            except Exception:
                time.sleep(0.1)
        res = subprocess.run(['node', os.path.join(HERE, 'stream_probe.mjs'), a.web, f'http://127.0.0.1:{port}', srv.base, tid],
                             capture_output=True, text=True, timeout=180)
        if res.returncode != 0:
            out['browser_error'] = (res.stderr or res.stdout)[-2000:]
        else:
            out.update(json.loads(res.stdout.strip().splitlines()[-1]))
    finally:
        if vite:
            try:
                os.killpg(vite.pid, signal.SIGTERM); vite.wait(10)
            except Exception:
                pass
        srv.close()
    print(json.dumps(out))
    if a.out:
        with open(a.out, 'w') as f:
            json.dump(out, f, indent=1)


if __name__ == '__main__':
    main()
