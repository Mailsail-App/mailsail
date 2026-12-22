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
