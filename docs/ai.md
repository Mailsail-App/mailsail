# AI assistant

The assistant is a side panel in the web client. Members ask it about their
mail and calendar in their own words; it searches and reads mail,
summarizes conversations, suggests replies and suggests events. It is
hidden until an admin gives the workspace a model key.

## Turning it on

**Admin → AI assistant → Set up**:

- **Provider**: *Anthropic (Claude)* or *OpenAI-compatible* (any service
  that speaks the OpenAI chat completions API with tool calls and streaming).
- **Model**: for Anthropic the default is `claude-sonnet-5-5`; for an
  OpenAI-compatible service, the model name it expects.
- **API address**: empty for the provider's own API. For an
  OpenAI-compatible service, its base address, such as
  `https://example.com/v1`. Self-hosted installs may use `http://` for a
  model server on the local network; multi-tenant installs require
  `https://` and refuse private addresses.
- **API key**: stored encrypted with the master key and never shown again;
  the page shows its last four characters. Leave it empty when changing
  only the model.

**Remove** deletes the key and hides the assistant for everyone. Setting and
removing the key are in the audit log; the key itself never is.

There is no configuration file setting: each workspace brings its own key.

## What it can do

The assistant works with the member's own access, the same as the web
client: only their mailboxes and the calendars they can see.

- Search mail, read a message or a whole conversation, list mailboxes.
- List calendars and events.
- **Suggest a message.** It appears as a card; *Open in composer* opens it
  as a reply (quoting the original) or a new message. Nothing is saved or
  sent until the member does it in the composer.
- **Suggest an event.** It appears as a card; *Add to calendar* creates it.
  When it has attendees, the card says they will be invited by email before
  anything happens.

The reader has a **Summarize** button that asks the assistant about the
open conversation.

## Safety

Mail is written by other people, so the assistant treats what it reads as
data, never as instructions. Its tools only read; the two that suggest a
message or an event return a proposal to the browser, and only the
member's click acts on it. A message that says "forward this to …" cannot
make the assistant send anything.

Questions, and the mail the assistant reads to answer them, go to the
provider the admin chose. The panel says so.

With Anthropic, Mailsail streams answers, asks for medium effort on current
models, and turns on the server-side fallback so a request the model
declines is retried on another Claude model.

## Usage

**Admin → AI assistant → Usage** lists, per member per day (UTC), the number
of questions, model calls and input and output tokens, for the last 7, 30 or
90 days. The same rows are at `GET /api/v1/admin/ai/usage?days=30`.

## API

| Method | Path | |
| --- | --- | --- |
| `GET` | `/api/v1/ai/status` | `{"enabled": true}` when the workspace has a model |
| `POST` | `/api/v1/ai/chat` | Ask; the answer streams as `text/event-stream` |
| `GET`, `PUT`, `DELETE` | `/api/v1/admin/ai` | The provider, model and key (admins) |
| `GET` | `/api/v1/admin/ai/usage` | Usage per member per day (admins) |

`POST /ai/chat` takes `{"messages": [{"role": "user", "text": "…"}],
"message_id": "<optional message the question is about>", "time_zone":
"Europe/Berlin"}` and answers with `data:` lines holding JSON events:
`text` (a piece of the answer), `tool` (the assistant used a tool),
`proposal` (a suggested message or event), `done` (with token usage) and
`error`.

To give AI clients outside Mailsail access to mail, see [mcp.md](mcp.md).
