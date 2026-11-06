# Milo 技术设计

本文描述 Milo 的 **Task 文档驱动架构**。安装见 [README](../README.md)，界面、API 与测试说明见 [前端开发说明](../web/README.md)。

## 1. 职责与事实来源

| 层次 | 当前职责 | 主要代码 |
| --- | --- | --- |
| Task 界面 | 持续对话、成果计划确认、成果清单与详情、交付物、交付检查、设置 | `web/src/task/` |
| 本地服务 | 任务请求、逐成果调度、执行中插话排队、停止、权限答复、工作目录和模型设置 | `internal/server/tasks.go`、`task_execution.go`、`permissions.go`、`workspaces.go` |
| 任务 | 单轮调用、会话归属、文档观察、工具事件、git 变更观察、产出归档 | `internal/task/task_document_runtime.go`、`task_outcomes.go`、`task_outputs.go`、`task_changes.go` |
| 运行器 | 启动真实运行器、流式解码、会话续接、进程退出、模型设置 | `internal/runner/agent.go`、`codex_agent.go`、`claude_permission_transport.go` |
| 远程推理 | 远程运行时：Agent 在推理服务器上运行，文件和命令经执行器回到本机；调度服务分配推理服务器，按用户记用量并提供管理端 | `internal/remoteturn/`、`internal/executor/`、`internal/toolbridge/`、`internal/usage/`，见 [远程推理](remote-inference.md) |
| Flow 库 | Flow 定义、存储、修订、导入导出与规范化 | `internal/flow/spec.go`、`store.go`、`editor.go`、`template.go` |
| 自动化 | 定时规则、自动化定义与运行记录 | `internal/automation/automation.go`、`cron.go` |
| 提示词 | 内置任务契约与用户覆盖 | `internal/prompt/prompts.go`、`system_prompts/` |

Agent 负责理解目标、拆分成果、使用工具和技能完成工作，并维护任务文档；Milo 负责**何时执行哪个成果**（调度）以及**实际发生了什么**（工具事件、git 变更、归档文件）。任务文档是 Agent 维护的业务状态，持久事件与真实工具/文件/git 记录是运行事实，两者不应混为一谈。

## 2. 成果驱动的任务文档

每个任务有持久的 Task 记录、会话、事件与工作目录。默认独立工作目录中使用 `.milo/task.json`；选择共享工作目录时使用 `.milo/tasks/<task-id>/task.json`，同目录还包含 `reference-flow.json`、`tools.json` 和交付目录 `deliverables/`。不要读取、覆盖或发布其他任务目录。

Agent 直接读写完整有效 JSON，先读取再保存，保留其他成果、用户回答和稳定 ID。文档观察约每 100ms 一次，调用结束时再刷新一次。运行器和工作目录属于 Milo 管理配置，不由文档改写。

### 字段契约

| 字段 | 含义与限制 |
| --- | --- |
| `plan[]` | 成果节点：用户能看到、能拿到或能做决定的结果，不是 Agent 的工作步骤。稳定 `id`、`name`（结果状态，如“插件页可以浏览本机技能”）、`outcome`（用户得到什么）、`acceptance`（2–4 条用户可核对的标准）、`depends_on`、`workflow`（这批成果的交付目标）、`status` |
| `plan[].status` | `proposed` 待确认 → `pending` 待执行 → `in_progress` → `completed`；`blocked` 等待用户；`not_applicable` 不需要做 |
| `plan[].result` | `{delivered, needs_you, limits, details}`：一句话说明用户得到了什么、需要用户做什么、限制；技术细节放 `details`，界面默认折叠 |
| `checks[]` | 交付检查（质量门）：单测、评审、合并、部署、用户自测等。`status` 为 `pending/passed/failed/skipped`，`note` 写结论；`owner: user` 只由用户确认，`requires_approval` 执行前要用户授权 |
| `outputs[]` | 用户要拿走的东西：`file`（工作目录内路径）、`link`（http/https）、`preview`（本地可访问地址）；可带 `node_id` 和参考交付物 `deliverable` |
| `execute` | Agent 在对话轮写 `true`，请求 Milo 开始或继续逐成果执行；Milo 读取后清除 |
| `new_task` | `{goal}`：本任务已交付后又提出无关的新目标时，建议另开任务；界面给出“新建任务 / 留在本任务” |
| `auth_required` | `{provider: "lark", scopes?}`：飞书报未登录或缺权限时写入，界面据此给出飞书授权卡片；每轮开始时 Milo 清掉 |

