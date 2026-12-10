# M3 verification

Every item on M3's acceptance list has an automated test, except real
delivery to Gmail, which is checked by hand below.

## Automated

```sh
make test              # unit tests, including the relay contract suite
make test-integration  # needs Docker; starts a throwaway PostgreSQL
```

| Acceptance criterion | Test |
| --- | --- |
| SMTP, SES, Resend and Postmark pass one contract suite against fakes | `TestContract` in `internal/mail/outbound/provider` (each fake checks what the real service checks: SigV4 signatures for SES, tokens and idempotency keys for the APIs, STARTTLS and AUTH for SMTP) |
| Saving a relay tests it first; on failure nothing is saved and the relay's error is shown | `TestSendingRelayCheckedBeforeSave`, `TestRelayAdminAPI` |
| Temporary errors retried with exponential backoff; after 72 h failed with a bounce notice | `TestTemporaryFailuresBackOffThenFail`, `TestBackoff`; permanent errors: `TestPermanentFailureBouncesAtOnce` |
| Running the same job twice never sends two emails | `TestRepeatedAttemptsSendOnce` (eight attempts at once, then the queue), `TestExpiredLeaseIsRetaken` |
| Hard bounce or complaint → suppression list; later sends drop it and say so | `TestBouncesAndComplaintsSuppress`, `TestDeliveryEventWebhooks` (SES, Resend and Postmark webhooks), `TestSendAPI` |
| Over the daily limit → refused with a clear error code (`429 daily_send_limit_reached`) | `TestDailyLimit`, `TestSendAPI` |
| Sent messages are DKIM-signed and pass DMARC against the published key | `TestSendThroughRelay` |
| DNS records follow the sending relay | `TestDomainFollowsSendingRelay`, `TestRecordsFollowTheRelay` |
| Tenant isolation for outbound jobs, delivery events and suppressions | `TestTenantIsolationOnEveryEndpoint`, `TestRowLevelSecurityWithoutApplicationFiltering`, `TestEventsStayInTheirWorkspace` |

## Manual: real sending, per relay

Needs a domain you control that is **Active** in Mailsail, a mailbox on it,
a Gmail address to send to, and an account at each relay you want to check.
Repeat for each relay; afterwards delete it so the next one becomes the
sender.

1. Under **Admin → Relays** add the relay with **Send mail** ticked:
   - **SMTP relay**: your provider's submission server, port 587,
     STARTTLS, and its credentials.
   - **Amazon SES**: region, an IAM key with `ses:SendRawEmail` and
     `ses:GetAccount`, a configuration set with an SNS event destination
     for Bounce and Complaint, and that topic's ARN. Verify the domain as
     an SES identity, and leave the sandbox or verify the Gmail address.
   - **Resend**: a full-access API key; add the domain in Resend and
     publish its records; create a webhook to the URL Mailsail shows for
     `email.bounced`, `email.complained`, `email.delivered`, and enter its
     signing secret.
   - **Postmark**: the server token and the account token; add the domain
     in Postmark (DKIM and Return-Path); add the webhook URL Mailsail
     shows for Bounce, Spam complaint and Delivery.
2. Check the relay refuses bad settings: enter a wrong password, key or
   token first. Expect the relay's own error and no new relay in the list.
3. Open the domain under **Admin → Domains** and click **Check again**.
   Expect every required record to pass; for Resend and Postmark expect
   the relay's records listed as verified.
4. Send a message. The API uses the web session for now (API keys come
   later), so sign in with curl first; the `Origin` header must be your
   `MAILSAIL_PUBLIC_URL`:

   ```sh
   BASE=https://mail.example.com
   curl -s -c jar -H "Origin: $BASE" -H "Content-Type: application/json" \
     -d '{"email":"you@your-domain","password":"…"}' $BASE/api/v1/auth/login
   curl -s -b jar -H "Origin: $BASE" -H "Content-Type: application/json" \
     -d '{"from":"you@your-domain","to":["you@gmail.com"],"subject":"M3 check","text":"Hello"}' \
     $BASE/api/v1/mail/send
   ```

   Expect `"status":"queued"`, the message in **Sent**, and
   `curl -s -b jar $BASE/api/v1/mail/messages/{message_id}/delivery`
   showing `sent` within a few seconds.
5. In Gmail open the message → **Show original**. Expect **SPF: PASS**,
   **DKIM: PASS** with domain `your-domain`, and **DMARC: PASS**. (With SES
   and an SMTP relay, the DKIM signature is Mailsail's, selector `ms1`; with
   Resend and Postmark it is the relay's.)
6. Bounce handling (SES, Resend, Postmark): send to the relay's bounce
   simulator — `bounce@simulator.amazonses.com`, `bounced@resend.dev`, or
   a Postmark test bounce from its dashboard. Expect the address under
   **Admin → Sending → Suppression list** with reason **Bounced**, and a
   new send to it listed under `removed` in the response.
7. Complaint handling: send to `complaint@simulator.amazonses.com` (SES)
   or `complained@resend.dev` (Resend). Expect reason **Spam report**.

Record the relay, the date and the three Gmail results for each run.
