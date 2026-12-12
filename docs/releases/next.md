Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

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
