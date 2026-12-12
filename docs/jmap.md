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

Create credentials under **Security** in the web client:

- **API key** (`msak_…`), sent as `Authorization: Bearer <key>`. Choose
  **Read and send**, **Read and draft** or **Read only** (the last two
  cannot change mail over JMAP), and optionally limit it to some
  mailboxes; the others are not listed. Best for scripts. The same keys
  connect AI clients to the [MCP server](mcp.md).
- **App password** (`msap_…`), sent as HTTP Basic with your email address
  as the user name. For mail apps that only know user name and password.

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
