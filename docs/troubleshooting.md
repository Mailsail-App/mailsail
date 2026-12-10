# Troubleshooting

Start with the logs: `docker compose logs app`. Every line is JSON; lines
belonging to one request or job share a `trace_id`, which is also returned to
clients in the `X-Trace-Id` response header.

## The app exits immediately with "invalid configuration"

The message lists each missing or invalid setting by environment variable and
YAML key. Fix them all and start again. See the
[configuration reference](configuration.md).

## "connect to database" at startup

The app could not reach PostgreSQL and exits; Compose restarts it. Check that
`MAILSAIL_DATABASE_URL` is right and the database is up
(`docker compose ps postgres`). If you changed `POSTGRES_PASSWORD` after the
first start, the database still has the old password.

## `/readyz` returns 503

The response names the failing check:

- `"database": "unavailable"`: PostgreSQL is down or unreachable.
- `"storage": "unavailable"`: the blob directory is not writable, or the S3
  bucket is missing or unreachable. With S3, verify the endpoint, credentials
  and bucket; set `MAILSAIL_STORAGE_S3_CREATE_BUCKET=true` to create a missing
  bucket at startup.

The cause is in the log under `"msg":"readiness check failed"`.

## "refusing to overwrite a master key"

`mailsail admin genkey --out` found an existing key file and left it alone,
because replacing the key would make stored secrets unreadable. Use
`--if-missing` to make this a no-op, or pick another path.

## Port 8080 is already in use

Set `MAILSAIL_PORT=<other port>` in `.env` and run `docker compose up -d`.

## Queue looks stuck

`/metrics` exposes `mailsail_queue_jobs{state=…}` (backlog is
`available + scheduled + retryable`) and
`mailsail_queue_last_heartbeat_timestamp_seconds`, which should advance about
once a minute. If it does not, check the log for queue errors and the
database connection.

## Every action fails with "The request was blocked"

The browser's address does not match `MAILSAIL_PUBLIC_URL`. Mailsail refuses
requests from any other origin. Set `MAILSAIL_PUBLIC_URL` to exactly what is
in the address bar (scheme, host and port, no path) and restart.

## Signing in works but the next page asks to sign in again

The session cookie is marked `Secure` when the public URL is `https://`, so
it is not sent over plain HTTP. Open the site over HTTPS, or for local
testing set `MAILSAIL_PUBLIC_URL` to the `http://localhost:…` address you use.

## Passkeys cannot be added or stopped working

Passkeys are bound to the host name in `MAILSAIL_PUBLIC_URL` and need HTTPS
(or `localhost`). Changing the host name invalidates existing passkeys;
people sign in with their password and add new ones.

## "Too many failed attempts" for everyone at once

Behind a reverse proxy every request appears to come from the proxy, so all
users share one sign-in limit. Set `MAILSAIL_TRUSTED_PROXIES` to the proxy's
IP or network.

## A domain stays on "Waiting for DNS"

Open the domain under Admin → Domains: each record shows what Mailsail
found. "Missing" means no record at that host; "Mismatch" shows the value it
saw. DNS changes can take hours to spread; **Check again** re-checks at once.
A domain that another workspace on the same server has already verified
cannot be activated a second time.

## Locked out of the only owner account

There is no password-reset email yet. Ask another owner or admin to remove
and re-add the account, or restore from a backup.

## "bind: address already in use" for port 25

Another mail server (often Postfix or Exim) is already listening on port 25.
Stop it, or set `MAILSAIL_SMTP_PORT` in `.env` to a free port for testing.
Other servers deliver only to port 25, so for real mail one of the two has
to give it up.

## Mail sent to my domain never arrives

1. Check the domain under **Admin → Domains**: the MX record must pass.
2. From another network, check that port 25 is reachable:
   `nc -vz mx.example.com 25` should print "succeeded" and the greeting
   should start with `220`. If it times out, your provider or firewall
   blocks port 25; ask them to open it or receive through a relay.
3. Check the log for `inbound message accepted` and `inbound message filed`
   with the sender's address domain. A `550 5.1.1` in the sender's bounce
   means the address does not exist: create the mailbox or an alias.
4. Look in the **Junk** folder.

## A message landed in Junk

Its stored authentication results say why: open the message and look at the
SPF, DKIM and DMARC results. A sender whose domain publishes DMARC `p=reject`
and whose mail fails DMARC always lands in Junk; usually that means the mail
was forwarded or the sender's own DNS is wrong.

## Relay webhooks return 401

The signature did not verify. For Resend, re-enter the signing secret of
the webhook that points at this relay's URL (each webhook has its own). For
SES, the SNS topic ARN in Mailsail must be exactly the topic the receipt
rule publishes to. Also check the server clock: signatures older than five
minutes are refused.

## SES deliveries are missing for large messages

SNS can only carry messages up to 150 KB. Larger ones arrive without
content; Mailsail logs `relay webhook: SES message dropped` and counts them in `mailsail_inbound_messages_total{source="ses",result="rejected"}`.
Receiving them through S3 is planned.
