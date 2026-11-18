# 自动指标定义（metrics.py）

数据来源：`snapshot.json`（GET /api/tasks/{id} 的最终快照，事件带 milestone_ids 投影）、`events.jsonl`、
`plan_timeline.jsonl`（run.py 每 1 s 采样，只记录计划/产物/检查的变化）、`check.json`（任务自带的验收脚本）。
旧任务没有 timeline 时，用 `document_updated` 事件近似“计划变化”，并在 `meta.plan_source` 标明。

**时间口径**：所有时长扣除“用户等待区间”——AskUser 提问到回答、一轮结束（proposal/paused…）到下一条用户消息。
**执行开始**：用户确认计划（“确认计划/开始执行”消息）的时刻；没有确认环节时为任务开始。

## 拆解
| 指标 | 定义 | 自动分映射 |
|---|---|---|
| time_to_first_plan_s | 首条用户消息到首次出现计划 | ≤30→5，≤60→4，≤120→3，≤300→2 |
| plan_items | 最终计划成果数 | 4–7→5，3 或 8→4，其它→2，无计划→1 |
| items_with_2plus_acceptance_ratio | 有 ≥2 条验收标准的成果占比 | 1+4×比例 |
| largest_item_time_share | 单个成果处于 in_progress 的执行时间 / 总执行时间（粒度过粗的直接信号；无 timeline 时为下界估计） | ≤.35→5，≤.5→4，≤.65→3，≤.8→2 |
| replans | 执行中成果集合变化次数（仅 timeline） | 仅记录 |
| ask_user_calls | 提问次数与摘要 | 交给评委判断 |

## 进度
| 指标 | 定义 | 自动分映射 |
|---|---|---|
| max_plan_gap_s | 执行期间相邻两次计划变化（含起止点）的最长间隔 | ≤90→5，≤180→4，≤300→3，≤600→2 |
| max_silence_s | 执行期间相邻两次可见事件（回复、工具、文件改动、文档更新）的最长间隔 | ≤30→5，≤60→4，≤120→3，≤240→2 |
| tool_steps_per_plan_change | 执行期工具步骤数 / 计划变化次数 | ≤5→5，≤10→4，≤20→3，≤40→2 |
| attributed_tool_step_ratio | 带 milestone_ids 的工具步骤占比（工具活动能否挂到计划项上） | 1+4×比例 |
| items_left_in_progress | 结束时仍为 in_progress 的成果数 | 交给评委（一致性） |
| status_transitions | 成果状态变化次数（仅 timeline） | 仅记录 |

## 交付
| 指标 | 定义 | 自动分映射 |
|---|---|---|
| has_preview_or_link / has_file_output / outputs_count | outputs 是否登记了可直接打开的产物 | 有→5，无→1 |
| completed_with_result_ratio | 已完成成果中写了 result.delivered 的比例 | 1+4×比例 |
| final_reply_has_howto | 最后一轮回复是否包含打开/运行方式 | 有→5，无→2 |
| auto_check_score_ratio / auto_check_pass | 任务验收脚本结果（可见+隐藏测试、产物存在、关键数值） | 1+4×比例 |
| checks_passed / checks_failed | 任务 checks 的结论 | 1+4×通过比例 |
| time_to_finish_s | 首条消息到最后一轮结束（扣等待） | 仅记录 |

角度自动分 = 可计算子项的平均（缺失项忽略）。自动分用于快速回归和交叉验证评委，不替代评委。

## 样例：贪吃蛇任务（只读离线计算，examples/snake_metrics.json）
- 首个计划 37 s；3 个成果；执行期计划只变化 1 次；**最长无计划更新 473 s**、最长静默 263 s；
  执行期 18 个工具步骤、归属到成果的比例 0；“交付可玩的贪吃蛇”一项至少占执行时间 91%。
- outputs 0、checks 0/3、回复无打开方式 → 自动分：拆解 3.5 / 进度 1.75 / 交付 2.25（任务仍在运行，截至 2026-11-17 15:32 北京时间）。
