import { useQuery } from "@tanstack/react-query";

import { api } from "../api";

/** A saved subject and body to start a message from. */
export interface Template {
  id: string;
  name: string;
  subject: string;
  body: string;
  /** One of the workspace's templates, which only admins change. */
  shared: boolean;
  updated_at: string;
}

export interface TemplateInput {
  name: string;
  subject: string;
  body: string;
  shared?: boolean;
}

export const templatesKey = ["mail-templates"];

/** Your templates, then the workspace's. */
export function useTemplates(enabled = true) {
  return useQuery({ queryKey: templatesKey, enabled, queryFn: () => api<Template[]>("GET", "/mail/templates"), staleTime: 60_000 });
}

/**
 * Puts a template into a message: its subject when the message has none,
 * and its body at the cursor (or in place of an empty body).
 */
export function applyTemplate(subject: string, body: string, cursor: number, tpl: Pick<Template, "subject" | "body">): { subject: string; body: string; cursor: number } {
  const nextSubject = subject.trim() ? subject : tpl.subject;
  if (!body.trim()) return { subject: nextSubject, body: tpl.body, cursor: tpl.body.length };
  const at = Math.max(0, Math.min(cursor, body.length));
  return { subject: nextSubject, body: body.slice(0, at) + tpl.body + body.slice(at), cursor: at + tpl.body.length };
}
