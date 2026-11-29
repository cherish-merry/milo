<p align="center">
  <a href="https://service.amilo.top"><img src="web/public/favicon.svg" width="80" height="80" alt="Milo logo" /></a>
</p>

<h1 align="center">Milo</h1>

<p align="center"><b>One workbench for your AI agents.</b><br/>Set the goal. Watch it move. Check the result.</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><strong>Download</strong></a> ·
  <a href="https://service.amilo.top">Website</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/cherish-merry/milo?color=5b4ff5" /></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-5b4ff5" /></a>
  <img alt="Platforms: macOS and Windows" src="https://img.shields.io/badge/macOS%20%7C%20Windows-5b4ff5" />
</p>

<p align="center">
  <picture>
    <source srcset=".github/readme/task-graph-dark.webp" media="(prefers-color-scheme: dark)" />
    <img src=".github/readme/task-graph.webp" width="100%" alt="Milo working on a weekly report: the progress graph shows two outcomes done and the anomaly report two steps in" />
  </picture>
</p>

Milo puts the agents you already use behind one interface. Hand it a goal: the agent lists the outcomes you will get, starts right away, and you watch the progress graph instead of a wall of logs. When it needs you, it asks in the conversation. When it is done, the files are waiting, ready to open.

It works with **Claude Code**, **Codex**, **DeepSeek Harness** and **Grok Build** on your own accounts, or with **Milo Cloud** if you'd rather not set up any of them.

## What you get

<table>
<tr>
<td width="50%" valign="middle">

### Progress at a glance

Every task is a short list of outcomes, each with acceptance criteria. The graph shows what is done, what is running and where it is stuck.

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-graph-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-graph.webp" alt="Progress graph of a task with five outcomes" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### Results, ready to open

Finished files, reports and links land in one place, attached to the outcome that produced them, together with what was checked.

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-results-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-results.webp" alt="Outcomes panel listing delivered files" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### Switch agents mid-task

Start with Claude Code, hand the next step to Codex, switch back. Milo relays the conversation so the next agent picks up where the last one stopped.

</td>
<td width="50%">
  <picture><source srcset=".github/readme/runtime-switch-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/runtime-switch.webp" alt="One conversation switching from Claude Code to Codex and back" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### Start a group. Be the boss.

Create roles, put them in a group, and give the goal to the owner. It splits the work, assigns it, and checks each result before it reaches you.

</td>
<td width="50%">
  <picture><source srcset=".github/readme/group-assign-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/group-assign.webp" alt="A group owner assigning work to a planner, a researcher and an engineer and accepting their results" width="100%" /></picture>
</td>
</tr>
<tr>
<td width="50%" valign="middle">

### You stay in control

Permission requests show the exact command and wait for you: allow this once, or deny. Nothing is granted for the whole session.

</td>
<td width="50%">
  <picture><source srcset=".github/readme/task-approve-dark.webp" media="(prefers-color-scheme: dark)" /><img src=".github/readme/task-approve.webp" alt="A permission request above the message box with Allow this time and Deny" width="100%" /></picture>
</td>
</tr>
</table>

**Also in the box:**

- **Automations**: run a task on a schedule, check first, and stay quiet when nothing changed.
- **Feishu (Lark) connector**: connect your own account once; tasks can then read and send messages, docs, sheets and calendar events through the official `lark-cli`.
- **Skills and memory**: uses the skills you installed for your agents, and remembers your preferences and corrections for the next task.
- **Your files stay local**: code and files live in a workspace on your computer, even when the agent runs in Milo Cloud.
- **Automatic updates**, light and dark themes, English and Chinese.

## Supported agents

<p>
  <a href="https://code.claude.com/docs/en/setup"><kbd>Claude Code</kbd></a> &nbsp;
  <a href="https://github.com/openai/codex"><kbd>Codex</kbd></a> &nbsp;
  <a href="https://deepseek-harness.github.io/deepseek-harness/"><kbd>DeepSeek Harness</kbd></a> &nbsp;
  <a href="https://x.ai/cli"><kbd>Grok Build</kbd></a> &nbsp;
  <a href="https://service.amilo.top/#pricing"><kbd><img src="web/public/favicon.svg" width="14" valign="middle" alt="" /> Milo Cloud</kbd></a>
</p>

Install one of the CLIs and sign in, and Milo finds it. Nothing else to configure.

## What does it cost?

The app is free. With your own agents, you use your own subscriptions.

[Milo Cloud](https://service.amilo.top/#pricing) is the optional paid part: sign in with Google and use the cloud models without managing any API keys, for US$9.90 a month (or 30 days at a time). Every local feature works without it.

## Install

Download from [Releases](https://github.com/cherish-merry/milo/releases/latest):

- **macOS 12+**, Apple silicon and Intel: `Milo-<version>-mac.dmg`. The build is not notarized yet; on first launch, allow it in System Settings → Privacy & Security, or run `xattr -dr com.apple.quarantine /Applications/Milo.app`.
- **Windows** (x64): `Milo-<version>-windows-x64-setup.exe`. Installs for the current user; SmartScreen may ask you to confirm.

Your data lives in `~/.milo` (`%USERPROFILE%\.milo` on Windows). You can move task data in Settings → General.

## Build from source

You need Go 1.26+, Node.js 24.x, npm and `make`.

```bash
git clone https://github.com/cherish-merry/milo.git
cd milo
make build
npm --prefix web ci
make web-dev        # backend on :8766, UI on http://localhost:1420
```

On Windows, `make` is not needed: `powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1` builds everything and serves it at <http://127.0.0.1:8766>.

The client connects to Milo Cloud at `https://service.amilo.top` by default. To use your own inference service, build with `make build MILO_SERVER_URL=http://127.0.0.1:8800`.

<details>
<summary><b>Project layout</b></summary>

| Path | What lives there |
| --- | --- |
| `cmd/milo/` | Entry point: `milo serve` (development), `milo app` (desktop sidecar) |
| `internal/server/` | Local HTTP API for tasks, groups, automations, connectors and settings |
| `internal/task/` | Task document, outcomes, progress, deliverables and git change tracking |
| `internal/runner/` | Claude Code, Codex, DeepSeek and Grok adapters, permissions, model settings |
| `internal/remoteturn/`, `internal/toolbridge/`, `internal/executor/` | Milo Cloud client: cloud agent turns, tool calls back to your workspace |
| `internal/team/` | Roles and group chats |
| `internal/automation/` | Scheduled automations |
| `internal/memory/`, `internal/skillsync/` | Long-term memory and optional skill sync to Milo Cloud |
| `internal/prompt/` | Built-in system prompts |
| `web/` | React + TypeScript + Vite UI |
| `desktop/` | Tauri shell that runs the Go backend as a sidecar |

The Milo Cloud server is a separate service and is not part of this repository.

</details>

## Security

Agents run with the permissions of the user who starts Milo. The workspace is **not** a sandbox, and the local API only accepts same-origin requests from this machine; do not expose it to a network. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Contributing

Issues and pull requests are welcome in English or Chinese. Small, focused changes are the easiest to review; for larger features, open an issue first. Read [CONTRIBUTING.md](CONTRIBUTING.md) and follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

[Apache License 2.0](LICENSE). Third-party attributions are in [NOTICE](NOTICE).
