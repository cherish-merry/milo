#!/usr/bin/env python3
"""End-to-end measurements against a freshly built `milo serve` on throw-away data dirs.

Usage: e2e.py --milo BIN --web WEB_DIR --out result.json [--skip-frontend] [--skip-real]

* stub server: PATH starts with scripts/bench/stubs (fake claude/codex/grok/dsh whose --help
  timings mirror the real CLIs on this Mac); measures task create/start latency, per-turn time,
  task list / incremental fetch latency.
* real server: the normal PATH, only GET /api/runtimes (CLI --help probes; no login, no model call).
* real ACP start-up: spawn grok / dsh / codex app-server and time the `initialize` reply only.
* frontend: vite + Chrome (Playwright) pointed at a stub server; counts /api requests per second
  while idle and while a task streams, and the lag between a chunk being produced and shown.
Nothing touches ~/.milo; every data dir is a fresh temp dir and is deleted afterwards.
"""
import argparse, json, os, select, shutil, socket, statistics, subprocess, sys, tempfile, time, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
STUBS = os.path.join(HERE, 'stubs')
HEADERS = {'Sec-Fetch-Site': 'same-origin', 'X-Milo-Workspace': '1', 'Content-Type': 'application/json'}


def free_port():
    s = socket.socket(); s.bind(('127.0.0.1', 0)); port = s.getsockname()[1]; s.close(); return port


class Server:
    def __init__(self, milo, env_extra=None, stub=True):
        self.data = os.path.realpath(tempfile.mkdtemp(prefix='milo-bench-data-'))
        self.port = free_port()
        env = dict(os.environ)
        if stub:
            env['PATH'] = STUBS + os.pathsep + env['PATH']
            env.update({'STUB_HELP_MS_CLAUDE': '70', 'STUB_HELP_MS_CODEX': '20', 'STUB_HELP_MS_GROK': '20', 'STUB_HELP_MS_DSH': '820',
                        'STUB_STARTUP_MS': '1000', 'STUB_CHUNKS': '3', 'STUB_CHUNK_MS': '20'})
        env.update(env_extra or {})
        self.log = open(os.path.join(self.data, '..', os.path.basename(self.data) + '.log'), 'w')
        self.proc = subprocess.Popen([milo, 'serve', '-data', self.data, '-project', self.data, '-port', str(self.port)],
                                     env=env, stdout=self.log, stderr=subprocess.STDOUT, cwd=self.data)
        self.base = f'http://127.0.0.1:{self.port}'
        for _ in range(200):
            try:
                self.get('/api/tasks?view=summary'); return
            except Exception:
                time.sleep(0.05)
        raise RuntimeError('milo did not start; see ' + self.log.name)

    def call(self, method, path, body=None, timeout=120):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(self.base + path, data=data, method=method, headers=dict(HEADERS, Host=f'127.0.0.1:{self.port}'))
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            return json.loads(raw) if raw else None

    def get(self, path):
        return self.call('GET', path)

    def timed(self, method, path, body=None):
        t0 = time.perf_counter(); value = self.call(method, path, body); return (time.perf_counter() - t0) * 1000, value

    def wait_idle(self, task_id, timeout=120):
        deadline = time.time() + timeout
        while time.time() < deadline:
            snap = self.get(f'/api/tasks/{task_id}')
            if not snap.get('active'):
                return snap
            time.sleep(0.02)
        raise RuntimeError('task did not finish')

    def close(self):
        self.proc.terminate()
        try:
            self.proc.wait(10)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        self.log.close()
        shutil.rmtree(self.data, ignore_errors=True)


def median(values):
    return round(statistics.median(values), 1) if values else None


def stub_measurements(milo):
    out = {}
    srv = Server(milo)
    try:
        work = os.path.realpath(tempfile.mkdtemp(prefix='milo-bench-ws-'))
        ws = srv.call('POST', '/api/workspaces', {'path': work, 'name': 'bench'})
        create_ms, created = srv.timed('POST', '/api/tasks', {'goal': 'hello', 'runtime': 'grok', 'workspace_id': ws['id'], 'permission_mode': 'auto'})
        tid = created['task']['id']
        t0 = time.perf_counter(); srv.wait_idle(tid); first_turn = create_ms + (time.perf_counter() - t0) * 1000
        starts, turns = [], []
        for i in range(4):
            ms, _ = srv.timed('POST', f'/api/tasks/{tid}/messages', {'message': f'turn {i}'})
            t0 = time.perf_counter(); snap = srv.wait_idle(tid)
            starts.append(ms); turns.append(ms + (time.perf_counter() - t0) * 1000)
        out['create_task_ms'] = round(create_ms, 1)
        out['first_turn_ms'] = round(first_turn, 1)
        out['message_start_ms_median'] = median(starts)
        out['next_turn_ms_median'] = median(turns)
        out['final_status'] = snap['task']['status']
        rt = [srv.timed('GET', '/api/runtimes')[0] for _ in range(5)]
        out['stub_runtimes_ms_first'] = round(rt[0], 1)
        out['stub_runtimes_ms_median'] = median(rt[1:])
        total = snap['events_total']
        lists = [srv.timed('GET', '/api/tasks?view=summary')[0] for _ in range(30)]
        incs = [srv.timed('GET', f"/api/tasks/{tid}?since_seq={total - 2}&plan_revision={urllib.request.quote(snap['plan_revision'])}")[0] for _ in range(30)]
        fulls = [srv.timed('GET', f'/api/tasks/{tid}')[0] for _ in range(30)]
        out['list_summary_ms_median'] = median(lists)
        out['incremental_get_ms_median'] = median(incs)
        out['full_get_ms_median'] = median(fulls)
        shutil.rmtree(work, ignore_errors=True)
    finally:
        srv.close()
    return out


