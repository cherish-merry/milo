#!/usr/bin/env python3
"""检查批次是否已经全部跑完、评完分，给 Milo 自动化的“运行前检查”用。

  python3 evals/quality/harness/watch.py --batch c1-outcomes

还没完成、或者已经报告过：不输出（自动化跳过本次，不调用模型）。
运行刚全部结束、还没评分：整理评委材料（judge.py 的 session 模式，不用本机额度），打印材料位置请 Agent 打分；只提醒一次。
评完分：打印汇总表（自动化把汇总交给 Agent 回复到对话里），同时记下已报告，之后不再重复。
退出码总是 0：Milo 自动化把非 0 退出码当作检查出错并发通知。
"""
import argparse
import json
import os
import subprocess
import sys

sys.dont_write_bytecode = True
HERE = os.path.dirname(os.path.abspath(__file__))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--batch", required=True)
    ap.add_argument("--mark", action="store_true", help="汇报后记下标记，之后不再输出（手动建的、不会自动停用的自动化用）")
    ap.add_argument("--eval-home", default=os.environ.get("MILO_EVAL_HOME", os.path.expanduser("~/.milo-evals")))
    a = ap.parse_args()
    batch = a.batch if os.path.isabs(a.batch) else os.path.join(a.eval_home, "runs", a.batch)
    marker = os.path.join(batch, ".reported")
    if not os.path.isdir(batch) or (a.mark and os.path.exists(marker)):
        return 0
    runs = []
    for d, dirs, files in os.walk(batch):
        if "run.json" in files:
            dirs[:] = []
            runs.append((d, json.load(open(os.path.join(d, "run.json"))).get("status"), "judge.json" in files))
    if not runs or any(s == "running" for _, s, _ in runs):
        return 0
    pending = [d for d, s, judged in runs if s not in ("error", "stopped") and not judged]
    if pending:
        marker_pending = os.path.join(batch, ".reported-pending")
        if os.path.exists(marker_pending):
            return 0  # 已经请评委打分了，等 judge.json
        subprocess.run([sys.executable, "-B", os.path.join(HERE, "judge.py"), "--batch", batch, "--eval-home", a.eval_home],
                       capture_output=True)
        prompts = [os.path.join(d, "judge_prompt.md") for d in pending]
        print(f"评测批次 {os.path.basename(batch)} 的运行已全部结束，等你打分（会话评委，不用本机额度）。"
              "请逐个读取下面的材料，按里面“输出”一节的要求写 judge-1.json，然后运行 judge.py 生成 judge.json：")
        print("\n".join(f"- {p}" for p in prompts))
        open(marker_pending, "w").close()
        return 0
    subprocess.run([sys.executable, "-B", os.path.join(HERE, "report.py"), "--batch", batch, "--eval-home", a.eval_home],
                   capture_output=True)
    report = os.path.join(batch, "report.md")
    print(f"评测批次 {os.path.basename(batch)} 已完成，报告：{report}\n")
    print(open(report, encoding="utf-8").read() if os.path.exists(report) else "（没有生成报告）")
    if a.mark:
        open(marker, "w").close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
