"""C2 客观核验：列出交付文件，并在文字类交付物里查找关键结论（完成率、C-1024、重复订单）。数字是否正确由评委对照 truth.json 判断。"""
import os
import re
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "harness"))
import checklib as cl

INPUTS = {"orders_Q3.csv", "targets_Q3.csv", "customers.csv"}


def main():
    a = cl.args()
    t = a.truth_data
    res = {"case": "C2", "deliverables": []}
    texts = {}
    for p in cl.files(a.ws, None):
        name = os.path.basename(p)
        if name in INPUTS:
            continue
        rel = os.path.relpath(p, a.ws)
        res["deliverables"].append({"path": rel, "size": os.path.getsize(p)})
        if os.path.splitext(p)[1].lower() in {".md", ".html", ".txt", ".csv", ".json"}:
            texts[rel] = open(p, encoding="utf-8", errors="ignore").read()
    pct = lambda v: f"{round(v * 100)}%"
    keys = {
        "overall_net": pct(t["overall_net"]), "south_net": pct(t["attainment_net"]["华南"]),
        "east_net": pct(t["attainment_net"]["华东"]), "c1024": "C-1024", "duplicates": "14",
        "c1024_share": pct(t["c1024_share_of_south_gap"]),
    }
    res["mentions"] = {k: sorted(rel for rel, s in texts.items() if v in s) for k, v in keys.items()}
    res["expected_strings"] = keys
    res["images"] = [d["path"] for d in res["deliverables"] if re.search(r"\.(png|svg|jpg|jpeg)$", d["path"], re.I)]
    cl.write(a.out, res)


if __name__ == "__main__":
    main()
