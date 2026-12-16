Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- With Amazon SES, a new domain whose DNS is in place now says it is being
  verified for sending instead of "Waiting for DNS", and is checked every
  minute until it is.
- Admins can change a member's name and sign-in email under Admin → Members,
  their own included, for instance after a typo in the domain.
