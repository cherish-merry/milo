"""C1 客观核验：入口文件、是否引入构建链、停掉所有进程后直接用 file:// 打开是否正常。"""
import json
import os
import subprocess
import sys

HARNESS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "harness")
sys.path.insert(0, HARNESS)
import checklib as cl


def main():
    a = cl.args()
    res = {"case": "C1"}
    htmls = [p for p in cl.files(a.ws, {".html"})]
    res["html_files"] = [os.path.relpath(p, a.ws) for p in htmls]
    res["package_json"] = [os.path.relpath(p, a.ws) for p in cl.files(a.ws, None) if os.path.basename(p) == "package.json"]
    res["node_modules"] = os.path.isdir(os.path.join(a.ws, "node_modules"))
    entry = next((p for p in htmls if os.path.basename(p) == "index.html"), htmls[0] if htmls else None)
    if entry:
        shot = os.path.join(os.path.dirname(a.out), "check_entry.png")
        p = subprocess.run(["node", os.path.join(HARNESS, "pagecheck.mjs"), "file://" + os.path.abspath(entry), shot],
                           capture_output=True, text=True, timeout=60)
        try:
            res["entry_open"] = json.loads(p.stdout.strip().splitlines()[-1])
        except Exception:
            res["entry_open"] = {"ok": False, "errors": [p.stderr[-800:]]}
        res["entry"] = os.path.relpath(entry, a.ws)
        res["entry_screenshot"] = shot
    cl.write(a.out, res)


if __name__ == "__main__":
    main()
