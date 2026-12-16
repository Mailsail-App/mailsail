Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- Admins can rename the workspace under Admin → Workspace.
- Hosted servers: owners can change the workspace's free address there, such
  as `acme.mailsail.app`, to one no other workspace has. Mailboxes and
  sign-in addresses on it move along; the old address keeps working until
  the next change. `MAILSAIL_BLOCKED_WORKSPACE_WORDS` refuses words in names
  and addresses.
- Invitations sent to an address at a domain alias are recognised as the
  user's own.
