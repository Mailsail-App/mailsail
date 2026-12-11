# Mailsail

Open-source workspace for your own domain: mail, calendar, contacts, files and
native mobile apps. One codebase runs as a one-command self-hosted install and
as the hosted service.

> **Status: early development.** Milestones M0–M3 are in place: the
> engineering skeleton, workspaces, accounts, sign-in (passwords, two-step,
> passkeys), domains with DNS checks, mailboxes, receiving mail over SMTP or
> through Amazon SES / Resend (with SPF/DKIM/DMARC checks, junk filtering,
> threading and search), and sending through an SMTP relay, Amazon SES,
> Resend or Postmark, with retries, bounce handling, a suppression list and a
> daily limit. Sending is available through the REST API; the mail client
> comes next.

## Quick start

```bash
docker compose up -d
```

Then open http://localhost:8080. See [docs/self-hosting.md](docs/self-hosting.md).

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
- [Kubernetes (Helm chart example)](deploy/helm/mailsail/README.md)

## License

[AGPL-3.0](LICENSE). The Mailsail name and logo are not licensed with the code.
Contributions are welcome under the [Contributor License Agreement](CLA.md);
see [CONTRIBUTING.md](CONTRIBUTING.md).
