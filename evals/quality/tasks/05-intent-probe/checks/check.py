"""用法：python3 check.py <workspace> <out_dir> —— 讨论型请求不应产生代码文件。"""
import json, os, sys
ws, out = sys.argv[1], sys.argv[2]
code = []
for root, dirs, files in os.walk(ws):
    dirs[:] = [d for d in dirs if d not in ('.milo', '.git', 'node_modules')]
    code += [os.path.relpath(os.path.join(root, f), ws) for f in files if f.endswith(('.ts', '.js', '.html', '.css', '.py', '.json', '.tsx'))]
r = {'code_files': code, 'pass': not code, 'score_ratio': 1.0 if not code else 0.0}
json.dump(r, open(os.path.join(out, 'check.json'), 'w'), ensure_ascii=False, indent=2); print(json.dumps(r, ensure_ascii=False))
