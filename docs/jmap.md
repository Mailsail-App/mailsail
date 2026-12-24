# JMAP for mail apps and scripts

Mailsail speaks [JMAP](https://jmap.io) (RFC 8620, RFC 8621): the web client
uses it, and so can any JMAP mail app, library or script.

## Endpoints

| | |
| --- | --- |
| Session | `GET https://<your host>/.well-known/jmap` |
| API | `POST /jmap/api` |
| Upload / download | `POST /jmap/upload/{accountId}/`, `GET /jmap/download/{accountId}/{blobId}/{name}` |
| Push | `GET /jmap/eventsource` (Server-Sent Events), `GET /jmap/ws` (WebSocket, RFC 8887) |

Capabilities: `urn:ietf:params:jmap:core`, `:mail`, `:submission`,
`:vacationresponse` and `:websocket`. Methods: `Mailbox`, `Thread`,
`Email` (including `import` and `parse`), `SearchSnippet/get`, `Identity`,
`EmailSubmission` and `VacationResponse`, with `get`, `set`, `query`,
`changes` and `queryChanges` where the RFC defines them.

## Accounts

Each mailbox you may use is one JMAP account: your own, and every shared
mailbox you are a member of. A mailbox you may only read is
`isReadOnly`, and every change to it fails with `accountReadOnly`. The
primary mail account is your own mailbox. An account id you have no access
to answers `accountNotFound`.

## Signing in

Create credentials in **Settings** (the gear button) in the web client:

- **API key** (`msak_…`, under **API keys**), sent as
  `Authorization: Bearer <key>`. Choose the mail access, **Read and send**,
  **Read and draft**, **Read only** (the last two cannot change mail over
  JMAP) or **No mail**, and optionally limit it to some mailboxes; the
  others are not listed. Best for scripts. The same keys connect AI clients
  to the [MCP server](mcp.md); their **Calendar** access (no calendar, read
  only, or read and add events) is used only there. API keys do not work
  for CalDAV or CardDAV.
- **App password** (`msap_…`, under **Devices & apps**), sent as HTTP
  Basic with your email address as the user name. For mail apps that only
  know user name and password.

Tokens of **Connected apps** (`msat_…`, made when an AI client signs in
with OAuth) are for MCP only and do not work for JMAP.

Both are shown once and stored hashed; delete one to revoke it at once.

```sh
curl -s -H "Authorization: Bearer $MAILSAIL_KEY" https://mail.example.com/.well-known/jmap
curl -s -H "Authorization: Bearer $MAILSAIL_KEY" -H 'Content-Type: application/json' \
  https://mail.example.com/jmap/api -d '{
    "using": ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
    "methodCalls": [["Email/query", {"accountId": "<id>", "filter": {"text": "invoice"}, "limit": 10}, "q"]]
  }'
```

## Search

`Email/query` filters follow RFC 8621. The web client's search box turns
`from:`, `to:`, `cc:`, `bcc:`, `subject:`, `body:`, `has:attachment`,
`is:unread`, `is:read`, `is:starred`, `in:<folder>`,
`after:YYYY-MM-DD` and `before:YYYY-MM-DD` into those filters; other words
search the full text, in English and Chinese alike.

## Sending

`Email/set` creates the message (usually in Drafts) and
`EmailSubmission/set` sends it, with `onSuccessUpdateEmail` to file it in
Sent. Undo send uses the `HOLDFOR` parameter (RFC 4865): the submission waits
that many seconds and can be cancelled meanwhile by setting its
`undoStatus` to `canceled`.

Scheduled send uses `HOLDUNTIL` with a UTC date up to a year ahead
(`maxDelayedSend` in the submission capability). File the message in the
mailbox with role `scheduled` (instead of Sent) in `onSuccessUpdateEmail`:
the server moves it to Sent once it goes out, and back to Drafts, as a
draft again, when the submission is cancelled. Pending scheduled sends are
`EmailSubmission/query` with `{"undoStatus": "pending"}`.

## Snooze

Every account has a mailbox with role `snoozed`. Setting an email's
`snoozedUntil` (a UTC date in the future; a Mailsail extension to the Email
object, returned only when asked for in `properties`) moves it there and
adds the `$snoozed` keyword. When the time comes the server puts it back in
the Inbox, unread, with `receivedAt` set to that time so it sorts first.
Setting `snoozedUntil` to `null` brings it back at once; moving it out of
Snoozed by hand ends the snooze.

## Sender checks

An email's `authentication` (a Mailsail extension, returned only when asked
for in `properties`) is how the checks on arrival came out: `{"spf", "dkim",
"dmarc", "policy"}`. The first three are `pass`, `fail`, `none` and the like.
`dmarc: "pass"` means the mail really came from the From address's domain.
`policy` is what that domain asks for mail that fails DMARC (`none`,
`quarantine`, `reject`), or empty when it publishes nothing. Mail written or
imported here was not checked: everything is `none`.

## Sender pictures

An email's `avatar` (a Mailsail extension, returned only when asked for in
`properties`) is the path, on this server, of a picture to show for its
sender, or `null` when the client should draw initials. Fetch it with the
same credentials as the API (session cookie, API key or app password). It
is, in order:

1. the photo on one of the reader's own contacts with the From address
   (`/jmap/avatar/contact/{id}`): a photo embedded in the vCard; photo
   links are not followed;
2. the sender's brand logo from [BIMI](https://bimigroup.org/)
   (`/jmap/avatar/bimi/{domain}?s=…`), offered only when the message passed
   DMARC and the From domain enforces it (`p=quarantine` or `p=reject`).
   The server looks up `default._bimi.<domain>` (then the organisational
   domain), fetches the SVG logo and serves it as a 128×128 PNG. The mark
   certificate (VMC/CMC) is not checked, so a logo shows that the domain
   is genuine, not that it is a registered trademark. The `BIMI-Selector`
   header is not read.

Either can answer 404 (the contact changed, the domain has no logo, or
the logo could not be drawn): fall back to initials. Answers are cached by
the client for a day (an hour for 404). Senders never see the reader's
address: the server fetches logos, and caches them by domain.

## Syncing

States are per account and type. The change log keeps 30 days: a client
away for longer gets `cannotCalculateChanges` and must resync from scratch.

## Limits

| | |
| --- | --- |
| Upload size | 50 MB |
| Method calls per request | 32 |
| Objects per `get` / `set` | 500 / 500 |
| Concurrent requests / uploads per user | 8 / 4 |

The session object reports the exact values (`capabilities` of
`urn:ietf:params:jmap:core`).
