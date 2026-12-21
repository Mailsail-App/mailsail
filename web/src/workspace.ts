// Types for the team features: groups, sharing, delegation, single
// sign-on, retention and legal holds, and security policies.

/** Someone in the workspace. */
export interface Person {
  id: string;
  email: string;
  display_name: string;
}

export type WhoCanPost = "anyone" | "workspace" | "members";

export interface GroupMember {
  user_id: string;
  email: string;
  display_name: string;
  role: "member" | "manager";
}

export interface Group {
  id: string;
  name: string;
  description: string;
  /** The mailing-list address; null for a group used only for sharing. */
  address: string | null;
  who_can_post: WhoCanPost;
  members_send: boolean;
  created_at: string;
  members: GroupMember[];
  may_manage: boolean;
}

export interface GroupInput {
  name: string;
  description: string;
  address: string;
  who_can_post: WhoCanPost;
  members_send: boolean;
}

export const groupsKey = ["groups"] as const;
export const peopleKey = ["people"] as const;

export interface Grant {
  id: string;
  role: "viewer" | "editor";
  user?: Person;
  group?: { id: string; name: string; address: string | null };
  created_at: string;
}

export interface Delegate {
  user_id: string;
  email: string;
  display_name: string;
  permission: "read" | "write";
}

export interface SSOSettings {
  configured: boolean;
  issuer?: string;
  client_id?: string;
  has_secret: boolean;
  enforced: boolean;
  auto_create: boolean;
  redirect_uri: string;
  scim: boolean;
  scim_token_hint?: string;
  scim_url: string;
}

export interface RetentionRule {
  id: string;
  mailbox_id: string | null;
  mailbox_address?: string;
  days: number;
  updated_at: string;
}

export interface LegalHold {
  id: string;
  mailbox_id: string | null;
  mailbox_address?: string;
  name: string;
  created_at: string;
  released_at: string | null;
  preserved: number;
}

export type Detector = "credit_card" | "cn_id" | "us_ssn" | "keyword" | "regex";

export interface ContentRule {
  name: string;
  detector: Detector;
  pattern?: string;
  scope: "external" | "all";
}

export interface SecurityPolicies {
  require_2fa: boolean;
  external_links: boolean;
  delegation: boolean;
  dlp_rules: ContentRule[];
  updated_at: string | null;
}

/** A display name with the address, or just the address. */
export function personLabel(p: { display_name: string; email: string }) {
  return p.display_name ? `${p.display_name} <${p.email}>` : p.email;
}
