import type { TFunction } from "i18next";

/** An error response from the server: `{"error": {"code", "message"}}`. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export async function api<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/v1${path}`, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "network", "Cannot reach the server.");
  }
  if (res.status === 204) return undefined as T;
  const data: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(res.status, err?.code ?? "unknown", err?.message ?? res.statusText);
  }
  return data as T;
}

/** A translated message for any thrown value, falling back to the server's own text. */
export function errorText(t: TFunction, err: unknown): string {
  if (err instanceof ApiError) return t(`errors.${err.code}`, { defaultValue: err.message });
  return t("errors.unknown");
}

export type Role = "owner" | "admin" | "member";

export interface User {
  id: string;
  email: string;
  display_name: string;
  role: Role;
  totp_enabled: boolean;
}

export interface Session {
  setup_required: boolean;
  user: User | null;
  workspace: { name: string } | null;
  password_min_length: number;
  host: string;
}

export interface Member {
  id: string;
  email: string;
  display_name: string;
  role: Role;
  status: "active" | "suspended";
  totp_enabled: boolean;
  created_at: string;
}

export type RecordStatus = "pass" | "missing" | "mismatch" | "error";

export interface DnsRecord {
  type: "mx" | "spf" | "dkim" | "dmarc";
  dns_type: "MX" | "TXT";
  host: string;
  expected: string;
  required: boolean;
  status: RecordStatus;
  observed: string;
  checked_at: string | null;
}

export interface Domain {
  id: string;
  name: string;
  status: "pending" | "active" | "failing";
  verified_at: string | null;
  last_checked_at: string | null;
  created_at: string;
  receiving: boolean;
  sending: boolean;
  records: DnsRecord[];
}

export type Permission = "owner" | "write" | "read";

export interface Alias {
  id: string;
  mailbox_id: string;
  address: string;
  is_catch_all: boolean;
  created_at: string;
}

export interface Mailbox {
  id: string;
  address: string;
  domain_id: string;
  display_name: string;
  type: "personal" | "shared";
  quota_bytes: number | null;
  created_at: string;
  members: { user_id: string; email: string; display_name: string; permission: Permission }[];
  aliases: Alias[];
}

export type RelayKind = "ses" | "resend";

export interface Relay {
  id: string;
  kind: RelayKind;
  name: string;
  inbound: boolean;
  status: "active" | "disabled";
  created_at: string;
  webhook_url: string;
  topic_arn?: string;
  api_key_hint?: string;
}

export interface AuditEntry {
  id: string;
  action: string;
  actor_email: string;
  target: string;
  detail: Record<string, unknown> | null;
  ip: string;
  created_at: string;
}

export interface Credential {
  id: string;
  name: string;
  created_at: string;
  last_used_at: string | null;
}
