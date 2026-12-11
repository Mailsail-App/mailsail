Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted installs: a workspace that signs up with its own domain gets no
  mail domain or alias on the free subdomain; the subdomain is only its web
  address. The control API returns it as `host`; `owner_alias` is gone.
