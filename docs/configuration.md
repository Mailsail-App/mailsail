# Configuration reference

Settings come from environment variables and, optionally, one YAML file
(`--config <file>` or `MAILSAIL_CONFIG`). An environment variable overrides
the same setting in the file. Configuration is validated at startup: if
anything required is missing or invalid, Mailsail refuses to start and lists
every problem by name.

## Core

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_DATABASE_URL` | `database.url` | **required** | PostgreSQL 16+ URL, `postgres://user:pass@host:5432/db` |
| `MAILSAIL_MASTER_KEY` | `master_key` | **required**¹ | 32 random bytes, base64. Encrypts secrets stored in the database. Generate with `mailsail admin genkey` |
| `MAILSAIL_MASTER_KEY_FILE` | `master_key_file` | – | ¹Alternative to the above: path of a file containing the key |
| `MAILSAIL_HTTP_ADDR` | `http.addr` | `:8080` | Listen address for the web UI and all HTTP APIs |
| `MAILSAIL_PUBLIC_URL` | `http.public_url` | `http://localhost:8080` | The address people type to reach Mailsail, e.g. `https://mail.example.com`. No path. Passkeys are bound to this host name, and requests from any other origin are refused, so set it before anyone signs in. With `https`, domains' `mta-sts.<domain>` records point at this host, which serves their MTA-STS policies ([deliverability.md](deliverability.md)) |
| `MAILSAIL_MAIL_HOST` | `mail.host` | host of the public URL | Host name your domains' MX records must point at. Shown on the DNS setup page, and named as the only MX in domains' MTA-STS policies |
| `MAILSAIL_CLIENT_HOST` | `mail.client_host` | the SMTP host name | Host name mail apps connect to for IMAP and SMTP submission, as given by automatic setup, the domains' SRV records and the settings page. The IMAP certificate must name it |
| `MAILSAIL_TRUSTED_PROXIES` | `http.trusted_proxies` | – | Comma-separated IPs or CIDR ranges of your reverse proxies. `X-Forwarded-For` is only believed when the request comes from one of them. Needed for per-IP sign-in limits and audit-log addresses to show real client IPs |
| `MAILSAIL_AUTO_MIGRATE` | `auto_migrate` | `true` | Apply pending database migrations when `serve` starts |
| `MAILSAIL_MULTI_TENANT` | `multi_tenant` | `false` | SaaS mode. Self-hosted installs keep one default tenant |
| `MAILSAIL_CONTROL_KEY` / `MAILSAIL_CONTROL_KEY_FILE` | `control.key` / `control.key_file` | unset (off) | Signs requests to the hosted service's control-plane API; see [hosting.md](hosting.md) |
| `MAILSAIL_HOSTED_DOMAIN` | `control.hosted_domain` | unset | Mail domain whose subdomains new hosted workspaces get |
| `MAILSAIL_BILLING_URL` | `control.billing_url` | unset | Hosted service's billing page; owners get a signed link to it ([hosting.md](hosting.md#billing-links)) |
| `MAILSAIL_BLOCKED_WORKSPACE_WORDS` | `control.blocked_words` | unset | Comma-separated words that cannot be in a workspace's new name or free address, such as your service's name or a bank's. Case, spaces and look-alike digits are ignored. New workspaces are checked by whatever creates them |
| `MAILSAIL_SYSTEM_MAIL_FROM` | `system_mail.from` | unset | From address for Mailsail's own messages (recovery and password reset links), such as `Mailsail <no-reply@example.com>`. Set it with the key below; otherwise they go through each workspace's relay |
| `MAILSAIL_SYSTEM_MAIL_RESEND_KEY` / `MAILSAIL_SYSTEM_MAIL_RESEND_KEY_FILE` | `system_mail.resend_key` / `system_mail.resend_key_file` | unset | Resend API key for those messages; a sending-only key on the From address's verified domain is enough |
| `MAILSAIL_CLOUDFLARE_CLIENT_ID` | `cloudflare.client_id` | unset (off) | A Cloudflare OAuth client. Turns on **Set up with Cloudflare** on a domain whose DNS is on Cloudflare: the admin approves on Cloudflare and Mailsail adds the missing records and brings an SPF record it asked for earlier up to date, leaving other services' records alone. Register the redirect URI `<public URL>/api/v1/cloudflare/callback` |
| `MAILSAIL_CLOUDFLARE_CLIENT_SECRET` / `MAILSAIL_CLOUDFLARE_CLIENT_SECRET_FILE` | `cloudflare.client_secret` / `cloudflare.client_secret_file` | unset | That client's secret |
| `MAILSAIL_CLOUDFLARE_SCOPES` | `cloudflare.scopes` | unset | Space-separated scopes to ask for, when the client needs them named (DNS edit on zones) |
| `MAILSAIL_CLOUDFLARE_AUTH_URL` / `MAILSAIL_CLOUDFLARE_TOKEN_URL` | `cloudflare.auth_url` / `cloudflare.token_url` | `https://dash.cloudflare.com/oauth2/auth` / `…/oauth2/token` | Cloudflare's OAuth endpoints, if they differ |
| `MAILSAIL_LOG_LEVEL` | `log.level` | `info` | `debug`, `info`, `warn` or `error` |
| `MAILSAIL_LOG_FORMAT` | `log.format` | `json` | `json` or `text` |

