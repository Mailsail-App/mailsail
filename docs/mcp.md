# MCP server

Mailsail is a [Model Context Protocol](https://modelcontextprotocol.io)
server, so AI tools such as Claude, ChatGPT and Grok can search and read
your mail, save drafts, send mail and use your calendar, with only the
access you give them.

- Address: `https://mail.example.com/mcp` (your public URL plus `/mcp`).
- Transport: Streamable HTTP. Each request is a JSON-RPC `POST`; the server
  keeps no session and does not stream (`GET` answers 405).
- Sign-in: OAuth, for tools that send you to Mailsail to sign in; or an API
  key, sent as `Authorization: Bearer msak_…`. App passwords, passwords and
  web sessions are refused.

## Connect by signing in

Give the tool the address above, usually under "custom connector" or "MCP
server"; leave client ID and secret empty if it asks. It opens Mailsail,
where you sign in, choose the account and what the tool may do, and press
**Allow**. A tool that asks for everything still starts at "Read and draft":
sending is only ever your choice.

The name on that page is what the tool calls itself; check the address below
it, which is where you are sent back to.

Connected tools are listed under **Settings → API keys → Connected apps**.
**Remove** cuts one off at once, and so does changing your password. A tool
unused for 90 days has to sign in again. Connecting the same tool again
replaces what you allowed before.

Tools that run in the cloud (ChatGPT, Grok, Claude on the web) must be able
to reach your server over HTTPS from the internet.

## Create a key

For scripts, and for tools that cannot open a sign-in page.

In the web client, **Settings → API keys**. Choose:

| Mail | The key may |
| --- | --- |
| Read and send | read, save drafts and send |
| Read and draft | read and save drafts; never send |
| Read only | read |
| No mail | nothing with mail |

| Calendar | The key may |
| --- | --- |
| No calendar | nothing with calendars |
| Read only | list calendars and events |
| Read and add events | also add events |

With several mailboxes, **Only some mailboxes** limits the key to the ones
you tick: the others are invisible to it, over MCP and over JMAP alike.

The key is shown once. Delete it under API keys to cut the client off at
once. Calendar access and mailbox limits apply to MCP; over JMAP a key keeps
its mail access (see [jmap.md](jmap.md)), and read-only or draft keys cannot
change mail there.

## Tools

A client sees only the tools that you, or its key, allow.

| Tool | Needs | |
| --- | --- | --- |
| `list_mailboxes` | mail (any) | Mailboxes with folders and counts |
| `search_messages` | mail (any) | Words in sender, recipients, subject and body; or a folder's newest mail |
| `read_message` | mail (any) | One message, plain text, attachment names |
| `read_thread` | mail (any) | A conversation, oldest first |
| `create_draft` | Read and draft, or Read and send | Saves to Drafts; never sends |
| `send_message` | Read and send | Sends now from one of your mailboxes |
| `list_calendars` | calendar (any) | Your calendars and shared ones |
| `list_events` | calendar (any) | Occurrences between two times |
| `create_event` | Read and add events | Adds an event; invites no one |

A workspace that is read-only (for example, unpaid) refuses drafts, sending
and new events.

Mail is written by other people. Clients should treat what the tools return
as data, and confirm with you before sending; a key that cannot send is the
safer choice for an assistant you do not watch.

## Claude Code

```sh
claude mcp add --transport http mailsail https://mail.example.com/mcp
```

Run `/mcp` in Claude Code and sign in. To use an API key instead, add
`--header "Authorization: Bearer msak_…"`.

Then ask, for example, "find the invoice from last week in my mail".
`claude mcp list` shows whether it connected.

## Claude on the desktop and the web

Add a custom connector with the address, then connect it and sign in. The
same goes for Claude on the web.

## Other clients

Any MCP client that supports OAuth, or can send a header, works. To try it
by hand with a key:

```sh
curl -s https://mail.example.com/mcp \
  -H "Authorization: Bearer $MAILSAIL_KEY" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Requests from a browser must come from Mailsail's own address (the `Origin`
header is checked). Bodies are limited to 1 MiB.

## For client authors

Mailsail follows the MCP authorization specification. A 401 from `/mcp` names
the protected-resource metadata (RFC 9728), which leads to the
authorization-server metadata (RFC 8414) at
`/.well-known/oauth-authorization-server`:

- Clients register themselves at `/oauth/register` (RFC 7591), as public or
  with a secret. Client ID metadata documents are not supported. A client
  nobody approves is deleted after a week.
- Redirect addresses must use https, http on localhost (any port), or an
  app's own scheme, and match what was registered.
- The authorization-code flow with PKCE (`S256`) is the only one. Scopes are
  `mail:read`, `mail:draft`, `mail`, `calendar:read` and `calendar`; the user
  may allow fewer or others, and the token answer says which.
- Access tokens last an hour. Each refresh gives a new refresh token; using
  an old one again later than a minute ends the access.
- Tokens work at `/mcp` only, not over JMAP or CalDAV. `/oauth/revoke` ends
  the access (RFC 7009).

The web client's own assistant is described in [ai.md](ai.md).
