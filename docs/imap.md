# IMAP and SMTP for mail apps

Mailsail serves IMAP and SMTP submission, so people can use any mail app:
Apple Mail, Outlook, Thunderbird, K-9 / Thunderbird for Android, the Gmail
app and so on. The [phone apps](mobile.md) and the web app use
[JMAP](jmap.md) instead.

IMAP covers **reading and organising** mail: folders, read and starred
state, moving, deleting, drafts. **Sending** goes through SMTP submission
on port 465 (implicit TLS) or 587 (STARTTLS).

## Setting up a mail app

1. In Mailsail on the web, open **Settings** (the gear button) →
   **Devices & apps** → **App passwords** and create one for the app (for
   example "Thunderbird on my laptop").
2. In the mail app, add an account with your email address and the app
   password. Thunderbird, Outlook, Apple Mail and most others find the
   settings by themselves (see [Automatic setup](#automatic-setup)).
   On iPhone, iPad or Mac you can instead download a profile from the
   **Mail apps** section of the account page,
   `https://<your Mailsail address>/account/security` (it is not in the
   Settings dialog yet), install it and enter the app password when Mail
   asks.
3. If the app asks for the settings, the same **Mail apps** section lists
   them, and they are:

   | Setting | Incoming (IMAP) | Outgoing (SMTP) |
   | --- | --- | --- |
   | Server | your Mailsail mail host (ask your administrator) | the same host |
   | Port | 993 with SSL/TLS, or 143 with STARTTLS | 465 with SSL/TLS, or 587 with STARTTLS |
   | User name | your email address: the one you sign in to Mailsail with, or your own mailbox's | the same |
   | Password | the app password, not your Mailsail password | the same app password |
   | Authentication | normal password | normal password (PLAIN or LOGIN) |

Your account password does not work over IMAP or SMTP, and you never type
a two-step code in a mail app: each app has its own password, which you can
revoke at any time under **App passwords**. If your workspace requires
two-step sign-in ([security policies](security-policies.md)) and you have
not set it up, mail apps are refused until you do.

## Automatic setup

Mail apps look for their settings in several places, and Mailsail
answers in each, for the verified domains on the server:

- **Thunderbird** (and K-9 / Thunderbird for Android, Evolution, KMail)
  fetches `https://autoconfig.<domain>/mail/config-v1.1.xml`.
- **Outlook** posts to `https://autodiscover.<domain>/autodiscover/autodiscover.xml`.
- **Apple Mail** and others read the DNS SRV records `_imaps._tcp`,
  `_submissions._tcp` and `_submission._tcp` (RFC 6186 and 8314).
- **iPhone, iPad and Mac** can install a configuration profile from the
  **Mail apps** section of `/account/security`. It holds the server, port and user
  name, never a password.

The domain's page in the admin settings lists these records under
**Mail apps** once IMAP is on, and checks them like the others. They are
optional: without them, people type the server in by hand. If the
domain's DNS is on Cloudflare, **Set up with Cloudflare** adds them too.

## What you see

- **Your own mailbox** is at the top. Its inbox is `INBOX`, and every other
  folder sits under its parent, the levels joined by `/`. Sent, Drafts,
  Trash, Junk and Archive are marked as such, so mail apps use them for
  their own sent mail, drafts and so on.
- **Other mailboxes you can open** (shared mailboxes, and personal ones
  shared with you) are under `Shared Mailboxes/<address>/`. With read
  permission you can read them but change nothing; reading a message
  there does not mark it read.
- **Labels** are IMAP keywords, so a label set in Mailsail shows up as a
  keyword (a tag in Thunderbird) and the other way round. Thunderbird's
  Junk and NonJunk tags are the standard `$Junk` and `$NotJunk`.
- **Snoozed** mail is in the Snoozed folder. Moving it back to the inbox
  ends the snooze, as in the web app.
- **Deleting**: a mail app marks a message `\Deleted` and then expunges
  it, which deletes it for good, as emptying the trash does in Mailsail.
  Most apps move deleted mail to Trash first.

Changes made anywhere show up everywhere: a message read on your phone is
read in Thunderbird the next time it checks, and new mail arrives while
the app is idling (IMAP IDLE), within a second or two.

A `/` in a folder name shows as `_`, because `/` separates the levels.

## Sending

A message sent from a mail app goes through the same queue, relay, DKIM
signing and sending limits as one sent from the web app, and is filed in
the Sent folder of the mailbox it comes from:

- The **From** address must be one you can send as in Mailsail: your
  own mailbox, its aliases (domain aliases included), a shared or
  delegated mailbox you may send from, or a [group](groups.md) whose
  members may send as it. Any other From is refused (`550 You cannot send as …`).
- **Bcc** recipients get the message but never see the Bcc header, and
  nor does anyone else.
- A message without a `Date` or `Message-ID` gets one.
- Many mail apps also save their own copy to Sent over IMAP. Mailsail
  recognises the copy by its Message-ID and keeps just one.
- Recipients and size are limited as in the web app: 50 recipients and
  25 MB per message.

## For administrators

IMAP and SMTP submission are off until you set a listen address. Plain
IMAP with STARTTLS and implicit TLS each have their own:

| Environment variable | What it does |
| --- | --- |
| `MAILSAIL_IMAP_TLS_ADDR` | Implicit TLS, usually `:993` |
| `MAILSAIL_IMAP_ADDR` | Plain IMAP with STARTTLS, usually `:143` |
| `MAILSAIL_IMAP_TLS_CERT_FILE`, `MAILSAIL_IMAP_TLS_KEY_FILE` | The certificate; defaults to the SMTP one. Renewed files are picked up within a minute, without a restart |
| `MAILSAIL_IMAP_INSECURE_AUTH` | Allows signing in without TLS: only behind a proxy that terminates TLS on a private network |
| `MAILSAIL_IMAP_MAX_CONNS_PER_USER` | Open connections per user, 20 by default |

SMTP submission is configured the same way:

| Environment variable | What it does |
| --- | --- |
| `MAILSAIL_SUBMISSION_TLS_ADDR` | Implicit TLS, usually `:465` |
| `MAILSAIL_SUBMISSION_ADDR` | STARTTLS, usually `:587` |
| `MAILSAIL_SUBMISSION_TLS_CERT_FILE`, `MAILSAIL_SUBMISSION_TLS_KEY_FILE` | The certificate; defaults to the IMAP one |
| `MAILSAIL_SUBMISSION_INSECURE_AUTH` | Allows signing in without TLS (as for IMAP) |

Mail apps are told the standard ports (993, 143, 465, 587) of the
listeners that are on, at `MAILSAIL_CLIENT_HOST`, which defaults to
the SMTP host name. Map those ports to the listen addresses if they
differ. The `autoconfig.` and `autodiscover.` hosts need the public web
address to be HTTPS, and a certificate for each; a TLS proxy that gets
certificates on demand can ask `/tls/allowed`, which allows them for
verified domains.

Submission is separate from the inbound SMTP server on port 25, which
never accepts a sign-in. The certificate must name the host people put in
their mail app. See the [configuration reference](configuration.md#imap)
and [self-hosting guide](self-hosting.md#mail-apps-imap-and-smtp).

Signing in goes through the same checks as the rest of Mailsail: app
passwords only, the per-address limit on failed attempts, suspended users
and workspaces refused. A workspace in read-only mode can be read but not
changed.

### How it works

Every IMAP command goes through the same code as the web and phone apps,
so permissions, snoozing, labels and the change log behave the same.
Each message has an IMAP UID in its folder that only grows: a message
moved to another folder gets a new UID there, as IMAP requires. Each
folder has a UIDVALIDITY that changes only when its UIDs start over,
which happens when a backup is restored. Mail apps then download the
folder again.

Not yet supported: CONDSTORE/QRESYNC (fast resync of flag changes), the
`\Recent` flag (always empty), and per-folder subscriptions (every folder
is subscribed). Searching headers other than Subject, From, To and Cc, or
message text, reads the messages, so on a very large folder it takes a
while.
