<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
    <img src="docs/brand/logo.svg" alt="Mailsail" width="300">
  </picture>
</p>

<p align="center">
  <b>Mail, calendars, contacts and files for your team, on your own domain.</b><br>
  Open source. Self-host it with one command, or run it as a hosted service.
</p>

<p align="center">
  <a href="https://github.com/Mailsail-App/mailsail/releases"><img alt="Release" src="https://img.shields.io/github/v/release/Mailsail-App/mailsail?include_prereleases&label=release"></a>
  <a href="https://github.com/Mailsail-App/mailsail/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/Mailsail-App/mailsail/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
</p>

<p align="center">
  <b>English</b> · <a href="README.zh-CN.md">简体中文</a>
</p>

---

> [!NOTE]
> **0.1.0 is an early release.** Everything below works and is tested, but
> expect rough edges and breaking changes before 1.0.

## Features

**Mail**
- Receive over SMTP, or through Amazon SES, Resend or Cloudflare Email
  Routing where port 25 is blocked.
- Send through an SMTP relay, Amazon SES, Resend or Postmark, with retries,
  bounce handling, a suppression list and sending limits.
- SPF, DKIM and DMARC checks, junk filtering, threads, rules, vacation
  replies, and full-text search (Chinese and Japanese included).
- Import from Google Takeout (mail, calendars, contacts and Drive), .mbox,
  .eml, .ics and .vcf files, or any IMAP server.

**Beyond mail**
- Calendars with invitations, shared calendars and reminders; free/busy
  lookup and "find a time"; meeting rooms booked by inviting them; contacts.
  Both sync with any CalDAV / CardDAV app.
- Drive: files and folders shared with people and groups as viewers or
  editors, a "Shared with me" view, share links and a trash.
- Groups that double as mailing lists, and mailbox delegation with a
  `Sender:` line naming who wrote.
- Booking pages where people outside the workspace book time with you.
- An AI assistant in the web client (Anthropic or any OpenAI-compatible
  model, with your own key), and an MCP server so Claude, ChatGPT and other
  AI tools can use your mail and calendar with the access you give them.

**Clients**
- A fast web client in 12 languages: English, Simplified and Traditional
  Chinese, Japanese, Korean, German, Spanish, French, Italian, Brazilian
  Portuguese, Russian and Turkish. It notifies of new mail even with no tab
  open (Web Push, encrypted to the browser).
