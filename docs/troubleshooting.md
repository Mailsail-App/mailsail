# Troubleshooting

Start with the logs: `docker compose logs app`. Every line is JSON (unless
`MAILSAIL_LOG_FORMAT=text`); lines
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

If the owner added a recovery email (**Settings → Password & 2FA**),
**Forgot your password?** on the sign-in page sends a reset link there. It
needs sending set up, or `MAILSAIL_SYSTEM_MAIL_*` (see
[self-hosting.md](self-hosting.md#forgotten-passwords)). Otherwise ask
another owner or admin to remove and re-add the account, or restore from a
backup.

## Mail apps, phone apps or scripts say two-step sign-in is required

The workspace requires two-step sign-in and this person has no
authenticator app or passkey yet. They turn one on under **Settings →
Password & 2FA** in the web app; their app passwords, keys and devices then
work again as they were (see
[security-policies.md](security-policies.md#require-two-step-sign-in)).

## Single sign-on or SCIM fails behind a reverse proxy

- Sign-in comes back as expired: `MAILSAIL_PUBLIC_URL` must be the address
  people open, and sign-in must start on that host (see [sso.md](sso.md)).
- The identity provider's SCIM calls get 404 from the proxy: pass `/scim/`
  through as well as `/api/`.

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

## A message landed in Promotions, or a newsletter did not

Only the message's header fields are read, never its text. A message is a
promotion when it has a marketing signal: one-click unsubscribe
(`List-Unsubscribe-Post`), a marketing service's campaign field (such as
`X-Mailchimp-Campaign`), a marketing `X-Mailer`, or `List-Post: NO`. Signs of
bulk-mail infrastructure (`Feedback-ID`, `X-SG-EID`, `X-CSA-Complaints`,
`Precedence: bulk`, a sending service's `X-Mailer`) count only together with a
way to unsubscribe, since Amazon SES, SendGrid and Mailgun also carry
receipts, password resets and person-to-person mail. `List-Unsubscribe` or
`List-Id` alone (GitHub, Jira) is not enough, and a discussion list counts
only with a marketing signal.

Before the headers, a mailbox's own context wins. A message is never a
promotion when it is an automatic reply (`Auto-Submitted: auto-replied`), its
sender is someone the mailbox has sent mail to or is in an owner's or
writer's contacts, or it replies to a message in the mailbox's Sent folder.

Moving a message from Promotions to the inbox removes its `$promotion` label
and keeps that sender's later mail out of Promotions; moving any message into
Promotions does the opposite. This is kept per mailbox and sender address
(`sender_sorting`) and always comes first.

What decided is stored with the message, in `messages.auth_details`:

```sql
SELECT subject, auth_details->'promotion' FROM messages
WHERE mailbox_id = '<mailbox id>' ORDER BY received_at DESC LIMIT 20;
```

`promotion` is the verdict, `signals` the bulk headers found and `because`
what overrode them: `learned`, `written-to`, `contact`, `reply` or
`auto-reply`. Mail with no bulk headers has no `promotion` entry.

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

## "The relay refused these settings" when adding a relay

Mailsail tried the settings before saving them and the relay said no; the
rest of the message is the relay's own answer. Common causes:

- **SMTP**: wrong port or encryption (587 is usually STARTTLS, 465 is TLS),
  a firewall blocking outgoing connections from the server, or a relay that
  wants a login (`530`/`535`) or offers none (`Unsupported authentication
  mechanism`: leave user name and password empty).
- **Amazon SES**: the access key lacks `ses:GetAccount`, the region is not
  the one the account sends from, or sending is paused for the account.
- **Resend**: the API key is "sending access" only; Mailsail needs a
  full-access key to check domains.
- **Postmark**: the server token belongs to a different server, or the
  account token is wrong.

## Sending is refused with `domain_not_ready`

The sender's domain is not **Active**. Open it under **Admin → Domains**:
SPF must include what the sending relay needs (`include:amazonses.com`
for SES), and DKIM must pass — Mailsail's `ms1` record for SMTP and SES, or
the relay's own records for Resend and Postmark. After switching relays,
click **Check again**: the records a domain needs follow the relay.

## Sending is refused with `daily_send_limit_reached`

The workspace has sent to its daily number of recipients (counted since
midnight UTC). See and change the limit under **Admin → Sending**, or the
installation default `MAILSAIL_SEND_DAILY_LIMIT`.

## Messages stay queued

The relay keeps answering with a temporary error. The message's delivery
status (`GET /api/v1/mail/messages/{id}/delivery`) shows the last error and
the next try; `mailsail_relay_errors_total{kind="temporary"}` rises while
it lasts. Mailsail keeps trying for 72 hours, then gives up and puts an
"Undelivered" notice in the sender's inbox.

## Bounces are not recorded

Delivery events reach Mailsail only through the relay's webhook. Check that
the webhook URL on the Relays page is subscribed for bounce and complaint
events (for SES: the configuration set's event topic, entered as **Events
SNS topic**), and that the configuration set is entered so SES tags each
message with it. SMTP relays cannot report bounces; they come back as
ordinary mail to the sender instead.

## Mail arrives at Gmail but shows DKIM or DMARC failing

Open the message in Gmail → **Show original**. With an SMTP relay or SES,
`DKIM: 'PASS' with domain your-domain` needs the `ms1._domainkey` record
exactly as shown on the domain page. With Resend or Postmark the relay
signs; its records must be verified on its side (the domain page shows
what it reports). A relay that rewrites messages (footers, link tracking)
breaks Mailsail's own signature; turn that off at the relay.

## New mail only shows up after a reload

The web client gets updates over `/jmap/eventsource`. A reverse proxy that
buffers responses holds them back: turn buffering off for that path
(nginx: `proxy_buffering off;`, or the server sends `X-Accel-Buffering: no`
already), and raise its read timeout above 60 seconds (the stream pings
every 60). Mail apps using `/jmap/ws` also need WebSocket upgrades passed
through.

## A JMAP app says "accountReadOnly"

The account is a shared mailbox you may only read, or the app signs in
with a **Read only** API key. Create a **Read and send** key, or ask an
admin for write access to the mailbox.

## A JMAP app has to download everything again

Changes are kept for 30 days. An app that has not synced for longer gets
`cannotCalculateChanges` and starts over; this is expected.

## Remote images do not load after "Load images"

Images are fetched by the server through `/jmap/image`, which only fetches
public `http`/`https` addresses on ports 80 and 443. Images on private
networks or other ports stay blocked on purpose.

## An IMAP import says the server refused the user name or password

Gmail, Outlook.com, iCloud and Fastmail do not accept your normal password
over IMAP when two-step verification is on: create an app password with the
provider and use that. For Gmail, also check that IMAP is enabled in Gmail's
settings.

## An IMAP import cannot connect

Check the server name and port (993 for TLS, 143 for STARTTLS) and that the
Mailsail server can reach it. Addresses on private networks, including
`localhost`, are refused on purpose.

## A Takeout import fails with "not a zip file" or "not an mbox file"

Export from Takeout as **.zip**, not `.tgz`, and choose the downloaded
`.zip` files as they are (or the `.mbox` file inside `Takeout/Mail/`). A
file that was cut short while downloading is not a readable zip: download
it again.

## A Takeout import says the storage is full

Drive files are only copied while the workspace has room; the ones left out
are counted as failed. Delete files or empty the Drive trash (or raise the
quota), then import the same archive again: what is already there is
skipped and the rest is added.

## An import seems stuck at "Waiting"

Imports run on the background queue; see [Queue looks stuck](#queue-looks-stuck).
A long import works in short runs and saves its place after each, so a restart
carries on where it stopped.

## A calendar app cannot find the account

Check that `https://<host>/.well-known/caldav` redirects to `/dav/` and
that a `PROPFIND` to `/dav/` with the app password answers `207`:

```sh
curl -si -X PROPFIND -u you@example.com:msap_… -H 'Depth: 0' https://mail.example.com/dav/
```

A `405` or `404` means the reverse proxy drops WebDAV methods or the path;
`401` means the user name is not the address you sign in with, or the app
password was deleted. If the app only knows your mail domain, add the SRV
records from [calendars.md](calendars.md).

## Invitations arrive but show no Yes / Maybe / No

The buttons appear only when one of your mailbox addresses is on the guest
list and the event has not been cancelled; an invitation forwarded to you,
or sent to an address that is not one of your mailboxes, shows the event
without them. Invitations in Spam, or from senders that fail DMARC, are not
added to your calendar until you answer them.

## A subscribed calendar shows "!"

The calendar could not be fetched; the reason is in the calendar's
settings. Mailsail refuses addresses on private networks and files over
20 MB, and retries every hour.
