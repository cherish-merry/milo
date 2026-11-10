<p align="center">
  <img src="web/public/favicon.svg" width="88" height="88" alt="Milo logo" />
</p>

<h1 align="center">Milo</h1>

<p align="center"><b>Outcomes, not replies.</b><br/>An open-source AI work companion that plans in outcomes you can check, delivers them one by one, and turns what worked into reusable flows.</p>

<p align="center">
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" /></a>
  <img alt="Status: alpha" src="https://img.shields.io/badge/status-alpha-orange.svg" />
  <a href="README.zh-CN.md">简体中文</a>
</p>

---

Most AI tools are built around a conversation: when the reply ends, the work is "done". Milo is built around **outcomes**. You describe a goal, the agent proposes a plan made of outcomes you can verify yourself, and once you confirm, Milo schedules them one at a time. Every result, file and code change is attached to the outcome that produced it, and delivery checks run before anything is called finished.

Milo runs on your machine and drives the agent CLI you already use (Claude Code or Codex). Your code, files and credentials stay local.

## Features

- **Outcome-driven tasks**: the agent plans in outcomes, each with an expected result and acceptance criteria you can verify without reading code. Nothing starts until you confirm the plan.
- **One outcome at a time**: Milo schedules outcomes in dependency order inside a single agent session. You can keep chatting while it works; messages are queued.
- **Results you can audit**: each outcome reports what you got, what needs you, and its limits. Technical details, deliverables and the git changes Milo observed are folded underneath.
- **Delivery checks**: unit tests, reviews, merges and self-tests are tracked as checks. Checks that need your approval or confirmation pause and wait for you.
- **Reusable flows**: save a delivered task as a Flow (steps plus links) and reference it next time. Flows are recommendations, not permissions.
- **FlowHub**: an optional self-hosted registry for sharing Flows and skills across a team.
- **Feishu connector**: connect your own Feishu (Lark) account once, and every task can work in Feishu on your behalf through the official `lark-cli`. Missing permissions show up as an authorization card in the chat.
- **Automations**: run tasks on a schedule, with quiet-when-idle, pre-checks and webhook notifications.
- **Real permission prompts**: tool approvals map to the exact request the runner made: allow once or deny. Nothing is granted for the whole session or forever.
- **Local first**: the web UI, a Go backend and a macOS desktop client. The API only accepts same-origin requests from the local machine.

## Quick start

You need Go 1.26+, Node.js 24.15+ (24.x), `make`, and an authenticated [Claude Code](https://code.claude.com/docs/en/setup) (`claude`) or Codex CLI (`codex`).

```bash
git clone https://github.com/milo-dev/milo.git
cd milo
make build
npm --prefix web ci
```

Start the backend:

```bash
mkdir -p "$HOME/.local/share/milo"
./milo serve -data "$HOME/.local/share/milo" -project . -port 8766
```

In a second terminal, start the web UI:

```bash
npm --prefix web run dev
```

Open <http://localhost:1420>. To use other ports, see [Getting started](docs/getting-started.md) (Chinese).

### Windows

The backend and the web UI build and run on Windows. The `make` targets are
Unix-oriented, so use the PowerShell script instead:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/run-windows.ps1
```

It builds the UI into the embedded bundle, compiles `milo.exe` with `-tags miloui`, and
serves everything from <http://127.0.0.1:8766>. Pass `-Port`, `-Data` or `-SkipWeb` to
change the port, the data directory (default `.milo-data`), or to reuse an existing UI
build. `go` and `npm` must be on `PATH`; commands that agents run default to a POSIX
shell when one is installed (Git Bash) and fall back to `cmd.exe`, and `MILO_SHELL`
overrides the choice. Claude Code, Codex and `lark-cli` installed through npm work as
well: Milo starts the program behind their `.cmd` wrappers directly.

To build a desktop installer (Tauri + NSIS), run `scripts/package-windows.ps1` on Windows
or the **Desktop (Windows)** GitHub workflow. See [Windows client](docs/desktop-windows.md)
(Chinese).

## How it works

```
 You ── goal ──▶ Agent proposes outcomes ──▶ You confirm
                                                │
              ┌─────────────────────────────────┘
              ▼
   Milo schedules outcome 1 ──▶ result · deliverables · git changes
   Milo schedules outcome 2 ──▶ ...
              │
              ▼
   Delivery checks ──▶ Delivered ──▶ (optional) save as a Flow
```

| Component | Path | Role |
| --- | --- | --- |
| Web UI | `web/` | React + TypeScript + Vite task workspace |
| Server | `internal/server/` | Local HTTP API for tasks, Flows, automations, connectors and settings |
| Tasks | `internal/task/` | Task document, outcome scheduling, delivery checks, deliverables, git change tracking |
| Flows | `internal/flow/` | Flow definition and the local Flow library |
| Runners | `internal/runner/` | Claude Code and Codex adapters, tool approvals, model settings |
| Automations | `internal/automation/` | Scheduled automations |
| CLI | `cmd/milo/` | `milo serve` for development, `milo app` for the desktop client |
| FlowHub | `cmd/flowhub/`, `internal/flowhub/` | Optional registry for sharing Flows and skills |
| Desktop | `desktop/` | Tauri shell that runs the Go backend as a sidecar |

Read the [architecture](docs/architecture.md) for the full design.

## Roadmap

Milo is in **alpha**. Interfaces and data formats may change between releases.

- [x] Outcome-driven tasks with plan confirmation and per-outcome scheduling
- [x] Claude Code and Codex runners, tool approvals, delivery checks
- [x] Flow library, FlowHub, automations, macOS desktop client
- [x] Feishu connector
- [ ] **Remote mode**: cloud inference plus local execution, so Milo works without a local agent CLI
- [ ] Wider model choice, with per-task token usage and cost tracking
- [ ] More connectors (issue trackers, code hosting, design tools)
- [ ] Windows and Linux desktop clients, auto-update
- [ ] English documentation for every guide

Have an idea? [Open a feature request](https://github.com/milo-dev/milo/issues/new/choose).

## Documentation

- [Getting started](docs/getting-started.md): build, run, your first task, security boundaries
- [Architecture](docs/architecture.md): task document, scheduling, runners, permissions
- [Remote inference](docs/remote-inference.md) (Chinese): agents run on shared inference servers; files and commands stay on your computer
- [Web UI development](web/README.md): UI contracts, local HTTP API, design tokens
- [FlowHub](docs/flowhub.md): self-hosted Flow and skill registry
- [macOS desktop client](docs/desktop-macos.md): packaging, signing, distribution

The in-depth guides are currently in Chinese. Translations are welcome.

## Security

Milo runs agents with the permissions of the user who starts the backend. The working directory is **not** a sandbox, and the local API is not meant to be exposed to a network. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request, and follow our [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Milo is licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for third-party attributions.
