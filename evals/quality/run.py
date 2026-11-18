#!/usr/bin/env python3
"""跑评测任务：启动隔离的 milo（临时数据目录 + 空闲端口），逐个创建任务、自动确认计划/回答提问，
按 1 s 采样计划状态（plan_timeline.jsonl），结束后导出快照、事件、工作区，并跑任务自带的 auto_check。

  python3 evals/quality/run.py --milo ./milo --runtime codex [--model gpt-5.6-sol] [--tasks 01,02] [--out evals/quality/results/<stamp>]
  python3 evals/quality/run.py --milo ./milo --runtime grok --stub     # 只验证流水线：PATH 前置 scripts/bench/stubs，不调用模型

注意：真实运行会调用模型、消耗额度。不读写 ~/.milo；运行时 CLI 用其自身的登录状态（不在此脚本中登录或修改）。
"""
import argparse, json, os, shutil, socket, subprocess, sys, tempfile, time, urllib.error, urllib.request, datetime

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
STUBS = os.path.join(REPO, 'scripts', 'bench', 'stubs')
HEADERS = {'Sec-Fetch-Site': 'same-origin', 'X-Milo-Workspace': '1', 'Content-Type': 'application/json', 'Accept-Language': 'zh-CN'}
SKIP_DIRS = {'node_modules', '.git', 'dist', '.venv', '__pycache__'}


def now_iso():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def free_port():
    s = socket.socket(); s.bind(('127.0.0.1', 0)); p = s.getsockname()[1]; s.close(); return p


class Milo:
    def __init__(self, binary, stub, data):
        self.data, self.port = data, free_port()
        env = dict(os.environ)
        if stub:
            env['PATH'] = STUBS + os.pathsep + env['PATH']
        self.log = open(os.path.join(data, 'milo.log'), 'w')
        self.proc = subprocess.Popen([binary, 'serve', '-data', data, '-project', data, '-port', str(self.port)],
                                     env=env, stdout=self.log, stderr=subprocess.STDOUT, cwd=data)
        self.base = f'http://127.0.0.1:{self.port}'
        for _ in range(300):
            try:
                self.call('GET', '/api/tasks?view=summary'); return
            except Exception:
                time.sleep(0.1)
        raise RuntimeError('milo 未启动，见 ' + self.log.name)

    def call(self, method, path, body=None, timeout=120):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(self.base + path, data=data, method=method, headers=dict(HEADERS, Host=f'127.0.0.1:{self.port}'))
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            return json.loads(raw) if raw else None

    def close(self):
        self.proc.terminate()
        try:
            self.proc.wait(10)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        self.log.close()


def copy_fixtures(spec, task_dir, work):
    for src, dst in (spec.get('fixtures') or {}).items():
        s, d = os.path.join(task_dir, src), os.path.normpath(os.path.join(work, dst))
        if os.path.isdir(s):
            shutil.copytree(s, d, dirs_exist_ok=True)
        else:
            os.makedirs(os.path.dirname(d), exist_ok=True); shutil.copy2(s, d)
    # 让代码类任务有 git 基线，便于 Agent 与评委看 diff
    subprocess.run(['git', 'init', '-q'], cwd=work)
    subprocess.run(['git', 'add', '-A'], cwd=work)
    subprocess.run(['git', '-c', 'user.name=eval', '-c', 'user.email=eval@local', 'commit', '-qm', 'fixture', '--allow-empty'], cwd=work)


def plan_signature(task):
    return {
        'plan_state': task.get('plan_state'),
        'plan': [{'id': m.get('id'), 'name': m.get('name') or m.get('title'), 'status': m.get('status'),
                  'delivered': bool(((m.get('result') or {}).get('delivered') or '').strip())} for m in task.get('plan') or []],
        'outputs': len(task.get('outputs') or []),
        'checks': {c.get('id'): c.get('status') for c in task.get('checks') or []},
    }


def answer_for(spec, question):
    policy = spec.get('answers') or {}
    if policy.get('default') == 'skip':
        return {}, True
    answers = {}
    for item in question.get('questions') or []:
        opts = item.get('options') or []
        answers[item['id']] = [opts[0]['label']] if opts else [policy.get('free_text') or '按你的推荐来。']
    return answers, False


def permission_decision(pm, work):
    """评测里的授权策略：工作区内的常规构建/安装/测试命令放行一次，其余拒绝（都记入 meta.permissions）。"""
    text = ' '.join(str(pm.get(k) or '') for k in ('tool', 'summary', 'reason'))
    risky = any(x in text for x in ('rm -rf /', 'sudo', '~/.', '/Users/', '.ssh', 'credential', 'login', 'keychain'))
    outside = '/' in text and work not in text and any(seg in text for seg in ('/etc/', '/usr/', '/Library/'))
    benign = any(x in text for x in ('npm', 'npx', 'pnpm', 'yarn', 'pip', 'python', 'node', 'git ', 'vite', 'playwright', 'curl', 'mkdir', 'open ', 'http'))
    return 'allow_once' if benign and not risky and not outside else 'deny'


