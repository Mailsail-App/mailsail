Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- When a reply goes out, the message it answers is marked as answered, in every app and over IMAP.
- [mac] Opening a message shows its whole conversation, your replies included, without going to Sent. Earlier messages fold to one line; a click opens them. Replied messages show an arrow in the list.
- [mac, ios] Replies from the apps join the conversation of the message they answer.