旧文档的字符串结果、`{body, limitations}` 结果和 `reported/done/skipped` 等状态别名仍按新语义展示；`todos`、顶层 `result` 不再投影。

### 拆分原则

节点按用户能感知的功能、场景或交付物纵向拆分，不按代码层（接口/后端/前端）或研发阶段（需求评审/编码/单测/合并）拆，也不单列“回归验证”节点：验证写进每个成果的验收标准，研发阶段写进 `checks`；有参考 Flow 时例外，按第 4 节一个环节一个成果。判据是“用户收到这个节点的结果时，不看代码能否判断它完成了”。问答和小改动不建计划；三个及以上可分别验收的成果才建。契约原文见 `internal/prompt/system_prompts/task_contract.md`。

## 3. 计划先行与逐成果调度

1. **规划**：需要拆解的交付，Agent 在这一轮只做只读调查，把成果写成 `proposed` 并在回复里请用户确认，不开始实现。
2. **确认**：用户点“确认并开始”（`manage` 的 `approve_plan`），或在对话里确认（Agent 把 `proposed` 改为 `pending` 并写 `execute: true`）。
3. **调度**：Milo 选出下一个成果——优先继续 `in_progress`，否则取依赖已满足的第一个 `pending`——先把它标为 `in_progress`，再在同一会话里发起一轮“执行成果节点”请求（`task_step_node.md`），事件记为 `step`。每轮只做这一个成果，所以界面上的进度是真实的。
4. **结束条件**：成果 `completed/not_applicable` 后调度下一个；`blocked` 时整体停下等用户（用户回复解决后 Agent 改回 `pending` 并写 `execute: true` 即继续）；同一成果连续两轮没有状态变化、单个成果超过 4 轮或一次执行超过 64 轮时暂停并说明原因。
5. **交付检查**：成果全部完成后，Milo 调度一轮“执行交付检查”（`task_step_checks.md`），只针对 Agent 负责的 `pending` 检查；需要授权的检查保持 `pending` 并在回复里请用户授权。每次执行只跑一轮检查，检查把某个成果打回 `pending` 时继续调度那个成果。
6. **插话**：执行中用户发的消息先排队（`POST /messages` 返回 `queued: true`），当前轮结束、调度下一个成果之前作为对话轮处理；Agent 写 `execute: true` 才继续调度。停止或出错时，排队消息保留为用户消息，随下一条消息一起交给 Agent。

计划阶段（`plan_state`）由文档推导并在 API 投影：`proposed` 待确认、`ready` 已确认有待执行成果、`blocked` 等待用户、`checking` 成果完成但检查未完成、`done` 全部完成。界面状态条、对话里的确认卡片和“继续执行”按钮（`manage` 的 `resume`）都依据它。

## 4. 参考 Flow：环节 + 连线

Flow 只有一种格式：**节点**加**连线**（下文“环节”即节点）。每个节点有名称和一篇 Markdown 文档（存于 `objective`，新节点预填“目标 / 交付物 / 完成标准（可选）/ 注意事项（可选）”模板），以及执行方和执行前审批两个开关；节点的 `depends_on` 就是连线，表示推荐顺序。早期分字段存放的交付物（`deliverable_description`）、完成标准、参考资料在读取时按小节合成进文档（`withStepDocuments`），存档不改写，下次保存即为单文档。Flow 是这类任务推荐的拆解方式，不授予执行权限，自身也不调度。

