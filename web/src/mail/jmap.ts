// A small JMAP client for the web app. It authenticates with the session
// cookie; the server checks the Origin of every request.

export const CAPS = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:ietf:params:jmap:submission", "urn:ietf:params:jmap:vacationresponse"];

export interface JmapAccount {
  name: string;
  isPersonal: boolean;
  isReadOnly: boolean;
}

export interface JmapSession {
  accounts: Record<string, JmapAccount>;
  primaryAccounts: Record<string, string>;
  username: string;
  apiUrl: string;
  downloadUrl: string;
  uploadUrl: string;
  eventSourceUrl: string;
  state: string;
}

export interface Mailbox {
  id: string;
  name: string;
  parentId: string | null;
  role: string | null;
  sortOrder: number;
  totalEmails: number;
  unreadEmails: number;
  totalThreads: number;
  unreadThreads: number;
  myRights: Record<string, boolean>;
}

export interface EmailAddress {
  name: string | null;
  email: string;
}

export interface BodyPart {
  partId: string | null;
  blobId: string | null;
  size: number;
  name: string | null;
  type: string;
  disposition: string | null;
  cid: string | null;
}

export interface Email {
  id: string;
  threadId: string;
  mailboxIds: Record<string, boolean>;
  keywords: Record<string, boolean>;
  receivedAt: string;
  sentAt: string | null;
  from: EmailAddress[] | null;
  to: EmailAddress[] | null;
  cc: EmailAddress[] | null;
  bcc: EmailAddress[] | null;
  replyTo: EmailAddress[] | null;
  subject: string | null;
  preview: string;
  hasAttachment: boolean;
  size: number;
  messageId: string[] | null;
  references: string[] | null;
  inReplyTo: string[] | null;
  attachments?: BodyPart[];
  textBody?: BodyPart[];
  htmlBody?: BodyPart[];
  bodyValues?: Record<string, { value: string }>;
  /** The sender's picture (contact photo or BIMI logo), served by us; null: draw initials. */
  avatar?: string | null;
}

export interface Identity {
  id: string;
  name: string;
  email: string;
  replyTo: EmailAddress[] | null;
  textSignature: string;
  htmlSignature: string;
  mayDelete: boolean;
}

export interface Vacation {
  id: "singleton";
  isEnabled: boolean;
  fromDate: string | null;
  toDate: string | null;
  subject: string | null;
  textBody: string | null;
  htmlBody: string | null;
}

/** A method-level error from the server, such as accountReadOnly. */
export class JmapError extends Error {
  readonly type: string;
  constructor(type: string, description?: string) {
    super(description || type);
    this.type = type;
  }
}

/** A per-object failure in a /set response, such as notFound. */
export interface SetError {
  type: string;
  description?: string;
  properties?: string[];
}

export type Call = [string, Record<string, unknown>, string];
export type Responses = [string, Record<string, unknown>, string][];

/** Sends method calls in one request and returns the responses. */
export async function request(calls: Call[]): Promise<Responses> {
  let res: Response;
  try {
    res = await fetch("/jmap/api", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ using: CAPS, methodCalls: calls }),
    });
  } catch {
    throw new JmapError("network", "Cannot reach the server.");
  }
  if (!res.ok) {
    const problem = (await res.json().catch(() => null)) as { type?: string; detail?: string } | null;
    throw new JmapError(res.status === 401 ? "unauthorized" : "serverFail", problem?.detail ?? res.statusText);
  }
  const body = (await res.json()) as { methodResponses: Responses };
  return body.methodResponses;
}

/** Makes one call and returns its arguments, throwing on a method error. */
export async function call<T = Record<string, unknown>>(method: string, args: Record<string, unknown>): Promise<T> {
  const [res] = await request([[method, args, "0"]]);
  return result<T>(res!);
}

/** The arguments of a response, throwing if it is an error. */
export function result<T = Record<string, unknown>>(res: [string, Record<string, unknown>, string]): T {
  if (res[0] === "error") throw new JmapError(String(res[1].type), res[1].description as string | undefined);
  return res[1] as T;
}

