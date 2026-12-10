# M4.5 verification: importing mail

M4.5 brings mail over from Gmail and other providers: a one-off IMAP copy and
a Google Takeout (mbox) upload. Each behaviour below has an automated test.

```sh
go test ./internal/mail/importer ./internal/netguard  # label mapping, mbox parsing, folder planning
make test-integration                                   # imports end to end (needs Docker)
make e2e                                                # a Takeout file uploaded from Settings
```

| Behaviour | Test |
| --- | --- |
| IMAP: every folder copied once, special-use folders mapped (Inbox, Sent, Drafts, Junk, Trash, Archive), nested folders kept, `\Seen` `\Flagged` `\Answered` `\Draft` and custom flags kept, the server's internal date kept, `\Deleted` mail left out | `TestImportFromIMAP` |
| IMAP: the login is checked before the import starts; bad host, port or security refused | `TestImportFromIMAP` |
| Duplicates skipped (by Message-ID, else by content), so an import can be run again | `TestImportFromIMAP` (second run imports nothing), `TestImportGoogleTakeout` |
| Resumable: work is done in short runs that save a cursor; an interrupted run carries on where it stopped | `TestImportFromIMAP` (runs of one batch each via `SetRunFor`), `TestMboxScanner` (resume at an offset), `TestPartsReader` |
| Progress reported (total, imported, skipped, failed, bytes) | `TestImportFromIMAP`, `TestImportGoogleTakeout` |
| Gmail labels: one folder (system label, else the first user label), other labels as keywords, never a duplicate message | `TestMapGmailLabels`, `TestImportGoogleTakeout`, over IMAP `TestImportFromGmailIMAP` |
| Takeout: resumable upload in 8 MiB parts, in any order; start refused until complete; wrong part sizes refused | `TestImportGoogleTakeout`, in the browser `web/e2e/import.spec.ts` |
| mbox parsing: mboxrd `>From` unquoting, very long lines, oversized messages skipped, files that are not mbox fail with a reason | `TestMboxScanner`, `TestImportGoogleTakeout` |
| Who may import: users into mailboxes they can write, admins into any mailbox; read-only members and strangers refused | `TestImportAccessAndLifecycle` |
| Cancel, remove, and uploads abandoned for a week cleaned up with their parts | `TestImportAccessAndLifecycle` |
| The IMAP password is encrypted (AES-256-GCM) and erased when the import ends | `TestImportFromIMAP` |
| No connections to private or loopback addresses (SSRF) | `TestDialerRefusesPrivate`, `TestPublic` |
| Tenant isolation: no import of another workspace can be read, changed or targeted; row-level security on `mail_imports` and `mail_import_parts` | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering` |

Set `MAILSAIL_TEST_LOG=1` (or `=info`) to see the server's log while an
integration test runs.
