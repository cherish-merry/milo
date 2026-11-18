# Milo 评测 v2

从用户角度评一次完整的多轮协作：模拟用户按剧本使用 Milo 界面（看界面、打字、点按钮、试用交付物、驳回、改需求），AI 评委按五个维度打分。方案说明见 `../SPEC-v2.md`。

## 设计约束

- **不依赖 Milo 的内部格式**：模拟用户只通过浏览器操作界面；记录的只有界面快照（可访问性树）、截图、用户日志和工作区。和 Milo 相关的代码只有 `harness/adapter_milo.py`（构建、启动、开第一个任务、在界面上打开任务），Milo 改版时只需改这一处。
- **不污染仓库**：构建在仓库外的副本里进行；所有运行产物写在评测目录（默认 `~/.milo-evals`，可用 `--eval-home` 或环境变量 `MILO_EVAL_HOME` 指定，不允许设在仓库内）。脚本不生成 `__pycache__`。
- **可重复执行**：夹具固定种子，每次生成的内容相同；批次可以续跑（跳过已完成的运行），`--rerun` 重跑没有正常结束的运行；评分和汇总也都可以重复执行。

## 目录

```
cases/<案例>/case.md     场景、剧本、验收标准（给模拟用户）+ 预埋事实、评委重点（只给评委）
cases/<案例>/case.json   初始消息、夹具、超时
cases/<案例>/check.py    客观核验（在工作区副本上运行）
fixtures/                夹具：shop 项目（C3/C4）、销售数据生成器（C2）、线上日志生成器（C3）
harness/                 运行器、浏览器驱动、模拟用户/评委提示词、评分与汇总
```

## 用法

```bash
# 1. 运行：自动构建带界面的 Milo（按源码指纹缓存），每个案例 × 运行时跑 N 次
python3 evals/quality/v2/harness/run.py --cases C1,C2,C3,C4 --runtimes codex,claude-code --repeat 3 --jobs 2 --batch base-1118

# 中断后续跑同一个批次（参数沿用 batch.json）
python3 evals/quality/v2/harness/run.py --batch base-1118

# 2. 评分：每个运行目录生成 judge.json（--samples 3 时取三次评分的中位数）
python3 evals/quality/v2/harness/judge.py --batch base-1118

# 3. 汇总，可与基线批次对比
python3 evals/quality/v2/harness/report.py --batch new-1125 --baseline base-1118
```

`--runtimes` 可以写成 `运行时:模型`，例如 `codex:gpt-5.6,claude-code:opus`。模拟用户默认用 `sonnet`（`--sim-model`），评委默认用 `opus`（`judge.py --model`），都通过本机 `claude` 命令行调用。

## 一次运行的产物（`~/.milo-evals/runs/<批次>/<案例>/<运行时>/r<N>/`）

| 文件 | 内容 |
|---|---|
| `run.json` | 状态（finished / gave_up / timeout / max_decisions / error）、用时、模拟用户决定次数和思考时间、费用 |
| `user_log.jsonl` | 模拟用户每次的观察、所处剧本步骤、想法、界面操作及结果 |
| `timeline/` | 每次界面变化时的可访问性快照，文件名是第几秒 |
| `shots/` | 截图：界面有变化时每 15 秒一张，每次用户决定前一张，结束时一张 |
| `workspace/` | 工作区最终状态；`diff_stat.txt`、`diff.patch` 是相对初始状态的改动 |
| `truth.json`、`check.json` | 真值和客观核验结果 |
| `judge.json` | 评分：五个维度的分数和证据、最主要的 3 个问题、是否合格 |
| `milo-data/`、`milo.log` | 被测 Milo 的数据目录和日志，只用于排查评测本身的问题，评委不看 |

## 判定规则

- 模拟用户在界面停止变化 10 秒后，或界面持续变化每满 120 秒，或 600 秒没有任何变化时做一次决定；可以选择等待。
- 结束条件：模拟用户验收通过或放弃、超过案例超时（不计模拟用户思考时间）、决定次数达到上限。
- 结束后先停掉 Milo 和 Agent 在工作区里启动的所有进程，再做客观核验，以检验交付物不依赖临时进程。
- 合格：五个维度都 ≥3 分。
