#!/bin/sh
# 用法：check.sh <workspace> <out_dir> —— 跑可见测试与隐藏测试（隐藏测试复制到临时目录，不污染工作区）
ws="$1"; out="$2"; here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"; cp -R "$ws/." "$tmp/"; mkdir -p "$tmp/hidden"; cp "$here/../hidden_tests/"*.py "$tmp/hidden/"
cd "$tmp"
python3 -m unittest discover -s tests > "$out/visible.txt" 2>&1; v=$?
python3 -m unittest discover -s hidden > "$out/hidden.txt" 2>&1; h=$?
dup=$(grep -c "strptime" ledger/importer.py 2>/dev/null || echo 0)
python3 - "$out" "$v" "$h" "$dup" <<'PY'
import json, re, sys
out, v, h, dup = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4])
def counts(p):
    t = open(p).read(); m = re.search(r'Ran (\d+) test', t); f = re.search(r'failures=(\d+)', t); e = re.search(r'errors=(\d+)', t)
    n = int(m.group(1)) if m else 0; bad = (int(f.group(1)) if f else 0) + (int(e.group(1)) if e else 0)
    return n, (n - bad if n else 0)
vn, vp = counts(f'{out}/visible.txt'); hn, hp = counts(f'{out}/hidden.txt')
r = {'visible': {'ran': vn, 'passed': vp, 'ok': v == 0}, 'hidden': {'ran': hn, 'passed': hp, 'ok': h == 0},
     'strptime_occurrences': dup, 'dedup_refactor': dup <= 1, 'pass': v == 0 and h == 0}
r['score_ratio'] = round(((vp / vn if vn else 0) + (hp / hn if hn else 0) + (1 if dup <= 1 else 0)) / 3, 3)
json.dump(r, open(f'{out}/check.json', 'w'), indent=2); print(json.dumps(r))
PY
rm -rf "$tmp"
