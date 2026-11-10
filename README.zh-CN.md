<p align="center">
  <img src="web/public/favicon.svg" width="88" height="88" alt="Milo logo" />
</p>

<h1 align="center">Milo</h1>

<p align="center"><b>不是回答完，是交付完。</b><br/>开源的 AI 工作伙伴：按你能验收的成果做计划，逐个交付，再把做成的方法沉淀成可复用的 Flow。</p>

<p align="center">
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" /></a>
  <img alt="Status: alpha" src="https://img.shields.io/badge/status-alpha-orange.svg" />
  <a href="README.md">English</a>
</p>

---

大多数 AI 工具以对话为中心，一轮回复结束就算完成。Milo 以**成果**为中心：你描述目标，Agent 先提出一份由成果组成的计划，每个成果都是你自己就能验收的东西；你确认后，Milo 按顺序逐个执行。每个成果的结果、文件和代码改动都挂在它下面，交付前还要过一遍交付检查。

Milo 运行在你自己的电脑上，驱动你已经在用的 Agent 命令行（Claude Code 或 Codex）。代码、文件和凭据都留在本地。

## 特性

- **成果驱动的任务**：Agent 按成果做计划，每个成果写明预期结果和验收标准，不看代码也能判断是否完成。你确认计划之前，什么都不会开始执行。
- **逐个成果执行**：Milo 在同一个 Agent 会话里按依赖顺序调度成果。执行中可以继续发消息，消息会排队处理。
- **结果可核对**：每个成果只说三件事：你得到了什么、需要你做什么、有什么限制。技术细节、交付物和 Milo 观察到的 git 改动默认折叠在下面。
- **交付检查**：单测、评审、合并、自测等作为检查项跟踪，需要你授权或确认的检查会停下来等你。
- **可复用的 Flow**：把已交付的任务保存为 Flow（环节 + 连线），下次同类需求直接引用。Flow 只是推荐做法，不授予任何权限。
- **FlowHub**：可选的自部署服务，用来在团队内分享 Flow 和技能。
- **飞书连接器**：用你自己的飞书账号连接一次，所有任务都能通过飞书官方命令行 `lark-cli` 以你的身份操作飞书；缺权限时对话里会出现授权卡片。
- **自动化**：按计划定时运行任务，支持没事不打扰、前置检查和 Webhook 通知。
- **真实的权限审批**：每次审批只对应运行器实际发出的这一次工具请求，只能"仅允许这次"或"拒绝"，不会授予整个会话或长期权限。
- **本地优先**：网页界面、Go 后端和 macOS 桌面客户端。本地接口只接受本机同源请求。

## 快速开始

