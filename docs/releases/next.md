Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- Admins can rename the workspace under Admin → Workspace. The name must not
  be another workspace's; addresses stay the same. Hosted servers can refuse
  words in it (`MAILSAIL_BLOCKED_WORKSPACE_WORDS`).
