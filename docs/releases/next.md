Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- A domain on Cloudflare offers **Set up with Cloudflare** whenever a
  record is missing. It was hidden while the domain was still active, such
  as after the server's sending relay changed, and after **Check again**.
  It also updates an SPF record Mailsail asked for earlier.
- Hosted servers with a platform relay (`MAILSAIL_PLATFORM_SES_*`): free
  subdomains no longer send mail; workspaces send from their own domain.
