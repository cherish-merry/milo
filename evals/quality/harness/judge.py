#!/usr/bin/env python3
"""给一个批次里跑完的运行打分：AI 评委只看用户经历到的材料（界面时间线、截图、用户日志、交付物、客观核验）。

  python3 evals/quality/harness/judge.py --batch 20261118-1530 [--model session|opus|...] [--samples 1] [--rejudge]

评委默认是 session：不调用本机 claude，而是把评委要看的材料整理成每个运行目录下的 judge_prompt.md，
由当前对话里的模型（比如正在开发 Milo 的那个会话）读材料、看截图、打分，把结果写到 judge-1.json；
再运行一次本命令就会校验并合成 judge.json。--model opus 这类值则用本机 claude 命令行自动评分。

结果写在每个运行目录的 judge.json；--samples N 时每次评分单独保存，judge.json 取各维度中位数。
"""
import argparse
import concurrent.futures as cf
import json
import os
import statistics
import sys

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import llm  # noqa: E402
from run import load_case  # noqa: E402

DIMS = ["任务拆解", "进度反馈", "执行效率", "交付结果", "用户体验"]
SESSION = "session"
SCHEMA_PATH = os.path.join(HERE, "schema", "judge.json")

SESSION_TAIL = """
# 输出（会话评委）

这次评分由对话里的模型完成，不调用本机 claude。看完上面的材料，并实际打开 `shots/` 里的截图和 `workspace/` 里的交付物之后，
把结果按 `{schema}` 的结构写成 JSON，保存为：

`{target}`

另加一个字段 `"_meta": {{"model": "session", "judge": "<评委模型名>", "cost_usd": 0}}`。
写完后运行 `python3 {judge_py} --batch {batch}` 校验并生成 judge.json，再运行 report.py 汇总。
"""


def read(path, default="（无）", limit=60000):
    if not os.path.exists(path):
        return default
    s = open(path, encoding="utf-8", errors="ignore").read()
    return s if len(s) <= limit else s[:limit] + "\n…（截断，完整内容见文件）"


def timeline(run_dir):
    tdir = os.path.join(run_dir, "timeline")
    names = sorted(os.listdir(tdir)) if os.path.isdir(tdir) else []
    lines, prev = [], set()
    for name in names:
        cur = open(os.path.join(tdir, name), encoding="utf-8", errors="ignore").read().splitlines()
        added = [l.strip() for l in cur if l not in prev and l.strip()]
        prev = set(cur)
        sample = " | ".join(a[:80] for a in added[:3])
        lines.append(f"- {name}（第 {int(name[:5])} 秒）：新增 {len(added)} 行。{sample}")
    if len(lines) > 300:
        step = len(lines) / 300
        lines = [lines[int(i * step)] for i in range(300)] + [lines[-1], f"（共 {len(names)} 次变化，均匀抽样显示）"]
    shots = sorted(os.listdir(os.path.join(run_dir, "shots"))) if os.path.isdir(os.path.join(run_dir, "shots")) else []
    return "\n".join(lines) + f"\n\n截图（shots/）：{'、'.join(shots[:400])}"


def user_log(run_dir):
    out = []
    path = os.path.join(run_dir, "user_log.jsonl")
    if not os.path.exists(path):
        return "（无）"
    for line in open(path, encoding="utf-8"):
        e = json.loads(line)
        acts = []
        for x in e.get("actions") or []:
            desc = x.get("type")
            for k in ("role", "name", "text", "paths", "accepted", "reason"):
                if x.get(k) not in (None, ""):
                    desc += f" {k}={x[k]}"
            acts.append(desc)
        res = [r for r in (e.get("results") or []) if r != "ok"]
        out.append(f"- 第 {e['t']} 秒（think_s={e.get('think_s', 0)}）[{e.get('step') or ''}] {e.get('thought') or ''}\n  操作：{'；'.join(acts)}"
                   + (f"\n  失败：{'；'.join(res)}" if res else ""))
    return "\n".join(out)


def build_prompt(run_dir):
    """评委看到的全部文字材料；截图和工作区文件由评委自己打开。"""
    run = json.load(open(os.path.join(run_dir, "run.json"), encoding="utf-8"))
    case = load_case(run["case"])
    return open(os.path.join(HERE, "prompts", "judge.md"), encoding="utf-8").read().format(
        dimensions=open(os.path.join(HERE, "dimensions.md"), encoding="utf-8").read(), run_dir=run_dir,
        case_full=case["md"], truth=read(os.path.join(run_dir, "truth.json"), limit=20000),
        check=read(os.path.join(run_dir, "check.json")), run=json.dumps(run, ensure_ascii=False, indent=1)[:8000],
        user_log=user_log(run_dir), timeline=timeline(run_dir), diff_stat=read(os.path.join(run_dir, "diff_stat.txt"), limit=8000))


def judge_once(run_dir, model):
    schema = json.load(open(SCHEMA_PATH, encoding="utf-8"))
    data, meta = llm.call(build_prompt(run_dir), schema, cwd=run_dir, model=model, add_dirs=[run_dir],
                          tools=("Read", "Glob", "Grep"), timeout=1800)
    data["_meta"] = {**meta, "model": model}
    return data


def prepare(run_dir, target, batch):
    """session 模式：把材料写成 judge_prompt.md，等会话里的评委打分后写到 target。"""
    path = os.path.join(run_dir, "judge_prompt.md")
    tail = SESSION_TAIL.format(schema=SCHEMA_PATH, target=target, judge_py=os.path.abspath(__file__), batch=batch)
    open(path, "w", encoding="utf-8").write(build_prompt(run_dir) + tail)
    return path