/** Throws the first per-object failure of a /set response, if any. */
export function checkSet(res: Record<string, unknown>) {
  for (const key of ["notCreated", "notUpdated", "notDestroyed"]) {
    const failures = res[key] as Record<string, SetError> | null | undefined;
    const first = failures && Object.values(failures)[0];
    if (first) throw new JmapError(first.type, first.description);
  }
  return res;
}

export async function getSession(): Promise<JmapSession> {
  const res = await fetch("/.well-known/jmap", { credentials: "same-origin" });
  if (!res.ok) throw new JmapError(res.status === 401 ? "unauthorized" : "serverFail");
  return (await res.json()) as JmapSession;
}

/** Uploads a file to an account and returns its blob id. */
export async function upload(accountId: string, file: Blob): Promise<{ blobId: string; type: string; size: number }> {
  const res = await fetch(`/jmap/upload/${accountId}/`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": file.type || "application/octet-stream" },
    body: file,
  });
  if (!res.ok) {
    const problem = (await res.json().catch(() => null)) as { limit?: string; detail?: string } | null;
    throw new JmapError(problem?.limit === "maxSizeUpload" ? "tooLarge" : "uploadFailed", problem?.detail);
  }
  return (await res.json()) as { blobId: string; type: string; size: number };
}

export function downloadUrl(accountId: string, blobId: string, name: string, type?: string) {
  const q = type ? `?accept=${encodeURIComponent(type)}` : "";
  return `/jmap/download/${accountId}/${blobId}/${encodeURIComponent(name || "attachment")}${q}`;
}

export function renderUrl(accountId: string, emailId: string, images: boolean) {
  return `/jmap/render/${accountId}/${emailId}${images ? "?images=1" : ""}`;
}

/** Calls onChange with the account ids whose data changed, until stopped. */
export function subscribe(onChange: (accounts: string[]) => void): () => void {
  if (typeof EventSource === "undefined") return () => {};
  const es = new EventSource("/jmap/eventsource?types=*&closeafter=no&ping=60", { withCredentials: true });
  let first = true;
  es.addEventListener("state", (ev) => {
    // The first event is the current state, not a change.
    if (first) {
      first = false;
      return;
    }
    try {
      const data = JSON.parse((ev as MessageEvent<string>).data) as { changed?: Record<string, unknown> };
      onChange(Object.keys(data.changed ?? {}));
    } catch {
      // ignore malformed events
    }
  });
  return () => es.close();
}

export function addressText(list: EmailAddress[] | null | undefined): string {
  return (list ?? []).map((a) => a.name || a.email).join(", ");
}

export function formatAddress(a: EmailAddress): string {
  if (!a.name) return a.email;
  const name = /[",;<>@()]/.test(a.name) ? `"${a.name.replace(/(["\\])/g, "\\$1")}"` : a.name;
  return `${name} <${a.email}>`;
}

/** Parses "Name <a@b>, c@d" into addresses; returns the invalid parts too. */
export function parseAddresses(text: string): { list: EmailAddress[]; invalid: string[] } {
  const list: EmailAddress[] = [];
  const invalid: string[] = [];
  // Split on commas and semicolons outside quotes and angle brackets.
  const parts: string[] = [];
  let cur = "";
  let quoted = false;
  let angle = false;
  for (const ch of text) {
    if (ch === '"') quoted = !quoted;
    else if (ch === "<" && !quoted) angle = true;
    else if (ch === ">" && !quoted) angle = false;
    if ((ch === "," || ch === ";") && !quoted && !angle) {
      parts.push(cur);
      cur = "";
    } else cur += ch;
  }
  parts.push(cur);
  for (const raw of parts) {
    const part = raw.trim();
    if (!part) continue;
    const m = /^(.*?)\s*<([^<>\s]+)>$/.exec(part);
    const email = (m ? m[2]! : part).trim();
    const name = m ? m[1]!.trim().replace(/^"(.*)"$/, "$1").replace(/\\(.)/g, "$1") : "";
    if (/^[^\s@<>()",;]+@[^\s@<>()",;]+\.[^\s@<>()",;]+$/.test(email)) list.push({ name: name || null, email });
    else invalid.push(part);
  }
  return { list, invalid };
}
