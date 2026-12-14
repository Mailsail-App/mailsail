Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Amazon SES: Mailsail adds each domain to SES with its own DKIM key once
  the domain's `ms1._domainkey` record is published, so SES needs no extra
  records or console steps; deleting the domain removes it from SES. A new
  domain becomes active once SES has verified it.
- `MAILSAIL_SEND_SPF_INCLUDE` replaces the relay's name in domains' SPF
  records with one of your own, such as `_spf.example.com`.
- Hosted servers no longer tell workspaces which relay sends their mail.
