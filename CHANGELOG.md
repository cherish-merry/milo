# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). While Milo is below 1.0, minor releases may include breaking changes.

## [Unreleased]

First public version, to be released as 0.1.0.

### Added

- Windows support for the backend and the web UI: file locks, symlink-safe opens, process-tree cancellation, shells and data locations now have Windows implementations, and `scripts/run-windows.ps1` builds and starts the server with the embedded UI.
- Windows desktop installer (Tauri + NSIS) built by `scripts/package-windows.ps1` or the Desktop (Windows) workflow. npm-installed `claude`, `codex` and `lark-cli` run without going through `cmd.exe`, the Feishu connector installs the Windows `lark-cli.exe`, and the workspace picker uses the native folder dialog.
- Outcome-driven tasks: the agent proposes a plan of verifiable outcomes; nothing runs until you confirm.
- Per-outcome scheduling in dependency order within one runner session, with queued messages while work is in progress.
- Outcome results (delivered / needs you / limits) with folded technical details, deliverables, and observed git changes.
- Delivery checks, including checks owned by the user and checks that require approval.
- Claude Code and Codex runners, with per-request tool approvals and permission modes.
- Flow library: reference flows made of steps and links, revisions, import and export, and saving a delivered task as a Flow.
- MiloHub: a self-hosted registry for sharing Flows and skills.
- Automations: scheduled tasks with quiet-when-idle, pre-checks, and webhook notifications.
- Plugins page for browsing locally installed skills.
- Feishu connector: connect your own Feishu account via the official `lark-cli` (installed on demand from the official release and verified by checksum), with in-chat authorization cards for missing permissions and a Feishu morning brief automation template.
- Light and dark themes, English and Chinese UI.
- macOS desktop client built with Tauri.
- Inference service sign-in is decided by the service: the client reads `GET /api/auth/methods` and shows Google sign-in and/or a token field. Milo's local features need no sign-in. The dispatch admin console gains a Settings view for Google login (client ID, secret, public URL, allowed domains, token lifetime) and for turning token login on or off; changes apply immediately.
- Feishu app credentials are never built into the code or the installer; the Feishu connector reuses the local `lark-cli` app or registers one, and the credentials stay in the local `lark-cli` config.

[Unreleased]: https://github.com/milo-dev/milo/commits/main
