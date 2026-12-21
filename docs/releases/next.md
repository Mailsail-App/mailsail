Changes on dev that are not released yet. Add a line with each change,
starting with the platforms it concerns when it is not the server's:
"- [mac, ios] Faster search." At a server release the untagged lines become
docs/releases/vX.Y.Z.md and VERSION names X.Y.Z; `scripts/release.py new
mac|ios|android X.Y.Z` moves an app's lines into its notes. See
docs/releases/README.md.

**Changes**

- [ios] Mail laid out with a left-aligned table, such as Fly.io's sign-in codes, shows in full instead of as an empty strip.
- Groups, which can be mailing lists: an address, who may post to it, and whether members may send as it. Managed under Admin → Groups or through SCIM.
- Drive files and folders can be shared with people and groups as viewers or editors, and a "Shared with me" view lists what others shared.
- Mailbox delegation: let a colleague read your mailbox, or also send as you, with a Sender line naming them.
- Single sign-on through any OpenID Connect provider, optionally required for members, and SCIM 2.0 provisioning of people and groups. See docs/sso.md.
- Retention rules and legal holds, with mbox export of held mail, under Admin → Compliance. See docs/compliance.md.
- Security policies: required two-step sign-in, switches for share links and delegation, rules that stop outgoing mail with card or ID numbers, and signing a member out everywhere. See docs/security-policies.md.
