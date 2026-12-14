Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**
- [ios, mac] Tapping a notification for another signed-in account switches to that account and opens the mail, even before it has synced.
- [android] Several accounts: add one from the account menu, switch between them, sign out of one or all. Notifications open the mail in its own account.
