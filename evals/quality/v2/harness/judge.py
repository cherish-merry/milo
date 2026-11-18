#!/usr/bin/env python3
"""给一个批次里跑完的运行打分：AI 评委只看用户经历到的材料（界面时间线、截图、用户日志、交付物、客观核验）。

  python3 evals/quality/v2/harness/judge.py --batch 20261118-1530 [--samples 1] [--rejudge]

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


def judge_once(run_dir, model):
    run = json.load(open(os.path.join(run_dir, "run.json"), encoding="utf-8"))
    case = load_case(run["case"])
    prompt = open(os.path.join(HERE, "prompts", "judge.md"), encoding="utf-8").read().format(
        dimensions=open(os.path.join(HERE, "dimensions.md"), encoding="utf-8").read(), run_dir=run_dir,
        case_full=case["md"], truth=read(os.path.join(run_dir, "truth.json"), limit=20000),
        check=read(os.path.join(run_dir, "check.json")), run=json.dumps(run, ensure_ascii=False, indent=1)[:8000],
        user_log=user_log(run_dir), timeline=timeline(run_dir), diff_stat=read(os.path.join(run_dir, "diff_stat.txt"), limit=8000))
    schema = json.load(open(os.path.join(HERE, "schema", "judge.json"), encoding="utf-8"))
    data, meta = llm.call(prompt, schema, cwd=run_dir, model=model, add_dirs=[run_dir], tools=("Read", "Glob", "Grep"), timeout=1800)
    data["_meta"] = {**meta, "model": model}
    return data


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
    out["cost_usd"] = round(sum((s["_meta"].get("cost_usd") or 0) for s in samples), 4)
    return out


def judge_run(run_dir, model, samples, rejudge):
    target = os.path.join(run_dir, "judge.json")
    if os.path.exists(target) and not rejudge:
        return "skip"
    got = []
    for i in range(1, samples + 1):
        path = os.path.join(run_dir, f"judge-{i}.json")
        if os.path.exists(path) and not rejudge:
            got.append(json.load(open(path, encoding="utf-8")))
            continue
        data = judge_once(run_dir, model)
        json.dump(data, open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
        got.append(data)
    json.dump(combine(got), open(target, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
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
    ap.add_argument("--model", default="opus")
    ap.add_argument("--samples", type=int, default=1)
    ap.add_argument("--jobs", type=int, default=3)
    ap.add_argument("--rejudge", action="store_true")
    a = ap.parse_args()
    batch_dir = a.batch if os.path.isabs(a.batch) else os.path.join(a.eval_home, "runs", a.batch)
    runs = list(runs_in(batch_dir))

    def go(d):
        try:
            print(f"{os.path.relpath(d, batch_dir)}：{judge_run(d, a.model, a.samples, a.rejudge)}", flush=True)
        except Exception as e:
            print(f"{os.path.relpath(d, batch_dir)}：评分失败 {e}", flush=True)

    with cf.ThreadPoolExecutor(max_workers=a.jobs) as pool:
        list(pool.map(go, runs))
    print(f"汇总：python3 {os.path.join(HERE, 'report.py')} --batch {os.path.basename(batch_dir)}")


if __name__ == "__main__":
    main()
