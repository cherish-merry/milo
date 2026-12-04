<p align="center">
  <a href="https://service.amilo.top"><img src="web/public/favicon.svg" width="72" height="72" alt="Milo 标志" /></a>
</p>

<h1 align="center">Milo · Agent 工作台</h1>

<p align="center"><b>所有 Agent，一张工作台。</b><br/>给目标，看进度，拿成果；一个人不够，就拉个群。</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><img alt="最新版本" src="https://img.shields.io/github/v/release/cherish-merry/milo?style=flat-square&color=5b4ff0" /></a>
  <a href="LICENSE"><img alt="License: Milo License" src="https://img.shields.io/badge/license-Milo%20License-5b4ff0?style=flat-square" /></a>
  <img alt="支持 macOS 和 Windows" src="https://img.shields.io/badge/macOS%20%7C%20Windows-5b4ff0?style=flat-square" />
</p>

<p align="center">
  <a href="README.md">English</a> · <b>简体中文</b>
</p>

<p align="center">
  <a href="#两种用法">两种用法</a> ·
  <a href="#为什么用-milo">为什么用 Milo</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#功能">功能</a> ·
  <a href="#常见问题">常见问题</a>
</p>

<p align="center">
  <img src=".github/readme/progress.webp" width="100%" alt="Milo 在做运营周报：进度图上两项成果并行在做" />
</p>

**Milo** 是一张 Agent 工作台。把目标交给它，它先列出你会拿到的几样成果，然后直接开工；进度画成一张图，做到哪、卡在哪一眼就能看到。做完的文件放在一处，点开就能验收；只有要你拍板的事，它才来问你。

干活的是你已经在用的 Agent：**Claude Code**、**Codex**、**DeepSeek Harness**、**Grok Build**，都用你自己的账号；一个都不想装，就用 **Milo Cloud**。Milo 负责它们周围的事：拆成果、画进度、收文件、等你点头、拉群分工。代码和文件始终留在你电脑上的工作目录里。

## 两种用法

| | **开一个任务** | **拉一个群** |
| --- | --- | --- |
| 适合 | 一件事、一个 Agent 就能做完：写周报、改页面、查数据 | 要几个角色配合的大活：规划、找资料、写代码、验收 |
| 怎么跑 | 一个 Agent 按你给的目标拆成几项成果，能同时做的并行跑 | 你只跟群主说一句，群主拆任务、派给各个角色，再把结果汇总给你 |
| 你怎么把控 | 边做边插话，不用停也不用从头来；要执行命令时等你点「允许这次」 | 群主先验一遍交上来的东西，过了才给你；你随时在群里插话 |
| 交付 | 挂在每项成果下的文件、报告和验证记录 | 每个角色的成果，加上群主的验收结论 |

两种用法都在同一张工作台上，左栏一眼能看到哪件在做、哪件等你。

<p align="center">
  <img src=".github/readme/group.webp" width="100%" alt="群主给规划师、资料员、工程师派活，并逐个验收他们交上来的东西" />
</p>

<p align="center"><sub>拉个群：群主拆任务、派活，交上来的东西先验一遍。</sub></p>

## 为什么用 Milo

直接在终端里让 Agent 干活，结果全看这一轮：它可能跳过计划、悄悄停在半路，满屏日志里你也很难看出做到了哪；换个 Agent 还得从头讲一遍。

- **所有 Agent 一张台面。** Claude Code、Codex、DeepSeek、Grok、Milo Cloud 在同一个界面里选，任务做到一半也能换，Milo 会把之前的对话转述给接手的那个。
- **给目标，不给步骤。** 说出要的结果就行，它先拆成几项你能验收的成果。
- **进度是一张图。** 不是一屏日志；能同时做的两条线一起跑，卡在哪一眼看到。
- **成果自己归档，拍板才找你。** 文件、报告挂在对应成果下面，随时点开；要执行命令、要你决定的事才停下来问。
- **一个人不够就拉个群。** 你当老板，群主带队，交上来的东西先替你验一遍。

## 快速开始