def real_runtimes(milo):
    srv = Server(milo, stub=False)
    try:
        values = [srv.timed('GET', '/api/runtimes') for _ in range(6)]
        found = {r['id']: r['available'] for r in values[0][1]['runtimes']}
        return {'real_runtimes_ms_first': round(values[0][0], 1), 'real_runtimes_ms_median': median([v[0] for v in values[1:]]), 'real_runtimes_available': found}
    finally:
        srv.close()


def acp_initialize_ms(cmd, message):
    t0 = time.time()
    p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, cwd=tempfile.gettempdir())
    p.stdin.write((json.dumps(message) + '\n').encode()); p.stdin.flush()
    buf, result = b'', None
    while time.time() - t0 < 30 and result is None:
        r, _, _ = select.select([p.stdout], [], [], 0.5)
        if not r:
            continue
        chunk = os.read(p.stdout.fileno(), 65536)
        if not chunk:
            break
        buf += chunk
        while b'\n' in buf and result is None:
            line, buf = buf.split(b'\n', 1)
            try:
                if json.loads(line).get('id') == 1:
                    result = (time.time() - t0) * 1000
            except ValueError:
                pass
    p.kill(); p.wait()
    return result


def real_acp():
    init = {'jsonrpc': '2.0', 'id': 1, 'method': 'initialize', 'params': {'protocolVersion': 1, 'clientCapabilities': {}}}
    probes = {
        'grok': (['grok', '--no-auto-update', 'agent', '--no-leader', 'stdio'], init),
        'dsh': (['dsh', '--profile', 'acp'], init),
        'codex_app_server': (['codex', 'app-server', '--stdio'], {'id': 1, 'method': 'initialize', 'params': {'clientInfo': {'name': 'milo-bench', 'version': '1'}}}),
    }
    out = {}
    for name, (cmd, msg) in probes.items():
        if not shutil.which(cmd[0]):
            continue
        values = [v for v in (acp_initialize_ms(cmd, msg) for _ in range(3)) if v is not None]
        out[f'real_{name}_initialize_ms_median'] = median(values)
    return out


def frontend(milo, web):
    srv = Server(milo, {'STUB_CHUNKS': '80', 'STUB_CHUNK_MS': '150', 'STUB_STARTUP_MS': '300'})
    vite = None
    try:
        work = os.path.realpath(tempfile.mkdtemp(prefix='milo-bench-ws-'))
        ws = srv.call('POST', '/api/workspaces', {'path': work, 'name': 'bench'})
        created = srv.call('POST', '/api/tasks', {'goal': 'frontend bench', 'runtime': 'grok', 'workspace_id': ws['id']})
        tid = created['task']['id']
        srv.call('POST', f'/api/tasks/{tid}/stop', {})
        srv.wait_idle(tid)
        port = free_port()
        env = dict(os.environ, MILO_API_TARGET=srv.base)
        vite = subprocess.Popen(['npx', 'vite', '--host', '127.0.0.1', '--port', str(port), '--strictPort'], cwd=web, env=env,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        for _ in range(200):
            try:
                urllib.request.urlopen(f'http://127.0.0.1:{port}/', timeout=1).read(); break
            except Exception:
                time.sleep(0.1)
        res = subprocess.run(['node', os.path.join(HERE, 'frontend_probe.mjs'), web, f'http://127.0.0.1:{port}', srv.base, tid],
                             capture_output=True, text=True, timeout=180)
        if res.returncode != 0:
            return {'frontend_error': (res.stderr or res.stdout)[-2000:]}
        shutil.rmtree(work, ignore_errors=True)
        return json.loads(res.stdout.strip().splitlines()[-1])
    finally:
        if vite:
            # npx 启动的 vite 是子进程：结束整个进程组，避免残留占用端口。
            import signal
            try:
                os.killpg(vite.pid, signal.SIGTERM)
                vite.wait(10)
            except (ProcessLookupError, subprocess.TimeoutExpired):
                try:
                    os.killpg(vite.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
        srv.close()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--milo', required=True)
    ap.add_argument('--web', required=True)
    ap.add_argument('--out', required=True)
    ap.add_argument('--skip-frontend', action='store_true')
    ap.add_argument('--skip-real', action='store_true')
    a = ap.parse_args()
    result = {}
    result.update(stub_measurements(a.milo))
    if not a.skip_real:
        result.update(real_runtimes(a.milo))
        result.update(real_acp())
    if not a.skip_frontend:
        result.update(frontend(a.milo, a.web))
    with open(a.out, 'w') as f:
        json.dump(result, f, indent=2, ensure_ascii=False)
    print(json.dumps(result, indent=2, ensure_ascii=False))


if __name__ == '__main__':
    main()
