# M4 verification

Every item on M4's acceptance list has an automated test.

```sh
make test-integration  # Go: JMAP server, rules, auto-reply, isolation (needs Docker)
pnpm --dir web test    # web client: search syntax, compose model, translations
make e2e               # Playwright: the web client and jmap-jam against a full server
```

`make e2e` builds the frontend and runs `web/e2e` against `TestE2EServer`
(`internal/api/e2e_server_integration_test.go`): a complete server on a
throwaway PostgreSQL, whose test relay delivers mail for local addresses
straight back in. To keep it running while you write tests:

```sh
pnpm --dir web build
MAILSAIL_E2E_ADDR=localhost:4777 go test -tags integration -count=1 -timeout 0 -run '^TestE2EServer$' ./internal/api/
```

Then sign in at http://localhost:4777 as `owner@northquay.co`,
`ana@northquay.co` or `lee@northquay.co` (100,000 messages), password
`correct horse battery staple`.

| Acceptance criterion | Test |
| --- | --- |
| JMAP Session and get / query / set / changes / queryChanges for Mailbox, Thread, Email, Identity, EmailSubmission, VacationResponse | `TestJMAPSession`, `TestJMAPMail`, `TestJMAPSubmission`, `TestJMAPEmailDetails`, `TestJMAPOtherChanges`, `TestJMAPQueryEdges` |
| Interoperates with a third-party JMAP client library | `web/e2e/interop.spec.ts`: [jmap-jam](https://github.com/htunnicliff/jmap-jam) with a Bearer API key — session, mailboxes, upload and `Email/import`, back-referenced query and get, changes, search, download, read-only keys |
| `Email/changes` after 1,000 offline changes; `cannotCalculateChanges` once the log has expired | `TestJMAPChangesAfterManyChanges` (also bulk statements: `TestJMAPLargeInbox`) |
| EventSource pushes a StateChange within 2 s of new mail | `TestJMAPEventSource`, `TestJMAPPushLatency`; WebSocket push: `TestJMAPWebSocket`; in the browser: `web/e2e/mail.spec.ts` (the recipient's list updates without a reload) |
| Another user's accountId → `accountNotFound` | `TestJMAPAccountIsolation`; every new table and route: `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering` |
| HTML in a sandboxed iframe, scripts stripped, remote images off until clicked and then proxied | `TestSanitizeEmailHTML`, `TestJMAPRender` (CSP, sandbox, blocked-image marker), `TestJMAPImageProxy` (private addresses and other ports refused) |
| 100k-message inbox: first screen ≤ 1 s, virtual list | `TestJMAPLargeInbox` (first page in ~0.2 s, deep pages and search too); `web/e2e/perf.spec.ts` (in Chromium, from navigation to rows on screen, ~0.35 s; fewer than 60 rows in the DOM) |
| Search: `from:` `to:` `subject:` `has:attachment` `is:unread`, date ranges, Chinese and English | `TestJMAPSearch`, `TestSearchIndex`; query syntax: `web/src/mail/search.test.ts`; in the browser: `web/e2e/mail.spec.ts` |
| Playwright: sign in → compose → send via a fake relay → receive → reply → archive → search | `web/e2e/mail.spec.ts` |
| Personal settings: theme, time zone, undo delay, shortcuts, API keys | `TestPreferences`, `TestJMAPCredentials`; the settings page is `/settings`, API keys are under **Security** |
| Rules and auto-reply (RFC 3834 rules, once per sender per 4 days) | `TestRulesAndAutoReply` |
| Undo send | `TestJMAPSubmission` (HOLDFOR, cancel before the deadline, too late after it) |