1. 到 [Releases](https://github.com/cherish-merry/milo/releases/latest) 下载安装包：
   - **macOS 12+**（Apple 芯片和 Intel）：`Milo-<版本>-mac.dmg`。安装包还没有公证，第一次打开要在「系统设置 → 隐私与安全性」里点「仍要打开」，或者执行 `xattr -dr com.apple.quarantine /Applications/Milo.app`。
   - **Windows**（x64）：`Milo-<版本>-windows-x64-setup.exe`，装在当前用户下，SmartScreen 可能会让你确认一下。
2. 二选一：用 Google 登录 Milo Cloud；或者装好并登录任意一个 Agent 命令行工具，Milo 会自己找到它。
3. 在「你想完成什么？」里写下目标，发出去。

### 用什么需要什么

| 我想…… | 需要 |
| --- | --- |
| 看看界面、建角色和群、配自动化 | 什么都不用，装好就能用 |
| 让 Agent 真的干活 | 登录 Milo Cloud，或者本机装好并登录 [Claude Code](https://code.claude.com/docs/en/setup)、[Codex](https://github.com/openai/codex)、[DeepSeek Harness](https://deepseek-harness.github.io/deepseek-harness/)、[Grok Build](https://x.ai/cli) 中的任意一个 |
| 让任务处理飞书消息、文档、表格、日程 | 在「插件 → 连接器」里连一次自己的飞书账号 |

数据存在 `~/.milo`（Windows 是 `%USERPROFILE%\.milo`），任务数据可以在「设置 → 通用」里换个位置。

<details>
<summary><b>从源码构建</b></summary>

<br>

需要 Go 1.26+、Node.js 24.x、npm 和 `make`。

```bash
git clone https://github.com/cherish-merry/milo.git
cd milo
make build
npm --prefix web ci
make web-dev        # 后端监听 8766，界面在 http://localhost:1420
```

Windows 上不需要 `make`：运行 `powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1`，构建完成后打开 <http://127.0.0.1:8766>。

客户端默认连接 Milo Cloud（`https://service.amilo.top`）。要连自己部署的推理服务，构建时这样指定：`make build MILO_SERVER_URL=http://127.0.0.1:8800`。

| 路径 | 内容 |
| --- | --- |
| `cmd/milo/` | 入口：`milo serve`（开发用）、`milo app`（桌面客户端的后端） |
| `internal/server/` | 本机 HTTP 接口：任务、群聊、自动化、连接器、设置 |
| `internal/task/` | 任务文档、成果、进度、产出和 git 变更记录 |
| `internal/runner/` | Claude Code、Codex、DeepSeek、Grok 适配，权限和模型设置 |
| `internal/remoteturn/`、`internal/toolbridge/`、`internal/executor/` | Milo Cloud 客户端：云端 Agent 的每一轮，以及工具调用回到本机工作目录 |
| `internal/team/` | 角色和群聊 |
| `internal/automation/` | 定时自动化 |
| `internal/memory/`、`internal/skillsync/` | 长期记忆；可选的技能同步到 Milo Cloud |
| `web/` | React + TypeScript + Vite 界面 |
| `desktop/` | Tauri 外壳，把 Go 后端作为 sidecar 启动 |

</details>

## 功能

| 方面 | 你能得到什么 |
| --- | --- |
| **台面** | 新建任务时选 Agent 和模型、思考强度、权限，收在一个面板里；任务中途换 Agent，对话会转述过去。 |
| **目标与成果** | 一句话的目标拆成几项带验收标准的成果；做完的文件、报告、链接挂在对应成果下，连同验证过什么。 |
| **进度图** | 成果和步骤实时画成图，并行的两条线一起跑；顶部一行写着正在做什么、多久前有进展。 |
| **插话与授权** | 执行中随时补一句，排队送进下一步；要运行命令时写清做什么，等你点「允许这次」或「拒绝」。 |
| **群聊** | 角色是一份职责加一个 Agent 绑定；群主拆任务、派活、先验收，你在群里随时插话。 |
| **自动化** | 定时跑任务，可以先检查再执行，没有新情况时不打扰你。 |
| **连接器** | 连一次自己的飞书账号，任务就能处理消息、云文档、表格和日程。 |
| **技能与记忆** | 直接用你给 Agent 装好的技能；记住你的偏好和纠正，下个任务照着做。 |
| **客户端** | macOS 和 Windows 桌面客户端，自动更新；浅色、深色主题，中文和英文界面。 |

<p align="center">
  <img src=".github/readme/results.webp" width="100%" alt="成果面板列出区域对比表和上周运营周报，点开就能看" />
</p>

<p align="center"><sub>成果自己归档：做好的文件，随时点开验收。</sub></p>

## 常见问题

**要花钱吗？**
客户端免费。用自己的 Agent 时，用的是你自己的订阅额度；Milo Cloud 是可选的订阅服务（[价格](https://service.amilo.top/#pricing)），不订阅也能用全部本机功能。

**我的代码和文件放在哪？**
始终在你电脑上的工作目录里。用自己的 Agent 时，一切按那个 Agent 自己的规则处理；用 Milo Cloud 时，Agent 读到的内容会发给云端模型，但文件不会存到云端，读写文件和执行命令都在你电脑上完成。

**和直接用 Claude Code、Codex 有什么不同？**
Milo 不替代它们，而是把它们放到一张工作台上：先拆成果、再画进度、收好文件、等你拍板，还能拉几个角色一起干。

**什么时候开任务，什么时候拉群？**
一个 Agent 能做完的事开任务；要规划、实现、验收分开做，或者想让几个 Agent 配合时拉群。

**支持 Linux 吗？**
暂时只有 macOS 和 Windows 客户端；在 Linux 上可以从源码构建，用浏览器打开。

## 安全

Agent 以启动 Milo 的用户身份运行，工作目录**不是**沙箱。本机接口只接受本机同源请求，不要把它暴露到网络上。发现安全漏洞请按 [SECURITY.md](SECURITY.md) 报告。

## 参与贡献

欢迎用中文或英文提 issue 和 pull request。小而聚焦的改动最容易合并；较大的功能请先开 issue 讨论。动手前请先读 [CONTRIBUTING.md](CONTRIBUTING.md)，并遵守 [行为准则](CODE_OF_CONDUCT.md)。

觉得 Milo 有用的话，点个 Star 能让更多人看到它。

## 许可证

[Milo License](LICENSE)：在 Apache License 2.0 的基础上加了几条附加条款。个人和公司内部可以自由使用、修改、自己部署；把 Milo 作为在线服务提供给别人、或嵌进对外销售的产品，需要先取得商业授权；基于 Milo 界面代码做的界面要保留 Milo 的名称和标志。商业授权请联系 miloservice@zohomail.cn。v0.2.1 及更早的版本仍按 Apache License 2.0。第三方声明见 [NOTICE](NOTICE)。