- **挂到任务**：选择 Flow 时把当时的修订固定为参考快照（`reference-flow.json` 的 `nodes`），后续编辑 Flow 不自动重写任务参考。快照只带环节、连线、说明和依赖，不带画布坐标、策略和授权设置。
- **提计划**：有参考时一个环节对应一个成果，节点 `id` 与 `reference_node_id` 写环节 ID，`depends_on` 沿用连线，节点数跟环节数走；只有与需求明显无关的环节才能跳过，并需用户确认。环节不改写成 `checks`，`checks` 只放环节之外的补充检查。
- **规范化**：读取、导入和安装时统一经过 `FlowSpec.Normalized`：仍按分字段写入的环节说明（交付物、完成标准、参考资料）合成一篇文档，结构化依赖写进使用说明的“## 依赖”小节。FlowHub 包摘要按原始内容计算。
- **新建 / 编辑**：新建 Flow 从零个环节开始，编辑器编辑流程名称、流程目标、使用说明，以及每个节点的名称、文档、执行方、执行前审批和连线。选中节点或连线按 Delete 删除，⌘Z 撤销。每次保存生成新修订，旧修订可在历史中恢复。
- **环节关卡**：环节 `owner: "user"` 表示由用户完成，`requires_human_approval` 表示执行前需授权，两者都写入快照。调度器派发前（`GateReadyNodes`）把对应的待执行成果标为 `blocked` 并写入 `gate`（`user` / `approval`），然后暂停；用户在界面上处理（`manage` 的 `answer_gate`：`approve` / `reject` / `done`）后继续。授权记录在任务记录的 `node_approvals`，不在 Agent 可写的任务文档里。
- **一个环节多个成果**：几个成果可以共用同一个 `reference_node_id`（例如把“编码”按功能拆开）。调度时按参考连线兜底：上游环节（包括跨过被跳过的环节）还有没完成的成果时，下游成果不开始。
- **依赖是声明**：Flow 依赖只写在使用说明（`readme`）的“依赖”小节，不和技能强绑定，挂 Flow 时也不检查是否已安装。早期的结构化 `dependencies` 读取时转成这一小节（`withDependencyNotes`），结构化字段清空。Agent 在参考的 `readme` 里读到依赖，按需使用。
- **新版本提示**：任务快照返回 `flow_update`（固定版本落后于最新修订时）；界面提示后由用户选择“切换到新版本”（等同 `set_flow` 重新固定），只换参考，不改已有成果；不切换就继续按原版本执行。
- **沉淀为 Flow**（`manage` 的 `save_as_flow`）：任务的每个成果成为一个节点，节点文档按模板写“目标”（成果的 `outcome`）、“交付物”（该成果登记的产出）、“完成标准”（成果的 `acceptance`），连线取成果的 `depends_on`；交付检查也成为节点（接在末端成果之后，保留执行方和审批）；任务里实际调用过的技能写进使用说明的“依赖”小节（注明用于哪些节点，只是声明）。随后在编辑器中继续修改。
- **未覆盖的环节**：有计划时，任务投影返回 `uncovered_steps`（既没有成果、也没确认跳过的环节），计划确认卡上逐个列出，可以“确认跳过”（`manage` 的 `skip_step`，记在任务记录的 `skipped_steps`）或让 Agent 补上。写给 Agent 的参考里，已跳过的环节标 `skipped: true`，不再安排或询问。

## 5. 单轮调用、产出归档与代码变更

`TaskRuntime.Execute` 每轮调用一次运行器；一次 CLI 调用内部可以多次使用工具。新任务生成会话并发送首次契约（`task_contract.md`）与交付规则（`task_outputs.md`）；已有会话沿同一 runtime resume，续聊时附带当前计划阶段的提示。上下文交付游标记录已确认消息；契约版本变化时补发交付规则。正常返回通常为 `paused`；本轮有操作被拒时仍完整结束本轮再记为 `blocked`；异常为 `failed`；用户主动停止记为 `cancelled`，超时、服务退出等其他取消记为 `stopped` 并写明原因。续接的会话在运行器侧已不存在时清空会话，下一轮新建会话并补发上下文。**进程正常退出、paused、成果 completed 和业务验收完成是不同层次。**

