"""调用评测用的模型（模拟用户和评委）。默认用本机 claude 命令行的无头模式，结构化输出。"""
import json
import os
import subprocess
import time


def call(prompt, schema, cwd, model="sonnet", add_dirs=(), tools=("Read", "Bash", "Glob", "Grep"), timeout=900):
    cmd = ["claude", "-p", "--output-format", "json", "--model", model, "--setting-sources", "",
           "--no-session-persistence", "--permission-mode", "bypassPermissions",
           "--allowedTools", ",".join(tools), "--json-schema", json.dumps(schema, ensure_ascii=False)]
    for d in add_dirs:
        cmd += ["--add-dir", d]
    started = time.time()
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1")
    env.pop("CLAUDECODE", None)
    p = subprocess.run(cmd, input=prompt, cwd=cwd, capture_output=True, text=True, timeout=timeout, env=env)
    elapsed = round(time.time() - started, 1)
    try:
        out = json.loads(p.stdout)
    except ValueError:
        raise RuntimeError(f"模型调用失败（exit {p.returncode}）：{(p.stderr or p.stdout)[-800:]}")
    data = out.get("structured_output")
    if data is None:
        try:
            data = json.loads(out.get("result") or "")
        except ValueError:
            raise RuntimeError(f"模型没有返回结构化结果：{str(out.get('result'))[-800:]}")
    return data, {"cost_usd": out.get("total_cost_usd"), "seconds": elapsed}
