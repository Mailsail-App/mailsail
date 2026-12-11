// Mailsail on Cloudflare: the server runs in a Container; this Worker
// passes web and API requests to it, hands it the mail Cloudflare Email
// Routing receives (Containers cannot take SMTP on port 25), and wakes it
// every few minutes so background jobs keep running.
import { Container, getContainer } from "@cloudflare/containers";

export interface Env {
  MAILSAIL: DurableObjectNamespace<Mailsail>;
  MAILSAIL_PUBLIC_URL: string;
  MAILSAIL_DATABASE_URL: string;
  MAILSAIL_MASTER_KEY: string;
  MAILSAIL_INBOUND_HTTP_SECRET: string;
  MAILSAIL_STORAGE_S3_ENDPOINT: string;
  MAILSAIL_STORAGE_S3_BUCKET: string;
  MAILSAIL_STORAGE_S3_ACCESS_KEY_ID: string;
  MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY: string;
}

export class Mailsail extends Container<Env> {
  defaultPort = 8080;
  sleepAfter = "30m";
  enableInternet = true; // PostgreSQL, R2 and mail relays

  constructor(ctx: DurableObjectState<{}>, env: Env) {
    super(ctx, env);
    this.envVars = {
      MAILSAIL_PUBLIC_URL: env.MAILSAIL_PUBLIC_URL,
      MAILSAIL_DATABASE_URL: env.MAILSAIL_DATABASE_URL,
      MAILSAIL_MASTER_KEY: env.MAILSAIL_MASTER_KEY,
      MAILSAIL_INBOUND_HTTP_SECRET: env.MAILSAIL_INBOUND_HTTP_SECRET,
      MAILSAIL_STORAGE_KIND: "s3",
      MAILSAIL_STORAGE_S3_ENDPOINT: env.MAILSAIL_STORAGE_S3_ENDPOINT,
      MAILSAIL_STORAGE_S3_REGION: "auto",
      MAILSAIL_STORAGE_S3_BUCKET: env.MAILSAIL_STORAGE_S3_BUCKET,
      MAILSAIL_STORAGE_S3_ACCESS_KEY_ID: env.MAILSAIL_STORAGE_S3_ACCESS_KEY_ID,
      MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY: env.MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY,
      MAILSAIL_STORAGE_S3_PATH_STYLE: "true",
      // Mail arrives through the Worker, not SMTP.
      MAILSAIL_SMTP_ADDR: "off",
      // Requests come from this Worker over Cloudflare's private network;
      // it sets X-Forwarded-For to the visitor's address.
      MAILSAIL_TRUSTED_PROXIES: "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,127.0.0.0/8,fc00::/7",
    };
  }
}

function server(env: Env) {
  return getContainer(env.MAILSAIL, "main");
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const headers = new Headers(request.headers);
    // Replace, never append: the visitor must not choose their address.
    headers.set("X-Forwarded-For", request.headers.get("CF-Connecting-IP") ?? "");
    headers.set("X-Forwarded-Proto", "https");
    return server(env).fetch(new Request(request, { headers }));
  },

  async email(message: ForwardableEmailMessage, env: Env): Promise<void> {
    const raw = await new Response(message.raw).arrayBuffer();
    const res = await server(env).fetch(
      new Request("http://mailsail/hooks/inbound", {
        method: "POST",
        headers: {
          Authorization: `Bearer ${env.MAILSAIL_INBOUND_HTTP_SECRET}`,
          "X-Mailsail-Mail-From": message.from,
          "X-Mailsail-Rcpt-To": message.to,
          "Content-Type": "message/rfc822",
        },
        body: raw,
      }),
    );
    if (res.ok) return;
    if (res.status === 413 || res.status === 422) {
      // Permanent: the sender gets a bounce.
      const { message: why } = (await res.json().catch(() => ({}))) as { message?: string };
      message.setReject(why || "Message refused");
      return;
    }
    // Temporary: throwing makes Cloudflare answer 4xx, so the sender retries.
    throw new Error(`Mailsail answered ${res.status}`);
  },

  async scheduled(_event: ScheduledController, env: Env): Promise<void> {
    await server(env).fetch(new Request("http://mailsail/readyz"));
  },
} satisfies ExportedHandler<Env>;
