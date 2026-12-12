Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Aliases can be on any of the workspace's verified domains, not just the
  mailbox's own: the admin page has a domain picker. A mailbox can have at
  most 30 aliases (catch-alls aside).
- Domain aliases: a domain's page can make it an alias of another domain, so
  every address there also works at this domain. The domain's own mailboxes
  and aliases still come first; then the other domain's addresses, this
  domain's catch-all, and the other domain's catch-all. Migration `00028`
  adds `domains.alias_of`.
