Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- AI tools connect by signing in: give Claude, ChatGPT, Grok or any other MCP
  client the address `https://<your server>/mcp`, and it opens Mailsail to ask
  what it may do. Connected apps are listed, and removed, under Settings → API
  keys. API keys still work. A reverse proxy that passes only some paths must
  also pass `/oauth/` and `/.well-known/oauth-*`.
- Migration 00034 adds the tables for this.
