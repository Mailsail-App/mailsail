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

/** Calls the REST API; a Blob body is sent as raw bytes, anything else as JSON. */
export async function api<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  const raw = body instanceof Blob;
  try {
    res = await fetch(`/api/v1${path}`, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? undefined : { "Content-Type": raw ? "application/octet-stream" : "application/json" },
      body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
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
  // detail is the part after "…: " in the server's message, such as the
  // relay's own answer in relay_check_failed.
  if (err instanceof ApiError) {
    const cut = err.message.indexOf(": ");
    return t(`errors.${err.code}`, { defaultValue: err.message, detail: cut < 0 ? err.message : err.message.slice(cut + 2) });
  }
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
  workspace: { name: string; read_only: boolean; hosted?: boolean } | null;
  password_min_length: number;
  host: string;
  /** The workspace whose own web address this is, such as acme.mailsail.app. */
  host_workspace?: string;
  /** False on a workspace's own web address, where passkeys do not work. */
  passkeys: boolean;
  /** Where new workspaces are created, on a hosted install. */
  signup_url?: string;
  /** The workspace requires two-step sign-in and the user has not set it up yet. */
  two_factor_required?: boolean;
}

/** An account signed in on this browser, which it can switch to. */
export interface SignedInAccount {
  user_id: string;
  email: string;
  display_name: string;
  workspace: string;
  /** The workspace's own address, where switching to it opens. */
  host?: string;
  current: boolean;
}

/** Use another account signed in on this browser, with a full page load so nothing of the last one stays. */
export async function switchAccount(userId: string) {
  const r = await api<{ url: string }>("POST", "/auth/switch", { user_id: userId });
  window.location.assign(r.url === "/" ? "/mail" : r.url + "mail");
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
  type:
    | "mx"
    | "spf"
    | "dkim"
    | "dmarc"
    | "mta_sts"
    | "mta_sts_host"
    | "tls_rpt"
    | "imap_srv"
    | "submissions_srv"
    | "submission_srv"
    | "autoconfig"
    | "autodiscover";
  dns_type: "MX" | "TXT" | "CNAME" | "SRV";
  host: string;
  expected: string;
  required: boolean;
  status: RecordStatus;
  observed: string;
  checked_at: string | null;
}

/** One way a mail app connects: IMAP or SMTP submission. */
export interface MailAppServer {
  protocol: "imap" | "smtp";
  host: string;
  port: number;
  socket: "tls" | "starttls";
}

/** How to set up a mail app for the signed-in user. */
export interface MailAppsInfo {
  enabled: boolean;
  incoming: MailAppServer[];
  outgoing: MailAppServer[];
  /** The user's own mailboxes; each works as the user name. */
  addresses: string[];
  username: string;
}

export interface Domain {
  id: string;
  name: string;
  /** "cloudflare" when the records can be added there in one step. */
  dns_host?: string;
  status: "pending" | "active" | "failing";
  verified_at: string | null;
  last_checked_at: string | null;
  created_at: string;
  receiving: boolean;
  sending: boolean;
  /** The records are in place; only the sending service has yet to verify the domain. */
  verifying?: boolean;
  records: DnsRecord[];
  sending_relay: "" | RelayKind;
  relay: RelayDomainStatus | null;
  /** The free subdomain a hosted service gave the workspace: no DNS to set, not listed. */
  hosted?: boolean;
  /** MX hosts other than this server that receive the domain's mail now. */
  mail_elsewhere: string[];
  /** Optional records for deliverability reports: MTA-STS and TLS-RPT. */
  reporting: DnsRecord[];
  /** Optional records that let mail apps set themselves up; empty while IMAP is off. */
  mail_apps: DnsRecord[];
  mta_sts_mode: MtaStsMode;
  /** The domain this one is an alias of: its addresses also work here. */
  alias_of: string | null;
}

export type MtaStsMode = "testing" | "enforce" | "none";

/** What a domain's DMARC aggregate and SMTP TLS reports say over a period. */
export interface DomainReports {
  days: number;
  dmarc_address: string;
  tls_address: string;
  dmarc: {
    messages: number;
    passed: number;
    daily: { day: string; passed: number; failed: number }[];
    failing: {
      source_ip: string;
      messages: number;
      reporters: string[];
      header_from: string;
      spf_domain: string;
      dkim_domain: string;
      disposition: string;
    }[];
    reports: { id: string; org_name: string; org_email: string; report_id: string; begin: string; end: string; policy: string; messages: number; passed: number; received_at: string }[];
  };
  tls: {
    success: number;
    failure: number;
    daily: { day: string; success: number; failure: number }[];
    reports: {
      id: string;
      org_name: string;
      report_id: string;
      begin: string;
      end: string;
      success: number;
      failure: number;
      received_at: string;
      policies: {
        type: string;
        domain: string;
        mx_hosts?: string[];
        success: number;
        failure: number;
        failures?: { result_type: string; sending_ip?: string; receiving_mx?: string; receiving_ip?: string; count: number; failure_reason?: string }[];
      }[];
    }[];
  };
}

export interface RelayDomainStatus {
  provider_id: string;
  kind: RelayKind;
  verified: boolean;
  records: { type: string; host: string; value: string; priority?: number; verified: boolean }[];
  checked_at: string;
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

export type WebhookEvent =
  | "message.received"
  | "message.sent"
  | "message.bounced"
  | "mailbox.created"
  | "mailbox.deleted"
  | "user.created"
  | "user.deleted"
  | "domain.verified";

/** An outgoing webhook endpoint (its secret is only shown when created or rotated). */
export interface Webhook {
  id: string;
  url: string;
  description: string;
  events: WebhookEvent[];
  /** Empty: message events of every mailbox. */
  mailbox_ids: string[];
  include_body: boolean;
  enabled: boolean;
  disabled_reason: string;
  disabled_at: string | null;
  consecutive_failures: number;
  last_success_at: string | null;
  last_failure_at: string | null;
  previous_secret_until: string | null;
  created_at: string;
}

export interface WebhookCreated extends Webhook {
  secret: string;
}

export interface WebhookDelivery {
  id: string;
  endpoint_id: string;
  event_id: string;
  event_type: string;
  data: unknown;
  status: "pending" | "succeeded" | "failed" | "cancelled";
  attempts: number;
  response_status: number | null;
  response_body: string;
  error: string;
  duration_ms: number | null;
  next_attempt_at: string | null;
  redelivery_of: string | null;
  occurred_at: string;
  created_at: string;
  finished_at: string | null;
}

export type RelayKind = "smtp" | "ses" | "resend" | "postmark";

export interface Relay {
  id: string;
  kind: RelayKind;
  name: string;
  inbound: boolean;
  outbound: boolean;
  is_default: boolean;
  status: "active" | "disabled";
  created_at: string;
  webhook_url?: string;
  topic_arn?: string;
  events_topic_arn?: string;
  region?: string;
  access_key_id?: string;
  configuration_set?: string;
  message_stream?: string;
  host?: string;
  port?: number;
  tls?: string;
  username?: string;
  api_key_hint?: string;
}

export interface SendingSettings {
  daily_limit: number | null;
  default_limit: number | null;
  effective_limit: number | null;
  used_today: number;
  editable: boolean;
  paused_at: string | null;
  paused_reason?: "bounce_rate" | "complaint_rate" | "operator";
  new_user_limit: number | null;
  new_until?: string;
}

// RecoveryInfo is the signed-in user's personal recovery address.
export interface RecoveryInfo {
  email: string;
  verified: boolean;
  sent?: boolean;
}

export interface WorkspaceInfo {
  name: string;
  hosted: boolean;
  plan: string;
  status: "active" | "read_only" | "suspended";
  status_reason?: string;
  billing_status: "none" | "trialing" | "active" | "past_due" | "canceled";
  trial_ends_at: string | null;
  read_only_at: string | null;
  created_at: string;
  quota_users: number | null;
  quota_storage_bytes: number | null;
  users: number;
  storage_bytes: number;
  can_delete: boolean;
  /** The workspace's web address on a hosted install, such as acme.mailsail.app. */
  address?: string;
  can_change_address: boolean;
  /** The caller, an owner, can open the hosted service's billing page. */
  billing: boolean;
}

export interface ExportInfo {
  id: string;
  status: "queued" | "running" | "done" | "failed";
  size: number;
  error?: string;
  created_at: string;
  finished_at: string | null;
  expires_at: string | null;
}

export interface BackupInfo {
  id: string;
  status: "queued" | "running" | "done" | "failed";
  origin: "manual" | "scheduled" | "uploaded";
  size: number;
  error?: string;
  mailsail_version?: string;
  restorable: boolean;
  problem?: "schema" | "key";
  requested_by?: string;
  taken_at: string | null;
  created_at: string;
  finished_at: string | null;
}

export interface BackupSettings {
  schedule: "off" | "daily" | "weekly";
  keep: number;
  next_run: string | null;
}

export interface RestoreRun {
  id: string;
  backup_id: string;
  status: "running" | "done" | "failed";
  error?: string;
  requested_by: string;
  started_at: string;
  finished_at: string | null;
}

export interface Suppression {
  address: string;
  reason: "hard_bounce" | "complaint" | "manual";
  source: string;
  detail: string;
  created_at: string;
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

/** What an app asks for at the approval page (OAuth). */
export interface OAuthRequestInfo {
  /** What the app calls itself; nobody has checked it. */
  name: string;
  return_to: string;
  scopes: string[];
  /** The accounts signed in on this browser, the one in use first. */
  accounts: { user_id: string; email: string; display_name: string; workspace: string; mailboxes: { id: string; address: string }[] }[];
}

export interface Credential {
  id: string;
  name: string;
  created_at: string;
  last_used_at: string | null;
  scopes?: string[];
}
