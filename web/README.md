# Milo App

React、TypeScript、Vite 客户端，入口为 Task 工作台；本地 Go 服务是任务、事件、结果与产物的事实来源。

## 开发与验证

从仓库根目录执行：

```bash
make web-install
make web-dev
```

`make web-dev` 构建 CLI，再通过仓库中的开发脚本启动后端和 Vite；分别启动与持久数据目录配置见 [快速上手](../docs/getting-started.md)。构建输出为 `web/dist`，不提交；打包的 Tauri 客户端见 [macOS 桌面客户端](../docs/desktop-macos.md)。

浏览器使用同源 `/api`。Vite 默认监听本机 1420，代理到 `http://127.0.0.1:8766`。前端 `--port`、后端 `-port` 和代理目标独立；端口被占用即失败。后端已在 8766 启动时可运行：

```bash
MILO_API_TARGET=http://127.0.0.1:8766 npm --prefix web run dev -- --port 1421
```

打开 http://localhost:1421。目标不带 `/api`；命令行变量优先于 `web/.env`，修改后重启 Vite。保持 `VITE_API_URL` 未设置，否则浏览器会绕过代理，影响本机同源权限接口。

```bash
go vet ./...
npm --prefix web run build
git diff --check
# 浏览器布局/交互：需要已安装 Google Chrome；选择空闲端口
PLAYWRIGHT_PORT=1422 npm --prefix web run test:layout
```

Playwright 使用 `web/playwright.config.ts` 的 Chrome channel，自行启动 Vite，不复用现有服务。项目处于早期阶段，以编译检查、浏览器布局测试和真实页面验证为主。

## 设计语言

界面风格克制，设计要点：冷调石墨中性色 + 靛蓝品牌色（主操作、发送、选中标记、运行中）、圆角矩形按钮（胶囊只给筛选和状态标签）、纸张叠放的淡阴影、选中是白色浮起，以及流程图里运行中的连线流动。

- `src/styles/theme.css`：按 radii-tokens 组织——色阶（`--milo-ink-50…950`、`--milo-accent-50…900`）→ 语义角色（`--milo-page`、`--milo-text-*`、`--milo-accent*`、`--milo-success` 等）→ 旧变量映射；另有间距（`--milo-space-*`，8pt 网格）、圆角（4/8/12/16/20/24）、阴影、字体和动效档位。最先加载。
- `src/styles/polish.css`：统一的组件层，在所有组件样式之后加载。
- 新样式只用语义变量，不写十六进制颜色；文字色已按 WCAG AA 校过（正文 ≥ 12:1、次要 ≥ 4.6:1），新增颜色要同样校验。
- 间距取 4 的倍数；动效只用 `--milo-motion-*` 档位和 `--milo-ease-*` 曲线（进入 ease-out、退出 ease-in、位移 ease-move、交互回弹 spring），列表错峰用 `--milo-stagger`，关键帧只动 transform / opacity，并遵守减弱动态效果设置。
- 深色模式：`theme.css` 里的 `:root[data-theme=dark]` 覆盖同名变量；`src/theme.ts` 负责跟随系统 / 浅色 / 深色三种选择（设置 → 通用 → 外观，侧栏底部也有快捷切换），在渲染前写入 `<html data-theme>`。

## 当前界面契约

- **调试设置**：仅页面 URL 带 `?debug`、`?debug=1` 或 `?debug=true`，且服务端 `/api/debug` 返回 `debug_prompts: true` 时展示 `Prompt · Debug`。已有查询参数时使用 `&debug=1`；无参数、`debug=0`、`debug=false` 或其他值均隐藏。运行时使用终端图标，Debug 使用虫子图标；URL 参数不会放开服务端调试权限。