The AI assistant has no setting here: each workspace's admin enters its own
model key in the web client, stored encrypted with the master key (see
[ai.md](ai.md)). On a multi-tenant install the provider address must be
`https://` and public. The MCP server is always on at `/mcp` and takes API
keys only (see [mcp.md](mcp.md)).

Losing the master key makes encrypted secrets unrecoverable. `genkey --out`
never overwrites an existing key file.

## Inbound SMTP

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_SMTP_ADDR` | `smtp.addr` | `:2525` | `host:port` to receive mail on. `off` turns SMTP receiving off (mail can still arrive through a relay). The Docker setup maps host port 25 to this |
| `MAILSAIL_SMTP_HOSTNAME` | `smtp.hostname` | the mail host | Name used in the greeting and in `Received:` headers |
| `MAILSAIL_SMTP_TLS_CERT_FILE` | `smtp.tls_cert_file` | – | PEM certificate (with chain) for STARTTLS. Set both or neither |
| `MAILSAIL_SMTP_TLS_KEY_FILE` | `smtp.tls_key_file` | – | PEM private key for STARTTLS |
| `MAILSAIL_INBOUND_HTTP_SECRET` | `smtp.http_secret` | – | At least 32 characters. Turns on `POST /hooks/inbound`, which takes mail received elsewhere (a Cloudflare Email Worker) where port 25 cannot be reached. See [docs/cloudflare.md](cloudflare.md) |

Fixed limits: 25 MB per message, 100 recipients per message, 60
connections per minute per client IP (`451` beyond that).

## IMAP

IMAP is off unless one of the addresses is set. See [imap.md](imap.md).

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_IMAP_TLS_ADDR` | `imap.tls_addr` | – (off) | `host:port` for IMAP over implicit TLS, usually `:993`. Needs a certificate |
| `MAILSAIL_IMAP_ADDR` | `imap.addr` | – (off) | `host:port` for plain IMAP with STARTTLS, usually `:143`. Needs a certificate, or `MAILSAIL_IMAP_INSECURE_AUTH` |
| `MAILSAIL_IMAP_TLS_CERT_FILE` | `imap.tls_cert_file` | the SMTP certificate | PEM certificate (with chain). Read again within a minute when the file changes. Set both or neither |
| `MAILSAIL_IMAP_TLS_KEY_FILE` | `imap.tls_key_file` | the SMTP key | PEM private key |
| `MAILSAIL_IMAP_INSECURE_AUTH` | `imap.insecure_auth` | `false` | Allow signing in without TLS, for a server behind a proxy that terminates TLS on a private network |
| `MAILSAIL_IMAP_MAX_CONNS_PER_USER` | `imap.max_conns_per_user` | `20` | Open IMAP connections per user |

Fixed limits: 50 MB per appended message.

