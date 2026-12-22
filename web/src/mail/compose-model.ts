import type { TFunction } from "i18next";

import { dropImages, EMPTY_LINE, htmlText, inert, originalHtml, quoteHtml, shownCids, SIGNATURE, splitQuote, textToHtml, wireHtml, type InlineFile, type Quote } from "./compose-html";
import { addressText, formatAddress, type Email, type EmailAddress, type Identity } from "./jmap";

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
  /** What is typed, as the HTML that is sent (see compose-html.ts). */
  body: string;
  /** The message answered or forwarded, below it. */
  quote: Quote | null;
  attachments: Attachment[];
  /** Images in the text or the quote. One taken out of the text stays here, for Undo, and is not sent. */
  inline: InlineFile[];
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
    quote: null,
    attachments: [],
    inline: [],
    inReplyTo: null,
    references: null,
    draftId: null,
  };
}

/** An address's signature as HTML. The apps only write the text: it wins where the two differ. */
export function identitySignature(identity: Identity | undefined): string {
  const text = identity?.textSignature?.trim() ?? "";
  const html = identity?.htmlSignature?.trim() ?? "";
  if (!html) return textToHtml(text);
  const plain = (v: string) => v.replace(/\s+/g, " ").trim();
  return !text || plain(htmlText(html)) === plain(text) ? html : textToHtml(text);
}

/** The signature as it goes into a new body: two empty lines, then "-- " and the text. */
export function signatureBlock(identity: Identity | undefined): string {
  const sig = signatureDiv(identity);
  return sig && EMPTY_LINE + EMPTY_LINE + sig;
}

function signatureDiv(identity: Identity | undefined): string {
  const sig = identitySignature(identity);
  if (!htmlText(sig).trim()) return "";
  const marked = htmlText(sig).startsWith("-- ") ? sig : `<div dir="auto">--&nbsp;</div>${sig}`;
  return `<div class="${SIGNATURE}">${marked}</div>`;
}

/**
 * The body after the sender changes from one identity to another: the old
 * signature gives way to the new one. A signature the user has edited is
 * left alone.
 */
