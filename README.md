<p align="center">
  <a href="https://service.amilo.top"><img src="web/public/favicon.svg" width="72" height="72" alt="Milo logo" /></a>
</p>

<h1 align="center">Milo · The Agent workbench</h1>

<p align="center"><b>Every agent, one workbench.</b><br/>Give a goal, watch it move, open the results — and start a group when one agent isn't enough.</p>

<p align="center">
  <a href="https://github.com/cherish-merry/milo/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/cherish-merry/milo?style=flat-square&color=5b4ff0" /></a>
  <a href="LICENSE"><img alt="License: Milo License" src="https://img.shields.io/badge/license-Milo%20License-5b4ff0?style=flat-square" /></a>
  <img alt="Platforms: macOS and Windows" src="https://img.shields.io/badge/macOS%20%7C%20Windows-5b4ff0?style=flat-square" />
</p>

<p align="center">
  <b>English</b> · <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="#two-ways-to-work">Two ways to work</a> ·
  <a href="#why-milo">Why Milo</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#features">Features</a> ·
  <a href="#faq">FAQ</a>
</p>

<p align="center">
  <img src=".github/readme/progress.webp" width="100%" alt="Milo working on a weekly report: the progress graph shows two outcomes running in parallel" />
</p>

**Milo** is a workbench for AI agents. Hand it a goal: it lists the outcomes you will get and starts right away. Progress is drawn as a graph, so you can see how far it got and where it's stuck. Finished files wait in one place, ready to check, and it only stops to ask when it needs your yes.

The work is done by agents you already use — **Claude Code**, **Codex**, **DeepSeek Harness** and **Grok Build**, on your own accounts — or by **Milo Cloud** if you'd rather not set any of them up. Milo handles everything around them: splitting the goal into outcomes, drawing progress, collecting files, waiting for approval, and running a group of roles. Code and files stay in a workspace on your computer.

## Two ways to work

| | **Start a task** | **Start a group** |
| --- | --- | --- |
| Best for | One job one agent can finish: a weekly report, a page fix, a data check | Bigger work that needs several roles: planning, research, code, review |
| How it runs | One agent splits your goal into outcomes and runs independent ones side by side | You tell the owner once; it splits the work, assigns roles and brings the results back |
| You stay in control by | Chiming in mid-run without stopping it; approving each command with *Allow once* | The owner checks what comes back before it reaches you; you can speak up in the group anytime |
| Delivers | Files, reports and checks attached to each outcome | Each role's results plus the owner's sign-off |

Both live on the same workbench; the sidebar shows what's running and what's waiting for you.

<p align="center">
  <img src=".github/readme/group.webp" width="100%" alt="A group owner assigning a planner, a researcher and an engineer, and checking each result" />
</p>

<p align="center"><sub>A group: the owner splits the work, assigns it, and checks it first.</sub></p>

## Why Milo

Ask an agent in a terminal to do something and the result depends on that one run. It may skip the plan or stop halfway, and a wall of logs makes it hard to tell how far it got. Switch to another agent and you explain everything again.

- **Every agent, one desk.** Pick Claude Code, Codex, DeepSeek, Grok or Milo Cloud in one place, and switch mid-task; Milo relays the conversation to the next one.
- **Give the goal, not the steps.** Say the result you want; it splits it into outcomes you can check.
- **Progress is a graph.** Not a wall of logs. Independent work runs side by side, and you see where it's stuck.
- **Results file themselves; you just sign off.** Files and reports attach to the outcome that produced them. It only stops for commands and decisions that need you.
- **One agent not enough? Start a group.** You're the boss, the owner leads, and whatever comes back is checked first.

## Quick start

