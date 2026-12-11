# Mailsail

Open-source workspace for your own domain: mail, calendar, contacts, files and
native mobile apps. One codebase runs as a one-command self-hosted install and
as the hosted service.

> **Status: 0.0.1, an early release.** Mail (receiving over SMTP, Amazon
> SES, Resend or Cloudflare Email Routing; sending through an SMTP relay,
> SES, Resend or Postmark), the web client, JMAP, calendars and contacts
> (CalDAV/CardDAV), files, imports from Gmail and IMAP, the iOS, Android and
> Mac apps, backups and workspace export all work. Expect rough edges and
> breaking changes before 1.0.

## Quick start

```bash
docker compose up -d
```

Then open http://localhost:8080. See [docs/self-hosting.md](docs/self-hosting.md).

### One-click deploy

[![Deploy on Zenavo](https://zenavo.app/deploy-button.svg)](https://zenavo.app/deploy?image=ghcr.io/mailsail-app/mailsail:0.0.1)
[![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https://github.com/Mailsail-App/mailsail/tree/main/deploy/cloudflare)

Neither platform can receive mail on port 25, so mail comes in through
Cloudflare Email Routing and goes out through a relay (Amazon SES, Resend or
Postmark). Read [docs/zenavo.md](docs/zenavo.md) or
[docs/cloudflare.md](docs/cloudflare.md) first: both need a few values
(a PostgreSQL database, a master key) and a few steps after deploying.

Other ways: the [Helm chart](deploy/helm/mailsail/README.md), or the binaries
and image of each [release](https://github.com/Mailsail-App/mailsail/releases).

## Development

Requirements: Go (version in `go.mod`), Node 24 + pnpm, Docker.

```bash
make test              # unit tests
make test-integration  # + integration tests (PostgreSQL and MinIO via testcontainers)
make e2e               # Playwright: the web client and a JMAP library against a full server
make cover             # all tests with coverage thresholds
make lint vuln         # vet, staticcheck, eslint, tsc, govulncheck, pnpm audit
make build             # binary with embedded frontend -> bin/mailsail
```

Frontend dev server with hot reload (proxies API calls to a server on :8080):

```bash
pnpm --dir web dev
```

## Layout

| Path | Contents |
| --- | --- |
| `cmd/mailsail` | Entry point: `serve`, `migrate`, `admin`, `healthcheck` |
| `internal/` | Server modules (config, db, storage, queue, api, obs, …) |
| `migrations/` | goose SQL migrations, embedded in the binary |
| `web/` | React + TypeScript frontend |
| `apps/MailsailKit`, `apps/AppleShared` | Shared Swift core and views of the Apple apps |
| `apps/ios`, `apps/android`, `apps/macos` | Native iPhone, Android and Mac apps |
| `pushrelay/` | Push relay for the official apps |
| `deploy/` | Docker Compose files |
| `docs/` | User and operator documentation |
| `web/e2e/` | End-to-end tests (Playwright), run against `TestE2EServer` |

## Documentation

- [Self-hosting guide](docs/self-hosting.md)
- [Configuration reference](docs/configuration.md)
- [Troubleshooting](docs/troubleshooting.md)
- [JMAP for mail apps and scripts](docs/jmap.md)
- [Importing mail from Gmail and other providers](docs/importing.md)
- [Calendars and contacts (CalDAV / CardDAV)](docs/calendars.md)
- [Drive: files, share links and the trash](docs/drive.md)
- [Running Mailsail as a hosted service (control-plane API)](docs/hosting.md)
- [Phone and Mac apps, notifications](docs/mobile.md)
- [Performance: targets, measurements, tuning](docs/performance.md)
- [Deploying on Zenavo](docs/zenavo.md) and [on Cloudflare](docs/cloudflare.md)
- [Kubernetes (Helm chart example)](deploy/helm/mailsail/README.md)

## License

[AGPL-3.0](LICENSE). The Mailsail name and logo are not licensed with the code.
Contributions are welcome under the [Contributor License Agreement](CLA.md);
see [CONTRIBUTING.md](CONTRIBUTING.md).
