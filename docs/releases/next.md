Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Domains on Cloudflare: "Set up with Cloudflare" adds the missing DNS
  records after the admin approves it on Cloudflare (OAuth). Existing
  records are never changed. Needs `MAILSAIL_CLOUDFLARE_CLIENT_ID` and
  `MAILSAIL_CLOUDFLARE_CLIENT_SECRET`, a Cloudflare OAuth client whose
  redirect URI is `<public URL>/api/v1/cloudflare/callback`.
