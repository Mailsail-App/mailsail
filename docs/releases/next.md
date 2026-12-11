Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Web: a top bar with mail search, an app switcher (Mail, Calendar,
  Contacts, Drive, Admin), settings and an account menu with the language
  and sign-out; the mail folders collapse to icons; the message list and
  reader share one card; admins see a notice when a domain's DNS is not in
  place; a loading screen shows while the app starts.
- Web: short mail addresses: `/mail/inbox`, `/mail/sent`,
  `/mail/inbox/<conversation>`; other mailboxes use `/mail/a/<id>/inbox`.
  Old links redirect.
