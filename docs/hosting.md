# Running Mailsail as a hosted service

A hosted install (`MAILSAIL_MULTI_TENANT=true`) serves many workspaces.
Sign-up, billing and the operator console are separate systems, not part
of this repository. They manage workspaces through the **control-plane
API** described here, which never exposes the contents of mail, files,
calendars or contacts.

## Settings

| Environment variable | YAML key | Description |
| --- | --- | --- |
| `MAILSAIL_CONTROL_KEY` / `MAILSAIL_CONTROL_KEY_FILE` | `control.key` / `control.key_file` | Shared key that signs control-plane requests: at least 32 random bytes, base64-encoded (`mailsail admin genkey`). Unset turns the API off (404) |
| `MAILSAIL_HOSTED_DOMAIN` | `control.hosted_domain` | The mail domain whose subdomains new workspaces get, such as `mailsail.email`. Unset turns provisioning off |
| `MAILSAIL_BILLING_URL` | `control.billing_url` | The billing system's page, such as `https://mailsail.app/billing`. Owners then see **Upgrade** or **Manage subscription** under Admin → Workspace, which opens a signed link to it (see [Billing links](#billing-links)). Needs the control key. Unset: no button |

### Sending through Amazon SES

One SES account can send the mail of every workspace. Its settings stay on
the server: workspaces refer to it, and never see it or its credentials.

| Environment variable | YAML key | Description |
| --- | --- | --- |
| `MAILSAIL_PLATFORM_SES_REGION` | `platform_ses.region` | The region, such as `us-east-1`. Unset turns the platform relay off |
| `MAILSAIL_PLATFORM_SES_ACCESS_KEY_ID` | `platform_ses.access_key_id` | Access key of an IAM user with the permissions in [self-hosting.md](self-hosting.md), including those that register domains |
| `MAILSAIL_PLATFORM_SES_SECRET_ACCESS_KEY` / `…_FILE` | `platform_ses.secret_access_key` / `…_file` | Its secret |
| `MAILSAIL_PLATFORM_SES_CONFIGURATION_SET` | `platform_ses.configuration_set` | Configuration set whose events go to the topic below. Set it together with the topic, or neither |
| `MAILSAIL_PLATFORM_SES_EVENTS_TOPIC_ARN` | `platform_ses.events_topic_arn` | SNS topic for Bounce, Complaint, Delivery and DeliveryDelay events. Without it bounces and complaints are not recorded, and sending is not paused for them |

At start, every workspace on a free subdomain gets the relay, as its
default unless it already has one; new workspaces get it when they are
created. Changing the key means changing the setting and restarting. With
the settings removed again, those workspaces cannot send.

Free subdomains cannot send while these settings are on, since every
workspace would share the hosted domain's reputation: to send, a workspace
adds a domain of its own. Mailsail's own messages, such as password
resets, still go out from them.

Once the server runs with these settings, subscribe the topic to
`<MAILSAIL_PUBLIC_URL>/hooks/provider/ses/platform` (HTTPS). Mailsail
confirms the subscription itself; this one webhook serves every workspace.

