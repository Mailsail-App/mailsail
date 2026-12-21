# Security policies

Admins set these under **Admin → Security**. Each change is recorded in the
audit log as `policy.change`.

## Require two-step sign-in

When this is on, everyone must have a second factor before they can use the
workspace. A second factor is an authenticator app (TOTP) or a passkey.
Signing in through [single sign-on](sso.md) also counts, because the
identity provider is then responsible for it.

Someone without a second factor can still sign in, but every page is
replaced by a prompt to set one up. The API answers `403
two_factor_required` to everything except signing in and out, reading
their own account, setting up two-step codes, passkeys or a password, and
unpairing a device.

You can only turn this on after setting up a second factor yourself, so an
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
(SMTP and JMAP) and the API. The subject, the text and the
names of attachments are checked.

| Detector | Finds |
| --- | --- |
| Credit card numbers | 13 to 19 digits that pass the Luhn check |
| Chinese ID numbers | 18-character resident ID numbers with a valid check digit |
| US Social Security numbers | `123-45-6789` style numbers, leaving out invalid ranges |
| Keywords | Any of the listed words or phrases, ignoring case |
| Regular expression | A pattern you write (Go RE2 syntax) |

Each rule applies either to mail with **recipients outside the workspace**
(the default) or to **all mail**. A workspace can have up to 50 rules.

A message that matches is not sent. The sender sees which rule stopped it,
and the audit log records `policy.message_blocked` with the rule's name and
the sender. The audit log never stores the message's content or the matched
text.

Content rules do not apply to automatic forwarding or vacation replies.

## Signing a member out everywhere

**Admin → Members → Sign out everywhere** ends all of a member's sessions in
browsers and the apps, and unpairs their phones and Macs. Use it when a
device is lost or someone leaves. Only an owner can do this to another
owner. Recorded as `user.sign_out`.
