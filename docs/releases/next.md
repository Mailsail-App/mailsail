Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted sign-up: "Open your mail" on the last page signs the new owner in
  (a one-time link, valid for an hour) instead of opening the sign-in page.
- Signing in again with an account already on the browser no longer lists
  it twice in the account chooser.
- Deliverability reports: each verified domain receives DMARC aggregate
  reports at `dmarc-reports@` and SMTP TLS reports at `tls-reports@`
  (zip, gzip or XML/JSON, size-limited), shown on the domain page as
  pass/fail per day, top failing sources and the reports received. The
  suggested DMARC record now carries the `rua=` address, and a TLS-RPT
  record is suggested. Mailsail also serves each domain's MTA-STS policy
  at `mta-sts.<domain>` (testing by default, enforce or off from the
  domain page) and suggests its records; Cloudflare setup adds them all.
  See docs/deliverability.md.
