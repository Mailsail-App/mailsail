# Using the web client

The web client is at your Mailsail address, such as
`https://mail.example.com`: mail at `/mail`, the calendar at `/calendar`,
contacts at `/contacts` and the [drive](drive.md) at `/drive`.

## Settings

The gear button opens **Settings**. What you set there follows you to
every device, except the language, which each browser keeps.

| Group | Tab | What it holds |
| --- | --- | --- |
| Mail | **General** | Theme, language, time zone, undo send, conversation view, keyboard shortcuts, new-mail notifications in this browser |
| Mail | **Signature** | A plain-text signature for each address you send from |
| Mail | **Auto-reply** | An away message with a first and optional last day |
| Mail | **Delegation** | Letting a colleague read or send from your mailbox ([groups.md](groups.md#delegation)); shown when you have a personal mailbox of your own |
| Mail | **Rules** | Sorting incoming mail |
| Mail | **Subscriptions** | Newsletters and mailing lists, and the Promotions folder |
| Mail | **Templates** | Saved messages to start from |
| Mail | **Blocked senders** | Addresses and domains whose mail goes straight to Spam |
| Mail | **Import** | Bringing mail in from elsewhere ([importing.md](importing.md)) |
| Calendar | **Booking page** | A public page where people book time with you ([calendars.md](calendars.md#booking-pages)) |
| Account | **Password & 2FA** | Password, recovery email, two-step codes and passkeys |
| Account | **Devices & apps** | Signed-in phones and computers, and app passwords for [mail apps](imap.md) |
| Account | **Mail apps** | IMAP and SMTP settings and the Apple configuration profile ([imap.md](imap.md)); shown when the server has IMAP turned on |
| Account | **API keys** | Keys for scripts ([JMAP](jmap.md)) and AI tools ([MCP](mcp.md)), and connected apps |

Each tab can be opened directly with `?settings=<tab>` in the address, for
example `?settings=delegation`.

## Languages

The interface speaks English, Simplified and Traditional Chinese,
Japanese, Korean, German, Spanish, French, Italian, Brazilian Portuguese,
Russian and Turkish. It starts in your browser's language and can be
changed under **Settings → General → Language**. Public pages (shared
links, booking pages) have their own language switch.

## Writing

- **Templates.** **Settings → Templates** keeps messages to start from:
  your own, and workspace templates that admins keep for everyone. Insert
  one from the composer's template button; its subject is used when the
  message has none yet.
- **Undo send.** **Settings → General → Undo send** holds sent mail for a
  few seconds so you can take it back with **Undo**.
- **Send later.** Next to **Send**, choose **Send later**: tomorrow
  morning, tomorrow afternoon, Monday morning, or a date and time of your
  own. The message waits in the **Scheduled** folder until then; open it
  there and choose **Edit** or **Cancel send**.
- **Signatures.** **Settings → Signature** keeps a plain-text signature
  for each address you send from; pick the address, write it and save. New
  messages, replies and forwards from that address start with it, below a
  `-- ` line. Switching the From address while writing swaps in the other
  address's signature, unless you have edited it. The signature is the
  sending identity's `textSignature` in [JMAP](jmap.md), so other JMAP
  apps see it too. Saving it from the web also sets the identity's
  `htmlSignature` to the same text, replacing an HTML signature another
  app set. The phone and Mac apps don't add signatures yet.

## Reading and organising

- **Conversations.** Replies are grouped into conversations unless you
  turn **Group replies into conversations** off.
- **Keyboard shortcuts** (turn them on under **Settings → General**):
  `j`/`k` next and previous, `e` archive, `#` delete, `s` star, `r` reply,
  `a` reply all, `f` forward, `c` compose, `/` search.
- **Snooze.** **Snooze** hides a conversation until later today, tomorrow,
  this weekend, next week or a time you pick. It waits in **Snoozed** and
  comes back to your Inbox then.
- **Labels.** **Label** in the reader adds coloured labels; type to find
  one or create it. A mailbox can have up to 500. In mail apps, labels
  appear as IMAP keywords.
- **All Inboxes.** **All Inboxes** in the sidebar shows the inboxes of
  every mailbox you can open (shared and delegated ones included) in one
  list.
- **Search.** The search box understands `from:`, `to:`, `cc:`, `bcc:`,
  `subject:`, `body:`, `has:attachment`, `is:unread`, `is:read`,
  `is:starred`, `in:` with a folder such as `in:sent`, `after:YYYY-MM-DD`
  and `before:YYYY-MM-DD`. Other words search the full text.

## Rules

**Settings → Rules** sorts incoming mail as it arrives. Each rule has
conditions and actions, and rules run in order. Spam is never touched.

- **Conditions** test From, To or Cc, Subject, Body, Mailing list or Has an
  attachment, with *contains*, *does not contain*, *is*, *starts with* or
  *ends with*. A rule matches when all, or any, of its conditions match.
- **Actions**: move to a folder, mark as read, star, add a label, forward
  to an address, or reject (don't keep).
- **Stop here** skips the rules below for a message that matched.
- Forwarding only sends on mail from senders that pass SPF, DKIM or DMARC
  and isn't spam, a limited number a day (`MAILSAIL_FORWARD_DAILY_LIMIT`,
  see [configuration.md](configuration.md#sending)). The copy goes out
  from your mailbox, with replies going to the original sender.
- **Recent activity** shows what the rules did lately.

## Auto-reply

**Settings → Auto-reply** answers mail while you are away, from a first
day to an optional last day. Each sender gets it at most once every four
days, and mailing lists, automatic mail and bounces never get one.

## Subscriptions and Promotions

**Settings → Subscriptions** lists newsletters and mailing lists that offer
a way to unsubscribe. **Unsubscribe** uses one-click unsubscribe where the
sender supports it, otherwise sends the request from your mailbox or opens
the sender's page. You can also move their mail to Archive and block the
sender.

**Put newsletters and promotions in the Promotions folder** files them
there, recognised by their mailing-list headers. They are labelled too, so
you can find them wherever they are.

## Several accounts

The account menu (your initial, bottom left) has **Add another account**:
sign in to a second account, even in another workspace, and switch
between them without signing out. **Sign out of all accounts** signs every
one out of this browser.

## Notifications

**Settings → General → New-mail notifications in this browser** shows new
mail even with no Mailsail tab open. Turn it on in each browser you use. On
iPhone and iPad, add Mailsail to the Home Screen first. For the phone and
Mac apps, see [mobile.md](mobile.md).
