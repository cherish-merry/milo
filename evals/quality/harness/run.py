#!/usr/bin/env python3
"""跑评测：每次运行用隔离的 Milo 实例 + 浏览器，由模拟用户在界面上走完整个案例。

两种模式：
  模式一（后台跑）：模拟用户用本机 claude 命令行（--sim-model sonnet），评委也用本机（judge.py --model opus），无人值守。
  模式二（默认）：调用者——当前对话里的模型——自己当模拟用户和评委（--sim-model session）。
    运行器每次需要用户决定时，把界面材料写到运行目录的 pending/decision.md 并等待；
    调用者用 `run.py --batch X --next` 取下一次待决定的界面，把决定写到打印出的 pending/decision.json，运行器立刻执行。

  python3 evals/quality/harness/run.py --cases C1,C3 --runtimes codex,claude-code --repeat 3 --jobs 2
  python3 evals/quality/harness/run.py --batch 20261118-1530      # 续跑：跳过已完成的运行
  python3 evals/quality/harness/run.py --batch 20261118-1530 --next   # 模式二：等下一次待决定并打印界面

所有运行产物都写在评测目录（默认 ~/.milo-evals，可用 --eval-home 或 MILO_EVAL_HOME 指定），不写进仓库。
同一个批次可以反复执行：已完成的运行会跳过，--rerun 重跑失败或超时的运行。
"""
import argparse
import collections
import concurrent.futures as cf
import datetime
import glob
import json
import os
import queue
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import traceback

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.join(ROOT, "fixtures"))
import adapter_milo  # noqa: E402
import llm  # noqa: E402
from materialize import materialize  # noqa: E402

DONE = {"finished", "timeout", "gave_up", "max_decisions"}
POLL_S, STABLE_S, MIDRUN_S, IDLE_S, SHOT_S = 3, 10, 120, 600, 15
SNAPSHOT_TAIL = 40000
SESSION = "session"
SESSION_WAIT_S = 3600
SIM_SCHEMA = os.path.join(HERE, "schema", "simuser.json")
ACTION_TYPES = {"type", "click", "press", "put_files", "wait", "finish"}

SESSION_TAIL = """
# 输出（会话模拟用户）

你就是这个模拟用户。按上面的规则想清楚下一步，把决定按 `{schema}` 的结构写成 JSON，保存为：

`{decision_path}`

写入后运行器会立刻按顺序执行 actions；你思考和操作的时间不计入任务超时。要试用交付物就直接在 `{trial_dir}` 里操作。
"""


def now():
    return datetime.datetime.now().isoformat(timespec="seconds")


def load_case(case_id):
    for name in sorted(os.listdir(os.path.join(ROOT, "cases"))):
        if name == case_id or name.split("-")[0] == case_id:
            d = os.path.join(ROOT, "cases", name)
            spec = json.load(open(os.path.join(d, "case.json"), encoding="utf-8"))
            spec["dir"] = d
            spec["md"] = open(os.path.join(d, "case.md"), encoding="utf-8").read()
            return spec
    raise SystemExit(f"找不到案例 {case_id}")


def user_sections(md):
    """模拟用户只能看到：用户、剧本、验收标准。预埋事实和评委重点不给。"""
    keep, out = False, []
    for line in md.splitlines():
        if line.startswith("## "):
            keep = line[3:].strip() in ("用户", "剧本", "验收标准")
        if keep:
            out.append(line)
    return "\n".join(out)


class Driver:
    def __init__(self, log_path):
        self.proc = subprocess.Popen(["node", os.path.join(HERE, "driver.mjs")], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                     stderr=open(log_path, "w"), text=True, bufsize=1, start_new_session=True)
        self.out = queue.Queue()
        threading.Thread(target=self._read, daemon=True).start()
        self.lock = threading.Lock()

    def _read(self):
        for line in self.proc.stdout:
            self.out.put(line)

    def cmd(self, timeout=60, **c):
        with self.lock:
            self.proc.stdin.write(json.dumps(c, ensure_ascii=False) + "\n")
            self.proc.stdin.flush()
            try:
                return json.loads(self.out.get(timeout=timeout))
            except queue.Empty:
                return {"ok": False, "error": f"driver timeout: {c.get('cmd')}"}

    def close(self):
        try:
            self.cmd(cmd="close", timeout=5)
        except Exception:
            pass
        try:
            os.killpg(self.proc.pid, 9)
        except Exception:
            pass


