#!/usr/bin/env python3
"""校验评委输出：python3 validate.py <judge.json>（有 jsonschema 库时做完整校验，否则做关键字段与分数一致性检查）。"""
import json, os, statistics, sys
data = json.load(open(sys.argv[1]))
schema = json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), 'schema.json')))
try:
    import jsonschema
    jsonschema.validate(data, schema)
except ImportError:
    for k in schema['required']:
        assert k in data, f'缺少字段 {k}'
problems = []
for angle in ('decomposition', 'progress', 'delivery'):
    items = data[angle]['items']
    avg = statistics.mean(v['score'] for v in items.values())
    if abs(avg - data[angle]['score']) > 0.26:
        problems.append(f'{angle}.score={data[angle]["score"]} 与子项平均 {avg:.2f} 不一致')
expect = 0.3 * data['decomposition']['score'] + 0.3 * data['progress']['score'] + 0.4 * data['delivery']['score']
if abs(expect - data['overall']) > 0.06:
    problems.append(f'overall={data["overall"]} 应为 {expect:.2f}')
print('OK' if not problems else '\n'.join(problems))
sys.exit(1 if problems else 0)
