Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Rules can forward a copy of a message to another address, through the workspace's relay, and can reject a message so it is never stored. Forwarding only happens for mail whose sender passed SPF, DKIM or DMARC and that isn't spam, skips loops, is capped per mailbox per day (`MAILSAIL_FORWARD_DAILY_LIMIT`, default 100) and is recorded in the audit log. **Settings → Rules** shows what rules recently forwarded or rejected, and why.
- Newsletters and promotions are recognised by their headers (List-Unsubscribe, List-Id, Precedence: bulk, bulk-mail service markers), labelled `$promotion` and filed in a new Promotions folder; it can be turned off per mailbox. The new **Settings → Subscriptions** lists senders that offer a way to unsubscribe, and unsubscribes in one click (RFC 8058 when the sender supports it and signed it with DKIM, otherwise by mail through the relay, otherwise by opening the sender's page), optionally archiving their mail and blocking them.
- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- AI assistant: a side panel in the web client that searches and reads
  mail, summarizes conversations (also from **Summarize** in the reader),
  and suggests replies and events that only happen when you click. Each
  workspace uses its own Anthropic or OpenAI-compatible key, set under
  **Admin → AI assistant**, stored encrypted and never shown again; the
  same page shows use per member per day. Hidden until a key is set. See
  docs/ai.md.
- MCP server at `/mcp` for Claude Desktop, Claude Code and other AI
  clients, signed in with an API key. API keys gain **Read and draft**,
  calendar access (read, or read and add events) and an optional limit to
  chosen mailboxes, which also applies over JMAP. See docs/mcp.md.
- Booking pages: share a link such as `/book/harriet/intro` and people
  outside the workspace pick a free time from your weekly hours and calendar,
  without signing in. Each meeting type has its own length, calendar, time
  zone, buffers, notice, booking window, daily limit and questions
  (Settings → Booking page). A booking puts the event on your calendar,
  invites the visitor with a link to cancel or reschedule, and emails you a
  notice. Rate limits, a timing check and a hidden field keep bots out; see
  docs/calendars.md.
- Outgoing webhooks: admins subscribe https endpoints to message, mailbox,
  member and domain events (Admin → Webhooks), with HMAC-SHA256 signatures,
  secret rotation, test events, about a day of retries, automatic turning
  off with an email to admins, and a delivery log with redelivery. See
  docs/webhooks.md.
- Deliverability reports: each verified domain receives DMARC aggregate
  reports at `dmarc-reports@` and SMTP TLS reports at `tls-reports@`
  (zip, gzip or XML/JSON, size-limited), shown on the domain page as
  pass/fail per day, top failing sources and the reports received. The
  suggested DMARC record now carries the `rua=` address, and a TLS-RPT
  record is suggested. Mailsail also serves each domain's MTA-STS policy
  at `mta-sts.<domain>` (testing by default, enforce or off from the
  domain page) and suggests its records; Cloudflare setup adds them all.
  See docs/deliverability.md.
- Import takes Google Takeout `.zip` archives as downloaded, several at once:
  besides mail, each calendar becomes a calendar of its own, contacts go to
  the address book, and the Drive folder is copied (folder tree kept, Google
  documents as the exported `.docx`/`.xlsx`) into a "Google Drive" folder,
  within the storage quota. `.eml` files (one, many, or a zip of them), and
  `.ics`/`.vcf` files, can be imported too. Re-imports skip what is already
  there (Message-ID or content, event UID, contact UID or email, file name),
  and the import list shows counts for each kind.
- Send later: schedule a message from the composer for tomorrow morning,
  Monday or any date and time in your time zone. It waits in the new
  Scheduled folder, where you can edit it or cancel it back to Drafts, and
  moves to Sent when it goes out. Over JMAP this is `HOLDUNTIL`, now up to
  a year ahead.
- Snooze: snooze a conversation until later today, tomorrow, the weekend,
  next week or a time you pick. It waits in the new Snoozed folder and
  comes back to the top of the Inbox, unread, when the time comes. Apps can
  use it over JMAP (`snoozedUntil` and the `$snoozed` keyword).
- Templates: save messages you send often under Settings → Templates and
  insert them from the composer. Admins can add workspace templates that
  everyone can use.
- Backups in the admin pages (self-hosted installs, owner only): create a
  backup of the whole server now (the same archive as `mailsail backup`,
  kept in the server's storage), list, download and delete backups, back up
  daily or weekly and keep the newest N, and restore a listed or uploaded
  backup after typing the workspace's name. On a hosted install, workspace
  admins get the workspace export there instead.
- Ten more interface languages: Traditional Chinese, Japanese, Korean,
  German, Spanish, French, Italian, Brazilian Portuguese, Russian and
  Turkish, in the web client and in the iPhone and Android apps. The web
  client picks one from the browser's languages and falls back to English;
  Settings can change it. Languages other than English load only when used.
