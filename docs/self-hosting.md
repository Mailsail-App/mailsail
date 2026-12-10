# Self-hosting guide

Mailsail runs anywhere Docker does: one stateless app container, PostgreSQL,
and a place to keep blobs (a local volume by default, or any S3-compatible
store).

> Mailsail is in early development (milestone M0). The stack starts and
> reports its health; mail features arrive with later milestones.

## Requirements

- A Linux host (amd64 or arm64) with Docker and the Compose plugin
- 2 vCPU / 4 GB RAM is the reference size

## Start

```bash
git clone https://github.com/Mailsail-App/mailsail.git
```

```bash
cd mailsail && docker compose up -d
```

This builds the image and starts three services:

| Service | Role |
| --- | --- |
| `keygen` | Runs once: creates the master key in the `secrets` volume if there is none |
| `postgres` | PostgreSQL 17 (not exposed outside the compose network) |
| `app` | Mailsail on port 8080 |

Open http://localhost:8080. The page shows whether the database and object
storage are reachable.

## Settings

Put overrides in a `.env` file next to `compose.yaml`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `MAILSAIL_PORT` | `8080` | Host port for the web UI and APIs |
| `POSTGRES_PASSWORD` | `mailsail` | Database password. Set before first start; changing it later requires changing it in PostgreSQL too |
| `MAILSAIL_IMAGE` | `mailsail:local` | Use a published image instead of the local build |

All application settings are listed in the [configuration reference](configuration.md).

## First run

Open the address in a browser. A new installation shows an install wizard
that creates your workspace and the first owner account; it works exactly
once. Then:

1. **Admin → Domains → Add domain.** Mailsail lists the MX, SPF, DKIM and
   DMARC records to create at your DNS provider and checks them every 5
   minutes for the first day (hourly afterwards). The domain becomes active
   when MX, SPF and DKIM are correct.
2. **Admin → Members** to add people, **Admin → Mailboxes and aliases** to
   give them addresses.
3. Each person can turn on two-step sign-in, add passkeys and create app
   passwords under **Account security** (their initial, bottom left).

Before inviting anyone, set `MAILSAIL_PUBLIC_URL` to the address people will
use (for example `https://mail.example.com`): passkeys are tied to that host
name. Behind a reverse proxy, also set `MAILSAIL_TRUSTED_PROXIES` to the
proxy's address so sign-in limits and the audit log see real client IPs.
Serve Mailsail over HTTPS for anything but local testing.

## Blobs in S3 / MinIO

To use the bundled MinIO instead of the local volume, set
`MINIO_ROOT_PASSWORD` in `.env` and start with the override file:

```bash
docker compose -f compose.yaml -f deploy/docker-compose.s3.yml up -d
```

For an external S3-compatible service (AWS S3, Cloudflare R2, …) set the
`MAILSAIL_STORAGE_S3_*` variables on the `app` service instead.

## What to back up

| Volume | Contents | If lost |
| --- | --- | --- |
| `mailsail_pgdata` | Database | All metadata is gone |
| `mailsail_data` | Blobs (raw messages, attachments, files) | Message bodies and files are gone |
| `mailsail_secrets` | Master key | Secrets stored in the database (relay credentials, TOTP secrets) can no longer be decrypted |

A built-in backup command is planned; until then, back up the three volumes.

## Upgrading

Pull the new code or image and run `docker compose up -d --build` again.
Database migrations are applied automatically at startup; several instances
starting together coordinate through a database lock.

## Health endpoints

| Endpoint | Meaning |
| --- | --- |
| `GET /healthz` | The process is alive (always 200 while it runs) |
| `GET /readyz` | 200 when the database and object storage are usable, otherwise 503 with the failing check named |
| `GET /metrics` | Prometheus metrics. **Not authenticated**: do not expose this path to the internet; block it at your reverse proxy |
