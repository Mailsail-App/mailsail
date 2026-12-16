Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- Importing an .mbox file whose text has unquoted lines starting with "From " no longer cuts those messages into pieces without a sender or subject. Importing the same file again repairs the messages an earlier import cut up and deletes the pieces.
- A mailbox you may only read says so above the message and in the right-click menu, instead of just leaving out Delete and the other actions.
