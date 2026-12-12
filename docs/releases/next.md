Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Send from a domain alias: when a domain is an alias of another, every
  mailbox's address and aliases there can also send as the same name at
  the alias domain, signed with the alias domain's own DKIM key. They show
  up as sending identities in the web app, the native apps and over JMAP,
  unless the alias domain gives that address to a mailbox or alias of its
  own. Migration `00029` adds the triggers that tell JMAP clients.