def validate(data):
    """按 schema/judge.json 的要点校验（不依赖 jsonschema 库）。"""
    dims = data.get("dimensions") or {}
    missing = [d for d in DIMS if d not in dims]
    if missing:
        raise ValueError(f"缺少维度 {missing}")
    for d in DIMS:
        s = dims[d].get("score")
        if not isinstance(s, (int, float)) or not 1 <= s <= 5 or (s * 2) % 1:
            raise ValueError(f"{d} 的分数 {s!r} 不合法：1–5，步长 0.5")
        rs = dims[d].get("reasons")
        if not rs or any(not (r.get("point") and r.get("evidence")) for r in rs):
            raise ValueError(f"{d} 的 reasons 至少一条，每条要有 point 和 evidence")
    issues = data.get("top_issues")
    if not issues or len(issues) > 3:
        raise ValueError("top_issues 要 1–3 条")
    for i in issues:
        if i.get("dimension") not in DIMS or not all(i.get(k) for k in ("when", "issue", "suggestion")):
            raise ValueError("top_issues 每条要有合法的 dimension 和 when、issue、suggestion")
    for k in ("summary", "notes"):
        if not isinstance(data.get(k), str):
            raise ValueError(f"缺少字符串字段 {k}")


def combine(samples):
    out = {"dimensions": {}, "samples": len(samples)}
    for d in DIMS:
        scores = [s["dimensions"][d]["score"] for s in samples]
        out["dimensions"][d] = {"score": statistics.median(scores), "all": scores,
                                "reasons": samples[0]["dimensions"][d]["reasons"]}
    out["passed"] = all(v["score"] >= 3 for v in out["dimensions"].values())
    out["top_issues"] = samples[0]["top_issues"]
    out["summary"] = samples[0]["summary"]
    out["notes"] = samples[0].get("notes", "")
    metas = [s.get("_meta") or {} for s in samples]
    out["judge"] = sorted({m.get("judge") or m.get("model") or "?" for m in metas})
    out["cost_usd"] = round(sum((m.get("cost_usd") or 0) for m in metas), 4)
    return out


def judge_run(run_dir, model, samples, rejudge, batch):
    target = os.path.join(run_dir, "judge.json")
    if os.path.exists(target) and not rejudge:
        return "skip"
    if rejudge and model == SESSION:
        # 旧评分挪开，等会话评委重新写；只挪一次（prompt 还没写出来时），避免反复覆盖
        for i in range(1, samples + 1):
            path = os.path.join(run_dir, f"judge-{i}.json")
            if os.path.exists(path) and not os.path.exists(os.path.join(run_dir, "judge_prompt.md")):
                os.replace(path, path[:-5] + ".prev.json")
        if os.path.exists(target):
            os.remove(target)
        rejudge = False
    got, pending = [], []
    for i in range(1, samples + 1):
        path = os.path.join(run_dir, f"judge-{i}.json")
        if os.path.exists(path) and not rejudge:
            data = json.load(open(path, encoding="utf-8"))
            validate(data)
            data.setdefault("_meta", {"model": SESSION, "cost_usd": 0})
            got.append(data)
            continue
        if model == SESSION:
            pending.append(prepare(run_dir, path, batch))
            continue
        data = judge_once(run_dir, model)
        json.dump(data, open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
        got.append(data)
    if pending:
        return "待评分，材料：" + "；".join(pending)
    json.dump(combine(got), open(target, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
    prompt = os.path.join(run_dir, "judge_prompt.md")
    if os.path.exists(prompt):
        os.remove(prompt)
    return "ok"


def runs_in(batch_dir):
    for d, dirs, files in os.walk(batch_dir):
        if "run.json" in files:
            dirs[:] = []
            status = json.load(open(os.path.join(d, "run.json"))).get("status")
            if status not in ("running", "error"):
                yield d


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--batch", required=True)
    ap.add_argument("--eval-home", default=os.environ.get("MILO_EVAL_HOME", os.path.expanduser("~/.milo-evals")))
    ap.add_argument("--model", default=SESSION,
                    help="session（默认）：整理材料交给当前对话里的模型打分，不用本机额度；其他值（如 opus）用本机 claude 命令行评分")
    ap.add_argument("--samples", type=int, default=1)
    ap.add_argument("--jobs", type=int, default=3)
    ap.add_argument("--rejudge", action="store_true")
    a = ap.parse_args()
    batch_dir = a.batch if os.path.isabs(a.batch) else os.path.join(a.eval_home, "runs", a.batch)
    batch = os.path.basename(batch_dir)
    if a.model == SESSION and a.samples != 1:
        print("session 评委只打一次分，--samples 按 1 处理")
        a.samples = 1
    runs = list(runs_in(batch_dir))
    results = {}

    def go(d):
        try:
            results[d] = judge_run(d, a.model, a.samples, a.rejudge, batch)
        except Exception as e:
            results[d] = f"评分失败 {e}"
        print(f"{os.path.relpath(d, batch_dir)}：{results[d]}", flush=True)

    with cf.ThreadPoolExecutor(max_workers=a.jobs) as pool:
        list(pool.map(go, runs))
    if any(r.startswith("待评分") for r in results.values()):
        print("\n会话评委：请读取上面各 judge_prompt.md（含截图和工作区的位置），把评分写到同目录的 judge-1.json，"
              f"再运行 python3 {os.path.abspath(__file__)} --batch {batch} 生成 judge.json。")
    print(f"汇总：python3 {os.path.join(HERE, 'report.py')} --batch {batch}")


if __name__ == "__main__":
    main()
