# 首次启动引导：先接上一个可用的运行时

日期：2026-11-20。承接同日的易用性讨论：运行时不内置（Claude Code 的许可不允许重分发，内置也解决不了登录和版本漂移），改为首次启动时检测本机运行时和推理服务，引导用户把其中一个接通。原型图在 `docs/onboarding/`，样式沿用 `outcomes-redesign/v3.css`，补充在 `onboarding/onboard.css`；`node docs/onboarding/render.mjs` 重新生成。

## 1. 一句话

首次打开 Milo，新任务页的欢迎语下面多一张卡：列出能接的运行时和各自的状态，每行一个按钮（登录 / 安装 / 连接）。安装和登录都在行里完成，Milo 在后台跑官方命令、用系统浏览器开登录页、完成后自动刷新。任一运行时就绪，引导结束，回到普通的新任务页，之后不再出现。不是弹窗、不是分步向导、不讲功能。

## 2. 原则

| 原则 | 意思 | 不做什么 |
|---|---|---|
| 只保证一件事 | 引导的唯一目标是至少一个可用的运行时；现有功能只在引导结束后的新任务页用一行灰字带过 | 不做功能导览，引导卡里不讲成果模式、Flow、自动化、连接器 |
| 不困住用户 | 卡片嵌在新任务页；侧栏、设置、插件照常能走；输入框可见、能打草稿，只是发送不可用并说明原因 | 不做全屏遮罩；不加“跳过”，跳过等于没完成，卡片一直在 |
| 动作在行里完成 | 安装、登录、连接都不离开卡片；Milo 后台跑命令，拿到登录链接交给系统浏览器，完成自动翻状态 | 不让用户去终端；失败时把命令给他，他能自己来 |
| 不内置、只调官方 | 安装是运行官方安装器或下载官方发布包；登录是 CLI 自己的登录，凭据由 CLI 自己保存 | 不分发 Claude Code 二进制；不读、不存用户的 CLI 凭据 |

## 3. 运行时的状态

每个运行时一个状态，由后端探测得出，扩展现有的 `/api/runtimes`（`internal/task/runtime_selection.go`）。探测只读、不登录、不调模型。

| 状态 | 怎么判定 | 行里显示 | 按钮 |
|---|---|---|---|
| `not_installed` | PATH 里找不到（现有） | 空心点 · 未检测到安装 | 安装（Claude Code、Codex）；怎么装（Grok、DeepSeek，只给官方命令和链接） |
| `incompatible` | 装了但 `--help` 缺能力（现有 `missing_capabilities` / `probe_failed`） | 琥珀 · 版本太旧，缺少 Milo 需要的能力 | 更新（走同一个安装器） |
| `login_required` | 能力够，登录探测失败 | 琥珀 · 已安装 · 未登录 | 登录 |
| `ready` | 能力够，登录探测通过或未知 | 绿 · 已就绪 · 已登录为 xxx | 无，显示 ✓ |
| `installing` / `logging_in` | Milo 发起的动作进行中 | 靛蓝脉冲 · 正在安装… / 正在登录… | 取消 |
| `failed` | 动作失败 | 琥珀 · 没装成 / 登录没有完成 | 重试；面板里看日志、我自己装 |

推理服务一行，状态来自现有的 `/api/inference`：

| 状态 | 判定 | 显示 | 按钮 |
|---|---|---|---|
| `not_configured` | 没有地址，也没有内置地址 | 空心 · 有团队的服务地址就填进来 | 连接 |
| `default_url` | 打包时内置了地址（`builtinServerURL`），还没登录 | 空心 · 团队共用的模型，本机不用装任何东西 · 还没登录 | 登录 |
| `configured` | 有令牌或 Google 账号，目录接口 200 | 绿 · 已登录 | ✓ |
| `expired` | 目录接口 401 | 琥珀 · 登录已过期 | 重新登录 |

登录探测的命令：

| 运行时 | 命令 | 判定 |
|---|---|---|
| Claude Code | `claude auth status` | 退出码 0 为已登录，输出里的邮箱用于显示；老版本没有这个子命令时记 `unknown`，按 `ready` 处理，第一次跑任务再报 |
| Codex | `codex login status` | 退出码 0 为已登录 |
| Grok、DeepSeek | 不探测，沿用现状 | `unknown`，按 `ready` |

缓存：结果进现有 `runtimeCache`（10 分钟 TTL + 可执行文件指纹）。Milo 发起的安装或登录结束时主动 `invalidateRuntimes()`，不等 TTL；凭据不在指纹里，因为 Claude Code 在 macOS 上存钥匙串，没有文件可看。

## 4. 推荐顺序

按顺序取第一条命中的规则，决定谁排第一、谁是唯一的主按钮：

