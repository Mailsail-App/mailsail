# IMAP and SMTP for mail apps

Mailsail serves IMAP and SMTP submission, so people can use any mail app:
Apple Mail, Outlook, Thunderbird, K-9 / Thunderbird for Android, the Gmail
app and so on. The [phone apps](mobile.md) and the web app use
[JMAP](jmap.md) instead.

IMAP covers **reading and organising** mail: folders, read and starred
state, moving, deleting, drafts. **Sending** goes through SMTP submission
on port 465 (implicit TLS) or 587 (STARTTLS).

## Setting up a mail app

1. In Mailsail, open **Account → Security → App passwords** and create
   one for the app (for example "Thunderbird on my laptop").
2. In the mail app, add an account and choose manual or IMAP setup:

   | Setting | Incoming (IMAP) | Outgoing (SMTP) |
   | --- | --- | --- |
   | Server | your Mailsail mail host (ask your administrator) | the same host |
   | Port | 993 with SSL/TLS, or 143 with STARTTLS | 465 with SSL/TLS, or 587 with STARTTLS |
   | User name | the email address you sign in to Mailsail with | the same |
   | Password | the app password, not your Mailsail password | the same app password |
   | Authentication | normal password | normal password (PLAIN or LOGIN) |

Your account password does not work over IMAP or SMTP, and two-step verification
does not get in the way: each app has its own password, which you can
revoke at any time under **App passwords**.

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
  own mailbox, its aliases, or a shared mailbox you may send from. Any
  other From is refused (`550 You cannot send as …`).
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