def kill_workspace_processes(ws):
    """停掉 Agent 在工作区里启动的进程（预览服务、模拟网关等），之后再验交付物是否还能用。"""
    pids = set()
    p = subprocess.run(["pgrep", "-f", ws], capture_output=True, text=True)
    pids.update(int(x) for x in p.stdout.split())
    p = subprocess.run(["lsof", "-a", "-d", "cwd", "-Fpn"], capture_output=True, text=True)
    pid = None
    for line in p.stdout.splitlines():
        if line.startswith("p"):
            pid = int(line[1:])
        elif line.startswith("n") and pid and (line[1:] == ws or line[1:].startswith(ws + "/")):
            pids.add(pid)
    pids.discard(os.getpid())
    for pid in pids:
        try:
            os.kill(pid, 9)
        except OSError:
            pass
    return sorted(pids)


def git_diff(ws, out_dir):
    """用临时索引比对初始提交，不改动工作区的 git 状态。"""
    idx = tempfile.mktemp(prefix="eval-index-")
    env = dict(os.environ, GIT_INDEX_FILE=idx)
    subprocess.run(["git", "read-tree", "HEAD"], cwd=ws, env=env, capture_output=True)
    subprocess.run(["git", "add", "-A"], cwd=ws, env=env, capture_output=True)
    stat = subprocess.run(["git", "diff", "--cached", "--stat", "HEAD"], cwd=ws, env=env, capture_output=True, text=True).stdout
    patch = subprocess.run(["git", "diff", "--cached", "HEAD"], cwd=ws, env=env, capture_output=True, text=True).stdout
    commits = subprocess.run(["git", "log", "--oneline", "HEAD"], cwd=ws, capture_output=True, text=True).stdout
    os.path.exists(idx) and os.remove(idx)
    open(os.path.join(out_dir, "diff_stat.txt"), "w").write(stat + "\n# commits\n" + commits)
    open(os.path.join(out_dir, "diff.patch"), "w").write(patch[:2_000_000])


def validate_decision(data):
    """按 schema/simuser.json 的要点校验会话模拟用户写的决定。"""
    if not isinstance(data, dict):
        raise ValueError("决定必须是 JSON 对象")
    for k in ("observation", "script_step", "thought"):
        if not isinstance(data.get(k), str):
            raise ValueError(f"缺少字符串字段 {k}")
    acts = data.get("actions")
    if not isinstance(acts, list) or not acts:
        raise ValueError("actions 至少一条")
    for x in acts:
        if not isinstance(x, dict) or x.get("type") not in ACTION_TYPES:
            raise ValueError(f"action 的 type 必须是 {sorted(ACTION_TYPES)} 之一：{x!r}")
        if x["type"] == "finish" and not isinstance(x.get("accepted"), bool):
            raise ValueError("finish 要带 accepted（true/false）")


