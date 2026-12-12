# MCP server

Mailsail is a [Model Context Protocol](https://modelcontextprotocol.io)
server, so AI clients such as Claude Desktop and Claude Code can search and
read your mail, save drafts, send mail and use your calendar, with only the
access you give them.

- Address: `https://mail.example.com/mcp` (your public URL plus `/mcp`).
- Transport: Streamable HTTP. Each request is a JSON-RPC `POST`; the server
  keeps no session and does not stream (`GET` answers 405).
- Sign-in: an API key, sent as `Authorization: Bearer msak_…`. App
  passwords, passwords and web sessions are refused.

## Create a key

In the web client, **Settings → Security → API keys**. Choose:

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

A client sees only the tools its key allows.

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
claude mcp add --transport http mailsail https://mail.example.com/mcp \
  --header "Authorization: Bearer msak_…"
```

Then ask, for example, "find the invoice from last week in my mail".
`claude mcp list` shows whether it connected.

## Claude Desktop

Claude Desktop's custom connectors sign in with OAuth, which Mailsail does
not offer, so connect through the `mcp-remote` bridge (needs Node.js). In
**Settings → Developer → Edit Config**, add to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "mailsail": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://mail.example.com/mcp", "--header", "Authorization:${MAILSAIL_AUTH}"],
      "env": { "MAILSAIL_AUTH": "Bearer msak_…" }
    }
  }
}
```

Restart Claude Desktop; Mailsail's tools appear under the tools menu.

## Other clients

Any MCP client that can send a header works. To try it by hand:

```sh
curl -s https://mail.example.com/mcp \
  -H "Authorization: Bearer $MAILSAIL_KEY" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Requests from a browser must come from Mailsail's own address (the `Origin`
header is checked). Bodies are limited to 1 MiB.

The web client's own assistant is described in [ai.md](ai.md).
