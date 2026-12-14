Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**
- [ios, mac] Tapping a notification for another signed-in account switches to that account and opens the mail, even before it has synced.
- [ios, mac] An unread count on the app icon (the Dock on a Mac): unread mail in the inboxes of every signed-in account.