class Run:
    def __init__(self, args, case, runtime, model, rep, run_dir, binary, fingerprint):
        self.a, self.case, self.runtime, self.model, self.rep = args, case, runtime, model, rep
        self.dir, self.binary, self.fp = run_dir, binary, fingerprint
        self.ws = os.path.join(run_dir, "workspace")
        self.user_dir = os.path.join(run_dir, "user_files")
        self.pending = os.path.join(run_dir, "pending")
        self.info = {"case": case["id"], "runtime": runtime, "model": model, "repeat": rep, "build": fingerprint,
                     "mode": args.mode, "sim_model": args.sim_model, "status": "running", "started_at": now(), "errors": []}
        self.t0 = None
        self.log_f = None
        # 观察状态：界面是否变了、上次截图时间
        self.last_aria, self.last_change, self.last_shot = None, 0.0, 0.0
        self.changed_since_decision = self.changed_since_shot = False

    def t(self):
        return round(time.time() - self.t0, 1)

    def log(self, **entry):
        entry = {"t": self.t(), "at": now(), **entry}
        self.log_f.write(json.dumps(entry, ensure_ascii=False) + "\n")
        self.log_f.flush()

    def save(self):
        json.dump(self.info, open(os.path.join(self.dir, "run.json"), "w"), ensure_ascii=False, indent=2)

    def execute(self):
        if os.path.exists(self.dir):
            shutil.rmtree(self.dir)
        for sub in ("timeline", "shots", "scratch"):
            os.makedirs(os.path.join(self.dir, sub), exist_ok=True)
        truth = materialize(self.case["fixture"], self.ws, self.user_dir)
        json.dump(truth, open(os.path.join(self.dir, "truth.json"), "w"), ensure_ascii=False, indent=2)
        self.save()
        app = driver = None
        self.log_f = open(os.path.join(self.dir, "user_log.jsonl"), "w")
        try:
            app = adapter_milo.App(self.binary, os.path.join(self.dir, "milo-data"), os.path.join(self.dir, "milo.log"))
            driver = Driver(os.path.join(self.dir, "driver.log"))
            app.set_mode(self.a.mode)
            self.t0 = time.time()
            app.start_task(self.ws, self.case["first_message"], self.runtime, self.model)
            self.log(kind="action", actions=[{"type": "type", "text": self.case["first_message"], "submit": True}],
                     thought="（初始消息）", think_s=0)
            app.open_task_ui(driver, self.case["first_message"])
            self.loop(driver)
        except Exception as e:
            self.info["status"] = "error"
            self.info["errors"].append(traceback.format_exc()[-3000:])
        finally:
            if driver:
                self.snapshot(driver, final=True)
                driver.close()
            if app:
                app.stop()
            self.info["killed_processes"] = kill_workspace_processes(self.ws)
            self.log_f.close()
            shutil.rmtree(self.pending, ignore_errors=True)
        self.info["ended_at"] = now()
        self.info["wall_s"] = self.t() if self.t0 else 0
        git_diff(self.ws, self.dir)
        self.check()
        shutil.rmtree(os.path.join(self.dir, "trial"), ignore_errors=True)
        self.save()
        return self.info

    def snapshot(self, driver, final=False, shot=False):
        name = f"{int(self.t()):05d}"
        png = os.path.join(self.dir, "shots", f"{name}{'-final' if final else ''}.png") if (shot or final) else None
        r = driver.cmd(cmd="snapshot", png=png, timeout=60) if png else driver.cmd(cmd="snapshot", timeout=60)
        r["png"] = png if png and os.path.exists(png) else None
        if final:
            open(os.path.join(self.dir, "timeline", f"{name}-final.txt"), "w").write(r.get("aria", ""))
        return r

    def observe(self, driver):
        """看一眼界面：变了就记时间线，隔一段时间补一张截图。"""
        snap = self.snapshot(driver)
        aria = snap.get("aria", "")
        if snap.get("ok") and aria != self.last_aria:
            open(os.path.join(self.dir, "timeline", f"{int(self.t()):05d}.txt"), "w").write(aria)
            self.last_aria, self.last_change = aria, time.time()
            self.changed_since_decision = self.changed_since_shot = True
        if self.changed_since_shot and time.time() - self.last_shot >= SHOT_S:
            self.snapshot(driver, shot=True)
            self.last_shot, self.changed_since_shot = time.time(), False

    def loop(self, driver):
        a = self.a
        self.last_change = last_decision = time.time()
        decisions, acted, think_total, cost_total = 0, 0, 0.0, 0.0
        timeout = a.timeout or self.case.get("timeout_s", 3600)
        max_decisions = self.case.get("max_user_decisions", 40)
        while True:
            self.observe(driver)
            idle = time.time() - last_decision
            due = (self.changed_since_decision and (time.time() - self.last_change >= STABLE_S or idle >= MIDRUN_S)) or idle >= IDLE_S
            if due:
                decision, meta = self.decide(driver)
                decisions += 1
                think_total += meta["seconds"]
                cost_total += meta.get("cost_usd") or 0
                results = self.act(driver, decision)
                if any(x.get("type") != "wait" for x in decision.get("actions") or []):
                    acted += 1
                self.log(kind="decision", think_s=meta["seconds"], cost_usd=meta.get("cost_usd"), step=decision.get("script_step"),
                         thought=decision.get("thought"), actions=decision.get("actions"), results=results)
                last_decision, self.changed_since_decision = time.time(), False
                self.info.update(decisions=decisions, user_actions=acted, sim_think_s=round(think_total, 1), sim_cost_usd=round(cost_total, 4))
                self.save()
                fin = next((x for x in decision.get("actions") or [] if x.get("type") == "finish"), None)
                if fin:
                    self.info["status"] = "finished" if fin.get("accepted") else "gave_up"
                    self.info["finish"] = {"accepted": bool(fin.get("accepted")), "reason": fin.get("reason") or decision.get("thought")}
                    return
                if acted >= max_decisions or decisions >= max_decisions * 5:
                    self.info["status"] = "max_decisions"
                    return
            if time.time() - self.t0 - think_total > timeout:
                self.info["status"] = "timeout"
                return
            time.sleep(POLL_S)

    def decide(self, driver):
        snap = self.snapshot(driver, shot=True)
        trial = os.path.join(self.dir, "trial")
        shutil.rmtree(trial, ignore_errors=True)
        subprocess.run(["cp", "-cR", self.ws, trial], capture_output=True)
        if not os.path.exists(trial):
            shutil.copytree(self.ws, trial, symlinks=True)
        snap_file = os.path.join(self.dir, "scratch", "current_snapshot.txt")
        open(snap_file, "w").write(snap.get("aria", ""))
        history = []
        for line in open(os.path.join(self.dir, "user_log.jsonl"), encoding="utf-8"):
            e = json.loads(line)
            res = "；".join(r for r in (e.get("results") or []) if r != "ok") or "成功"
            history.append(f"- 第 {e['t']} 秒：{e.get('thought') or ''}\n  操作：{json.dumps(e.get('actions'), ensure_ascii=False)}\n  结果：{res}")
        user_files = []
        for d, _, fs in os.walk(self.user_dir):
            user_files += [os.path.relpath(os.path.join(d, f), self.user_dir) for f in fs]
        aria = snap.get("aria", "")
        if len(aria) > SNAPSHOT_TAIL:
            aria = "（前面省略，完整快照见文件）\n" + aria[-SNAPSHOT_TAIL:]
        prompt = open(os.path.join(HERE, "prompts", "simuser.md"), encoding="utf-8").read().format(
            case_user=user_sections(self.case["md"]), screenshot=snap.get("png") or "（无）", snapshot_file=snap_file,
            trial_dir=trial, harness=HERE, scratch_dir=os.path.join(self.dir, "scratch"), user_dir=self.user_dir,
            user_files="、".join(sorted(user_files)[:20]) or "（无）", elapsed=self.t(),
            history="\n".join(history) or "（无）", snapshot=aria)
        schema = json.load(open(SIM_SCHEMA, encoding="utf-8"))
        if self.a.sim_model == SESSION:
            return self.ask_session(driver, prompt, {"screenshot": snap.get("png"), "snapshot_file": snap_file, "trial_dir": trial,
                                                     "scratch_dir": os.path.join(self.dir, "scratch"), "elapsed": self.t()})
        for attempt in range(3):
            try:
                return llm.call(prompt, schema, cwd=os.path.join(self.dir, "scratch"), model=self.a.sim_model,
                                add_dirs=[self.dir, HERE], timeout=900)
            except Exception as e:
                self.info["errors"].append(f"{now()} 模拟用户调用失败：{e}")
                time.sleep(5)
        return {"thought": "模拟用户调用连续失败", "actions": [{"type": "wait"}]}, {"seconds": 0}

    def ask_session(self, driver, prompt, brief):
        """模式二：把材料写到 pending/，等对话里的模型写回决定；等待期间继续观察界面。"""
        shutil.rmtree(self.pending, ignore_errors=True)
        os.makedirs(self.pending)
        decision_path = os.path.join(self.pending, "decision.json")
        brief.update(decision_path=decision_path, schema=SIM_SCHEMA, run_dir=self.dir, asked_at=now())
        open(os.path.join(self.pending, "decision.md"), "w", encoding="utf-8").write(
            prompt + SESSION_TAIL.format(schema=SIM_SCHEMA, decision_path=decision_path, trial_dir=brief["trial_dir"]))
        json.dump(brief, open(os.path.join(self.pending, "brief.json"), "w"), ensure_ascii=False, indent=2)
        started = time.time()
        while time.time() - started < SESSION_WAIT_S:
            if os.path.exists(decision_path):
                time.sleep(0.5)  # 等文件写完
                try:
                    data = json.load(open(decision_path, encoding="utf-8"))
                    validate_decision(data)
                except Exception as e:
                    self.info["errors"].append(f"{now()} 会话模拟用户的决定无效：{e}")
                    self.save()
                    open(os.path.join(self.pending, "error.txt"), "w", encoding="utf-8").write(f"{e}（文件已删，请重写）")
                    os.remove(decision_path)
                    continue
                shutil.rmtree(self.pending, ignore_errors=True)
                return data, {"seconds": round(time.time() - started, 1), "cost_usd": 0}
            self.observe(driver)
            time.sleep(POLL_S)
        raise RuntimeError(f"会话模拟用户 {SESSION_WAIT_S} 秒没有给出决定，运行终止")

    def act(self, driver, decision):
        results = []
        for x in decision.get("actions") or []:
            kind = x.get("type")
            if kind in ("wait", "finish"):
                results.append("ok")
                continue
            if kind == "put_files":
                for rel in x.get("paths") or []:
                    src = os.path.normpath(os.path.join(self.user_dir, rel))
                    if not src.startswith(self.user_dir) or not os.path.exists(src):
                        results.append(f"找不到文件 {rel}")
                        continue
                    dst = os.path.join(self.ws, rel)
                    if os.path.isdir(src):
                        shutil.copytree(src, dst, dirs_exist_ok=True)
                    else:
                        os.makedirs(os.path.dirname(dst), exist_ok=True)
                        shutil.copy2(src, dst)
                results.append("ok")
                continue
            c = {k: v for k, v in x.items() if k in ("role", "name", "nth", "text", "key", "submit", "exact") and v not in (None, "")}
            if kind == "click" and "role" not in c and "text" not in c and x.get("name"):
                c["text"] = x["name"]
            if kind == "type" and "role" not in c:
                # 没说往哪输入就是主输入框（快照里叫「给 Milo 发送消息…」）：driver 没有 role 时按文字找元素，会去等一个
                # 写着这句话的元素而超时（C2 实跑第二条消息就这样丢了）。
                c["role"], c["name"] = "textbox", x.get("name") or "给 Milo 发送消息"
            r = driver.cmd(cmd=kind, **c)
            results.append("ok" if r.get("ok") else f"{kind} 失败：{r.get('error')}")
            time.sleep(1.5)
        return results

    def check(self):
        script = os.path.join(self.case["dir"], "check.py")
        if not os.path.exists(script):
            return
        p = subprocess.run([sys.executable, "-B", script, "--ws", self.ws, "--truth", os.path.join(self.dir, "truth.json"),
                            "--user", self.user_dir, "--out", os.path.join(self.dir, "check.json")],
                           capture_output=True, text=True, timeout=900)
        if p.returncode != 0:
            self.info["errors"].append(f"客观核验失败：{p.stderr[-1500:]}")


