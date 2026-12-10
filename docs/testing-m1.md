# M1 verification

Everything in M1's acceptance list is covered by automated tests, except
passkeys in real browsers, which need a person and a fingerprint.

## Automated

```sh
make test              # unit tests
make test-integration  # needs Docker; starts a throwaway PostgreSQL
```

| Acceptance criterion | Test |
| --- | --- |
| Fresh install redirects every page to the wizard; wizard works once | `TestInstallWizard` |
| Passwords stored with Argon2id | `TestPasswordHashIsArgon2id`, `TestSetupSignsTheOwnerIn` |
| More than 10 failed sign-ins per IP per minute → 429 | `TestLoginRateLimit` |
| With TOTP on, a password alone does not sign in | `TestTOTP` |
| Passkey registration and sign-in (virtual authenticator) | `TestPasskey` |
| A member gets 403 on every admin endpoint | `TestMemberIsForbiddenOnEveryAdminRoute` |
| Expected DNS records listed; pass / missing / mismatch | `TestDomainDNSStates`, `TestCheckRecordStates` |
| One domain cannot be active in two tenants | `TestDomainCannotBeActiveInTwoTenants` |
| App password shown once; password change revokes app passwords and device keys | `TestAppPasswordsAndPasswordChange` |
| User creation, role change, domain add/delete are audited | `TestAuditLog` |
| Tenant A cannot reach tenant B through any endpoint | `TestTenantIsolationOnEveryEndpoint` |
| Row-level security holds with application filtering off | `TestRowLevelSecurityWithoutApplicationFiltering` |

The integration tests live in `internal/api`; the unit tests in
`internal/auth` and `internal/domain`.

## Manual: passkeys in Chrome and Safari

Passkeys only work on `https://` or on `http://localhost`. Run this once in
Chrome and once in Safari (macOS with Touch ID, or any device with a screen
lock).

1. Start Mailsail (`docker compose up -d`) and open <http://localhost:8080>.
   Finish the install wizard if it appears.
2. Click your initial at the bottom left to open **Account security**.
3. Under **Passkeys**, type a name and click **Add a passkey**. Approve the
   browser prompt. The passkey appears in the list as "never used".
4. Click the sign-out icon above your initial.
5. On the sign-in page click **Use a passkey**, choose the passkey and
   approve. You are signed in without typing an email or password.
6. Open **Account security** again: the passkey now shows a "last used" time.
7. Click **Remove** next to it, sign out, and try **Use a passkey** again:
   sign-in is refused.
