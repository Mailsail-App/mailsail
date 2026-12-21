# Single sign-on and SCIM

Mailsail can sign people in through your identity provider (Okta,
Microsoft Entra ID, Google Workspace, Keycloak, Authentik, or any other
OpenID Connect provider). It can also keep the workspace's people and
groups in step with the provider's directory through SCIM 2.0.

## Single sign-on (OpenID Connect)

1. In your identity provider, create an OpenID Connect web application.
   - Redirect (callback) URI: `https://<your Mailsail address>/api/v1/auth/sso/callback`.
     **Admin → Single sign-on** shows the exact value.
   - Scopes: `openid email profile`.
2. Under **Admin → Single sign-on**, enter:
   - The **issuer**, for example `https://acme.okta.com` or
     `https://login.microsoftonline.com/<tenant id>/v2.0`. Mailsail reads
     the provider's settings from `<issuer>/.well-known/openid-configuration`.
   - The **client ID** and **client secret**. The secret is encrypted with
     the master key and never shown again.
3. Save. The sign-in page now has a **Sign in with single sign-on** button.
   People enter their email address, and the address's domain (one of the
   workspace's verified domains) picks the workspace.

Sign-in uses the authorization code flow with PKCE, a nonce and a state
bound to a short-lived cookie. The provider's signing keys are fetched
again when a token carries an unknown key, so key rotation needs no
action. An account matches on its email address, which the provider must
report as verified.

**Options**

- **Require single sign-on.** Members can no longer sign in with a
  password; signing in with one starts single sign-on instead. Owners
  keep password sign-in, so a broken provider cannot lock the workspace
  out.
- **Create accounts on first sign-in.** Someone the provider vouches for,
  with an address on one of the workspace's domains, gets an account the
  first time they sign in. Without it, an admin or SCIM must add them
  first.

A failed sign-in returns to the sign-in page with a reason (expired,
refused by the provider, no account, account suspended). Details are in
the server log; tokens and claims are never logged.

## SCIM provisioning

SCIM lets the identity provider add, change, suspend and remove people,
and manage groups (see [Groups](groups.md)).

1. Under **Admin → Single sign-on → SCIM**, select **Create token**. The
   token (starting `mssc_`) is shown once; only its hash is stored. Making
   a new token replaces the old one, and **Revoke** turns SCIM off.
2. In your identity provider, set:
   - SCIM base URL: `https://<your Mailsail address>/scim/v2`
   - Authentication: bearer token, the token from step 1.

Supported: `/Users` and `/Groups` with GET (including `filter=userName eq
"…"` and paging), POST, PUT, PATCH and DELETE, plus
`/ServiceProviderConfig`, `/ResourceTypes` and `/Schemas`.

- Setting `active` to false suspends the person and signs them out
  everywhere. Setting it back to true restores them.
- DELETE removes the person, as **Admin → Members** does.
- Owners are managed in Mailsail only: SCIM cannot suspend, change or
  delete them.

Every change made through SCIM is in the audit log, marked with source
`scim`.
