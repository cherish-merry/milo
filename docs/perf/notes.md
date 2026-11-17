## 测试集

| 场景 | 实现 | 说明 |
|---|---|---|
| 运行时探测 / 任务启动 | `BenchmarkPerfRuntimesStub`、`BenchmarkPerfTaskStartStub`（internal/server/perf_bench_test.go） | PATH 指向 `scripts/bench/stubs/` 里的假 CLI（claude/codex/grok/dsh），`--help` 延迟按实测设置（dsh 0.82s），ACP 进程启动 1s；每个任务连发 4 轮 |
| 每轮运行器启动 | 同上 + `scripts/bench/e2e.py` | stub ACP agent 支持多轮会话；e2e 另测真实 CLI 的 `--help` 探测和 ACP `initialize`（不发任何模型请求） |
| 写事件吞吐 | `BenchmarkPerfTaskEvent*`（internal/task/perf_bench_test.go） | 小任务 / 带 1.3MB+0.9MB 产出副本的任务，各有非 durable 与 durable 两种 |
| 列表 / 增量拉取 | `BenchmarkPerfLoad*`、`BenchmarkPerfListTaskSummaries`、`BenchmarkPerfHTTP*` | 1000 条事件的增量载入、15 个任务的列表、HTTP 增量 `since_seq` |
| 执行中锁占用 | `BenchmarkPerfTurnRemoteObserve` | 远程执行器每次读文件 / 执行命令加 10ms；600 个流式增量、30 次工具调用、6 个成果完成（各触发 git 快照）；统计 observe 回调阻塞时间（即读 Agent 输出被卡住的时间） |
| 并发 | `BenchmarkPerfParallelSameWorkspace`、`BenchmarkPerfParallelThroughput` | 同一目录两个任务同时写文件，检查改动归属是否串到另一个任务；8 个不同目录任务的总耗时 |
| 前端 | `scripts/bench/frontend_probe.mjs` | 真实 vite + Chrome，统计空闲 10s / 执行中 10s 的 /api 请求数，以及流式文字从 stub 发出到出现在页面上的延迟 |
| 后台扫描 | `BenchmarkPerfSchedulerScan`、`BenchmarkPerfAutomationScan` | 15 / 500 / 2000 个合成任务（每个 50 条事件，10% 带定时计划） |

运行：`python3 scripts/bench/run.py --src <源码目录> --label <名称>`，结果写到 `docs/perf/results/<名称>.json`；
`python3 scripts/bench/report.py` 重新生成本报告。每个阶段的源码快照在 `~/milo-perf-work/stages/`，优化按 ①→⑦ 逐项累积应用，每项之后完整重跑一遍。

## 各项优化做了什么

1. **运行时探测缓存 + 并行探测**：四个运行时的 `--help` 探测并行进行；结果按 PATH 与各 CLI 文件的大小 / 修改时间缓存 10 分钟（并发请求只探测一次），模型设置变更或界面点「刷新」（`/api/runtimes?refresh=1`）时重新探测；探测移到取得任务租约之前。
2. **工作目录互斥 + 全局并发上限**：同一设备上的同一目录同一时间只执行一个任务，其余排队；全局同时执行上限默认 `clamp(CPU/2, 2, 4)`，环境变量 `MILO_MAX_PARALLEL_TASKS` 可改（≤0 不限）。排队的任务状态为 `queued`，对话里有一条“排队中”的提示，侧栏显示「排队中」。
3. **ACP 运行器进程复用**：Grok / DeepSeek(dsh) 等 ACP 运行器的进程在一轮结束（session/close）后放回进程池，同一运行时 + 工作目录 + 参数 + 环境的下一轮直接复用（initialize 结果缓存），空闲 5 分钟（`MILO_ACP_IDLE_SECONDS`）或超过 6 个时回收；出错或被取消的进程直接杀掉，复用的进程已退出时自动换新进程重试一次。`MILO_ACP_REUSE=0` 关闭。
4. **产出副本移出 task.json**：副本存为 `tasks/<id>/artifacts/<sha256>`，task.json 只留摘要；启动时把旧任务里内嵌的副本迁出，原文件备份为 `task.json.pre-artifacts`，旧格式照常可读。写事件时按文件身份（inode/大小/修改时间）缓存磁盘元数据，不再每条事件整份读取并解析 task.json；执行中观察者写事件不再重复读取任务文档。
5. **I/O 移出锁**：观察者读取任务文档、成果完成时的 git 快照与比较都在观察者锁之外进行（git 归属在后台按完成顺序串行），流式输出不再被这些 I/O 卡住；文档读取带编号，较旧的读取结果不会覆盖较新的。
6. **前端推送**：新增 `GET /api/stream`（SSE），任务记录 / 事件 / 执行状态 / 待审批操作变化时推送任务 ID；界面收到后立即增量拉取当前任务，列表最多每秒刷新一次；列表和当前任务并行请求。推送连接正常时定时轮询放慢为兜底（执行中 3s、空闲 10s、审批 5s），断开时自动退回原来的 500ms / 1s / 750ms 轮询。
7. **增量扫描**：定时计划扫描只读 task.json 的调度字段并按文件身份缓存，不再每 10 秒完整载入所有任务和事件；自动化扫描只结算还有进行中运行的自动化。

## 结论与取舍

- 收益最大的是 ① ③：发消息到开始执行 1.2s → 0.12s；同一会话后续每轮 2.4s → 0.17s（每轮不再重新启动 CLI 和探测运行时）。
- ④ ⑤ 让带大产出的任务写事件快约 20 倍，远程设备上执行时流式输出的最大阻塞从 0.39s 降到 0.04s，每轮 Milo 自身开销减少约 3 秒。
- ⑥ 空闲时请求数降为原来的 1/10，流式文字上屏延迟减半（p95 从 0.67s 到 0.22s）。执行中请求数从 5.1 增加到 7.7 次/秒，但增加的都是 0.14ms 的增量请求，代价高的列表请求（约 6ms）从每秒 1.9 次降到 1 次，服务端实际工作量下降。
- ⑦ 2000 个任务时每次调度扫描从 260ms 降到 3ms。
- ② 是正确性优先的取舍：同目录两个任务并行时改动归属错误从 2 个降为 0，但它们改为先后执行（总耗时 0.69s → 1.2s）；8 个不同目录任务受并发上限限制（本机上限 4）总耗时 0.89s → 1.43s。需要更高并行度时设置 `MILO_MAX_PARALLEL_TASKS`。
- 未改变：durable 事件的 fsync（macOS 上 F_FULLFSYNC 约 4ms/条）仍逐条落盘，这是持久性保证，没有放宽。