def run_task(milo, spec, task_dir, out, args):
    work = os.path.realpath(tempfile.mkdtemp(prefix=f'milo-eval-{spec["id"]}-'))
    copy_fixtures(spec, task_dir, work)
    ws = milo.call('POST', '/api/workspaces', {'path': work, 'name': spec['id']})
    body = {'goal': spec['prompt'], 'images': [], 'runtime': args.runtime, 'workspace_id': ws['id'], 'permission_mode': 'auto'}
    if args.model:
        body['model'] = args.model
    started = time.time()
    snap = milo.call('POST', '/api/tasks', body)
    tid = snap['task']['id']
    meta = {'task_id': tid, 'workspace': work, 'runtime': args.runtime, 'model': args.model, 'stub': args.stub,
            'started_at': now_iso(), 'approvals': [], 'answers': [], 'resumes': [], 'timeout': False, 'permissions': [], 'permissions_seen': []}
    timeline = open(os.path.join(out, 'plan_timeline.jsonl'), 'w')
    last_sig, idle_polls, deadline = None, 0, started + (args.timeout or spec.get('timeout_s', 1800))
    while True:
        try:
            snap = milo.call('GET', f'/api/tasks/{tid}')
        except Exception as e:
            meta.setdefault('errors', []).append(f'{now_iso()} poll: {e}'); time.sleep(2)
            if time.time() > deadline:
                meta['timeout'] = True; break
            continue
        task, active = snap['task'], snap.get('active')
        sig = plan_signature(task)
        if sig != last_sig:
            timeline.write(json.dumps(dict(time=now_iso(), active=active, **sig), ensure_ascii=False) + '\n'); timeline.flush()
            last_sig = sig
        try:
            perms = milo.call('GET', f'/api/tasks/{tid}/permissions') or []
        except Exception as e:
            perms = []; meta.setdefault('errors', []).append(f'{now_iso()} permissions: {e}')
        for pm in perms:
            if pm['id'] in meta['permissions_seen']:
                continue
            meta['permissions_seen'].append(pm['id'])
            decision = permission_decision(pm, work)
            try:
                milo.call('POST', f'/api/tasks/{tid}/permissions/{pm["id"]}/answer', {'decision': decision})
            except Exception as e:
                meta.setdefault('errors', []).append(f'{now_iso()} answer permission: {e}')
            meta['permissions'].append({'time': now_iso(), 'tool': pm.get('tool'), 'summary': pm.get('summary'), 'reason': pm.get('reason'), 'decision': decision})
        questions = milo.call('GET', f'/api/tasks/{tid}/questions') or []
        pending = [q for q in questions if not q.get('stale')]
        if pending:
            q = pending[0]
            answers, skipped = answer_for(spec, q)
            try:
                milo.call('POST', f'/api/tasks/{tid}/questions/{q["id"]}/answer', {'answers': answers, 'skipped': skipped})
            except urllib.error.HTTPError as e:
                meta.setdefault('errors', []).append(f'{now_iso()} answer question: {e.code} {e.read()[:300]!r}')
                milo.call('POST', f'/api/tasks/{tid}/questions/{q["id"]}/answer', {'answers': {}, 'skipped': True})
            meta['answers'].append({'time': now_iso(), 'question_id': q['id'], 'answers': answers, 'skipped': skipped})
            idle_polls = 0
        elif not active:
            state = task.get('plan_state')
            if state == 'proposed' and spec.get('approve_plan', True) and len(meta['approvals']) < 3:
                milo.call('POST', f'/api/tasks/{tid}/manage', {'action': 'approve_plan'})
                meta['approvals'].append(now_iso()); idle_polls = 0
            elif state == 'ready' and len(meta['resumes']) < args.max_resumes:
                # Agent 中途停下且仍有未完成成果：模拟用户点「继续」，次数计入指标
                milo.call('POST', f'/api/tasks/{tid}/manage', {'action': 'resume'})
                meta['resumes'].append(now_iso()); idle_polls = 0
            else:
                idle_polls += 1
                if idle_polls >= 3:
                    break
        else:
            idle_polls = 0
        if time.time() > deadline:
            meta['timeout'] = True
            try:
                milo.call('POST', f'/api/tasks/{tid}/stop', {})
                for _ in range(60):
                    if not milo.call('GET', f'/api/tasks/{tid}').get('active'):
                        break
                    time.sleep(1)
            except Exception as e:
                meta.setdefault('errors', []).append(f'{now_iso()} stop: {e}')
            break
        time.sleep(1)
    timeline.close()
    meta['finished_at'] = now_iso(); meta['wall_s'] = round(time.time() - started, 1)
    snap = milo.call('GET', f'/api/tasks/{tid}')
    json.dump(snap, open(os.path.join(out, 'snapshot.json'), 'w'), ensure_ascii=False, indent=2)
    tdir = os.path.join(milo.data, 'tasks', tid)
    for name in ('events.jsonl', 'task.json'):
        if os.path.exists(os.path.join(tdir, name)):
            shutil.copy2(os.path.join(tdir, name), os.path.join(out, name))
    shutil.copytree(work, os.path.join(out, 'workspace'), ignore=shutil.ignore_patterns(*SKIP_DIRS), dirs_exist_ok=True)
    diff = subprocess.run(['git', 'diff', 'HEAD', '--stat'], cwd=work, capture_output=True, text=True).stdout
    open(os.path.join(out, 'git_diff_stat.txt'), 'w').write(diff)
    subprocess.run(['git', 'add', '-A'], cwd=work)
    open(os.path.join(out, 'git_diff.patch'), 'w').write(subprocess.run(['git', 'diff', '--cached', 'HEAD'], cwd=work, capture_output=True, text=True).stdout)
    json.dump(meta, open(os.path.join(out, 'meta.json'), 'w'), ensure_ascii=False, indent=2)
    check = spec.get('auto_check')
    if check:
        path = os.path.join(task_dir, check)
        cmd = ['node', path] if path.endswith('.mjs') else ['sh', path] if path.endswith('.sh') else [sys.executable, path]
        env = dict(os.environ, MILO_WEB_DIR=os.path.join(REPO, 'web'))
        r = subprocess.run(cmd + [work, out], capture_output=True, text=True, env=env)
        open(os.path.join(out, 'check.log'), 'w').write(r.stdout + r.stderr)
    if not args.keep_workspace:
        shutil.rmtree(work, ignore_errors=True)
    return tid


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--milo', required=True, help='milo 可执行文件（go build -o milo ./cmd/milo）')
    ap.add_argument('--runtime', default='codex')
    ap.add_argument('--model')
    ap.add_argument('--tasks', help='逗号分隔的任务前缀，如 01,02；默认全部非 optional 任务')
    ap.add_argument('--include-optional', action='store_true')
    ap.add_argument('--out')
    ap.add_argument('--timeout', type=int, help='覆盖每个任务的 timeout_s')
    ap.add_argument('--max-resumes', type=int, default=2)
    ap.add_argument('--stub', action='store_true', help='使用 scripts/bench/stubs 假运行时，只验证流水线')
    ap.add_argument('--keep-workspace', action='store_true')
    args = ap.parse_args()
    stamp = datetime.datetime.now().strftime('%Y%m%d-%H%M%S')
    out_root = os.path.abspath(args.out or os.path.join(HERE, 'results', f'{stamp}-{args.runtime}{"-stub" if args.stub else ""}'))
    os.makedirs(out_root, exist_ok=True)
    wanted = args.tasks.split(',') if args.tasks else None
    specs = []
    for name in sorted(os.listdir(os.path.join(HERE, 'tasks'))):
        p = os.path.join(HERE, 'tasks', name, 'task.json')
        if not os.path.exists(p):
            continue
        spec = json.load(open(p))
        if wanted and not any(name.startswith(w) for w in wanted):
            continue
        if spec.get('optional') and not (args.include_optional or wanted):
            continue
        specs.append((name, spec))
    data = os.path.realpath(tempfile.mkdtemp(prefix='milo-eval-data-'))
    milo = Milo(os.path.abspath(args.milo), args.stub, data)
    print(f'milo on :{milo.port}, data {data}, out {out_root}', flush=True)
    try:
        for name, spec in specs:
            out = os.path.join(out_root, spec['id']); os.makedirs(out, exist_ok=True)
            print(f'== {spec["id"]} ...', flush=True)
            tid = run_task(milo, spec, os.path.join(HERE, 'tasks', name), out, args)
            subprocess.run([sys.executable, os.path.join(HERE, 'metrics.py'), '--run', out, '--out', os.path.join(out, 'metrics.json')], stdout=subprocess.DEVNULL)
            print(f'   done task {tid} → {out}', flush=True)
    finally:
        milo.close()
        shutil.copy2(os.path.join(data, 'milo.log'), os.path.join(out_root, 'milo.log'))
        shutil.rmtree(data, ignore_errors=True)
    print(out_root)


if __name__ == '__main__':
    main()