1. 有 `ready` 的：不显示卡片，显示就绪行（第 6 节）。
2. 有 `login_required` 的本机运行时：它排第一并标“推荐”。装好的离能用只差一步，哪怕安装包内置了团队地址。多个时按 Claude Code、Codex、Grok、DeepSeek。
3. 安装包内置了推理服务地址：推理服务排第一并推荐，本机什么都不用装。
4. 都没有：Claude Code 排第一并推荐，Codex 第二，推理服务第三（按钮是“连接”）。

Grok、DeepSeek 默认收在卡片底部的“更多运行时”里，点开才列出。它们没有一键安装和登录探测，只有“怎么装”。

## 5. 原型图

| 文件 | 看什么 |
|---|---|
| `onboarding/a-empty.png` | 首次启动、本机什么都没有、安装包内置了团队地址：卡片结构、推荐行、输入框的不可用态。下方：没有内置地址时的排序；点“安装”展开的面板；安装进行中；没装成；Windows 的命令和 git 提示 |
| `onboarding/b-login.png` | 本机已装 Claude Code 但没登录：装了的排第一，登录面板在等浏览器。下方：要粘贴代码；登录没完成；版本太旧；推理服务的 Google / 令牌面板；先要地址；推理服务登录中 |
| `onboarding/c-ready.png` | 任一运行时就绪：卡片消失，回到新任务页的欢迎语、三条示例和一行功能提示，输入框恢复。下方：之后某次启动运行时失效时的琥珀条；空工作目录的示例；设置页的运行时卡；模型选择器第一级的同一套状态 |

## 6. 界面

**位置与层次**。卡片放在新任务页欢迎语（现有 `.welcome`，`web/src/task/TaskConversation.tsx`）下面，宽 720。层次按现有三层：页面层是 ink-50，卡片是表面层（白底、1px 描边、lifted 阴影、圆角 lg），行里展开的面板是 ink-50 做一级内凹（圆角 md）。主按钮靛蓝（`theme.css`：主操作用靛蓝，不用黑色反相），次按钮描边，取消是幽灵按钮。状态点四态：空心没装、琥珀要你做点什么、绿就绪、靛蓝脉冲进行中，脉冲用伪元素的 scale + opacity。入场 rise 220ms ease-out，行错峰 60ms，面板展开 unfold 220ms；只动 transform 和 opacity；`prefers-reduced-motion` 全关。暗色用现有 `--milo-*` 变量，原型只画浅色。

**卡头**。eyebrow“开始之前”，标题“先接上一个运行时”，一句说明：Milo 自己不带模型，接上一个就能开始，之后随时在模型选择器里换。引导只有这一步，不画进度。

**行**。36px 图标（云 / `>_`）、名字加小字（本机 · 版本，或服务地址）、推荐标（accent-100 底）、状态点加一句话、右侧动作。行高不低于 64，行间细分隔线，没有外框。一张卡最多可见 4 行，更多收起。

**展开面板**。只在用户点了动作后出现，一次只展开一行，点同一行的“收起”或别的行的动作就切换。内容固定三段：一句说明（做什么、装到哪、之后谁更新）、命令或等待说明、按钮行（主动作、备选、右侧小字提示）。安装面板把命令原样显示并可复制；登录面板只说在等浏览器，给“重新打开登录页”。

**输入框**。不隐藏。文本框可输入，草稿照常保存；发送按钮禁用，占位文字“接上运行时后就能发消息”。工具条右侧的模型选择器和卡片同步：琥珀点加原因（还没有可用的运行时 / Claude Code · 未登录）。

**就绪即结束**。任一运行时 `ready`，前端把完成写进后端（`PUT /api/settings/onboarding`），卡片消失，回到普通的新任务页；没有“已就绪”的状态行和“换一个”，换运行时在模型选择器里。模型选择器此时已选中这个运行时的默认模型（推理服务是它推荐的模型）。

**新任务页的引导**（不属于首启引导，常驻）。欢迎语副标题按现在的做法说清：小事直接答，大事列成清单逐项交付，每一项都能自己验收。下面“不知道从哪开始？试试这些”加三条示例（标题加一句），点了填进输入框、不发送：有工作目录时是看项目、改一处代码（体现清单和验收）、查一件事；工作目录为空（默认私有目录）时换成不依赖已有文件的三条。最下面一行灰字带过现有的三样功能：群和角色、自动化、/ 引用 Flow。

**只做一次**。要不要引导，等设置、本机运行时、推理服务三样都有结果再下结论，期间按普通页面显示，已有运行时的老用户不会看到卡片闪一下。第一个任务创建成功时后端也补记一次完成，作兜底。

**之后的启动**。当前选中的运行时失效（登录过期、CLI 被卸载、令牌失效）：不重新展开卡片，只在输入框上方出一条琥珀提示：原因、“重新登录”主按钮、“换一个”。模型选择器里同步显示。

