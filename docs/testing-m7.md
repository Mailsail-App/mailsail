# M7 verification

Every item on M7's acceptance list has an automated test. The parts that
belong to the hosted service (sign-up, Stripe, operators' console, abuse
rules) live in the private `mailsail-cloud` repository and are tested there
against fakes of the control plane and of Stripe; they reach Mailsail only
through the signed control-plane API, which is tested here. Both sides
check the same signature test vector, so they cannot drift apart.

```sh
make test-integration                               # Go, needs Docker
pnpm --dir web e2e                                  # Playwright: drive, export
go test -race ./...                                 # in mailsail-cloud
```

| Acceptance criterion | Test |
| --- | --- |
| Files up to 5 GB, resumable uploads | `TestDriveUploadResumes` (parts, resume after a break, `MaxFileSize`), `web/e2e/drive.spec.ts` |
| Uploads refused at the quota | `TestDriveQuota` |
| Share links with password and expiry; expired links 404 | `TestDriveShareLinks`, `web/e2e/drive.spec.ts` |
| Trash and search | `TestDriveTrashAndSearch` |
| Sign-up to first received mail ≤ 10 min | `TestControlProvision` (a provisioned workspace receives mail at once); mailsail-cloud `TestSignup`; the live check below |
| Stripe: payment succeeded, renewal failed, subscription canceled update the plan | mailsail-cloud `TestWebhookEvents` (signed events → control-plane calls); `TestControlPlansAndBilling` (what those calls do) |
| 14 days unpaid → read-only | `TestControlPlansAndBilling` (the billing job), `TestReadOnlyWorkspace` (what read-only allows: web API, JMAP, DAV) |
| New workspaces: 50 mails per user per day for 7 days | `TestNewWorkspacePerUserLimit` |
| Bounce rate > 5 % or complaints > 0.1 % pause sending and alert | `TestAutoPause` (pause, metric, log alert, audit entry, resume) |
| Operators: usage, suspend and resume, every action logged, no contents | `TestControlUsageWithoutContents`, `TestControlSignatures` (every signed request recorded); mailsail-cloud `TestConsole`, `TestLoginLimit` |
| Plans and user limits | `TestControlPlansAndBilling`, `TestUserLimit` |
| Export: mbox, ics, vcf, files zip | `TestWorkspaceExport` (opens the zip and checks each part; `>From` escaping; trash left out; expiry), `web/e2e/workspace.spec.ts` |
| Self-deletion, purged after 30 days | `TestWorkspaceDeletion` (signed out, mail refused, restore, purge of rows and stored objects, subdomain freed) |
| Tenant isolation of drive items, exports and control data | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering` (the operators' log is unreadable by the app role) |

## Live check: sign-up to first mail

With both services on one machine:

1. Start Mailsail's test server:
   `MAILSAIL_E2E_ADDR=localhost:4777 go test -tags integration -run '^TestE2EServer$' ./internal/api/`
   (control key `control-plane-test-key-0123456789abcdef`, hosted domain `hosted.test`).
2. Start mailsail-cloud with `MAILSAIL_URL=http://localhost:4777`,
   `MAILSAIL_HOSTED_DOMAIN=hosted.test` and that key (base64), and sign up
   at `http://localhost:8090`.
3. Sign in to `http://localhost:4777` as `owner@northquay.co` and send a
   message to the new address; sign in as the new owner.

On 2026-12-11 the message was in the new inbox about one second after it
was sent. Suspending the workspace from the console signed its owner out
(401), resuming let them back in, and every step appeared in the
operators' log under `console:ops@127.0.0.1`.

## Before going live

- Stripe in test mode: create the price, point a webhook endpoint at
  `/stripe/webhook` with the events in mailsail-cloud's README, and run a
  checkout with a test card; check the workspace's plan changes.
- Wildcard DNS and certificate for the hosted domain (`docs/hosting.md`).
- Mail to a new subdomain from an outside provider arrives.
