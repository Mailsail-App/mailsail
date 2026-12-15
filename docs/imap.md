# IMAP

Mailsail serves IMAP, so people can read their mail in any mail app:
Apple Mail, Outlook, Thunderbird, K-9 / Thunderbird for Android, the Gmail
app and so on. The [phone apps](mobile.md) and the web app use
[JMAP](jmap.md) instead.

IMAP covers **reading and organising** mail: folders, read and starred
state, moving, deleting, drafts. Sending from a mail app (SMTP submission
on ports 587 and 465) is not available yet. Until it is, send from the
web app, a phone app or a JMAP client.

## Setting up a mail app

1. In Mailsail, open **Account → Security → App passwords** and create
   one for the app (for example "Thunderbird on my laptop").
2. In the mail app, add an account and choose manual or IMAP setup:

   | Setting | Value |
   | --- | --- |
   | Server | your Mailsail mail host (ask your administrator) |
   | Port | 993 with SSL/TLS, or 143 with STARTTLS |
   | User name | the email address you sign in to Mailsail with |
   | Password | the app password, not your Mailsail password |

Your account password does not work over IMAP, and two-step verification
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

## For administrators

IMAP is off until you set a listen address. Plain IMAP with STARTTLS and
implicit TLS each have their own:

| Environment variable | What it does |
| --- | --- |
| `MAILSAIL_IMAP_TLS_ADDR` | Implicit TLS, usually `:993` |
| `MAILSAIL_IMAP_ADDR` | Plain IMAP with STARTTLS, usually `:143` |
| `MAILSAIL_IMAP_TLS_CERT_FILE`, `MAILSAIL_IMAP_TLS_KEY_FILE` | The certificate; defaults to the SMTP one. Renewed files are picked up within a minute, without a restart |
| `MAILSAIL_IMAP_INSECURE_AUTH` | Allows signing in without TLS: only behind a proxy that terminates TLS on a private network |
| `MAILSAIL_IMAP_MAX_CONNS_PER_USER` | Open connections per user, 20 by default |

The certificate must name the host people put in their mail app. See the
[configuration reference](configuration.md#imap) and
[self-hosting guide](self-hosting.md#mail-apps-imap).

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