export function swapSignature(body: string, from: Identity | undefined, to: Identity | undefined): string {
  const next = signatureDiv(to);
  const root = inert(body);
  const all = root.querySelectorAll(`.${SIGNATURE}`);
  const old = all[all.length - 1];
  if (!old) {
    if (!next || signatureDiv(from)) return body; // none before, or taken out by hand
    return body ? body + next : signatureBlock(to);
  }
  if (htmlText(old.innerHTML) !== htmlText(signatureDiv(from))) return body;
  if (next) old.outerHTML = next;
  else {
    old.remove();
    if (!htmlText(root.innerHTML).trim() && !root.querySelector("img")) return "";
  }
  return root.innerHTML;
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

/** The lines above a quoted message: "On …, … wrote:", or what a forward says of where it came from. */
export function quoteLines(t: TFunction, fmt: Intl.DateTimeFormat) {
  return (e: Email, forward: boolean): string[] => {
    const date = fmt.format(new Date(e.sentAt ?? e.receivedAt));
    if (!forward) return [t("mail.quoteHeader", { date, name: addressText(e.from) })];
    const people = (l: EmailAddress[] | null) => (l ?? []).map(formatAddress).join(", ");
    return [
      `---------- ${t("mail.forwarded")} ----------`,
      `${t("mail.compose.from")}: ${people(e.from)}`,
      `${t("mail.detailsDate")}: ${date}`,
      `${t("mail.compose.subject")}: ${e.subject ?? ""}`,
      `${t("mail.compose.to")}: ${people(e.to)}`,
      ...(e.cc?.length ? [`${t("mail.compose.cc")}: ${people(e.cc)}`] : []),
    ];
  };
}

/** The properties of a message that a reply, a forward or an edited draft is made from. */
export const bodyProperties = {
  properties: ["subject", "from", "to", "cc", "bcc", "replyTo", "messageId", "references", "inReplyTo", "textBody", "htmlBody", "bodyValues", "attachments", "preview", "keywords", "mailboxIds", "receivedAt", "sentAt", "threadId", "avatar"],
  fetchTextBodyValues: true,
  fetchHTMLBodyValues: true,
};

const files = (email: Email, inline: InlineFile[]): Attachment[] => {
  const shown = new Set(inline.map((f) => f.blobId));
  return (email.attachments ?? [])
    .filter((a) => a.blobId && !shown.has(a.blobId))
    .map((a) => ({ blobId: a.blobId!, name: a.name ?? "attachment", type: a.type, size: a.size }));
};

/** A draft that replies to (or forwards) an email. `header` gives the lines above the original. */
export function replyDraft(
  email: Email,
  mode: "reply" | "replyAll" | "forward",
  accountId: string,
  identity: Identity | undefined,
  mine: string[],
  header: (email: Email, forward: boolean) => string[],
): Draft {
  const d = emptyDraft(accountId, identity);
  const original = originalHtml(email);
  const html = original.html || textToHtml(bodyText(email));
  const above = header(email, mode === "forward");
  d.inline = original.inline;
  if (mode === "forward") {
    d.subject = prefixSubject("Fwd", email.subject);
    d.quote = { html: quoteHtml(above, html, false), text: `\n\n${above.join("\n")}\n\n${bodyText(email)}`, emailId: email.id };
    d.attachments = files(email, original.inline);
    return d;
  }
  const r = replyRecipients(email, mine, mode === "replyAll");
  d.to = r.to.map(formatAddress).join(", ");
  d.cc = r.cc.map(formatAddress).join(", ");
  d.subject = prefixSubject("Re", email.subject);
  d.quote = { html: quoteHtml(above, html, true), text: `\n\n${above.join("\n")}\n${quote(bodyText(email))}\n`, emailId: email.id };
  d.inReplyTo = email.messageId;
  d.references = [...(email.references ?? []), ...(email.messageId ?? [])];
  return d;
}

/** A saved draft, to go on writing. */
export function draftFrom(e: Email, accountId: string, identityId: string): Draft {
  const { html, inline } = originalHtml(e);
  const { body, quote } = splitQuote(html);
  const list = (l: Email["to"]) => (l ?? []).map(formatAddress).join(", ");
  return {
    accountId,
    identityId,
    to: list(e.to),
    cc: list(e.cc),
    bcc: list(e.bcc),
    subject: e.subject ?? "",
    body,
    quote,
    attachments: files(e, inline),
    inline,
    inReplyTo: e.inReplyTo,
    references: e.references,
    draftId: e.id,
  };
}

/** Whether there is anything written. */
export function hasContent(d: Draft): boolean {
  return !!(d.to.trim() || d.subject.trim() || d.attachments.length || htmlText(d.body).trim() || shownCids(d.body).size);
}

/** For another account, which cannot read this one's files: without them. */
export function withoutFiles(d: Draft): Pick<Draft, "body" | "quote" | "attachments" | "inline"> {
  return { body: dropImages(d.body, d.inline), quote: d.quote && { ...d.quote, html: dropImages(d.quote.html, d.inline) }, attachments: [], inline: [] };
}

/**
 * Names files by their place in the copy just saved: that of the copy it
 * replaced is gone. `parts` are the new copy's attachments.
 */
export function repointFiles(d: Draft, parts: NonNullable<Email["attachments"]>): Pick<Draft, "attachments" | "inline"> {
  const left = [...parts];
  const take = (match: (p: (typeof parts)[number]) => boolean) => {
    const i = left.findIndex((p) => p.blobId && match(p));
    return i < 0 ? undefined : left.splice(i, 1)[0]!.blobId!;
  };
  const inline = d.inline.map((f) => ({ ...f, blobId: take((p) => p.cid?.toLowerCase() === f.cid.toLowerCase()) ?? f.blobId }));
  const attachments = d.attachments.map((a) => ({ ...a, blobId: take((p) => (p.name ?? "attachment") === a.name && p.size === a.size) ?? a.blobId }));
  return { attachments, inline };
}

/** The JMAP Email object for a draft. */
export function toEmail(d: Draft, identity: Identity, drafts: string, to: EmailAddress[], cc: EmailAddress[], bcc: EmailAddress[]) {
  const html = wireHtml(d.body, d.quote);
  const e: Record<string, unknown> = {
    mailboxIds: { [drafts]: true },
    keywords: { $draft: true, $seen: true },
    from: [{ name: identity.name || null, email: identity.email }],
    subject: d.subject,
    textBody: [{ partId: "t", type: "text/plain" }],
    htmlBody: [{ partId: "h", type: "text/html" }],
    bodyValues: { t: { value: htmlText(d.body) + (d.quote?.text ?? "") }, h: { value: html } },
  };
  if (to.length) e.to = to;
  if (cc.length) e.cc = cc;
  if (bcc.length) e.bcc = bcc;
  if (identity.replyTo?.length) e.replyTo = identity.replyTo;
  if (d.inReplyTo?.length) e.inReplyTo = d.inReplyTo;
  if (d.references?.length) e.references = d.references;
  const shown = shownCids(html);
  const parts = [
    ...d.inline.filter((f) => shown.has(f.cid.toLowerCase())).map((f) => ({ blobId: f.blobId, type: f.type, name: f.name, cid: f.cid, disposition: "inline" })),
    ...d.attachments.map((a) => ({ blobId: a.blobId, type: a.type, name: a.name, disposition: "attachment" })),
  ];
  if (parts.length) e.attachments = parts;
  return e;
}