## SMTP submission

Sending from mail apps, off unless one of the addresses is set. See
[imap.md](imap.md#sending).

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_SUBMISSION_TLS_ADDR` | `submission.tls_addr` | – (off) | `host:port` for submission over implicit TLS, usually `:465`. Needs a certificate |
| `MAILSAIL_SUBMISSION_ADDR` | `submission.addr` | – (off) | `host:port` for submission with STARTTLS, usually `:587`. Needs a certificate, or `MAILSAIL_SUBMISSION_INSECURE_AUTH` |
| `MAILSAIL_SUBMISSION_TLS_CERT_FILE` | `submission.tls_cert_file` | the IMAP certificate | PEM certificate (with chain). Read again within a minute when the file changes. Set both or neither |
| `MAILSAIL_SUBMISSION_TLS_KEY_FILE` | `submission.tls_key_file` | the IMAP key | PEM private key |
| `MAILSAIL_SUBMISSION_INSECURE_AUTH` | `submission.insecure_auth` | `false` | Allow signing in without TLS, for a server behind a proxy that terminates TLS on a private network |

Fixed limits: the sending limits of the web app (50 recipients, 25 MB per
message, the daily limit) and 60 new connections per minute per client IP.

## Sending

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_SEND_DAILY_LIMIT` | `send.daily_limit` | `0` (no limit) | Recipients each workspace may send to per UTC day, unless an admin sets the workspace's own limit under **Admin → Sending**. On a multi-tenant install the plan sets it and admins cannot change it |
| `MAILSAIL_SEND_SPF_INCLUDE` | `send.spf_include` | unset | A name the domains' SPF records include in place of the relay's own, such as `_spf.example.com` (whose TXT record then includes the relay, e.g. `v=spf1 include:amazonses.com ~all`). Domains publish `v=spf1 mx include:<name> ~all` and never name the relay |
| `MAILSAIL_FORWARD_DAILY_LIMIT` | `send.forward_daily_limit` | `100` | Messages each mailbox's rules may forward per 24 hours. Forwarded copies also count against the workspace's sending limits. `0` turns rule forwarding off |
| `MAILSAIL_SEND_NEW_DAILY_PER_USER` | `send.new_daily_per_user` | `50` multi-tenant, `0` otherwise | Recipients each user of a new workspace may send to per UTC day; `0` for no cap |
| `MAILSAIL_SEND_NEW_DAYS` | `send.new_days` | `7` | How many days from its creation a workspace counts as new |
| `MAILSAIL_SEND_AUTO_PAUSE` | `send.auto_pause` | `true` multi-tenant, `false` otherwise | Pause a workspace's sending when its bounce or complaint rate is too high. Mail still arrives; on a self-hosted install an admin resumes it under **Admin → Sending** |
| `MAILSAIL_SEND_PAUSE_BOUNCE_RATE` | `send.pause_bounce_rate` | `0.05` | Share of recipients that bounced for good, over the last 7 days, above which sending pauses (`0.05` or `5%`) |
| `MAILSAIL_SEND_PAUSE_COMPLAINT_RATE` | `send.pause_complaint_rate` | `0.001` | Share of recipients that reported mail as spam above which sending pauses |
| `MAILSAIL_SEND_PAUSE_MIN_RECIPIENTS` | `send.pause_min_recipients` | `200` | Recipients a workspace must have sent to in the period before its rates can pause it |
| `MAILSAIL_PUSH_RELAYS` | `push.relays` | `https://push.mailsail.app` | Push relays the apps may register with, comma-separated `https://` addresses, or `off`. The official relay delivers to the official apps; the server needs no Apple or Google keys and sends it only encrypted previews |

Relays themselves are configured in the admin UI, not here; their
credentials are stored encrypted with the master key. Fixed limits: 50
recipients and 25 MB per message.

## Object storage

| Environment variable | YAML key | Default | Description |
| --- | --- | --- | --- |
| `MAILSAIL_STORAGE_KIND` | `storage.kind` | `local` | `local` or `s3` |
| `MAILSAIL_STORAGE_LOCAL_PATH` | `storage.local.path` | **required** for `local` (the Docker image sets `/data/blobs`) | Directory for blobs |
| `MAILSAIL_STORAGE_S3_ENDPOINT` | `storage.s3.endpoint` | **required** for `s3` | `https://…` or `http://…` URL of the S3 API |
| `MAILSAIL_STORAGE_S3_BUCKET` | `storage.s3.bucket` | **required** for `s3` | Bucket name |
| `MAILSAIL_STORAGE_S3_ACCESS_KEY_ID` | `storage.s3.access_key_id` | **required** for `s3` | |
| `MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY` | `storage.s3.secret_access_key` | **required** for `s3` | |
| `MAILSAIL_STORAGE_S3_REGION` | `storage.s3.region` | `us-east-1` | |
| `MAILSAIL_STORAGE_S3_PATH_STYLE` | `storage.s3.path_style` | `false` | Path-style addressing; needed for MinIO |
| `MAILSAIL_STORAGE_S3_CREATE_BUCKET` | `storage.s3.create_bucket` | `false` | Create the bucket at startup if missing |

## Tracing

Every request and queue job gets a trace ID, visible in logs (`trace_id`) and
in the `X-Trace-Id` response header. To export spans, set the standard
OpenTelemetry variables, e.g. `OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318`
(OTLP over HTTP).

## Example YAML

```yaml
http:
  addr: ":8080"
database:
  url: postgres://mailsail:change-me@localhost:5432/mailsail
master_key_file: /etc/mailsail/master.key
smtp:
  addr: ":2525"
  hostname: mx.example.com
  tls_cert_file: /etc/mailsail/tls/fullchain.pem
  tls_key_file: /etc/mailsail/tls/privkey.pem
imap:
  tls_addr: ":993"
submission:
  tls_addr: ":465"
  addr: ":587"
send:
  daily_limit: 2000
push:
  relays: https://push.mailsail.app
log:
  level: info
  format: json
storage:
  kind: s3
  s3:
    endpoint: https://s3.eu-central-1.amazonaws.com
    region: eu-central-1
    bucket: my-mailsail
    access_key_id: AKIA...
    secret_access_key: ...
```

## Hosted service's sending relay

Only for a hosted server (`MAILSAIL_MULTI_TENANT=true`): a shared Amazon SES
relay for workspaces on free subdomains. Region, access key ID and secret
go together, and so do the configuration set and the topic ARN. See
[hosting.md](hosting.md) for what each one does.

| Environment variable | YAML key |
| --- | --- |
| `MAILSAIL_PLATFORM_SES_REGION` | `platform_ses.region` |
| `MAILSAIL_PLATFORM_SES_ACCESS_KEY_ID` | `platform_ses.access_key_id` |
| `MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY` / `…_FILE` | `platform_ses.secret_access_key` / `…_file` |
| `MAILSAIL_PLATFORM_SES_CONFIGURATION_SET` | `platform_ses.configuration_set` |
| `MAILSAIL_PLATFORM_SES_EVENTS_TOPIC_ARN` | `platform_ses.events_topic_arn` |

## Commands

Every command takes `--config FILE` to read a YAML file as well as the
environment.

| Command | Purpose |
| --- | --- |
| `mailsail serve` | Run the server |
| `mailsail migrate up` | Apply pending migrations and exit (safe to repeat) |
| `mailsail migrate status` | List migrations and whether each is applied |
| `mailsail admin genkey [--out file] [--if-missing]` | Generate a master key |
| `mailsail healthcheck [--url URL]` | Exit 0 if a running server's `/readyz` returns 200 |
| `mailsail backup -o FILE [--no-objects] [--keep N]` | Write the database and stored files to one archive (`-` for standard output; `{time}` in the name becomes the time, and `--keep` keeps the newest N). See [self-hosting.md](self-hosting.md#backing-up) |
| `mailsail restore [--force] [--other-key] FILE` | Restore an archive into an empty database. See [self-hosting.md](self-hosting.md#restoring) |
| `mailsail version` | Print the version |
