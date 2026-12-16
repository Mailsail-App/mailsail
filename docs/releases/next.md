Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- [mac, ios, android] A shared mailbox you are given access to appears at the next sync, and one you lose access to goes away, without restarting the app.
- [android] The menu names each mailbox when you have several, your own first.
