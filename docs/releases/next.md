Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Backups in the admin pages (self-hosted installs, owner only): create a
  backup of the whole server now (the same archive as `mailsail backup`,
  kept in the server's storage), list, download and delete backups, back up
  daily or weekly and keep the newest N, and restore a listed or uploaded
  backup after typing the workspace's name. On a hosted install, workspace
  admins get the workspace export there instead.