- **侧栏导航**：「新建」开始新任务，「插件」打开插件页；任务列表、已归档入口与设置保持在同一栏。
- **插件**：技能、连接器与 Flow 三个分区。连接器首版只有飞书，状态由后端 `/api/connectors` 提供，连接、扫码与解绑都在弹窗里完成。技能只读展示运行器 CLI 已安装的内容（`~/.claude/skills`、`~/.codex/skills`、`~/.codex/skills/.system`、`~/.agents/skills`），可按运行时筛选「全部 / 通用 / Claude Code / Codex」。归属按软链解析后的真实目录判定：同一真实目录被多个运行器软链时只算一次；装在共享目录的技能只算「通用」，不再按具体运行器重复归类；各运行器各装一份的同名技能合并成一条，但分别计入各自运行时，因此各运行时之和可以大于「全部」。列表只展示名称与说明，来源与真实路径在详情页。Milo 不安装、不启用、不授权技能。Flow 分区即本地 Flow 库与 FlowHub。
- **任务列表**：按工作目录分组展示，点击目录标题可折叠整组（选择持久保存），组内置顶优先、其余按最近更新排序，单个目录超过 5 条先只显示 5 条并提供展开；每行展示标题、最近更新的相对时间和最近一条消息预览，悬停时时间让位给操作菜单；支持新任务、固定、重命名、复制、归档及已归档恢复；活动任务的管理操作由后端检查。
- **对话**：目标、补充消息、必要追问和简短结论；工具活动留在执行过程。发送新消息启动一轮调用，后续沿同一 runtime/session 续接，不因选中节点创建新 Agent。
- **流程**：交付里程碑 DAG；用稳定节点 ID 与显式 `depends_on` 表示依赖，不按数组顺序或名称猜边。Flow 库是参考与编辑入口，不是默认 Task 的强制节点调度器。
- **提醒**：只展示不阻塞当前工作的后续事项；阻塞问题留在对话中。区分 Agent / 用户归属，不猜测未标明的责任人。
- **结果**：只展示顶层最终交付和必要限制；不展示当前进度、节点摘要、历史版本或空结果占位语。只有 `delivered` / `ready` / `completed` 等最终状态（或显式最终决定）进入此页。
- **节点详情**：流程图负责节点名称和状态；详情只展示该节点的简短结论、显式交付清单及实际归档文件，不重复参考要求和执行流水。
- **文件与引用**：文件要经过后端显式发布校验才有 artifact ID 和下载入口；外部 http/https 引用或纯文字不伪装为下载文件。
- **设置**：运行器探测、按运行器的模型连接及提示词。任务创建后运行器与工作目录锁定，不能把已有会话直接换给另一运行器。

刷新从持久记录恢复，轮询更新任务和活动状态；不自动重新提交消息。`src/task/TaskWorkspace.tsx` 负责页面编排，`TaskConversation.tsx` 负责对话，`TaskProgress.tsx` 负责流程图与节点详情，`outcome/` 统一负责最终结果、提醒及结果投影。数据访问与状态分别在 `api.ts`、`useTasks.ts`，类型在 `model.ts`。

## 本地 HTTP API

下表是路由指南，不是重复维护的 schema；以 `internal/server/`、`src/task/api.ts` 和 `src/task/model.ts` 为准。

| 功能 | 主要路由 |
| --- | --- |
| 健康检查 | `GET /api/health` |
| 任务 | `GET/POST /api/tasks`、`GET /api/tasks/{id}` |
| 对话与停止 | `POST /api/tasks/{id}/messages`、`POST /api/tasks/{id}/stop` |
| 文档与管理 | `PUT /api/tasks/{id}/document`、`POST /api/tasks/{id}/manage` |
| 业务问题 | `POST /api/tasks/{id}/decisions/{decisionID}/answer` |
| 工具权限 | `GET /api/tasks/{id}/permissions`、`POST /api/tasks/{id}/permissions/{permissionID}/answer` |
| 产物下载 | `GET /api/tasks/{id}/artifacts/{artifactID}` |
| 运行器与模型 | `GET /api/runtimes`、`GET /api/model-settings`、`PUT /api/model-settings/{runtime}` |
| Flow 库 | `GET /api/flows`、`GET/PATCH /api/flows/{id}`，以及 revisions / restore 路由 |
| Flow 新建与收发 | `POST /api/flows/new`、`POST /api/flows/import`、`GET /api/flows/{id}/export` |
| 已安装技能 | `GET /api/skills`、`GET /api/skills/{id}` |

Claude 工具权限答复只对应真实待处理请求，不接受前端改写工具输入或永久扩权；失效请求不能用于下一次执行。Codex 不具备相同审批桥接。服务监听 loopback，并校验浏览器来源；工作目录和工具审批接口另检查本机同源。Markdown 不启用 raw HTML；本地来源检查仍不能替代认证、操作系统隔离或多用户安全。

## Flow 修订

Flow 保存使用 `base_revision` 并生成不可变修订。创建任务时保存 Flow 参考快照，实际执行统一由 Task 工作台负责。详细边界见 [技术设计](../docs/architecture.md)。
