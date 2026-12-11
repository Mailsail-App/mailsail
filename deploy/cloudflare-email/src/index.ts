// Receives mail with Cloudflare Email Routing and hands it to a Mailsail
// server over HTTPS, for servers that cannot receive SMTP on port 25
// (Zenavo, most PaaS and many clouds).
export interface Env {
  MAILSAIL_URL: string;
  MAILSAIL_INBOUND_HTTP_SECRET: string;
}

export default {
  async email(message: ForwardableEmailMessage, env: Env): Promise<void> {
    const raw = await new Response(message.raw).arrayBuffer();
    const res = await fetch(new URL("/hooks/inbound", env.MAILSAIL_URL), {
      method: "POST",
      headers: {
        Authorization: `Bearer ${env.MAILSAIL_INBOUND_HTTP_SECRET}`,
        "X-Mailsail-Mail-From": message.from,
        "X-Mailsail-Rcpt-To": message.to,
        "Content-Type": "message/rfc822",
      },
      body: raw,
    });
    if (res.ok) return;
    if (res.status === 413 || res.status === 422) {
      // Permanent: the sender gets a bounce.
      const { message: why } = (await res.json().catch(() => ({}))) as { message?: string };
      message.setReject(why || "Message refused");
      return;
    }
    // Temporary (including a wrong secret, so mail waits while it is
    // fixed): throwing makes Cloudflare answer 4xx and the sender retry.
    throw new Error(`Mailsail answered ${res.status}`);
  },
} satisfies ExportedHandler<Env>;
