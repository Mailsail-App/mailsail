# Mailsail on Zenavo

[Zenavo](https://zenavo.app) runs Docker images on your own servers (or its
shared cluster) and manages them for you.

[![Deploy on Zenavo](https://zenavo.app/deploy-button.svg)](https://zenavo.app/deploy?image=ghcr.io/mailsail-app/mailsail:0.2.0)

The button creates a project with the Mailsail image as its first service.
Then:

1. **Add a database.** In the project: **Add Service → Databases →
   PostgreSQL**, version 18 (16 or later works). Keep the name
   `postgresql`. With the CLI: `zenavo service add --database postgresql:18`.
2. **Set Mailsail's variables** (the service's **Variables** tab, *Edit Raw
   Variables*):

   ```
   MAILSAIL_DATABASE_URL=${POSTGRESQL_CONNECTION_STRING}
   MAILSAIL_MASTER_KEY=${SECRET:base64:32}
   MAILSAIL_PUBLIC_URL=https://mail.example.com
   MAILSAIL_INBOUND_HTTP_SECRET=${SECRET:hex:32}
   MAILSAIL_SMTP_ADDR=off
   ```

   Copy the generated master key somewhere safe afterwards: stored
   passwords and API keys cannot be read without it.
3. **Keep files.** Add a volume mounted at `/data` (raw messages,
   attachments and Drive files live in `/data/blobs`), or use S3 / R2
   instead (see [self-hosting.md](self-hosting.md#blobs-in-s3--minio)).
4. **Give it an address.** Under **Networking**, bind your domain (or a
   Zenavo one) to port `8080`, and set `MAILSAIL_PUBLIC_URL` to it.
5. Open the address and create the first account
   ([self-hosting.md](self-hosting.md#first-run)).

**Receiving mail.** Zenavo only publishes ports 30000–32767, so port 25 is
out of reach. Let Cloudflare receive the mail and hand it over: deploy the
Email Worker with the same `MAILSAIL_INBOUND_HTTP_SECRET` as described in
[cloudflare.md](cloudflare.md#mail-for-a-mailsail-running-elsewhere).
Alternatively, receive through Amazon SES or Resend (**Admin → Relays**).

**Sending mail** goes through a relay as usual: add an SMTP relay, Amazon
SES, Resend or Postmark under **Admin → Relays**.

**Upgrading.** Change the image tag in the service's settings; migrations run
when the new version starts. Take a backup first
([self-hosting.md](self-hosting.md#backing-up)).
