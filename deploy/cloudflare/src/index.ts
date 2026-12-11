// Mailsail on Cloudflare: the server runs in a container that the Mailsail
// Durable Object starts and looks after. This Worker passes web and API
// requests to it, hands it the mail Cloudflare Email Routing receives
// (containers cannot take SMTP on port 25), and wakes it every few minutes
// so background jobs keep running.
import { DurableObject } from "cloudflare:workers";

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

const PORT = 8080;
const INSTANCE = "basic"; // ¼ vCPU, 1 GiB; Mailsail idles at about 60 MB
const READY_TIMEOUT_MS = 120_000; // the first start runs the migrations
const IDLE_TIMEOUT_MS = 30 * 60_000; // the cron trigger comes every 5 minutes

export class Mailsail extends DurableObject<Env> {
  // Set while the server is starting, so that concurrent requests wait
  // for the same start.
  private starting: Promise<void> | null = null;
  private ready = false;

  async fetch(request: Request): Promise<Response> {
    try {
      await this.start();
    } catch (err) {
      return new Response(`Mailsail is starting or unavailable: ${String(err)}`, {
        status: 503,
        headers: { "Retry-After": "5" },
      });
    }
    return this.container().getTcpPort(PORT).fetch(request);
  }

  private container(): Container {
    const c = this.ctx.container;
    if (!c) throw new Error("no container: check the containers entry in wrangler.jsonc");
    return c;
  }

  private start(): Promise<void> {
    if (this.ready && this.container().running) return Promise.resolve();
    this.ready = false;
    this.starting ??= this.boot().finally(() => (this.starting = null));
    return this.starting;
  }

  private async boot(): Promise<void> {
    const c = this.container();
    const image = c.images.base;
    if (c.running) {
      // A deploy does not move running containers to the new image.
      const info = await c.inspect();
      if (info && info.image !== image) await c.destroy();
    }
    if (!c.running) {
      c.start({ image, instance: INSTANCE, enableInternet: true, env: this.serverEnv() });
      // When the server stops, the next request starts it again.
      c.monitor().catch(() => {}).finally(() => (this.ready = false));
    }
    await c.setInactivityTimeout(IDLE_TIMEOUT_MS);
    await this.waitUntilReady(c);
    this.ready = true;
  }

  private async waitUntilReady(c: Container): Promise<void> {
    const deadline = Date.now() + READY_TIMEOUT_MS;
    let last = "";
    while (Date.now() < deadline) {
      try {
        const res = await c.getTcpPort(PORT).fetch("http://mailsail/readyz");
        if (res.ok) return;
        last = `readyz answered ${res.status}`;
      } catch (err) {
        last = String(err);
      }
      await new Promise((r) => setTimeout(r, 500));
    }
    throw new Error(`not ready after ${READY_TIMEOUT_MS / 1000}s (${last})`);
  }

  private serverEnv(): Record<string, string> {
    const e = this.env;
    return {
      MAILSAIL_PUBLIC_URL: e.MAILSAIL_PUBLIC_URL,
      MAILSAIL_DATABASE_URL: e.MAILSAIL_DATABASE_URL,
      MAILSAIL_MASTER_KEY: e.MAILSAIL_MASTER_KEY,
      MAILSAIL_INBOUND_HTTP_SECRET: e.MAILSAIL_INBOUND_HTTP_SECRET,
      MAILSAIL_STORAGE_KIND: "s3",
      MAILSAIL_STORAGE_S3_ENDPOINT: e.MAILSAIL_STORAGE_S3_ENDPOINT,
      MAILSAIL_STORAGE_S3_REGION: "auto",
      MAILSAIL_STORAGE_S3_BUCKET: e.MAILSAIL_STORAGE_S3_BUCKET,
      MAILSAIL_STORAGE_S3_ACCESS_KEY_ID: e.MAILSAIL_STORAGE_S3_ACCESS_KEY_ID,
      MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY: e.MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY,
      MAILSAIL_STORAGE_S3_PATH_STYLE: "true",
      // Mail arrives through the Worker, not SMTP.
      MAILSAIL_SMTP_ADDR: "off",
      // Requests come from this Durable Object over Cloudflare's private
      // network; the Worker sets X-Forwarded-For to the visitor's address.
      MAILSAIL_TRUSTED_PROXIES: "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,127.0.0.0/8,fc00::/7",
    };
  }
}

// One server: every request goes to the same Durable Object.
function server(env: Env) {
  return env.MAILSAIL.getByName("main");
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
