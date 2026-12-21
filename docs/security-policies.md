# Security policies

Admins set these under **Admin → Security policies**. Each change is recorded in the
audit log as `policy.change`.

## Require two-step sign-in

When this is on, everyone must set up a second factor before they can use
the web client and the REST API. A second factor is an authenticator app (TOTP) or a passkey.
Signing in through [single sign-on](sso.md) also counts, because the
identity provider is then responsible for it.

Someone without a second factor can still sign in, but every page is
replaced by a prompt to set one up. The API answers `403
two_factor_required` to everything except signing in and out, reading
their own account, setting up two-step codes, passkeys or a password, and
unpairing a device.

The check covers the web client's pages and the REST API (`/api/v1`) only.
JMAP, IMAP and SMTP, CalDAV and CardDAV, and MCP do not check it, so
existing app passwords, API keys and connected apps keep working for
someone without a second factor.

You can only turn this on while your own session has a second factor (an
authenticator app, a passkey, or a sign-in through single sign-on), so an
admin cannot lock themselves out.

## Links that anyone can open

Turning this off stops people from making [Drive](drive.md) share links.
Links that already exist answer 404 until links are allowed again; they are
not deleted. Sharing with people and groups in the workspace is not
affected.

## Mailbox delegation

Turning this off stops people from giving others access to their mailbox
(see [delegation](groups.md#delegation)). Existing delegates keep their
access until the owner removes them.

## Content rules

Content rules stop outgoing mail that contains sensitive data. They are
checked whenever mail is sent: from the web client, the apps, mail apps
(SMTP and JMAP) and the API. The subject, the text and HTML bodies, and
the names of attachments are checked.

| Detector | Finds |
| --- | --- |
| Credit card numbers | 13 to 19 digits that pass the Luhn check |
| Chinese ID numbers | 18-character resident ID numbers with a valid check digit |
| US Social Security numbers | `123-45-6789` style numbers, leaving out invalid ranges |
| Keywords | Any of the listed words or phrases, separated by commas. Case is ignored, and a keyword matches inside longer words too |
| Regular expression | A pattern you write (Go RE2 syntax). Case-sensitive unless the pattern starts with `(?i)` |

Each rule applies either to mail with **recipients outside the workspace**
(the default) or to **all mail**. A workspace can have up to 50 rules, each
with a name of up to 100 characters. Other servers of the same installation
may take up to 30 seconds to apply a change.

A message that matches is not sent. The sender sees which rule stopped it,
and the audit log records `policy.message_blocked` with the rule's name and
the sender. The audit log never stores the message's content or the matched
text.

Content rules do not apply to automatic forwarding or vacation replies.

## Signing a member out everywhere

**Admin → Members → Sign out everywhere** ends all of a member's sessions in
browsers and the apps, and unpairs their phones and Macs. Use it when a
device is lost or someone leaves. **App passwords for mail apps keep
working**: when someone leaves, also suspend or delete the member under
**Admin → Members**, which stops those too. Only an owner can do this to
another owner. Recorded as `user.sign_out`.
