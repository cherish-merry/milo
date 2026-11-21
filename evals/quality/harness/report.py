#!/usr/bin/env python3
"""汇总一个批次的评分：每个案例 × 运行时的合格率、各维度中位数、常见问题；可和另一个批次对比。

  python3 evals/quality/harness/report.py --batch 20261118-1530 [--baseline 20261110-0900]

报告写在批次目录的 report.md / report.json。
"""
import argparse
import json
import os
import statistics
import sys

sys.dont_write_bytecode = True
DIMS = ["任务拆解", "进度反馈", "执行效率", "交付结果", "用户体验"]


def collect(batch_dir):
    groups = {}
    for d, dirs, files in os.walk(batch_dir):
        if "run.json" not in files:
            continue
        dirs[:] = []
        run = json.load(open(os.path.join(d, "run.json"), encoding="utf-8"))
        judge = json.load(open(os.path.join(d, "judge.json"), encoding="utf-8")) if "judge.json" in files else None
        key = (run["case"], os.path.basename(os.path.dirname(d)))
        groups.setdefault(key, []).append({"dir": d, "run": run, "judge": judge})
    return groups


def summarize(items):
    judged = [x for x in items if x["judge"]]
    med = lambda xs: round(statistics.median(xs), 2) if xs else None
    out = {"runs": len(items), "judged": len(judged),
           "status": {s: sum(1 for x in items if x["run"].get("status") == s) for s in {x["run"].get("status") for x in items}},
           "pass_rate": round(sum(1 for x in judged if x["judge"]["passed"]) / len(judged), 2) if judged else None,
           "dims": {d: med([x["judge"]["dimensions"][d]["score"] for x in judged]) for d in DIMS},
           "wall_s": med([x["run"].get("wall_s") or 0 for x in items]),
           "sim_think_s": med([x["run"].get("sim_think_s") or 0 for x in items]),
           "decisions": med([x["run"].get("decisions") or 0 for x in items]),
           "judge": sorted({j for x in judged for j in (x["judge"].get("judge") or ["?"])}),
           "issues": [f"[{i['dimension']}] {i['issue']}" for x in judged for i in x["judge"]["top_issues"]]}
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--batch", required=True)
    ap.add_argument("--baseline")
    ap.add_argument("--eval-home", default=os.environ.get("MILO_EVAL_HOME", os.path.expanduser("~/.milo-evals")))
    a = ap.parse_args()
    path = lambda b: b if os.path.isabs(b) else os.path.join(a.eval_home, "runs", b)
    batch_dir = path(a.batch)
    cur = {k: summarize(v) for k, v in collect(batch_dir).items()}
    base = {k: summarize(v) for k, v in collect(path(a.baseline)).items()} if a.baseline else {}
    lines = [f"# 评测报告：{os.path.basename(batch_dir)}", ""]
    if a.baseline:
        lines += [f"对比基线：{a.baseline}（括号里是变化）", ""]
    lines += ["| 案例 | 运行时 | 运行/已评 | 合格率 | " + " | ".join(DIMS) + " | 用时中位数 s | 用户决定次数 |",
              "|---|---|---|---|" + "---|" * len(DIMS) + "---|---|"]
    for (case, rt), s in sorted(cur.items()):
        b = base.get((case, rt))
        fmt = lambda v, bv: "–" if v is None else (f"{v}" if bv is None else f"{v}（{v - bv:+.2f}）")
        cells = [fmt(s["dims"][d], b["dims"][d] if b else None) for d in DIMS]
        lines.append(f"| {case} | {rt} | {s['runs']}/{s['judged']} | {fmt(s['pass_rate'], b['pass_rate'] if b else None)} | "
                     + " | ".join(cells) + f" | {s['wall_s']} | {s['decisions']} |")
    lines += ["", "## 各组问题", ""]
    for (case, rt), s in sorted(cur.items()):
        lines.append(f"### {case} · {rt}")
        lines.append(f"状态：{s['status']}" + (f"；评委：{'、'.join(s['judge'])}" if s["judge"] else ""))
        lines += [f"- {i}" for i in s["issues"]] or ["- （未评分）"]
        lines.append("")
    open(os.path.join(batch_dir, "report.md"), "w", encoding="utf-8").write("\n".join(lines))
    json.dump({f"{k[0]}|{k[1]}": v for k, v in cur.items()}, open(os.path.join(batch_dir, "report.json"), "w", encoding="utf-8"),
              ensure_ascii=False, indent=2)
    print("\n".join(lines[: 6 + len(cur)]))
    print(f"\n完整报告：{os.path.join(batch_dir, 'report.md')}")


if __name__ == "__main__":
    main()
