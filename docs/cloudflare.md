# Mailsail on Cloudflare

Two ways to use Cloudflare:

- **Everything on Cloudflare**: the server runs as a
  [Cloudflare Container](https://developers.cloudflare.com/containers/)
  behind a Worker, files go to R2, and mail comes in through Email Routing.
  The database is yours to bring.
- **Only incoming mail**: Mailsail runs elsewhere (on [Zenavo](zenavo.md),
  a PaaS, or a server whose port 25 is blocked) and a small Email Worker
  hands it the mail Cloudflare receives.

Either way, mail goes out through a relay (an SMTP relay, Amazon SES, Resend or Postmark):
add one under **Admin → Relays** after signing in.

## Everything on Cloudflare

[![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https://github.com/Mailsail-App/mailsail/tree/main/deploy/cloudflare)

What you need first:

- The **Workers Paid** plan (Containers need it).
- A **PostgreSQL 16+** database reachable from the internet, for example a
  [Neon](https://neon.tech) project. Its user must be allowed to create
  roles (Mailsail creates a restricted role for row-level security); Neon's
  owner role can.
- An **R2 API token** with *Object Read & Write* on the `mailsail` bucket
  (the deploy creates the bucket; you can create the token for it right
  after, then set the two values below as secrets). Note your account ID:
  the endpoint is `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`.
- A **master key**: `openssl rand -base64 32`, and an **inbound secret**:
  `openssl rand -hex 32`. Keep a copy of the master key somewhere safe:
  stored passwords and API keys cannot be read without it.

The deploy page asks for these values:

| Value | |
| --- | --- |
| `MAILSAIL_PUBLIC_URL` | The address people will use: `https://mailsail.<your-subdomain>.workers.dev`, or a custom domain you route to the Worker |
| `MAILSAIL_DATABASE_URL` | `postgres://…` with `sslmode=require` |
| `MAILSAIL_MASTER_KEY` | The master key |
| `MAILSAIL_INBOUND_HTTP_SECRET` | The inbound secret |
| `MAILSAIL_STORAGE_S3_ENDPOINT` | `https://<ACCOUNT_ID>.r2.cloudflarestorage.com` |
| `MAILSAIL_STORAGE_S3_ACCESS_KEY_ID`, `MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY` | The R2 token's keys |

The first request starts the container and runs the database migrations,
which takes a few seconds. Then open the address and create the first
account, as in [self-hosting.md](self-hosting.md#first-run).

**Receiving mail.** In the Cloudflare dashboard, open your domain →
**Email → Email Routing**, enable it (Cloudflare adds its MX records), and
under **Routing rules** set the **catch-all** action to *Send to a Worker*,
`mailsail`. Then add the domain under **Admin → Domains** in Mailsail. Its
MX check will show Cloudflare's servers instead of Mailsail's host: that is
expected here.

**How it runs.**

- One container (instance type `basic`: ¼ vCPU, 1 GiB), started and
  looked after by a Durable Object (Cloudflare's *Durable Object
  scheduling*, in public beta). Mailsail needs about 60 MB when idle, so
  this is plenty for a small team; for more, change `INSTANCE` in
  `deploy/cloudflare/src/index.ts`.
- The first request after a start waits until the server answers
  `/readyz` (up to two minutes the very first time, while the database
  migrations run); until then requests get `503` with `Retry-After`.
- A cron trigger every 5 minutes keeps it awake so that sending, retries,
  reminders and other background jobs keep running. Expect the cost of one
  `basic` container running all month.
- The container's disk is thrown away when it restarts; everything lives in
  PostgreSQL and R2, so nothing is lost.
- Cloudflare may restart the container at any time; requests during the
  restart take a few seconds longer.
- Backups: `mailsail backup` needs a shell next to the database. Run it from
  any machine with the same environment (database URL, master key, R2
  settings), or use your database provider's backups plus R2's.

**Upgrading.** Change the tag in `deploy/cloudflare/Dockerfile` in your copy
of the repository and redeploy (`npx wrangler deploy` in that folder, or
push if you connected Workers Builds). The next request sees that the
running container has the old image, stops it and starts the new one, which
runs the migrations.

## Mail for a Mailsail running elsewhere

[![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https://github.com/Mailsail-App/mailsail/tree/main/deploy/cloudflare-email)

1. On the Mailsail server, set `MAILSAIL_INBOUND_HTTP_SECRET` to a random
   value (`openssl rand -hex 32`) and restart it.
2. Deploy the Email Worker with the button. It asks for `MAILSAIL_URL`
   (e.g. `https://mail.example.com`) and the same secret. The Workers Free
   plan is enough.
3. In the Cloudflare dashboard, enable **Email Routing** for each domain
   and set its catch-all action to *Send to a Worker*, `mailsail-email`.

The Worker posts each message to `POST /hooks/inbound` on the server:

| Mailsail answers | The Worker |
| --- | --- |
| `200` | Accepts the message |
| `422` (no such address), `413` (over 25 MB) | Refuses it; the sender gets a bounce |
| anything else, or no answer | Fails temporarily; the sender retries for days |

A wrong secret gets `401`, so mail waits (rather than bouncing) while you
fix it.
