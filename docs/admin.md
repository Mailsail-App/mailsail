# Administering a workspace

Owners and admins see **Admin** in the account menu (your initial, bottom
left). Its pages:

| Page | What it is for |
| --- | --- |
| **Domains** | Domains the workspace receives and sends for, their DNS records and checks, and domain aliases |
| **Members** | People who can sign in, their roles, suspending and signing them out |
| **Mailboxes and aliases** | Personal and shared mailboxes, who can open them, aliases and catch-alls |
| **Groups** | Groups and mailing lists ([groups.md](groups.md)) |
| **Relays** | Receiving and sending through relay services ([self-hosting.md](self-hosting.md#sending-mail)); not shown on a hosted install |
| **Sending** | The daily sending limit and the suppression list |
| **Workspace** | Name, export, and deleting the workspace |
| **AI assistant** | The provider for the assistant ([ai.md](ai.md)) |
| **Webhooks** | Endpoints that hear about mail events ([webhooks.md](webhooks.md)) |
| **Backups** | Backups and restores, for the server's owner ([self-hosting.md](self-hosting.md#backups-from-the-admin-pages)) |
| **Audit log** | Security-relevant changes |
| **Security policies** | Two-step sign-in, links, delegation, content rules ([security-policies.md](security-policies.md)) |
| **Single sign-on** | OpenID Connect and SCIM ([sso.md](sso.md)) |
| **Retention & holds** | Retention rules and legal holds ([compliance.md](compliance.md)) |

## Roles

- **Owner**: everything an admin can do, plus the things that could lock
  the workspace out: deleting the workspace, backups and restores, and
  managing other owners. Owners keep password sign-in when single sign-on
  is required.
- **Admin**: the Admin pages.
- **Member**: their own mail, calendar, contacts and drive, and what
  others share with them.

## Members

**Add member** creates an account with the address they sign in with and
an initial password to share with them privately. From a member's row
you can change their role or sign-in address, **Suspend** them (they can
no longer sign in, and their app passwords stop working),
**Sign out everywhere**, or delete them. Deleting signs them out and
cannot be undone. The **Two-step** column shows who has a second factor.

## Mailboxes and aliases

A mailbox is an address that receives mail.

- **Personal** mailboxes belong to one person.
- **Shared** mailboxes are team addresses such as `support@`. Under **Who
  has access**, give people **Owner**, **Read and send** or **Read only**.
  Shared mailboxes appear in each person's mailbox list and, for mail
  apps, under `Shared Mailboxes/` ([imap.md](imap.md)).

A mailbox's **display name** is the sender name on mail it sends.

**Aliases** are extra addresses that deliver straight into a mailbox, on
any of the workspace's domains. People can also send from them. A
mailbox can be the **catch-all** for a domain: everything sent to an
address at that domain with no mailbox or alias of its own lands there.
Deleting a mailbox removes its aliases too.

## Domain aliases

On a domain's page, **Domain alias** makes it an alias of another of the
workspace's domains: mail to any address at it that has no mailbox or
alias of its own goes to the same address at the other domain (mail to
`anyone@example.org` reaches `anyone@example.com`). People can also send
from those addresses. A domain that others already use as their target
cannot itself be an alias.

## Audit log

**Admin → Audit log** lists security-relevant changes in the workspace,
newest first: sign-ins and failed sign-ins, members and roles, passwords,
recovery emails, two-step and passkeys, app passwords, connected apps,
domains, mailboxes and aliases, relays and sending, webhooks, the AI
assistant, and the 0.1.0 team features (groups, delegation, Drive shares,
single sign-on, policies, retention and holds). Each entry
shows when, who, what, the target and the IP address. Entries cannot be
edited or deleted.

Behind a reverse proxy, set `MAILSAIL_TRUSTED_PROXIES` so the log sees
real client addresses. The same list is at `GET /api/v1/admin/audit-logs`
(newest first; page with `before` and `limit`).
