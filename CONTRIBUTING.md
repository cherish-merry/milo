# Contributing to Milo

Thanks for your interest in Milo! This guide explains how to set up a development environment and get a change merged. Issues and pull requests are welcome in English or Chinese.

## Ways to contribute

- **Report a bug**: [open a bug report](https://github.com/milo-dev/milo/issues/new/choose) with steps to reproduce.
- **Suggest a feature**: open a feature request and describe the problem you want solved, not only the solution.
- **Improve the docs**: fixes, clarifications, and English translations of the Chinese guides are very welcome.
- **Send code**: pick an issue labeled `good first issue` or `help wanted`, or open an issue first for larger changes so we can agree on the approach.

Security issues must **not** be reported in public issues. See [SECURITY.md](SECURITY.md).

## Development setup

Requirements:

- Go 1.26 or later, `make`
- Node.js 24.15 or later (24.x), npm
- An authenticated [Claude Code](https://code.claude.com/docs/en/setup) or Codex CLI, to run real tasks
- Optional: Rust toolchain, only to build the macOS desktop client

```bash
make build                 # builds ./milo
npm --prefix web ci
./milo serve -data "$HOME/.local/share/milo-dev" -project . -port 8766
npm --prefix web run dev   # in another terminal, then open http://localhost:1420
```

Use a separate `-data` directory for development so you don't mix it with your everyday data. See [Getting started](docs/getting-started.md) for ports and proxy settings.

## Project layout

| Path | What lives there |
| --- | --- |
| `cmd/milo/` | Milo entry point (`milo serve`, `milo app`) |
| `cmd/flowhub/` | FlowHub entry point |
| `internal/server/` | Local HTTP API: tasks, Flows, automations, connectors, settings |
| `internal/task/` | Outcome-driven tasks: task document, plan scheduling, checks, deliverables, git changes |
| `internal/flow/` | Flow definition and the local Flow library (revisions, import and export) |
| `internal/runner/` | Claude Code and Codex adapters, tool approvals, model settings |
| `internal/automation/` | Scheduled automations and cron parsing |
| `internal/prompt/` | Built-in system prompts and user overrides |
| `internal/flowhub/` | FlowHub registry and HTTP server |
| `web/` | Web UI (React, TypeScript, Vite) |
| `desktop/` | Tauri desktop shell |
| `docs/` | Architecture and user guides |

## Before you open a pull request

Run the same checks as CI:

```bash
test -z "$(gofmt -l cmd internal)"
go vet ./...
go build ./...
npm --prefix web run build
git diff --check
```

For UI changes, also run the browser layout tests (requires Google Chrome) and attach screenshots of light and dark mode to the pull request:

```bash
PLAYWRIGHT_PORT=1422 npm --prefix web run test:layout
```

UI code must use the semantic design tokens in `web/src/styles/theme.css` (`--milo-*`). Don't hard-code colors; spacing uses multiples of 4; animations only change `transform` and `opacity` and respect `prefers-reduced-motion`. See [web/README.md](web/README.md#设计语言).

## Commit messages

We use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat: show token usage per outcome
fix: keep the composer draft when switching tasks
docs: translate the architecture guide
```

Common types: `feat`, `fix`, `docs`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`.

## Pull request process

1. Fork the repository and create a branch from `main`.
2. Keep each pull request focused on one change. Update docs and `CHANGELOG.md` (under **Unreleased**) when behavior changes.
3. Fill in the pull request template, including how you verified the change.
4. A maintainer will review your pull request. Please respond to feedback; we squash-merge once it is approved and CI passes.

## License of contributions

By submitting a contribution, you agree that it is licensed under the [Apache License 2.0](LICENSE), the same license as the project, as described in section 5 of the license.

## Code of Conduct

Everyone participating in this project is expected to follow our [Code of Conduct](CODE_OF_CONDUCT.md).