**产出归档**在每轮结束时进行一次，避免把写到一半的文件记成版本：

- `file` 的 `path` 是工作目录内的相对路径（工作目录内的绝对路径和相对任务目录书写的 `deliverables/...` 也会被识别），不需要 Agent 计算 SHA-256；如果写了摘要但与文件不符则不归档。
- 同一个产出 `id` 的内容变化即新增一个版本（最多 10 个），界面展示最新版本和版本数。
- 不超过 2 MiB 的文件保存副本；更大的文件（最大 4 GiB）只登记路径与摘要，下载时重新读取并核对摘要，文件已被改写时返回 410 并提示重新登记。任务内保存副本的总量不超过 24 MiB，超出后的文件改为只登记路径。
- 无法归档的原因（找不到文件、路径不在工作目录、ID 重复、摘要不符、版本数已满）记录在任务上并显示在产出旁，不再静默丢弃。
- 归属只看 `node_id`，不按标题猜测；不隐式捕获写入 `deliverables/` 的 Write。

**代码变更**由 Milo 观察：每轮执行前后各记录一次工作目录所在 git 仓库的 HEAD 与未提交改动，只报告本轮新增的提交和文件变化（执行前已有的改动不计入，`.milo/` 排除），记为 `changes` 事件并归属到本轮调度的成果。界面在成果详情和对话中展示文件、行数、提交和分支。不是 git 仓库时不记录。

刷新/重连读取持久状态，不自动重发用户消息。进程和审批等待不是持久任务调度器，服务重启后不能承诺自动恢复执行；先检查状态，再点“继续执行”或在对话中续接。

## 6. Claude 工具审批与进程生命周期

Task 的 Claude 适配器使用 CLI 流式调用及 `auto` 权限模式，工具集与主机规则由适配层约束；不是绕过权限模式。真实 `can_use_tool` 请求通过双向 `control_request` / `control_response` 协议进入 Milo，UI 仅允许/拒绝该待处理请求，不能改写输入。并非所有工具必然弹窗：是否需要请求仍由 CLI 权限判断决定。

请求绑定 task、session、request 和 tool-use 标识，重复/不完整请求拒绝；不应用 `permission_suggestions`，不写永久授权规则。业务问题回答、Flow 参考和工具授权互不替代。

双向 stdin 在执行及等待审批期间保持开放。收到终态 `result` 时解码结果、撤销未返回的审批、**关闭 stdin**，再给予 5 秒进程退出宽限；只在终态后启用该退出计时，不用它截断正常审批等待。终态已完整收到时，宽限到点被结束或非零退出码都不改变本轮结果，不会把已完成的回合记为失败而重发。进程退出或停止后撤销等待，迟到审批不得落入下一次执行，也不因协议写失败重放用户回合。实现入口为 `claude_permission_transport.go`（Codex app-server 共用同一进程管道）。

## 7. Codex、模型设置与本机权限

Codex 普通调用通过 `exec` / `exec resume` 使用任务文档协议；Task 执行在存在权限处理器时改用 app-server 双向 JSON-RPC，将命令、文件变更和附加权限请求接入与 Claude 相同的一次性审批卡。界面只返回本次 `accept` / `decline`，不回 `acceptForSession` 或执行策略修订，不写永久规则或会话级放行。app-server 发来的其他请求都会应答：旧版审批明确拒绝，MCP 询问取消，`requestUserInput` 回空答案，未知方法回 -32601，避免本轮无限等待。临时 schema 与图片写在工作目录之外的私有临时目录。

