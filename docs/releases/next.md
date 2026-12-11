Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Domains on Cloudflare: "Replace with Mailsail's records" deletes another
  mail service's MX and SPF on Cloudflare and adds Mailsail's, after a
  confirmation. The new record goes in before the old one is removed.
- DNS checks ask the domain's own nameservers first, so records added a
  moment ago show as found instead of waiting for cached answers to expire.
