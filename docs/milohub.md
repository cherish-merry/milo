# MiloHub

MiloHub is the standalone registry for publishing and downloading immutable versions of Milo Flows and skills.

```bash
make milohub-build
MILOHUB_PUBLISH_TOKEN=change-me ./milohub-server -data "$HOME/.local/share/milohub" -port 8770
```

Open `http://127.0.0.1:8770`. Configure Milo with the MiloHub URL and the same token used for publishing (see [Milo configuration](#milo-configuration)).

Published semantic versions are immutable. The first release supports public discovery and authenticated publishing; organization/private access control is reserved in the package model but is not listed or downloadable without a future identity layer.

## Server options

| Option | Default | Meaning |
| --- | --- | --- |
| `-data` | `.milohub-data` | Data directory. Flows live in `packages/<namespace>/<name>/<version>.json`; skills in `skills/` as `<namespace>/<name>/<version>/` directories (`package.json` plus `files/`). |
| `-addr` | `127.0.0.1` | Listen host or IP. Use `0.0.0.0` (or `::`) to accept connections from other machines; put MiloHub behind HTTPS in that case so tokens are not sent in clear text. |
| `-port` | `8770` | Listen port. |
| `-insecure-open-publish` | off | Allow anyone to publish when `MILOHUB_PUBLISH_TOKEN` is unset. Local development only; a warning is logged at startup. |

Publishing requires `MILOHUB_PUBLISH_TOKEN`. Without it (and without `-insecure-open-publish`) MiloHub is read-only and `POST /api/v1/flows` returns `403`. Clients authenticate with `Authorization: Bearer <token>`; the scheme is case-insensitive, and a bare token without the `Bearer` scheme is rejected with `401`.

## HTTP API

| Request | Result |
| --- | --- |
| `GET /api/v1/flows?q=<text>` | Latest public version of every package, newest publication first. |
| `GET /api/v1/flows/{namespace}/{name}/versions` | All public versions of one package, highest version first: `{"versions": [...]}`. `404` when none exist. |
| `GET /api/v1/flows/{namespace}/{name}/{version}` | One package: `{"package": {...}}`. |
| `GET /api/v1/flows/{namespace}/{name}/{version}/download` | The same package as a JSON download. |
| `POST /api/v1/flows` | Publish `{"namespace","name","version","visibility","flow"}`. `409` if the version already exists. |

### Skills

Skills are published as zip archives (`{kind}` below is `skills`):

| Request | Result |
| --- | --- |
| `GET /api/v1/{kind}?q=<text>` | Latest public version of every package, newest publication first: `{"packages": [...]}` (without `readme`). |
| `GET /api/v1/{kind}/{namespace}/{name}/versions` | All public versions, highest first. |
| `GET /api/v1/{kind}/{namespace}/{name}/{version}` | One package with `readme` and its downloadable `files` (`name`, `digest`, `size`). |
| `GET /api/v1/{kind}/{namespace}/{name}/{version}/files/{file}` | Downloads one file. Clients must verify `size` and the `sha256:` digest. |
| `POST /api/v1/{kind}?namespace=&name=&version=[&visibility=]` | Publish; the request body is the zip (up to 50 MB). Same token rules and `409` as Flows. |

- **Skill**: the zip has `SKILL.md` at its root or inside a single top-level folder. The front matter `name` becomes the skill ID, `description` the summary and the body the README. The zip is stored unchanged as the single file `skill.zip`; Milo unpacks it with the same safety checks as a local import.

Each version is staged in a temporary directory and renamed into place, so a version either exists completely or not at all. A MiloHub without skill support answers these routes with its HTML index; Milo reports that MiloHub needs an upgrade.

Namespaces and names are 1–63 lowercase letters, digits, `.`, `_` or `-`. Versions must be lowercase [Semantic Versioning 2.0](https://semver.org) without build metadata (for example `1.2.0` or `1.2.0-rc.1`), so versions such as `1.0.0-RC` and `1.0.0-rc` cannot collide on case-insensitive file systems. "Latest" means the highest version by semver precedence (`1.0.0-rc.1` < `1.0.0` < `1.10.0`), not the most recently published one.

Each version is written to a temporary file, flushed to disk and then hard-linked to its final name, so a crash never leaves a half-written version behind and an existing version is never overwritten. Unreadable package files are skipped and logged. Error responses never include server paths; internal failures return a generic `500` and are logged on the server.

## Milo configuration

Milo reads the MiloHub URL and token from **Settings → General → MiloHub** (stored in `<data>/settings/milohub.json` with mode `0600`) and falls back to environment variables for any field left empty:

1. URL: the settings value, otherwise `MILOHUB_URL`, otherwise the address built into a packaged client (`MILO_MILOHUB_URL` at packaging time).
2. Token: the settings value, otherwise `MILOHUB_TOKEN`.

The settings API never returns the token, only `token_set`. Leaving the token field blank keeps the stored token; it can be cleared explicitly. A stored token is bound to the URL it was saved with: when the URL moves to a different origin (scheme, host or port) without a new token, or the URL is cleared, the stored token is deleted so it is never sent to another host. The packaged desktop app does not inherit shell environment variables, so configure the token in Settings there.

## Reusable package metadata

Every newly published Flow includes:

- `readme`: Markdown usage instructions shown before and after installation.
- `dependencies.skills`: stable Skill IDs, optional minimum versions, reasons, and the nodes that use them.
- `dependencies.cli`: executable names with optional minimum versions, reasons, and the nodes that use them.

Dependencies are declarative metadata for the user. Milo never executes commands named by a package and never installs dependencies silently.

Installing a package only updates a local Flow that was previously installed from, or published as, the same registry package (`source` registry, namespace and name). A local Flow that merely shares the title or ID is left untouched; the package is installed as a separate Flow with a unique ID and name.

A Flow published for the first time goes to namespace `local` with a name derived from its lowercased local ID. When that ID yields an empty or generic name (for example Flows with Chinese titles, whose IDs fall back to `flow`, `flow-2`, …), the name becomes `flow-<hash>` from the local ID and a random per-installation value (`<data>/settings/milohub-publisher`), so different users do not collide. Later versions reuse the recorded `source` name.

Every published version must include a README. When Milo publishes a local Flow that has no usage guide yet, it generates a basic one first.
