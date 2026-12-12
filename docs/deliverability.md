# Deliverability reports

Each domain's page in **Admin → Domains** shows what other mail systems
report about it:

- **DMARC aggregate reports** (RFC 7489): for each day, how much mail
  claiming to be from the domain passed or failed DMARC at Gmail, Outlook
  and other receivers, and which sources failed most.
- **SMTP TLS reports** (RFC 8460): how many senders reached this server
  over TLS, and which TLS failures they saw.

It also serves the domain's **MTA-STS** policy (RFC 8461), which tells
senders to deliver to this server only over valid TLS.

All of these records are optional. They never affect whether the domain is
active.

## Report addresses

Every verified domain receives reports at two addresses, without a mailbox:

| Address | Receives |
| --- | --- |
| `dmarc-reports@<domain>` | DMARC aggregate reports |
| `tls-reports@<domain>` | SMTP TLS reports |

Mail to them is read as reports and is not filed in any mailbox. If a
mailbox or alias with the same address exists, it gets the mail instead
and nothing is read as a report.

The suggested DNS records point there:

| Host | Type | Value |
| --- | --- | --- |
| `_dmarc.<domain>` | TXT | `v=DMARC1; p=none; rua=mailto:dmarc-reports@<domain>` |
| `_smtp._tls.<domain>` | TXT | `v=TLSRPTv1; rua=mailto:tls-reports@<domain>` |

A DMARC record that already exists with another policy still passes the
check. Add the `rua=` address to it to get reports here; other report
addresses may stay in the list.

Reports arrive as zip, gzip or plain XML (DMARC) and gzip or plain JSON
(TLS) attachments. Mailsail limits what it reads: 10 MiB per attachment,
16 MiB per report once decompressed, at most 200 times the compressed size,
5 reports per message, 10 files per zip and 5,000 rows per DMARC report.
A report that breaks a limit or does not parse is logged and dropped. A
report about another domain is dropped too, and so is a report sent to the
wrong address (a DMARC report sent to `tls-reports@`). A report a receiver
sends twice is kept once.

Reports are kept with the domain and deleted with it.

## MTA-STS

The policy is served at `https://mta-sts.<domain>/.well-known/mta-sts.txt`
by Mailsail itself, for every verified domain:

```
version: STSv1
mode: testing
mx: <MAILSAIL_MAIL_HOST>
max_age: 86400
```

Two more records are suggested when `MAILSAIL_PUBLIC_URL` uses `https`:

| Host | Type | Value |
| --- | --- | --- |
| `_mta-sts.<domain>` | TXT | `v=STSv1; id=<policy id>` |
| `mta-sts.<domain>` | CNAME | the public URL's host |

The policy host check passes for a CNAME to the public host, or for an A
or AAAA record with one of its addresses.

The `id` is derived from the policy, so it changes whenever the policy
does (a new mode, or a new mail host). The domain page then shows the
`_mta-sts` record as a mismatch until it is updated; senders fetch the
policy again only when the id changes.

Domains start in **testing**: senders report TLS failures but still
deliver. Watch the TLS reports, then switch the mode to **enforce** on the
domain page (senders then refuse to deliver without valid TLS; `max_age`
becomes two weeks) or to **off** (`mode: none`) to withdraw it.

Enforce only when the domain's MX points straight at this server and its
SMTP listener has a valid certificate for `MAILSAIL_MAIL_HOST`. When mail
reaches Mailsail through a relay or Cloudflare Email Routing, the policy's
`mx` is not where senders connect; leave the mode in testing or turn it off.

### HTTPS for mta-sts hosts

Senders fetch the policy over HTTPS, so the proxy in front of Mailsail
needs a certificate for each `mta-sts.<domain>`. With on-demand TLS (see
[hosting.md](hosting.md)), `GET /tls/allowed?domain=mta-sts.<domain>`
answers 200 for every verified domain, so Caddy gets the certificates as
senders ask. Otherwise add the names to your certificate yourself.

## Cloudflare

**Set up with Cloudflare** on the domain page also adds the reporting
records, the `mta-sts` CNAME unproxied. It is offered on an active domain
while one of them is missing. An existing DMARC record without the report
address is left alone unless you choose to replace records.

## API

- `GET /api/v1/admin/domains/{id}/reports?days=30`: daily pass/fail
  counts, top failing sources and the reports received (DMARC and TLS).
- `PUT /api/v1/admin/domains/{id}/mta-sts` with `{"mode": "enforce"}`
  (`testing`, `enforce` or `none`).
- The domain's `reporting` list holds the three optional records and their
  check results; `mta_sts_mode` its current mode.
