import { formatAddress, type Email, type EmailAddress, type Identity } from "./jmap";

export interface Attachment {
  blobId: string;
  name: string;
  type: string;
  size: number;
}

/** What the compose window edits. Addresses are kept as typed text. */
export interface Draft {
  accountId: string;
  identityId: string;
  to: string;
  cc: string;
  bcc: string;
  subject: string;
  body: string;
  attachments: Attachment[];
  inReplyTo: string[] | null;
  references: string[] | null;
  /** The saved draft this replaces, if any. */
  draftId: string | null;
}

export function emptyDraft(accountId: string, identity: Identity | undefined): Draft {
  return {
    accountId,
    identityId: identity?.id ?? "",
    to: "",
    cc: "",
    bcc: "",
    subject: "",
    body: signatureBlock(identity),
    attachments: [],
    inReplyTo: null,
    references: null,
    draftId: null,
  };
}

/** The signature as it goes into a new body: two blank lines, then "-- " and the text. */
export function signatureBlock(identity: Identity | undefined): string {
  const sig = identity?.textSignature?.trim();
  return sig ? `\n\n${sig.startsWith("-- ") ? sig : `-- \n${sig}`}` : "";
}

/**
 * The body after the sender changes from one identity to another: the old
 * signature gives way to the new one. A signature the user has edited is left
 * alone, and one is only added where the body still has room for it at the top.
 */
export function swapSignature(body: string, from: Identity | undefined, to: Identity | undefined): string {
  const old = signatureBlock(from);
  const next = signatureBlock(to);
  if (old === next) return body;
  if (old) {
    // The whole signature, up to the end of a line: "Me" is not in "Me, edited".
    for (let at = body.indexOf(old); at >= 0; at = body.indexOf(old, at + 1)) {
      const end = at + old.length;
      if (end === body.length || body[end] === "\n") return body.slice(0, at) + next + body.slice(end);
    }
    return body;
  }
  if (body.trim() === "") return next;
  return body.startsWith("\n\n") ? next + body : body;
}

/** A plain-text signature as HTML, for clients that write HTML mail. */
export function signatureHtml(text: string): string {
  if (!text.trim()) return "";
  const esc = text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  return `<div>${esc.split("\n").join("<br>")}</div>`;
}

/** "Re: Re: Hello" → "Re: Hello"; also handles 回复 and Fwd. */
export function prefixSubject(prefix: "Re" | "Fwd", subject: string | null): string {
  const base = (subject ?? "").replace(/^\s*((re|fw|fwd|aw|sv|回复|答复|转发)\s*[:：]\s*)+/i, "").trim();
  return `${prefix}: ${base}`;
}

const lower = (a: EmailAddress) => a.email.toLowerCase();

/** The recipients of a reply: the sender, or everyone for reply-all, never yourself. */
export function replyRecipients(email: Email, mine: string[], all: boolean): { to: EmailAddress[]; cc: EmailAddress[] } {
  const me = new Set(mine.map((m) => m.toLowerCase()));
  const fromMe = (email.from ?? []).some((a) => me.has(lower(a)));
  // Replying to your own sent message goes to its recipients.
  let to = fromMe ? (email.to ?? []) : email.replyTo?.length ? email.replyTo : (email.from ?? []);
  let cc: EmailAddress[] = [];
  if (all) {
    const rest = fromMe ? (email.cc ?? []) : [...(email.to ?? []), ...(email.cc ?? [])];
    cc = rest.filter((a) => !me.has(lower(a)));
  }
  const seen = new Set<string>();
  const dedupe = (list: EmailAddress[]) =>
    list.filter((a) => {
      const k = lower(a);
      if (seen.has(k) || (me.has(k) && !fromMe)) return false;
      seen.add(k);
      return true;
    });
  to = dedupe(to);
  cc = dedupe(cc);
  return { to, cc };
}

export function quote(text: string): string {
  return text
    .replace(/\s+$/, "")
    .split("\n")
    .map((l) => (l.startsWith(">") ? `>${l}` : `> ${l}`))
    .join("\n");
}

export function bodyText(email: Email): string {
  const part = email.textBody?.[0]?.partId;
  return (part && email.bodyValues?.[part]?.value) || email.preview || "";
}

/** A draft that replies to (or forwards) an email. */
export function replyDraft(
  email: Email,
  mode: "reply" | "replyAll" | "forward",
  accountId: string,
  identity: Identity | undefined,
  mine: string[],
  header: (email: Email) => string,
): Draft {
  const d = emptyDraft(accountId, identity);
  const original = bodyText(email);
  if (mode === "forward") {
    d.subject = prefixSubject("Fwd", email.subject);
    d.body = `${signatureBlock(identity)}\n\n${header(email)}\n\n${original}`;
    d.attachments = (email.attachments ?? []).filter((a) => a.blobId).map((a) => ({ blobId: a.blobId!, name: a.name ?? "attachment", type: a.type, size: a.size }));
    return d;
  }
  const r = replyRecipients(email, mine, mode === "replyAll");
  d.to = r.to.map(formatAddress).join(", ");
  d.cc = r.cc.map(formatAddress).join(", ");
  d.subject = prefixSubject("Re", email.subject);
  d.body = `${signatureBlock(identity)}\n\n${header(email)}\n${quote(original)}\n`;
  d.inReplyTo = email.messageId;
  d.references = [...(email.references ?? []), ...(email.messageId ?? [])];
  return d;
}

/** The JMAP Email object for a draft. */
export function toEmail(d: Draft, identity: Identity, drafts: string, to: EmailAddress[], cc: EmailAddress[], bcc: EmailAddress[]) {
  const e: Record<string, unknown> = {
    mailboxIds: { [drafts]: true },
    keywords: { $draft: true, $seen: true },
    from: [{ name: identity.name || null, email: identity.email }],
    subject: d.subject,
    textBody: [{ partId: "t", type: "text/plain" }],
    bodyValues: { t: { value: d.body } },
  };
  if (to.length) e.to = to;
  if (cc.length) e.cc = cc;
  if (bcc.length) e.bcc = bcc;
  if (identity.replyTo?.length) e.replyTo = identity.replyTo;
  if (d.inReplyTo?.length) e.inReplyTo = d.inReplyTo;
  if (d.references?.length) e.references = d.references;
  if (d.attachments.length) e.attachments = d.attachments.map((a) => ({ blobId: a.blobId, type: a.type, name: a.name, disposition: "attachment" }));
  return e;
}
