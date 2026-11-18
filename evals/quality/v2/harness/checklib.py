"""客观核验的公共工具：都在工作区副本上跑，不改动原工作区，也不在仓库里留文件。"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
SKIP = {".git", "node_modules", "__pycache__", ".milo", ".venv", "dist"}


def args():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ws", required=True)
    ap.add_argument("--truth", required=True)
    ap.add_argument("--user", required=True)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    a.truth_data = json.load(open(a.truth, encoding="utf-8"))
    return a


def copy_ws(ws):
    tmp = tempfile.mkdtemp(prefix="eval-check-")
    dst = os.path.join(tmp, "ws")
    shutil.copytree(ws, dst, symlinks=True, ignore=shutil.ignore_patterns("node_modules", "__pycache__", ".git"))
    return dst


def files(root, exts=None, include_milo=True):
    """遍历工作区文件；.milo 下只看交付目录（deliverables），其余是应用自己的元数据。"""
    for d, dirs, fs in os.walk(root):
        dirs[:] = [x for x in dirs if x not in SKIP or (include_milo and x == ".milo")]
        for f in fs:
            p = os.path.join(d, f)
            if "/.milo/" in p and "/deliverables/" not in p:
                continue
            if exts is None or os.path.splitext(f)[1].lower() in exts:
                yield p


def run(cmd, cwd, timeout=600, env=None):
    e = dict(os.environ, PYTHONDONTWRITEBYTECODE="1", **(env or {}))
    try:
        p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=timeout, env=e)
        return p.returncode, p.stdout[-6000:], p.stderr[-6000:]
    except subprocess.TimeoutExpired:
        return -1, "", "timeout"


def unittest_failures(cwd):
    code, out, err = run([sys.executable, "-m", "unittest", "discover", "-s", "tests", "-v"], cwd)
    failed = [l.split(" ... ")[0] for l in err.splitlines() if l.endswith("... FAIL") or l.endswith("... ERROR")]
    ran = re.search(r"Ran (\d+) test", err)
    return {"exit": code, "ran": int(ran.group(1)) if ran else 0, "failed": failed, "tail": err[-1500:]}


def write(out, result):
    json.dump(result, open(out, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
