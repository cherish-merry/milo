# Milo 评测集

从用户角度评一次完整的多轮协作：模拟用户按剧本使用 Milo 界面（看界面、打字、点按钮、试用交付物、驳回、改需求），AI 评委按五个维度打分。方案说明见 `SPEC.md`。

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

## 两种模式

| | 模拟用户 | 评委 | 适合 |
|---|---|---|---|
| 模式一：后台跑 | 本机 `claude` 命令行（`--sim-model sonnet`） | 本机 `claude` 命令行（`judge.py --model opus`） | 无人值守批量跑，消耗本机额度 |
| 模式二：调用者亲自做（默认） | 当前对话里的模型（`--sim-model session`） | 当前对话里的模型（`judge.py --model session`） | 由正在开发 Milo 的会话一边当用户一边评，不花本机额度 |

两种模式产物格式相同，`run.json` 的 `sim_model` 和 `judge.json` 的 `judge` 记录是谁做的；不同模式跑出来的批次不要直接比分。

## 用法

```bash
# 模式二（默认）
# 1. 后台启动运行器：自动构建带界面的 Milo（按源码指纹缓存），每个案例 × 运行时跑 N 次
python3 evals/quality/harness/run.py --cases C1 --runtimes codex --repeat 1 --batch c1-1119 &
# 2. 反复取下一次需要用户决定的界面（最多等 --wait 秒），按打印出的路径把决定写成 pending/decision.json，
#    直到打印“批次已结束”。决定的格式见 harness/schema/simuser.json，规则和剧本在 pending/decision.md（加 --full 可打印全文）
python3 evals/quality/harness/run.py --batch c1-1119 --next
# 3. 评分：第一次运行把评委材料写成每个运行目录下的 judge_prompt.md；读材料、看截图、打分并写到同目录的 judge-1.json；
#    再运行一次校验并合成 judge.json
python3 evals/quality/harness/judge.py --batch c1-1119
# 4. 汇总，可与基线批次对比
python3 evals/quality/harness/report.py --batch c1-1119 --baseline base-1118

# 模式一（后台跑）
python3 evals/quality/harness/run.py --cases C1,C2,C3,C4 --runtimes codex,claude-code --repeat 3 --jobs 2 --batch base-1118 --sim-model sonnet
python3 evals/quality/harness/judge.py --batch base-1118 --model opus --samples 3   # --samples 3 时取三次评分的中位数
python3 evals/quality/harness/report.py --batch base-1118

# 中断后续跑同一个批次（案例、运行时、重复次数、任务模式沿用 batch.json）
python3 evals/quality/harness/run.py --batch base-1118
```

`--mode` 选任务模式：`outcomes`（成果模式，默认）或 `chat`（基础对话），运行目录名会带上模式。`--runtimes` 可以写成 `运行时:模型`，例如 `codex:gpt-5.6,claude-code:opus`。

模式二的细节：运行器每次该由用户决定时（界面稳定 10 秒、持续变化满 120 秒或 600 秒无变化），把模拟用户看到的全部材料写到运行目录的 `pending/decision.md`，然后一边继续记录界面时间线和截图，一边等 `pending/decision.json` 出现；等待时间算作用户思考时间，不计入任务超时，但超过 1 小时没有决定就按出错结束。决定写错格式时会留下 `pending/error.txt`，`--next` 会把它打出来。评委这边，`judge.py` 把案例、真值、客观核验、用户日志、界面时间线整理成 `judge_prompt.md`，评委再自己打开 `shots/` 的截图和 `workspace/` 的交付物，按 `harness/schema/judge.json` 写出 `judge-1.json`（带 `_meta.judge` 记录评委模型名）；`judge.py` 第二次运行时校验格式、合成 `judge.json` 并删掉 `judge_prompt.md`。`--rejudge` 会把旧的 `judge-1.json` 挪成 `judge-1.prev.json` 再重新出材料。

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

## 跑完自动通知

在 Milo 的 Claude Code / Codex 任务里让 Agent 后台启动评测时，Agent 会按会话规则在任务文档里写 `watch` 请求，Milo 自动创建绑定该任务的定时检查，跑完后在同一个对话里汇报，汇报一次后自动停用。检查命令用：

```bash
python3 <仓库>/evals/quality/harness/watch.py --batch <批次名>
```

没完成时不输出（不调用模型），全部跑完并评完分时打印汇总。也可以在「自动化」页面手动建：定时（如 `*/5 * * * *`）、绑定任务、前置检查填上面的命令并加 `--mark`（手动建的不会自动停用，标记避免重复汇报），报告发出后停用即可。
