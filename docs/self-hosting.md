# Self-hosting guide

Mailsail runs anywhere Docker does: one stateless app container, PostgreSQL,
and a place to keep blobs (a local volume by default, or any S3-compatible
store).

> Mailsail is in early development (milestone M2). It receives mail, over
> SMTP or through a relay; sending, the web mail client, calendar and
> contacts arrive with later milestones.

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
| `app` | Mailsail: web UI and APIs on port 8080, inbound SMTP on port 25 |

Open http://localhost:8080. The page shows whether the database and object
storage are reachable.

## Settings

Put overrides in a `.env` file next to `compose.yaml`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `MAILSAIL_PORT` | `8080` | Host port for the web UI and APIs |
| `MAILSAIL_SMTP_PORT` | `25` | Host port for inbound SMTP. Other servers only deliver to port 25; change it for local testing or when you receive through a relay only |
| `MAILSAIL_SMTP_HOSTNAME` | the mail host | Name the SMTP server greets with |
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

## Receiving mail

Mail reaches Mailsail in one of two ways. You can use both at once.

### Directly over SMTP

1. Add your domain under **Admin → Domains** and create the DNS records it
   lists. The MX record points at `MAILSAIL_MAIL_HOST`; that name must
   resolve to this server.
2. Make sure port 25 on the server is reachable from the internet. Many
   home connections and some cloud providers (AWS, GCP, Azure, DigitalOcean
   by default) block it; ask the provider to lift the block, or use a relay.
3. Create mailboxes under **Admin → Mailboxes and aliases**.

Mail to an address that does not exist is refused during the SMTP
conversation (`550 5.1.1`), so nobody else ends up sending bounces. Messages
over 25 MB are refused with `552`. While the database or blob storage is
unavailable, senders get `451` and retry later; nothing is half stored.

To offer STARTTLS, mount a certificate and key and set
`MAILSAIL_SMTP_TLS_CERT_FILE` and `MAILSAIL_SMTP_TLS_KEY_FILE` (see the
[configuration reference](configuration.md#inbound-smtp)). The certificate
must name `MAILSAIL_SMTP_HOSTNAME`.

### Through a relay (Amazon SES or Resend)

If port 25 is not an option, let a relay service receive the mail and
forward it to Mailsail over HTTPS. Under **Admin → Receiving** click **Add
relay**; the page then shows the webhook URL to give the relay.

- **Amazon SES**: create a receipt rule for your domain with an **SNS**
  action, encoding **Base64**, publishing to a topic. Enter that topic's ARN
  in Mailsail, then subscribe the webhook URL (HTTPS protocol) to the topic.
  Mailsail checks the SNS signature, accepts only that topic, and confirms
  the subscription on its own. SNS carries messages up to 150 KB; larger
  ones (which SES can only deliver through S3) are not supported yet and
  are dropped with a warning in the log.
- **Resend**: enter an API key and, after creating a webhook for the
  `email.received` event pointing at the webhook URL, its signing secret
  (`whsec_…`). Mailsail verifies each webhook and downloads the message
  with the API key.

`MAILSAIL_PUBLIC_URL` must be the HTTPS address the relay can reach.
Webhooks with a wrong or missing signature get `401` and store nothing. API
keys and secrets are stored encrypted with the master key.

The relay's own SPF/DKIM/DMARC and spam verdicts are used for messages that
arrive this way, since the relay saw the original connection.

### Authentication and junk mail

Every message gets SPF, DKIM and DMARC results, stored with it. Messages
that fail DMARC where the sender's policy is `reject` or `quarantine`, and
messages that look like spam (failed checks, missing standard headers, a
relay's spam or virus verdict), go to the **Junk** folder rather than being
refused. Unreachable DNS never counts against a message.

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

Mail-related metrics:

| Metric | Meaning |
| --- | --- |
| `mailsail_inbound_messages_total{source,result}` | Messages received over `smtp`, `ses` or `resend`, by result: `accepted`, `rejected` or `deferred` at the door, then `delivered` or `junk` once filed |
| `mailsail_inbound_filing_seconds{source}` | Time from acceptance to the message being visible in its mailbox |
| `mailsail_relay_webhooks_total{kind,result}` | Relay webhook calls, including signature failures |
| `mailsail_queue_jobs{state}` | Background jobs by state; a growing `available` count means a backlog |