**设置页**。设置 → 通用 新增“运行时”卡：同一份探测结果，每行同样的按钮，底部“重新检测”和“重新显示引导”。模型选择器第一级的本机运行时行（`ModelSelector.tsx` 的 `LocalRuntimeEntry`）改用同一套状态文案，未就绪的行末直接给按钮，不再只有一句“未检测到本地安装”。

## 7. 动作

### 7.1 安装

| 运行时 | Milo 做什么 | 装到哪 | 之后谁更新 |
|---|---|---|---|
| Claude Code | 运行 Anthropic 官方安装脚本：macOS / Linux `curl -fsSL https://claude.ai/install.sh \| bash`，Windows `irm https://claude.ai/install.ps1 \| iex` | 用户目录 `~/.local/bin`（官方默认） | Claude Code 自己自动更新 |
| Codex | 运行 OpenAI 官方安装脚本：macOS / Linux `curl -fsSL https://chatgpt.com/codex/install.sh \| sh`，Windows `irm https://chatgpt.com/codex/install.ps1 \| iex`（实现时改为和 Claude Code 同一条路：官方安装器自带平台判断和校验，Milo 不用维护版本号和哈希表） | 用户目录 `~/.local/bin`（官方默认） | Codex 自己更新 |
| Grok、DeepSeek | 不动手，面板里只显示官方命令和链接 | — | — |

流程：点“安装”→ 面板显示说明和命令 →“开始安装”→ 后端起子进程，stdout / stderr 写 `<数据目录>/logs/install-<runtime>.log` → 行进入 `installing`，面板进度条 → 退出码 0 → `invalidateRuntimes()` 重新探测 → 行变成 `login_required`（或 `ready`），并自动展开登录面板，等用户点“登录”，不自动发起。失败 → `failed`，面板显示退出码和最后一行输出，按钮：重试、看日志、我自己装（复制命令，面板保留“装好后点重新检测”）。超时 10 分钟。Milo 不改安装器、不改装后的二进制。

### 7.2 登录

| 运行时 | 命令 | 浏览器 | 完成判定 |
|---|---|---|---|
| Claude Code | `claude auth login` | CLI 输出登录链接，Milo 解析后用系统浏览器打开；回调回到 CLI 自己的本地端口 | 进程退出码 0，再跑一次 `claude auth status` |
| Codex | `codex login` | 同上，CLI 自己起本地回调 | 退出码 0，再跑 `codex login status` |
| 推理服务 | 现有 `GoogleSignIn` / 令牌（`InferenceService.tsx`） | 桌面客户端在系统浏览器 | `/api/inference/models?refresh=1` 返回 200 |

流程：行进入 `logging_in`，面板“已在浏览器里打开登录页，登录完成后这里会自动更新”加“重新打开登录页”。CLI 要求粘贴代码时（输出里出现提示），面板多一个输入框，内容写进子进程 stdin。5 分钟没完成就结束子进程，记 `failed`；用户点取消同样结束子进程。完成后 `invalidateRuntimes()`，行变 `ready`，卡片收成一行，模型选择器选中默认模型。凭据由 CLI 自己保存（钥匙串或它的配置目录），Milo 不读、不存。后端同一时刻只允许一个安装或登录动作，重复请求 409，和 lark-cli 安装一致。

### 7.3 连接推理服务

沿用现有对话框的逻辑，搬进行内面板：填地址 → `/api/inference/auth` 问服务端支持哪种登录 → 显示 Google 按钮或令牌输入框 → `/api/inference/models?refresh=1` 校验 → `configured`。有内置地址时省掉地址那一步，直接显示登录按钮。登录完成读一次目录，把推荐模型写进新任务草稿（现有 `preferServiceModel`）。

## 8. 数据与接口

- `GET /api/runtimes`：`RuntimeInfo` 加字段 `auth`（`signed_in` / `login_required` / `unknown`）、`account`、`version`、`install`（`managed` 有一键安装 / `manual` 只给命令）、`action`（`{kind: install | login, state: running | failed, exit_code, last_line, needs_code, log}`，没有动作时省略）。
- `POST /api/runtimes/{id}/install`、`POST /api/runtimes/{id}/login`：发起动作，返回当前 `RuntimeInfo`。`DELETE /api/runtimes/{id}/action` 取消。`POST /api/runtimes/{id}/action/code` 提交粘贴的代码。进行中前端每秒轮询 `/api/runtimes`，不另开事件流。
- `GET` / `PUT` / `DELETE /api/settings/onboarding` → `<数据目录>/settings/onboarding.json`：`{"completed_at": "2026-11-20T08:12:00Z", "runtime": "claude-code"}`。放后端不放 localStorage：桌面客户端的后端端口每次随机，localStorage 按 origin 隔离，跨启动留不住。
- 完成判定：引导期间任一运行时就绪时前端 `PUT` 写入；`POST /api/tasks` 成功时服务端补写作兜底。设置页“重新显示引导”就是 `DELETE`，随后卡片直接展开，用户收起时若已有运行时就绪则再次完成。
- 安装日志在 `<数据目录>/logs/`，“看日志”用现有的产物打开方式。