1. Download from [Releases](https://github.com/cherish-merry/milo/releases/latest):
   - **macOS 12+**, Apple silicon and Intel: `Milo-<version>-mac.dmg`. The build is not notarized yet; on first launch, allow it in System Settings → Privacy & Security, or run `xattr -dr com.apple.quarantine /Applications/Milo.app`.
   - **Windows** (x64): `Milo-<version>-windows-x64-setup.exe`. Installs for the current user; SmartScreen may ask you to confirm.
2. Either sign in to Milo Cloud with Google, or install and sign in to any agent CLI; Milo finds it on its own.
3. Type your goal under *What do you want to accomplish?* and send it.

### What you need

| I want to… | You need |
| --- | --- |
| Look around, create roles and groups, set up automations | Nothing; it works right after install |
| Have agents do real work | A Milo Cloud sign-in, or one of [Claude Code](https://code.claude.com/docs/en/setup), [Codex](https://github.com/openai/codex), [DeepSeek Harness](https://deepseek-harness.github.io/deepseek-harness/) or [Grok Build](https://x.ai/cli) installed and signed in |
| Let tasks work with Feishu (Lark) messages, docs, sheets and calendars | Connect your own Feishu account once under Plugins → Connectors |

Your data lives in `~/.milo` (`%USERPROFILE%\.milo` on Windows). You can move task data in Settings → General.

<details>
<summary><b>Build from source</b></summary>

<br>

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
| `web/` | React + TypeScript + Vite UI |
| `desktop/` | Tauri shell that runs the Go backend as a sidecar |

</details>

## Features

| Area | What you get |
| --- | --- |
| **Desk** | Agent, model, reasoning effort and permissions in one panel when you start a task; switch agents mid-task and the conversation is relayed. |
| **Goals & outcomes** | A one-line goal becomes a few outcomes with acceptance criteria; files, reports and links attach to the outcome that produced them, with what was checked. |
| **Progress graph** | Outcomes and steps drawn live, parallel work side by side; one line at the top says what's running and when it last moved. |
| **Steering & approval** | Add a note anytime and it goes into the next step; commands show exactly what they'll do and wait for *Allow once* or *Deny*. |
| **Group chat** | A role is a job description bound to an agent; the owner splits, assigns and checks, and you can speak up in the group anytime. |
| **Automations** | Run tasks on a schedule, check first, and stay quiet when nothing changed. |
| **Connectors** | Connect your own Feishu account once; tasks can then work with messages, docs, sheets and calendars. |
| **Skills & memory** | Uses the skills you installed for your agents, and remembers your preferences and corrections for the next task. |
| **Desktop apps** | macOS and Windows clients with automatic updates, light and dark themes, English and Chinese. |

<p align="center">
  <img src=".github/readme/results.webp" width="100%" alt="Results panel listing the comparison sheet and the weekly report, ready to open" />
</p>

<p align="center"><sub>Results file themselves: open and check them anytime.</sub></p>

## FAQ

**What does it cost?**
The app is free. With your own agents you use your own subscriptions. Milo Cloud is an optional subscription ([pricing](https://service.amilo.top/#pricing)); every local feature works without it.

**Where do my code and files go?**
They stay in the workspace on your computer. With your own agents, each agent's own terms apply. With Milo Cloud, what the agent reads is sent to the cloud model, but files are not stored in the cloud; reading, writing and commands all run on your computer.

**How is this different from using Claude Code or Codex directly?**
Milo doesn't replace them; it puts them on one workbench. It splits the goal into outcomes, draws progress, collects files, waits for your sign-off, and lets several roles work together.

**When should I start a task, and when a group?**
Start a task when one agent can finish the job. Start a group when you want planning, building and review done by separate roles, or several agents working together.

**Is there a Linux app?**
Not yet; there are macOS and Windows clients. On Linux you can build from source and use it in the browser.

## Security

Agents run with the permissions of the user who starts Milo. The workspace is **not** a sandbox, and the local API only accepts same-origin requests from this machine; do not expose it to a network. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Contributing

Issues and pull requests are welcome in English or Chinese. Small, focused changes are the easiest to review; for larger features, open an issue first. Read [CONTRIBUTING.md](CONTRIBUTING.md) and follow the [Code of Conduct](CODE_OF_CONDUCT.md).

If Milo is useful to you, a star helps others find it.

## License

[Milo License](LICENSE): Apache License 2.0 with additional conditions. You can use, modify and self-host Milo freely, including inside your own company. Offering Milo as a hosted service to others or embedding it in a product you sell needs a commercial license, and interfaces built from Milo's UI code must keep the Milo name and logo. Contact miloservice@zohomail.cn for a commercial license. Versions up to v0.2.1 remain under Apache License 2.0. Third-party attributions are in [NOTICE](NOTICE).
