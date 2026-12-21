# Single sign-on and SCIM

Mailsail can sign people in through your identity provider (Okta,
Microsoft Entra ID, Google Workspace, Keycloak, Authentik, or any other
OpenID Connect provider). It can also keep the workspace's people and
groups in step with the provider's directory through SCIM 2.0.

## Single sign-on (OpenID Connect)

Before you start, set `MAILSAIL_PUBLIC_URL` (`http.public_url`) to the
address people open, such as `https://mail.example.com`. The redirect URI
is built from it, and sign-in has to start on that same host: the state
cookie belongs to it, and a sign-in begun on another name comes back as
expired.

1. In your identity provider, create an OpenID Connect web application.
   - Redirect (callback) URI: `https://<your Mailsail address>/api/v1/auth/sso/callback`.
     **Admin → Single sign-on** shows the exact value.
   - Scopes: `openid email profile`.
2. Under **Admin → Single sign-on**, enter:
   - The **issuer**, for example `https://acme.okta.com` or
     `https://login.microsoftonline.com/<tenant id>/v2.0`. Mailsail reads
     the provider's settings from `<issuer>/.well-known/openid-configuration`.
   - The **client ID** and, for a confidential client, the **client
     secret**. Leave the secret empty for a public client, which then
     relies on PKCE alone. A saved secret is encrypted with the master key
     and never shown again; leave the field empty when you change other
     settings to keep it.
3. Save. The sign-in page now has a **Sign in with single sign-on** button.
   People enter their email address. An existing account with that
   address picks its workspace; otherwise the address's domain (one of the
   workspace's verified domains) does.

Sign-in uses the authorization code flow with PKCE, a nonce and a state
bound to a short-lived cookie. The provider's signing keys are fetched
again when a token carries an unknown key, so key rotation needs no
action. An account matches on its email address. A token whose
`email_verified` claim is false is refused; a token without the claim is
accepted.

**Options**

- **Require single sign-on.** Everyone except owners (admins included)
  can no longer sign in with a password or a passkey; signing in with a
  password starts single sign-on instead. Owners keep theirs, so a broken
  provider cannot lock the workspace out. App passwords for mail apps keep
  working.
- **Add people on their first sign-in.** Someone the provider vouches for,
  with an address on one of the workspace's **verified** domains, gets an
  account and a personal mailbox the first time they sign in, as long as
  the plan has room for another user. Without it, an admin or SCIM must
  add them first.

A failed sign-in returns to the sign-in page with a reason (expired,
refused by the provider, no account, account suspended). Details are in
the server log; tokens and claims are never logged.

## SCIM provisioning

SCIM lets the identity provider add, change, suspend and remove people,
and manage groups (see [Groups](groups.md)).

1. Set up single sign-on first; without it the server answers
   `sso_not_set_up`. Then, in the **Provisioning (SCIM)** section of
   **Admin → Single sign-on**, select **Make a token** (**New token** once
   one exists). The token (starting `mssc_`) is shown once; only its hash
   is stored. A new token replaces the old one, and **Revoke** turns SCIM
   off.
2. In your identity provider, set:
   - SCIM base URL: `https://<your Mailsail address>/scim/v2`
   - Authentication: bearer token, the token from step 1.

Supported: `/Users` and `/Groups` with GET, POST, PUT, PATCH and DELETE,
plus `/ServiceProviderConfig`, `/ResourceTypes` and `/Schemas`.

- Filters are `eq` on one attribute: users on `userName`, `emails.value`
  or `externalId`; groups on `displayName` or `externalId`.
- Paging uses `startIndex` and `count` (100 by default, at most 200).
  `excludedAttributes=members` leaves members out of groups.
- PATCH applies `add` and `replace`; on users, `remove` is ignored.
  Attributes Mailsail does not keep are ignored.
- Bulk operations, sorting and ETags are not supported.
- Groups created through SCIM have no address, so they are not mailing
  lists until an admin gives them one under **Admin → Groups**.

- Setting `active` to false suspends the person and signs them out
  everywhere. Setting it back to true restores them.
- DELETE removes the person, as **Admin → Members** does.
- Owners are managed in Mailsail only: SCIM cannot suspend or delete
  them or change their address. It can still rename them and set their
  `externalId`.

Every change SCIM makes to a person is in the audit log, marked with
source `scim`. Group changes are logged too, without that mark.