## 9. 平台差异

| | macOS | Windows | Linux |
|---|---|---|---|
| Claude Code 安装命令 | `curl -fsSL https://claude.ai/install.sh \| bash` | `irm https://claude.ai/install.ps1 \| iex`（PowerShell） | 同 macOS |
| 装后能否找到 | `~/.local/bin` 已在 `commonRunnerPaths`，登录 shell 的 PATH 也会合并 | `%USERPROFILE%\.local\bin` 要补进探测路径：`cmd/milo/client.go` 的 `commonRunnerPaths` 在 Windows 现在返回空 | 同 macOS |
| 面板多的一句 | 无 | 没检测到 git 时：没有 Git for Windows 也能用，Agent 执行命令会走 PowerShell | 无 |
| 打开登录页 | `open` | `rundll32 url.dll,FileProtocolHandler`（现有） | `xdg-open` |
| 推理服务 Google 登录 | 桌面客户端在系统浏览器，完成后窗口回前台（现有 `ACTIVATE_LINE`） | 同左 | 浏览器方式：当前页跳转 |
| npm 装的 CLI | 直接可用 | `.cmd` 包装脚本已由 `internal/platform/command.go` 解析 | 直接可用 |

## 10. 注意力预算

卡片任一时刻：最多一行展开、最多一个主按钮、不超过 4 行可见。就绪后页面上只剩欢迎语、三张示例和一行灰字提示。引导全程只有一种交互：行末的按钮。回复和面板里不出现工具名、协议名、内部状态名。

## 11. 不做什么

- 不做功能导览、多步向导、开屏弹窗。
- 不内置运行时，不分发 Claude Code，不保存 CLI 凭据。
- 不加“跳过”。
- 不替用户选工作目录，默认私有目录可用；工作目录在第一个任务里按需选。
- 不改模型选择器的结构，只改状态文案并补按钮。
- Grok、DeepSeek 不做一键安装和登录探测。

## 12. 承接现有代码

| 改哪里 | 做什么 |
|---|---|
| `web/src/task/TaskConversation.tsx` `.welcome` | 下面挂就绪卡，没有卡片时挂示例与功能提示；按 `/api/settings/onboarding` 和 `/api/runtimes` 决定显示哪种 |
| `web/src/task/RuntimeSettings.tsx` `runtimeReason` | 状态文案改成第 3 节的一套，给模型选择器和设置页共用 |
| `web/src/task/ModelSelector.tsx` `LocalRuntimeEntry` | 未就绪的行末加按钮；工具条触发器显示琥珀点加原因 |
| `web/src/task/InferenceService.tsx` | 把地址 → 认证方式 → 登录的逻辑抽成可嵌在面板里的组件 |
| `internal/task/runtime_selection.go` | 探测加 `auth` / `account` / `version`，`claude auth status`、`codex login status` |
| `internal/server/runtime_actions.go`（新） | 安装、登录、取消、粘贴代码、看日志的接口；动作状态机，日志在 `<数据目录>/logs/runtime-<id>-<kind>.log` |
| `internal/server/onboarding_settings.go`（新） | `onboarding.json` 的读写；`tasks.go` 在第一个任务创建成功时写入 |
| `web/src/task/runtimeStatus.ts`、`Onboarding.tsx`、`onboarding.css`（新） | 状态判定与文案；就绪卡、新任务页的示例与提示、失效提示、设置页的运行时卡 |
| `cmd/milo/client.go` `commonRunnerPaths` | Windows 补 `%USERPROFILE%\.local\bin` 和 `%APPDATA%\npm` |

## 13. 验收

- 截图比对：按 `a-empty`、`b-login`、`c-ready` 三张图逐张对照结构和视觉，交付前截图放在一起看。
- e2e（新增 `web/e2e/onboarding.pw.ts`）：mock `/api/runtimes` 的四种组合，推荐行和主按钮符合第 4 节；安装、登录的状态机（进行中、失败、取消、粘贴代码）；就绪后卡片消失、`onboarding.json` 写入，示例填入不发送；刷新后不再显示；失效提示条。
- 实机：macOS 用全新的数据目录和没有 CLI 的用户走一遍 A → C；Windows 实机一遍，覆盖 PowerShell 安装器、`.cmd` 包装脚本和 `%USERPROFILE%\.local\bin` 的探测。
