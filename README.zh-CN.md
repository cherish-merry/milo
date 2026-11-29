<p align="center">
  <a href="https://service.amilo.top"><img src="web/public/favicon.svg" width="80" height="80" alt="Milo 标志" /></a>
</p>

<h1 align="center">Milo</h1>

<p align="center"><b>把你的 AI Agent 收进一个工作台。</b><br/>定目标，看进展，验成果。</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><strong>下载</strong></a> ·
  <a href="https://service.amilo.top">官网</a> ·
  <a href="README.md">English</a>
</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><img alt="最新版本" src="https://img.shields.io/github/v/release/cherish-merry/milo?color=5b4ff5" /></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-5b4ff5" /></a>
  <img alt="支持 macOS 和 Windows" src="https://img.shields.io/badge/macOS%20%7C%20Windows-5b4ff5" />
</p>

<p align="center">
  <picture>
    <source srcset=".github/readme/task-graph-dark.webp" media="(prefers-color-scheme: dark)" />
    <img src=".github/readme/task-graph.webp" width="100%" alt="Milo 在做运营周报：进度图显示两项成果已完成，异常说明做到第 2 步" />
  </picture>
</p>

Milo 把你已经在用的 Agent 放进同一个界面。把目标交给它：Agent 先列出你会拿到的几样成果，然后直接开工；你看进度图，不用盯着满屏日志。需要你拍板时，它在对话里问你；做完了，文件都放在一处，点开就能看。

支持 **Claude Code**、**Codex**、**DeepSeek Harness**、**Grok Build**，都用你自己的账号；一个都不想装的话，用 **Milo Cloud** 也行。

## 你能得到什么

<table>
<tr>
<td width="50%" valign="middle">

### 进度，一眼看清

每个任务是几样带验收标准的成果。进度图上看得到哪些做完了、哪个在做、卡在哪里。

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-graph-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-graph.webp" alt="一个任务的五项成果进度图" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 成果，直接打开

做完的文件、报告和链接都放在一处，挂在产出它的那项成果下面，连同验证过什么一起给你。

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-results-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-results.webp" alt="成果面板列出已交付的文件" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### Agent，随时换

先用 Claude Code，下一步交给 Codex，再切回来。Milo 会把之前的对话转述过去，接手的 Agent 从上一个停下的地方继续。

</td>
<td width="50%">
  <picture><source srcset=".github/readme/runtime-switch-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/runtime-switch.webp" alt="同一条对话里从 Claude Code 切到 Codex 再切回" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 拉个群，当老板

建几个角色拉进一个群，把目标交给群主。群主拆任务、派活，每份结果先替你验一轮再交给你。

</td>
<td width="50%">
  <picture><source srcset=".github/readme/group-assign-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/group-assign.webp" alt="群主给规划师、资料员、工程师派活并验收结果" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### 由你说了算

要执行命令时，授权请求写清楚具体做什么，等你点「允许这次」或「拒绝」，不会一次放开整个会话。

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-approve-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-approve.webp" alt="输入框上方的授权请求，有允许这次和拒绝两个按钮" width="100%" /></picture>
</td>
</tr>
</table>

**还有这些：**

- **自动化**：按计划定时跑任务，可以先检查再执行，没有新情况时不打扰你。
- **飞书连接器**：连一次自己的飞书账号，任务就能通过官方 `lark-cli` 收发消息、处理云文档、表格和日程。
- **技能与记忆**：直接用你给 Agent 装好的技能；记住你的偏好和纠正，下个任务照着做。
- **文件留在本机**：代码和文件始终在你电脑上的工作目录里，用 Milo Cloud 时也一样。
- **自动更新**，浅色和深色主题，中文和英文界面。

## 支持的 Agent

<p>
  <a href="https://code.claude.com/docs/en/setup"><kbd>Claude Code</kbd></a> &nbsp;
  <a href="https://github.com/openai/codex"><kbd>Codex</kbd></a> &nbsp;
  <a href="https://deepseek-harness.github.io/deepseek-harness/"><kbd>DeepSeek Harness</kbd></a> &nbsp;
  <a href="https://x.ai/cli"><kbd>Grok Build</kbd></a> &nbsp;
  <a href="https://service.amilo.top/#pricing"><kbd><img src="web/public/favicon.svg" width="14" valign="middle" alt="" /> Milo Cloud</kbd></a>
</p>

装好任意一个命令行工具并登录，Milo 就能找到它，不用另外配置。

## 要花钱吗？

客户端免费。用你自己的 Agent 时，花的是你自己的订阅额度。

唯一收费的是可选的 [Milo Cloud](https://service.amilo.top/#pricing)：用 Google 登录就能用云端模型，不用管任何 API 密钥，每月 9.90 美元（也可以单次买 30 天）。不订阅也能用全部本机功能。

## 安装

到 [Releases](https://github.com/cherish-merry/milo/releases/latest) 下载：

- **macOS 12+**（Apple 芯片和 Intel）：`Milo-<版本>-mac.dmg`。安装包还没有公证，第一次打开时要在「系统设置 → 隐私与安全性」里点「仍要打开」，或者执行 `xattr -dr com.apple.quarantine /Applications/Milo.app`。
- **Windows**（x64）：`Milo-<版本>-windows-x64-setup.exe`。安装在当前用户下，SmartScreen 可能会让你确认一下。

数据存在 `~/.milo`（Windows 是 `%USERPROFILE%\.milo`），任务数据可以在「设置 → 通用」里换个位置。

## 从源码构建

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

<details>
<summary><b>目录结构</b></summary>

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
| `internal/prompt/` | 内置系统提示词 |
| `web/` | React + TypeScript + Vite 界面 |
| `desktop/` | Tauri 外壳，把 Go 后端作为 sidecar 启动 |

Milo Cloud 的服务端是单独的服务，不在本仓库。

</details>

## 安全

Agent 以启动 Milo 的用户身份运行，工作目录**不是**沙箱。本机接口只接受本机同源请求，不要把它暴露到网络上。发现安全漏洞请按 [SECURITY.md](SECURITY.md) 报告。

## 参与贡献

欢迎用中文或英文提 issue 和 pull request。小而聚焦的改动最容易合并；较大的功能请先开 issue 讨论。动手前请先读 [CONTRIBUTING.md](CONTRIBUTING.md)，并遵守 [行为准则](CODE_OF_CONDUCT.md)。

## 许可证

[Apache License 2.0](LICENSE)，第三方声明见 [NOTICE](NOTICE)。
