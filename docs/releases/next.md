Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- Hosted servers can send every workspace's mail through one Amazon SES
  account (`MAILSAIL_PLATFORM_SES_*`). Existing and new workspaces use it
  without seeing it, the credentials stay on the server, and one webhook
  takes bounces and complaints for all of them.
- Erasing a deleted workspace also removes its domains from SES.
