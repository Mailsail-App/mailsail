# M2 verification

Every item on M2's acceptance list has an automated test. The SMTP replies
can also be checked by hand with [swaks](https://jetmore.org/john/code/swaks/).

## Automated

```sh
make test              # unit tests, including the MIME corpus
make test-integration  # needs Docker; starts a throwaway PostgreSQL
```

| Acceptance criterion | Test |
| --- | --- |
| swaks: existing address → 250, unknown → 550, over 25 MB → 552 | `TestSMTPResponseCodes` (also `TestSMTPProtocolErrors`) |
| Storage failure → SMTP 4xx and no partial record | `TestStorageFailureDefers` |
| 250 → visible in the mailbox, p95 ≤ 5 s | `TestDeliveryLatency`; `TestDeliveryLatencyWithHangingDNS` holds it with DNS unreachable |
| Process killed mid-job → message stored in full after restart, no duplicate | `TestCrashRecovery` (kills a child process before and after the commit), `TestReprocessIsIdempotent` |
| ≥ 200 real-world samples: no panic, ≥ 99 % of subjects and bodies decoded | `TestCorpus` over 320 messages in `internal/mail/mime/testdata/corpus` (currently 100 %) |
| SPF / DKIM / DMARC stored; DMARC fail with `p=reject` → Junk | `TestAuthResultsAndJunk`, `TestSPF`, `TestDKIM`, `TestDMARC`, `TestEvaluate` |
| Reply chains share a thread; same subject without references stays apart | `TestThreading` |
| Wrong webhook signature → 401, nothing stored | `TestWebhookRejectsBadSignatures`, `TestRelayAdminAPI` |
| Tenant isolation, including mail tables under RLS | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering`, `TestMultiTenantDelivery`, `TestMailReadAPI` |
| Full-text search, including Chinese | `TestSearchIndex`, `TestMailReadAPI` |

The sample corpus comes from open-source projects (MIT, Apache-2.0 and PSF
licensed) plus generated multilingual messages; its `README.md` lists the
sources, licenses and how to regenerate the expected results.

## Manual: SMTP replies with swaks

1. Start Mailsail with SMTP on a free port and finish the install wizard:

   ```sh
   MAILSAIL_SMTP_PORT=2525 docker compose up -d
   ```

2. Under **Admin → Domains** add a domain you control and publish its DNS
   records until it shows **Active**. Under **Admin → Mailboxes and
   aliases** create `you@your-domain`.

3. An existing address is accepted (`250`):

   ```sh
   swaks --server localhost:2525 --to you@your-domain --from test@example.org
   ```

4. An unknown address is refused (`550 5.1.1`):

   ```sh
   swaks --server localhost:2525 --to nobody@your-domain --from test@example.org
   ```

5. A message over 25 MB is refused (`552`):

   ```sh
   head -c 27000000 /dev/zero | base64 > /tmp/big.txt
   ```

   ```sh
   swaks --server localhost:2525 --to you@your-domain --from test@example.org --attach /tmp/big.txt
   ```

6. Within a few seconds of step 3, the message counts under
   `GET /api/v1/mail/mailboxes` and `mailsail_inbound_messages_total` on
   `/metrics` go up. (The mail client itself arrives in a later milestone.)