The limits for new workspaces and automatic pausing of sending are in
[configuration.md](configuration.md#sending).

## DNS for free subdomains

A new workspace gets `<subdomain>.<hosted domain>`, verified at once. It
receives mail immediately, so publish these records once, on the hosted
domain:

| Host | Type | Value |
| --- | --- | --- |
| `*.mailsail.email` | MX | `10 mx.mailsail.email` (this server's `MAILSAIL_MAIL_HOST`) |
| `*.mailsail.email` | TXT | the SPF record of your outbound relay, such as `v=spf1 include:amazonses.com -all` |
| `_dmarc.mailsail.email` | TXT | `v=DMARC1; p=quarantine; adkim=r; aspf=r` (covers subdomains) |

Set `MAILSAIL_SEND_SPF_INCLUDE` (such as `_spf.mailsail.email`, publishing
`v=spf1 include:amazonses.com ~all`) so workspaces' own domains include
your name rather than the relay's. With SES as the platform relay, verify
the hosted domain itself in SES; workspaces' own domains are added to SES
for them, with their DKIM keys, when those records are published. The
relay's kind is not shown to workspaces.

Each workspace's domain also has its own DKIM key. The provisioning
response lists it in `domain.records` (type `dkim`). Publish it, for
example through your DNS provider's API, before the workspace sends mail.

## Workspace web addresses

Each workspace can also be opened at its subdomain, such as
`https://acme.mailsail.email`: the sign-in page names the workspace, and
sign-in works there as at `MAILSAIL_PUBLIC_URL`. Passkeys belong to the
public address and are offered only there. Links in system mail still use
the public address.

Point a wildcard A (or AAAA) record at the server, `*.mailsail.email`, and
let the TLS proxy get certificates on demand. Before each one it should ask
`GET /tls/allowed?domain=<host>`: Mailsail answers 200 for its public
address, for each existing workspace's subdomain, for `mta-sts.<domain>`
of each verified domain (its MTA-STS policy, see
[deliverability.md](deliverability.md)), for `autoconfig.<domain>` and
`autodiscover.<domain>` while IMAP is on (mail app setup, see
[imap.md](imap.md#automatic-setup); the hosted domain counts too, as
Thunderbird asks `autoconfig.<hosted domain>` for its subdomains), and
404 for anything else. With Caddy:

```
{
	on_demand_tls {
		ask http://mailsail:8080/tls/allowed
	}
}

https:// {
	tls {
		on_demand
	}
	reverse_proxy mailsail:8080
}
```

Owners can change their workspace's address under Admin → Workspace, at most
three times a week, since each address needs a certificate. The address
before stays the workspace's, for web and mail, until the next change, so
nobody else can take it at once. Mailboxes, aliases and sign-in addresses on
the free subdomain move to the new one.

## Billing links

When an owner clicks the billing button, Mailsail sends them to
`MAILSAIL_BILLING_URL?t=<workspace id>&e=<expiry>&s=<signature>`:

- `e` is when the link stops working, in Unix seconds, 15 minutes after it
  was made.
- `s` is the hex HMAC-SHA256, with the control key, of
  `billing\n<workspace id>\n<e>`.

The billing page checks the signature and the expiry, then sends the owner
on to pay (for example Stripe Checkout) or to manage an existing
subscription (for example Stripe's customer portal). The page learns
nothing else from Mailsail; whatever it changes comes back through the
control-plane API.

## Signing requests

Every request to `/control/v1` carries four headers:

| Header | Value |
| --- | --- |
| `X-Mailsail-Timestamp` | Unix time in seconds; at most 5 minutes from the server's clock |
| `X-Mailsail-Nonce` | A fresh random value (16–100 characters), never reused |
| `X-Mailsail-Operator` | Who is acting: an operator's address, or a system such as `billing` |
| `X-Mailsail-Signature` | `hex(HMAC-SHA256(key, canonical))` |

`canonical` is these six lines joined by `\n`: the method, the request URI
(path and query exactly as sent), the timestamp, the nonce, the operator,
and `hex(SHA-256(body))` (of the empty string when there is no body). Go
code can use `control.Sign` from `internal/control`. A request that is
unsigned, wrongly signed, stale or replayed gets `401 invalid_signature`.
Repeated failures from one address are refused for 15 minutes.

Every signed request is written to the operators' log (`GET /actions`)
with the operator, the address it came from, and the result. Each change
to a workspace is also written to the workspace's own audit log, where its
admins can see it.

## Endpoints

| Method and path | Does |
| --- | --- |
| `POST /tenants` | Create a workspace, its owner and their mailbox on a free subdomain (see below) |
| `GET /tenants?q=&status=&limit=&offset=` | List workspaces, newest first, with usage |
| `GET /tenants/{id}` | One workspace with usage: users, mailboxes, domains, storage, recipients sent today |
| `PUT /tenants/{id}/plan` | `{"plan", "quota_users", "quota_storage_bytes", "daily_send_limit"}`; `null` limits mean none |
| `PUT /tenants/{id}/status` | `{"status": "active" \| "read_only" \| "suspended"}` |
| `PUT /tenants/{id}/billing` | `{"status": "trialing" \| "active" \| "past_due" \| "canceled", "trial_ends_at"}` |
| `POST /tenants/{id}/sending/pause` and `/resume` | Pause or resume the workspace's sending |
| `DELETE /tenants/{id}` | Delete a workspace, as its owner can (see below) |
| `POST /tenants/{id}/restore` | Bring back a deleted workspace within 30 days |
| `GET /actions?tenant=&limit=` | The operators' log, newest first |

Provisioning body:

```json
{
  "name": "Acme",
  "subdomain": "acme",
  "plan": "trial",
  "quota_users": 5,
  "quota_storage_bytes": 32212254720,
  "billing_status": "trialing",
  "trial_ends_at": "2027-01-01T00:00:00Z",
  "owner": {
    "local_part": "ana", "display_name": "Ana Lin", "password": "…",
    "recovery_email": "ana@gmail.com"
  },
  "domain": "acme.com",
  "team_size": "2-10",
  "relay": { "kind": "ses", "name": "Hosted", "send": true, "…": "…" }
}
```

Subdomains are 1–32 lowercase letters, digits and single hyphens. Names
such as `www`, `mail` and `admin` are reserved. `relay` is optional and
takes the same fields as **Admin → Relays**: it gives the workspace a
relay of its own instead of the [platform relay](#sending-through-amazon-ses). If any step fails, nothing is kept.

The rest is optional too:

- `domain` adds the workspace's own domain next to the free subdomain,
  pending until its DNS records are published. The answer's
  `custom_domain` lists them, so the sign-up page can show them.
- `owner.recovery_email` is the owner's personal address, outside the
  workspace. Mailsail sends it a link to confirm it; `recovery_sent` in
  the answer says whether the link went out. It needs a sending relay (the
  platform's or `relay`), or better, give the server a
  system sender (`MAILSAIL_SYSTEM_MAIL_FROM` and
  `MAILSAIL_SYSTEM_MAIL_RESEND_KEY`): then every workspace's recovery mail
  goes out from that one address. Otherwise the address is kept and the
  owner sends the link later from **Account → Security**.
- `team_size` is kept as given (a number or a range such as `2-10`) and
  shown with the workspace.

## Statuses and billing

- **active**: normal.
- **read_only**: everything can be read and exported, nothing can be
  changed, and no mail can be sent; mail still arrives. Users see a
  banner.
- **suspended**: nobody can sign in, and existing sessions end; mail
  still arrives.
- **deleted**: deleted by its owner (**Admin → Workspace**) or by an
  operator. Nobody can sign in, and mail to its addresses is refused.
  `POST /tenants/{id}/restore` brings it back within 30 days. After that,
  an hourly job erases all its rows and stored objects, logs
  `tenant.purged`, and frees its subdomain.

A workspace that is `past_due` or `canceled`, or `trialing` past
`trial_ends_at`, becomes read-only 14 days later. An hourly job does
this. Reporting `active` (paid) again makes it active, unless an operator
set read-only by hand. **Admin → Workspace** shows admins their plan,
usage and the date the workspace would become read-only.
