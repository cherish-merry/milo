# Security Policy

## Supported versions

Milo is in alpha. Security fixes are made on the `main` branch and included in the next release. Older releases do not receive backports.

| Version | Supported |
| --- | --- |
| `main` / latest release | Yes |
| Older releases | No |

## Reporting a vulnerability

**Please do not report security vulnerabilities in public issues, discussions, or pull requests.**

Report them privately through GitHub: go to the repository's **Security** tab and choose **Report a vulnerability** (GitHub private vulnerability reporting).

Please include:

- A description of the issue and its impact
- Steps to reproduce, or a proof of concept
- The affected version or commit, your OS, and the runner you used (Claude Code or Codex)

What to expect:

- We aim to acknowledge reports within 3 business days.
- We will keep you informed while we investigate and fix the issue.
- Once a fix is released, we will publish an advisory and credit you, unless you prefer to remain anonymous.

## Security model

Knowing what Milo does and does not protect against helps you judge whether something is a vulnerability.

**Milo is designed to:**

- Listen only on the loopback interface.
- Accept API requests only from the same origin on the local machine. The Host must be a loopback address (to block DNS rebinding), forwarding headers are rejected, and browser requests must be same-origin. Pages on other localhost ports are rejected too.
- Require an extra header for workspace-changing requests, and send `frame-ancestors 'self'` so the UI cannot be embedded by other sites.
- Map every tool approval to the exact pending request from the runner, with no session-wide or permanent grants.

**Milo does not provide:**

- An OS-level sandbox. Agents run with the permissions of the user who starts the backend, and the working directory is not an isolation boundary.
- Authentication or multi-tenant isolation. Do not expose the local API to a network.
- Encrypted storage for model connection keys. Keys saved in settings are stored in the data directory; protect that directory.

Reports that a bypass of the items under "designed to" is possible are in scope. Behavior that follows from the items under "does not provide" is generally out of scope, but we still welcome suggestions for hardening.