模型配置由 `model_settings*.go` 及应用服务维护：

- 原生 `native` 模式继承后端子进程的 CLI 环境；模型留空时沿用 CLI 默认选择，不强制固定模型 ID。
- Claude 模型菜单通过 `GET /api/model-settings/claude-code/models` 读取本地 CLI 的初始化响应，不维护静态模型名单。接口在任务实际目录或已注册的草稿工作目录启动同一 CLI、沿用执行连接配置，仅发送 `initialize` 控制请求；禁用工具、hooks、MCP 和会话持久化，不发送用户消息或推理请求，10 秒超时。返回值只包含模型标识、显示名称、解析后模型及默认选择，不返回账号信息或凭据。
- 菜单直接使用 CLI 的模型名称，提交对应的 `value`；例如 CLI 返回 `default` 时按该标识选择默认模型，而不是擅自映射到某个版本。支持刷新；发现失败明确报错、保留当前选择，不回退到固定的三个别名。未选择工作目录的新任务在临时隔离目录探测，避免误读 Milo 工程配置。Codex 仍沿用“自动 + 已保存模型配置”，本次没有增加其运行时模型发现。
- 已有任务不提供新增模型 ID 输入框或模型配置入口；切换只更新当前任务，下一轮生效，不重建会话、不清除历史或成果，也不修改提供商、密钥或新任务默认值。
- 正在执行时需先停止或等待本轮结束后切换；`POST /api/tasks/{id}/manage` 的 `set_model` 操作通过执行租约防止并发覆盖（忙碌返回 409），必须提供字符串 `model`，空字符串表示“自动”。运行时与工作目录仍保持不变。
- 自定义 Claude 连接通过子进程 `ANTHROPIC_API_KEY` / `ANTHROPIC_BASE_URL` 注入；自定义 Codex 连接使用 `MILO_MODEL_API_KEY` 和 provider CLI 参数（Responses 协议）。不改写用户全局 CLI 配置。
- 设置按 runtime 保存于 `<data>/model-settings/`，敏感文件权限为 0600，API 返回隐藏密钥的视图；这不是加密钥匙串。保护本机账号、目录和备份。
- 已保存的密钥只沿用到原连接地址：修改 Base URL 的主机（scheme/host/port）而未重新填写密钥时保存会被拒绝，避免旧密钥被发往新地址。
- 后端继承启动时环境；修复 PATH/认证变量后应在合适环境重新启动后端，而不是把密钥发到任务聊天或提交到仓库。

服务仅监听 loopback，全部接口执行同一套本机同源校验：对端与 Host 必须是回环地址（防 DNS 重绑定），拒绝转发头，浏览器请求的 `Origin` / `Sec-Fetch-Site` 必须同源，localhost 其他端口的页面同样被拒；不发 CORS 头。工作目录相关写操作另需 `X-Milo-Workspace` 头。Vite `/api` 代理保留原 Host，因此保持同源；`VITE_API_URL` 跨源直连会被拒绝。界面响应带 `frame-ancestors 'self'`，防止被其他站点嵌入。来源检查不是认证，尚不提供公网多租户安全、OS 沙箱或完整会话令牌体系。同一数据目录只允许一个后端进程；`Ctrl+C` 退出前先取消全部进行中的回合（结束其进程组并记为已停止）。

## 8. 当前边界

交互式执行统一使用 Task 协议。Flow 只作为创建任务时固定的参考快照，不存在独立的 Flow 运行入口。

当前实现不承诺：并行执行多个成果、通用语义验收验证器、模型一定产出业务成果、每个 completed 成果一定有文件、服务崩溃后自动续跑，或 Claude/Codex 完全一致的能力。逐成果调度在同一个会话里串行进行。业务成果应由实际结果、文件、验证记录及人工验收判断。

验证命令与浏览器已知失败基线见 [App 文档](../web/README.md#开发与验证)。不要把单元测试通过或文件完整性检查表述为真实业务已上线。