- Native iPhone, Android and Mac apps with push notifications. They go
  through a relay that holds none of your keys. Get them on the
  [App Store](https://apps.apple.com/app/id6846182663),
  [Google Play](https://play.google.com/store/apps/details?id=app.mailsail.android)
  and [mailsail.app/download](https://mailsail.app/download) (Mac).
- IMAP and SMTP for any mail app (Apple Mail, Outlook, Thunderbird…),
  which set themselves up from an email address and an app password.
- [JMAP](https://jmap.io) for other mail apps and for scripts.

**For administrators**
- Workspaces, members, domains with DNS checks, mailboxes and aliases.
- Sign-in with passwords, two-step codes, passkeys and app passwords, or
  single sign-on through any OpenID Connect provider, with SCIM 2.0
  provisioning of people and groups.
- Security policies: required two-step sign-in, workspace-wide switches
  for share links and delegation, content rules that stop outgoing card
  and ID numbers, and signing a member out everywhere.
- Retention rules and legal holds, with mbox export of held mail.
- Built-in backup and restore, workspace export, an audit log,
  Prometheus metrics and traces.
- A single Go binary with PostgreSQL. A mailbox of a million messages lists
  in 6 ms and searches in under 300 ms; the server idles at about 60 MB
  ([measurements](docs/performance.md)).

## Quick start

You need Docker. Clone the repository:

```bash
git clone https://github.com/Mailsail-App/mailsail.git && cd mailsail
```

Start Mailsail and PostgreSQL with the released image:

```bash
MAILSAIL_IMAGE=ghcr.io/mailsail-app/mailsail:0.1.0 docker compose up -d
```

Open http://localhost:8080. The setup wizard creates your workspace and the
first account. Then add your domain under **Admin → Domains** and create the
DNS records it lists. The [self-hosting guide](docs/self-hosting.md) covers
the rest: receiving and sending mail, TLS, backups and upgrades.

Leave out `MAILSAIL_IMAGE=…` to build the image from source instead.

## Deploy

| Where | How |
| --- | --- |
| Your own server | Docker Compose, as above: [self-hosting guide](docs/self-hosting.md) |
| Kubernetes | `helm install mailsail oci://ghcr.io/mailsail-app/charts/mailsail --version 0.1.0`: [chart README](deploy/helm/mailsail/README.md) |
| Zenavo | [![Deploy on Zenavo](https://zenavo.app/deploy-button.svg)](https://zenavo.app/deploy?image=ghcr.io/mailsail-app/mailsail:0.1.0) [guide](docs/zenavo.md) |
| Cloudflare | [![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https://github.com/Mailsail-App/mailsail/tree/main/deploy/cloudflare) [guide](docs/cloudflare.md) |
| Anything else | Binaries for Linux and macOS, and the image `ghcr.io/mailsail-app/mailsail` (amd64, arm64), on the [releases page](https://github.com/Mailsail-App/mailsail/releases) |

Zenavo and Cloudflare cannot receive mail on port 25, so there mail comes in
through Cloudflare Email Routing. Read their guide before you click: you
need a PostgreSQL database, a master key and a few steps after deploying.

## Documentation

| Topic | |
| --- | --- |
| Running it | [Self-hosting](docs/self-hosting.md) · [Configuration](docs/configuration.md) · [Troubleshooting](docs/troubleshooting.md) · [Deliverability reports](docs/deliverability.md) · [Performance](docs/performance.md) · [Releasing](docs/releasing.md) |
| Platforms | [Zenavo](docs/zenavo.md) · [Cloudflare](docs/cloudflare.md) · [Kubernetes](deploy/helm/mailsail/README.md) |
| Using it | [The web client](docs/web-client.md) · [Importing mail](docs/importing.md) · [Calendars and contacts](docs/calendars.md) · [Drive](docs/drive.md) · [Groups and delegation](docs/groups.md) · [Phone and Mac apps](docs/mobile.md) · [Mail apps (IMAP and SMTP)](docs/imap.md) · [Webhooks](docs/webhooks.md) |
| Administering it | [Admin pages, members, aliases and the audit log](docs/admin.md) · [AI assistant](docs/ai.md) · [Single sign-on and SCIM](docs/sso.md) · [Security policies](docs/security-policies.md) · [Retention and legal holds](docs/compliance.md) |
| Building on it | [JMAP for apps and scripts](docs/jmap.md) · [MCP for AI tools](docs/mcp.md) · [Hosted service and control-plane API](docs/hosting.md) |

## Development

Requirements: Go (version in `go.mod`), Node 24 with pnpm, and Docker.

```bash
make test              # unit tests
make test-integration  # + integration tests (PostgreSQL and MinIO in containers)
make e2e               # Playwright: the web client and a JMAP library against a full server
make cover             # all tests with coverage thresholds
make lint vuln         # vet, staticcheck, eslint, tsc, govulncheck, pnpm audit
make test-perf         # performance targets (about 15 minutes)
make build             # binary with the web client built in -> bin/mailsail
```

Web client with hot reload (passes API calls to a server on :8080):

```bash
pnpm --dir web dev
```

<details>
<summary>Repository layout</summary>

| Path | Contents |
| --- | --- |
| `cmd/mailsail` | The binary: `serve`, `migrate`, `admin`, `backup`, `restore`, `healthcheck` |
| `internal/` | Server modules (mail, jmap, auth, calendar, drive, api, db, storage, …) |
| `migrations/` | SQL migrations, built into the binary |
| `web/` | React + TypeScript web client; `web/e2e/` has the end-to-end tests |
| `apps/` | Native iPhone, Android and Mac apps, and their shared Swift code |
| `pushrelay/` | Push relay for the official apps |
| `deploy/` | Docker Compose files, Helm chart, Cloudflare Workers |
| `docs/` | User and operator documentation |

</details>

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md)
first; contributions are accepted under the
[Contributor License Agreement](CLA.md).

## License

[AGPL-3.0](LICENSE). The Mailsail name and logo are not licensed with the code.