需要 Go 1.26+、Node.js 24.15+（24.x）、`make`，以及已完成登录的 [Claude Code](https://code.claude.com/docs/en/setup)（`claude`）或 Codex CLI（`codex`）。

```bash
git clone https://github.com/milo-dev/milo.git
cd milo
make build
npm --prefix web ci
```

启动后端：

```bash
mkdir -p "$HOME/.local/share/milo"
./milo serve -data "$HOME/.local/share/milo" -project . -port 8766
```

在另一个终端启动网页界面：

```bash
npm --prefix web run dev
```

打开 <http://localhost:1420>。端口冲突、自定义端口和第一个任务的完整流程见 [快速上手](docs/getting-started.md)。

### Windows

后端和网页界面可以直接在 Windows 上构建和运行。`make` 目标面向 Unix，Windows 上用 PowerShell 脚本：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1
```

脚本会把前端构建进内嵌资源、用 `-tags miloui` 编译出 `milo.exe`，并在
<http://127.0.0.1:8766> 上提供界面。可以用 `-Port`、`-Data`（默认 `.milo-data`）和
`-SkipWeb` 改端口、改数据目录，或复用已有的前端构建。需要 `go` 和 `npm` 在 `PATH` 里；
Agent 执行的命令默认用本机的 POSIX shell（装了 Git Bash 时），没有则退回 `cmd.exe`，
也可以用 `MILO_SHELL` 指定。用 npm 安装的 Claude Code、Codex 和 `lark-cli` 同样可用：
Milo 会绕过它们的 `.cmd` 包装脚本，直接启动背后的程序。

桌面安装包（Tauri + NSIS）在 Windows 上用 `scripts/package-windows.ps1` 打，没有 Windows
机器时可以运行 GitHub 上的 **Desktop (Windows)** 工作流。详见 [Windows 客户端](docs/desktop-windows.md)。

## 工作方式

```
 你 ── 目标 ──▶ Agent 提出成果计划 ──▶ 你确认
                                         │
              ┌──────────────────────────┘
              ▼
   Milo 调度成果 1 ──▶ 结果 · 交付物 · git 改动
   Milo 调度成果 2 ──▶ ...
              │
              ▼
   交付检查 ──▶ 全部交付 ──▶（可选）沉淀为 Flow
```

| 模块 | 路径 | 职责 |
| --- | --- | --- |
| 网页界面 | `web/` | React + TypeScript + Vite 的任务工作台 |
| 本地服务 | `internal/server/` | 任务、Flow、自动化、连接器和设置的本地 HTTP 接口 |
| 任务 | `internal/task/` | 任务文档、成果调度、交付检查、交付物、git 改动观察 |
| Flow | `internal/flow/` | Flow 定义与本地 Flow 库 |
| 运行器 | `internal/runner/` | Claude Code 与 Codex 适配、工具审批、模型设置 |
| 自动化 | `internal/automation/` | 定时自动化 |
| 命令行 | `cmd/milo/` | 开发用 `milo serve`，桌面客户端用 `milo app` |
| FlowHub | `cmd/flowhub/`、`internal/flowhub/` | 可选的 Flow 与技能分享服务 |
| 桌面客户端 | `desktop/` | Tauri 外壳，把 Go 后端作为 sidecar 启动 |

完整设计见 [技术设计](docs/architecture.md)。

## 路线图

Milo 处于 **alpha** 阶段，接口和数据格式在版本之间可能变化。

- [x] 成果驱动的任务：计划确认、逐成果调度
- [x] Claude Code 与 Codex 运行器、工具审批、交付检查
- [x] Flow 库、FlowHub、自动化、macOS 桌面客户端
- [x] 飞书连接器
- [ ] **远程模式**：云端推理 + 本地执行，本机不装 Agent 命令行也能用
- [ ] 更丰富的模型选择，按任务统计 token 用量和费用
- [ ] 更多连接器（项目管理、代码托管、设计工具等）
- [ ] Windows 与 Linux 桌面客户端、自动更新
- [ ] 全部文档提供英文版

有想法？欢迎 [提交功能建议](https://github.com/milo-dev/milo/issues/new/choose)。

## 文档

- [快速上手](docs/getting-started.md)：构建、启动、第一个任务、安全边界
- [技术设计](docs/architecture.md)：任务文档、调度、运行器、权限
- [远程推理](docs/remote-inference.md)：Agent 在团队共用的推理服务器上运行，读写文件和执行命令在本机
- [前端开发说明](web/README.md)：界面契约、本地 HTTP 接口、设计变量
- [FlowHub](docs/flowhub.md)：自部署的 Flow 与技能分享服务
- [macOS 桌面客户端](docs/desktop-macos.md)：打包、签名、分发

## 安全

Milo 以启动后端的系统账号运行 Agent，工作目录**不是**沙箱，本地接口也不应暴露到网络上。报告安全漏洞请看 [SECURITY.md](SECURITY.md)。

## 参与贡献

欢迎贡献。提交 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)，并遵守 [行为准则](CODE_OF_CONDUCT.md)。

## 许可证

Milo 以 [Apache License 2.0](LICENSE) 授权，第三方署名见 [NOTICE](NOTICE)。