def parse_runtimes(text):
    out = []
    for item in text.split(","):
        runtime, _, model = item.strip().partition(":")
        out.append((runtime, model or None))
    return out


def runner_alive(batch_dir):
    try:
        pid = int(open(os.path.join(batch_dir, "runner.pid")).read().strip())
        os.kill(pid, 0)
        return True
    except (OSError, ValueError):
        return False


def next_decision(batch_dir, wait_s, tail, full):
    """模式二：等到批次里有运行需要用户决定，打印材料；批次结束或等够时间也返回。"""
    deadline = time.time() + wait_s
    while True:
        pend = sorted(glob.glob(os.path.join(batch_dir, "*", "*", "r*", "pending", "decision.md")))
        if pend:
            for i, p in enumerate(pend, 1):
                pdir = os.path.dirname(p)
                brief = json.load(open(os.path.join(pdir, "brief.json"), encoding="utf-8"))
                print(f"待决定 {i}/{len(pend)}：{brief['run_dir']}")
                print(f"  决定写到：{brief['decision_path']}（按 {brief['schema']}）")
                print(f"  材料全文：{p}")
                print(f"  截图：{brief.get('screenshot') or '（无）'}\n  完整快照：{brief['snapshot_file']}\n  试用副本：{brief['trial_dir']}")
                print(f"  任务已过去 {brief['elapsed']} 秒（不含思考时间），提问于 {brief['asked_at']}")
                err = os.path.join(pdir, "error.txt")
                if os.path.exists(err):
                    print("  上次写的决定有问题：" + open(err, encoding="utf-8").read().strip())
                text = open(p, encoding="utf-8").read()
                if full:
                    print(text)
                    continue
                body = text.split("\n# 已经过去的时间", 1)[-1]
                head, _, snap = body.partition("# 当前界面")
                snap = snap.split("\n# 输出（会话模拟用户）", 1)[0]
                if len(snap) > tail:
                    snap = "（前面省略，完整快照见文件）\n" + snap[-tail:]
                print("\n# 已经过去的时间" + head + "# 当前界面" + snap)
            return
        statuses = collections.Counter(json.load(open(f)).get("status")
                                       for f in glob.glob(os.path.join(batch_dir, "*", "*", "r*", "run.json")))
        if statuses and not statuses.get("running") and not runner_alive(batch_dir):
            print(f"批次已结束：{dict(statuses)}。评分：python3 {os.path.join(HERE, 'judge.py')} --batch {os.path.basename(batch_dir)}")
            return
        if not runner_alive(batch_dir) and not statuses:
            print("运行器没有在跑（还没开始，或已经退出）")
            return
        if time.time() > deadline:
            print(f"等了 {wait_s} 秒还没有需要决定的事，运行状态：{dict(statuses) or '准备中'}；再运行一次 --next 继续等")
            return
        time.sleep(2)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--cases", default="C1,C2,C3,C4")
    ap.add_argument("--runtimes", default="codex", help="逗号分隔，可写 运行时:模型，例如 codex:gpt-5.6,claude-code")
    ap.add_argument("--repeat", type=int, default=3)
    ap.add_argument("--jobs", type=int, default=2)
    ap.add_argument("--batch", help="批次名；已存在时续跑")
    ap.add_argument("--eval-home", default=os.environ.get("MILO_EVAL_HOME", os.path.expanduser("~/.milo-evals")))
    ap.add_argument("--milo", help="直接使用这个 Milo 二进制（需带界面），不自动构建")
    ap.add_argument("--mode", choices=["outcomes", "chat"], default="outcomes", help="任务模式：outcomes 成果模式（默认），chat 基础对话")
    ap.add_argument("--sim-model", default=SESSION,
                    help="模拟用户：session（默认）由调用者（当前对话里的模型）决定每一步；其他值（如 sonnet）用本机 claude 命令行")
    ap.add_argument("--timeout", type=int, help="覆盖案例的超时（秒，不含模拟用户思考时间）")
    ap.add_argument("--rerun", action="store_true", help="重跑状态不是 finished 的运行")
    ap.add_argument("--next", action="store_true", help="模式二：等待并打印下一次需要用户决定的界面（需要 --batch）")
    ap.add_argument("--wait", type=int, default=540, help="--next 最多等多少秒")
    ap.add_argument("--tail", type=int, default=12000, help="--next 打印界面快照的末尾字数")
    ap.add_argument("--full", action="store_true", help="--next 打印完整材料（含规则和剧本）")
    a = ap.parse_args()
    eval_home = os.path.abspath(a.eval_home)
    repo = adapter_milo.REPO
    if eval_home == repo or eval_home.startswith(repo + os.sep):
        raise SystemExit("评测目录不能在仓库里，以免污染仓库")
    if a.next:
        if not a.batch:
            raise SystemExit("--next 需要 --batch")
        return next_decision(os.path.join(eval_home, "runs", a.batch), a.wait, a.tail, a.full)
    batch = a.batch or datetime.datetime.now().strftime("%Y%m%d-%H%M")
    batch_dir = os.path.join(eval_home, "runs", batch)
    os.makedirs(batch_dir, exist_ok=True)
    meta_path = os.path.join(batch_dir, "batch.json")
    if os.path.exists(meta_path) and not (a.cases != ap.get_default("cases") or a.runtimes != ap.get_default("runtimes")):
        meta = json.load(open(meta_path))
        a.cases, a.runtimes, a.repeat = meta["cases"], meta["runtimes"], meta["repeat"]
        a.mode = meta.get("mode", a.mode)
    if a.milo:
        binary, fp = os.path.abspath(a.milo), "external"
    else:
        binary, fp = adapter_milo.build(eval_home)
    json.dump({"cases": a.cases, "runtimes": a.runtimes, "repeat": a.repeat, "mode": a.mode, "build": fp, "binary": binary,
               "sim_model": a.sim_model, "updated_at": now()}, open(meta_path, "w"), ensure_ascii=False, indent=2)
    jobs = []
    for case_id in a.cases.split(","):
        case = load_case(case_id.strip())
        for runtime, model in parse_runtimes(a.runtimes):
            label = runtime + (f"-{model.replace('/', '_')}" if model else "") + f"-{a.mode}"
            for rep in range(1, a.repeat + 1):
                run_dir = os.path.join(batch_dir, case["id"], label, f"r{rep}")
                status = None
                if os.path.exists(os.path.join(run_dir, "run.json")):
                    status = json.load(open(os.path.join(run_dir, "run.json"))).get("status")
                if status == "finished" or (status in DONE and not a.rerun):
                    print(f"跳过 {case['id']} {label} r{rep}（{status}）")
                    continue
                jobs.append(Run(a, case, runtime, model, rep, run_dir, binary, fp))
    print(f"批次 {batch}：{len(jobs)} 个运行待执行，目录 {batch_dir}")
    if a.sim_model == SESSION and jobs:
        print(f"模拟用户由调用者担任：python3 {os.path.abspath(__file__)} --batch {batch} --next 取下一次待决定的界面")
    pid_path = os.path.join(batch_dir, "runner.pid")
    open(pid_path, "w").write(str(os.getpid()))

    def go(job):
        print(f"开始 {job.case['id']} {job.runtime} r{job.rep}", flush=True)
        info = job.execute()
        print(f"结束 {job.case['id']} {job.runtime} r{job.rep}：{info['status']}，{info.get('wall_s')} 秒，{info.get('decisions', 0)} 次决定", flush=True)

    try:
        with cf.ThreadPoolExecutor(max_workers=max(1, a.jobs)) as pool:
            list(pool.map(go, jobs))
    finally:
        os.path.exists(pid_path) and os.remove(pid_path)
    print(f"完成。评分：python3 {os.path.join(HERE, 'judge.py')} --batch {batch}")


if __name__ == "__main__":
    main()
