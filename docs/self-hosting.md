# Self-hosting guide

Mailsail runs anywhere Docker does: one stateless app container, PostgreSQL,
and a place to keep blobs (a local volume by default, or any S3-compatible
store).

> 0.1.0 is an early release: expect rough edges and breaking changes before
> 1.0. The released image is `ghcr.io/mailsail-app/mailsail:0.1.0`
> (linux/amd64 and linux/arm64).

## Requirements

- A Linux host (amd64 or arm64) with Docker and the Compose plugin
- 2 vCPU / 4 GB RAM is the reference size

## Start

```bash
git clone https://github.com/Mailsail-App/mailsail.git
```

```bash
cd mailsail && MAILSAIL_IMAGE=ghcr.io/mailsail-app/mailsail:0.1.0 docker compose up -d
```

Leave out `MAILSAIL_IMAGE=…` to build the image from source instead (or put
it in `.env`, see below). This starts three services:

| Service | Role |
| --- | --- |
| `keygen` | Runs once: creates the master key in the `secrets` volume if there is none |
| `postgres` | PostgreSQL 17 (not exposed outside the compose network) |
| `app` | Mailsail: web UI and APIs on port 8080, inbound SMTP on port 25 |

Open http://localhost:8080. A new installation shows the install wizard
(see [First run](#first-run)). `GET /readyz` tells whether the database and
object storage are reachable.

## Settings

Put these in a `.env` file next to `compose.yaml`; the compose file reads
them:

| Variable | Default | Meaning |
| --- | --- | --- |
| `MAILSAIL_PORT` | `8080` | Host port for the web UI and APIs |
| `MAILSAIL_SMTP_PORT` | `25` | Host port for inbound SMTP. Other servers only deliver to port 25; change it for local testing or when you receive through a relay only |
| `MAILSAIL_SMTP_HOSTNAME` | the mail host | Name the SMTP server greets with |
| `POSTGRES_PASSWORD` | `mailsail` | Database password. Set before first start; changing it later requires changing it in PostgreSQL too |
| `MAILSAIL_IMAGE` | `mailsail:local` | Use a published image (such as `ghcr.io/mailsail-app/mailsail:0.1.0`) instead of the local build |
| `MAILSAIL_PUBLIC_URL` | `http://localhost:8080` | The address people open, such as `https://mail.example.com` |
| `MAILSAIL_MAIL_HOST` | | The host name your MX records point at |
| `MAILSAIL_TRUSTED_PROXIES` | | Address of your reverse proxy, so real client IPs are seen |

Only these reach the app through `.env`: the compose file passes the app a
fixed list of variables. Every other application setting (all of them are
in the [configuration reference](configuration.md)) goes in the `app`
service's `environment:` in a `docker-compose.override.yml`, for example:

```yaml
# docker-compose.override.yml
services:
  app:
    environment:
      MAILSAIL_SEND_DAILY_LIMIT: "2000"
```

Then run `docker compose up -d` again. The settings below that name an
environment variable all go there.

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
   passwords in **Settings** (the gear button): **Password & 2FA** and
   **Devices & apps**.

Before inviting anyone, set `MAILSAIL_PUBLIC_URL` to the address people will
use (for example `https://mail.example.com`): passkeys are tied to that host
name. Behind a reverse proxy, also set `MAILSAIL_TRUSTED_PROXIES` to the
proxy's address so sign-in limits and the audit log see real client IPs.
Serve Mailsail over HTTPS for anything but local testing.

## Receiving mail

Mail reaches Mailsail in one of three ways. You can use several at once.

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
forward it to Mailsail over HTTPS. Under **Admin → Relays** click **Add
relay**, tick **Receive mail**; the page then shows the webhook URL to give
the relay.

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

### Through Cloudflare Email Routing

Cloudflare can be your domain's mail server and hand each message to
Mailsail over HTTPS, for any number of domains, with nothing to configure
per workspace. Set `MAILSAIL_INBOUND_HTTP_SECRET` on the server and deploy
the small Email Worker in `deploy/cloudflare-email`; see
[cloudflare.md](cloudflare.md#mail-for-a-mailsail-running-elsewhere). The
Worker refuses mail for unknown addresses and messages over 25 MB (the
sender gets a bounce) and makes the sender retry while Mailsail is
unreachable. SPF cannot be checked on this path (the sender's address is
not passed on); DKIM and DMARC are.

### Authentication and junk mail

Every message gets SPF, DKIM and DMARC results, stored with it. Messages
that fail DMARC where the sender's policy is `reject` or `quarantine`, and
messages that look like spam (failed checks, missing standard headers, a
relay's spam or virus verdict), go to the **Junk** folder rather than being
refused. Unreachable DNS never counts against a message.

## Sending mail

Mailsail does not deliver to the internet itself: it hands every message to
a relay service, which keeps your mail off IP blocklists and handles
delivery. Under **Admin → Relays** click **Add relay** and pick one:

| Service | What to enter | Who signs (DKIM) | Bounces and complaints |
| --- | --- | --- | --- |
| **SMTP relay** (your provider's smarthost, Mailgun/SendGrid SMTP, …) | Server, port, encryption (STARTTLS, TLS or none), optional user name and password | Mailsail, with the domain's `ms1` key | Not reported (SMTP has no callback) |
| **Amazon SES** | Region, an access key allowed `ses:SendRawEmail` and `ses:GetAccount` (and, to register domains for you, `ses:GetEmailIdentity`, `ses:CreateEmailIdentity`, `ses:PutEmailIdentityDkimSigningAttributes` and `ses:DeleteEmailIdentity`), optional configuration set and its events SNS topic | Mailsail, with the domain's `ms1` key | Through the configuration set's SNS topic |
| **Resend** | A full-access API key, and the webhook signing secret | Resend, with its own key | Through the Resend webhook |
| **Postmark** | The server API token; optionally the account token and message stream | Postmark, with its own key | Through the Postmark webhook |

Before a relay is saved, Mailsail connects to it with the settings given
(an SMTP login, or a call to the service's API). If the relay refuses,
nothing is saved and its own error is shown.

The first relay that sends becomes the workspace's sending relay; **Use for
sending** switches to another one.

### DNS for sending

The domain page lists what each domain needs for the sending relay in use:

- **SPF**: `v=spf1 mx ~all`, plus `include:amazonses.com` for SES. With an
  SMTP relay, add your provider's own include as well (extra mechanisms are
  fine). `MAILSAIL_SEND_SPF_INCLUDE` puts a name of your own in its place,
  such as `_spf.example.com` publishing `v=spf1 include:amazonses.com ~all`:
  domains then never name the relay, and a new relay needs no DNS change
  from them.
- **DKIM**: with an SMTP relay or SES, publish the `ms1._domainkey` record
  Mailsail generated; messages are signed with it before they leave.
  Resend and Postmark sign with their own keys instead: add the domain in
  their dashboard and publish the records they show. Mailsail asks them
  and lists those records, and whether they are verified, on the domain
  page (for Postmark this needs the account token).
- **SES** sends only for domains verified as identities. Once a domain's
  `ms1._domainkey` record is published, Mailsail adds the domain to SES
  with that same key ("bring your own DKIM"), so SES verifies it against
  the record already there and the domain needs nothing more. A new domain
  becomes active once SES has verified it, usually within minutes. A
  domain already in SES is left as it is. If the access key may not manage
  identities, verify the domains in the SES console yourself. Deleting a
  domain removes the identity Mailsail added. The account must also be out
  of the SES sandbox to send to anyone.

A domain can send once its required records pass.

### Bounce and complaint webhooks

For SES, Resend and Postmark the relay's webhook URL (shown on the Relays
page) receives delivery events:

- **SES**: create a configuration set with an SNS event destination for
  Bounce, Complaint, Delivery and DeliveryDelay, enter the configuration
  set and its topic ARN in Mailsail, and subscribe the webhook URL to that
  topic.
- **Resend**: in the webhook that points at Mailsail, also tick
  `email.bounced`, `email.complained`, `email.delivered` and
  `email.delivery_delayed`.
- **Postmark**: add the webhook URL (it carries a password Mailsail
  generated) to your server's webhooks for Bounce, Spam complaint and
  Delivery.

A hard bounce or a spam complaint puts the address on the **suppression
list** (**Admin → Sending**). Later messages leave it out, and the send
response lists what was left out and why. Admins can remove an address or
add one by hand.

### Retries and failures

A relay that answers with a temporary error (SMTP 4xx, HTTP 429 or 5xx, a
timeout) is tried again after 1, 2, 4, … minutes, then hourly, for up to
72 hours. A permanent error (SMTP 5xx, a rejected message), or 72 hours
without success, marks the message failed and puts an "Undelivered" notice
in the sender's inbox. A message is never handed to the relay twice by
Mailsail; if the server dies in the moment between the relay accepting a
message and Mailsail recording it, the next attempt sends it again with the
same idempotency key, which Resend uses to drop the copy (other relays may
deliver it twice).

### Daily limit

Self-hosted installs have no daily limit unless you set one. Set a default
for every workspace with `MAILSAIL_SEND_DAILY_LIMIT`, or per workspace
under **Admin → Sending**. Each recipient counts once; the count restarts
at midnight UTC. Over the limit the API answers `429
daily_send_limit_reached`.

### Sending through the API

`POST /api/v1/mail/send` with `from` (one of your mailboxes or their
aliases you may write to), `to`, `cc`, `bcc` (at most 50 recipients in
all), `subject`, `text` and/or `html`, optional `attachments`
(`filename`, `content_type`, base64 `content`) and `in_reply_to` (a message
ID, to keep the thread). The message is saved in **Sent** and queued; `GET
/api/v1/mail/messages/{id}/delivery` shows its progress per recipient. The
API authenticates with the web session; scripts and mail apps use
[JMAP](jmap.md) with an API key or app password instead.
[testing-m3.md](testing-m3.md) shows a curl example.

### Forgotten passwords

Each user can add a personal recovery email under **Settings → Password &
2FA**.
Mailsail sends it a link to confirm it. Once it is confirmed, **Forgot your
password?** on the sign-in page sends a reset link there, valid for an
hour. Setting a new password that way signs the user out everywhere and
revokes their app passwords and device keys. Each user gets at most three
links of each kind an hour. The page answers the same for every address,
so it does not reveal who has an account.

These messages come from `no-reply@` one of the workspace's active domains,
through its default relay, so they need sending set up. Without it, the
address is still saved, but no link goes out. To send them from one
address of your own through Resend instead, for every workspace, set
`MAILSAIL_SYSTEM_MAIL_FROM` and `MAILSAIL_SYSTEM_MAIL_RESEND_KEY`
([configuration.md](configuration.md)).

## Mail apps (JMAP)

Mailsail serves JMAP at `/.well-known/jmap`, the standard discovery path.
If a reverse proxy sits in front, pass `/jmap/` and `/.well-known/jmap`
through, with no response buffering for `/jmap/eventsource` and with
WebSocket upgrades allowed for `/jmap/ws`, or push updates arrive late.
See [jmap.md](jmap.md) for clients and API keys.

## Single sign-on and SCIM

Sign-in through an OpenID Connect provider returns to
`/api/v1/auth/sso/callback` on `MAILSAIL_PUBLIC_URL`, so set that first.
SCIM provisioning is served at `/scim/v2`: a reverse proxy that passes only
some paths must pass `/scim/` too. See [sso.md](sso.md).

## Mail apps (IMAP and SMTP)

To let people use any mail app, turn on IMAP and SMTP submission with a
certificate that names
the host they will type in (usually `MAILSAIL_MAIL_HOST`):

```yaml
# docker-compose.override.yml
services:
  app:
    environment:
      MAILSAIL_IMAP_TLS_ADDR: ":9993"
      MAILSAIL_IMAP_TLS_CERT_FILE: /tls/fullchain.pem
      MAILSAIL_IMAP_TLS_KEY_FILE: /tls/privkey.pem
      MAILSAIL_SUBMISSION_TLS_ADDR: ":9465"
      MAILSAIL_SUBMISSION_ADDR: ":9587"
    ports:
      - "993:9993"
      - "465:9465"
      - "587:9587"
    volumes:
      - /etc/letsencrypt/live/mail.example.com:/tls:ro
```

Open ports 993, 465 and 587 in the firewall. If people should type a
different host than the SMTP host name, set `MAILSAIL_CLIENT_HOST` to it
(and use a certificate that names it). Submission uses the IMAP
certificate unless you set its own. Users sign in with an app password;
see [imap.md](imap.md) for what they need to enter, how folders appear
and what they may send as.

Each domain's page then also lists optional **Mail apps** records (SRV
records and the `autoconfig.` and `autodiscover.` hosts) so that mail
apps set themselves up from an email address. The two hosts point at
your public web address, which needs certificates for them: with
on-demand TLS asking `/tls/allowed` ([hosting.md](hosting.md)) the proxy
gets them as mail apps ask; otherwise add the names to your certificate.

## AI tools (MCP)

Claude, ChatGPT, Grok and others connect to `/mcp` and sign in with OAuth. A
reverse proxy must pass `/mcp`, `/oauth/` and `/.well-known/oauth-*` through,
and `http.public_url` must be the HTTPS address people open. See
[mcp.md](mcp.md).

## Phone apps and notifications

The iPhone and Android apps connect to your server by its address and need
nothing set up on the server. New-mail notifications go through the
official push relay, which holds the Apple and Google keys, so your server
needs none: it only needs outbound HTTPS to `push.mailsail.app`. Previews
are encrypted to each phone before they leave your server. Set
`push.relays: off` to turn notifications off. See [mobile.md](mobile.md).

The web app can notify too, with no tab open: each person turns on
**Settings → General → New-mail notifications in this browser** in each
browser they use. These are standard Web Push notifications: your server
sends them straight to the browser's push service (Google, Mozilla, Apple,
Microsoft), with no relay, so it needs outbound HTTPS to those. The preview
is encrypted to the browser's own keys, and the server signs with a VAPID
key derived from its master key, so changing the master key means everyone
turns browser notifications on again. Signing a browser out stops its
notifications. On iPhone and iPad, Safari notifies only for a web app added
to the Home Screen, and the app needs `http.public_url` to be the HTTPS
address people open.

## Calendar and contacts apps (CalDAV / CardDAV)

Calendars and contacts are served at `/dav/`, with discovery at
`/.well-known/caldav` and `/.well-known/carddav`. A reverse proxy must pass
these through with every request method (PROPFIND, REPORT, MKCALENDAR, …).
See [calendars.md](calendars.md) for apps and the optional DNS records.

## Drive

Users keep files at `/drive` and share them by link; see [drive.md](drive.md).
Uploads arrive in 8 MB parts, so a reverse proxy must allow request bodies of
at least 8 MB (`client_max_body_size 9m;` in nginx).

## Exporting and deleting a workspace

Under **Admin → Workspace**, an admin can export everything: one zip with
every mailbox as mbox files (one per folder), each calendar as an `.ics`
file, each address book as a `.vcf` file, and the drive's files, plus a
`manifest.json`. Exports are built in the background and assembled in the
system's temporary directory, so leave room there for the largest
workspace. The zip is kept in blob storage for 7 days. Exports work while
a workspace is read-only.

An owner can also delete the workspace. Everyone is signed out and mail is
refused at once. The data is erased 30 days later; until then it can be
restored (`POST /control/v1/tenants/{id}/restore`, see
[hosting.md](hosting.md)).

## Importing mail

Users import from Settings → Import; see [Importing](importing.md).
IMAP imports make outbound connections to port 993 or 143 of the provider,
so allow those through any egress firewall. Takeout uploads are stored as
parts in blob storage until the import ends, so leave room for the largest
export you expect (a Google export with Drive can be tens of GB). Drive files
from an archive count against the workspace's storage quota.

## Blobs in S3 / MinIO

To use the bundled MinIO instead of the local volume, set
`MINIO_ROOT_PASSWORD` in `.env` and start with the override file:

```bash
docker compose -f compose.yaml -f deploy/docker-compose.s3.yml up -d
```

For an external S3-compatible service (AWS S3, Cloudflare R2, …) set the
`MAILSAIL_STORAGE_S3_*` variables on the `app` service instead.

## Kubernetes

An example Helm chart is in [deploy/helm/mailsail](../deploy/helm/mailsail):
the server, a generated master key, an optional single PostgreSQL, port 25
on a LoadBalancer, an optional Ingress and an optional daily backup job.
Read its [README](../deploy/helm/mailsail/README.md) before using it.

## What to back up

| Volume | Contents | If lost |
| --- | --- | --- |
| `mailsail_pgdata` | Database | All metadata is gone |
| `mailsail_data` | Blobs: raw messages, attachments, drive files, exports | Message bodies and files are gone |
| `mailsail_secrets` | Master key | Secrets stored in the database (relay credentials, TOTP secrets) can no longer be decrypted |

### Backing up

`mailsail backup` writes the database and every stored file to one
compressed archive. It reads everything in one consistent snapshot, so the
server can keep running:

```bash
docker compose exec app mailsail backup -o /data/mailsail-$(date +%F).tar.gz
```

The command needs a directory it can write to: `/data` exists in the
image, a new subdirectory does not (the image has no shell to make one).
`{time}` in the name becomes the backup's time, and `--keep N` deletes all
but the newest N archives with that name pattern:

```bash
docker compose exec app mailsail backup -o "/data/mailsail-{time}.tar.gz" --keep 7
```

Or write the archive straight to the host with `-o -`:

```bash
docker compose exec -T app mailsail backup -o - > mailsail-$(date +%F).tar.gz
```

Copy the archive somewhere else, and keep the master key
(`mailsail_secrets`) apart from it: the archive does not contain the key,
and secrets stored in the database (relay credentials, TOTP secrets) only
open with it.

With S3 storage you may back up the bucket on its own (versioning or
replication) and keep the archive small: `mailsail backup --no-objects`
lists the files instead of including them, and a restore checks that every
listed file is in the bucket.

### Restoring

Restore into a new, empty instance with the same Mailsail version and the
same master key, with the server stopped:

```bash
docker compose run --rm app restore /data/mailsail-2026-12-11.tar.gz
```

(`run` already starts the `mailsail` binary, so the command is just
`restore`.) The archive must be inside the container, for example in the
`data` volume.

The restore applies migrations, then loads everything in one transaction;
if anything is wrong (another master key, another schema version, a
damaged archive) it stops and leaves the database as it was. `--force`
replaces the workspaces of a database that is not empty; `--other-key`
restores without the old master key, leaving its stored secrets unusable
(re-enter relay credentials, set up TOTP again). Then start the server and
upgrade as usual if needed. Every folder gets a new IMAP UIDVALIDITY, so
mail apps download their folders again instead of trusting what they had
cached.

### Backups from the admin pages

The workspace's owner can do the same under **Admin → Backups**, without a
shell:

- **Create backup now** queues the same archive as `mailsail backup`, made
  in the background and kept in the server's storage under `backups/`
  (the local data directory or the S3 bucket). The list shows each
  backup's date, size and origin, with download and delete.
- **Schedule** makes a backup every day or every week and keeps the newest
  N scheduled ones (deleting older ones). Backups made by hand or uploaded
  stay until deleted.
- **Restore** replaces everything on the server with a backup from the
  list, or one uploaded (a `.tar.gz` made by `mailsail backup` with its
  files inside). It asks for the workspace's name to be typed out. The
  server answers nothing else while it runs; on any error nothing
  changes. The list of backups and the schedule are not part of a backup,
  so they survive a restore.

The archive is not encrypted, like the CLI's; download copies and keep
them somewhere safe. Backups kept on the same disk or bucket as the data
do not protect against losing that disk or bucket: download them, or copy
`backups/` elsewhere. On a hosted (multi-tenant) install these pages are
not offered; workspace admins export their workspace under **Admin →
Workspace** (or **Backups**) instead.

The restore is rehearsed by the tests (`TestBackupRestoreDrill`): a
workspace's mail, calendars, contacts and files are exported before a
backup and after restoring it into a new instance, and must be identical.

## Upgrading

With the published image, change the tag in `MAILSAIL_IMAGE` (for example to
`ghcr.io/mailsail-app/mailsail:0.1.0`), then:

```bash
docker compose pull app && docker compose up -d
```

Don't add `--build` here: the app service has both `image:` and `build:`, so
`--build` builds from source and gives the result the published image's
name. If you build from source, pull the new code and run
`docker compose up -d --build`.

Read the version's notes in [docs/releases](releases/) first. Database
migrations are applied automatically at startup; several instances starting
together coordinate through a database lock. With `MAILSAIL_AUTO_MIGRATE=false`,
run `mailsail migrate up` yourself before starting the new version.

From 0.0.24 to 0.1.0: migrations 00038 to 00042 only add tables, columns and
triggers, and nothing changes until an admin turns a new feature on. A
reverse proxy that passes only some paths must now also pass `/scim/` (see
[sso.md](sso.md)).

## Health endpoints

| Endpoint | Meaning |
| --- | --- |
| `GET /healthz` | The process is alive (always 200 while it runs) |
| `GET /readyz` | 200 when the database and object storage are usable, otherwise 503 with the failing check named |
| `GET /metrics` | Prometheus metrics. **Not authenticated**: do not expose this path to the internet; block it at your reverse proxy |

Mail-related metrics:

| Metric | Meaning |
| --- | --- |
| `mailsail_inbound_messages_total{source,result}` | Messages received over `smtp`, `ses`, `resend` or `http` (the Cloudflare Email Worker), by result: `accepted`, `rejected` or `deferred` at the door, then `delivered` or `junk` once filed |
| `mailsail_inbound_filing_seconds{source}` | Time from acceptance to the message being visible in its mailbox |
| `mailsail_relay_webhooks_total{kind,result}` | Relay webhook calls (received mail and delivery events), including signature failures |
| `mailsail_queue_jobs{state}` | Background jobs by state; a growing `available` count means a backlog |
| `mailsail_outbound_submitted_total{result}` | Messages submitted for sending: `queued`, `over_limit` or `paused` |
| `mailsail_outbound_messages_total{relay,result}` | Messages a relay accepted (`sent`) or that were given up (`failed`) |
| `mailsail_relay_errors_total{relay,kind}` | Failed send attempts, `temporary` or `permanent` |
| `mailsail_relay_send_seconds{relay}` | Time a relay took to answer a send |
| `mailsail_delivery_events_total{type}` | Bounces, complaints and deliveries reported by relays |
| `mailsail_sending_paused_total{reason}` | Workspaces whose sending was paused automatically (`bounce_rate`, `complaint_rate`). Alert on any increase: `increase(mailsail_sending_paused_total[5m]) > 0`. The server also logs `ALERT: workspace sending paused` at error level |
