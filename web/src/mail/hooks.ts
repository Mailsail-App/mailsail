import { useQueries, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

import { api } from "../api";
import { call, getSession, request, result, subscribe, type Email, type Identity, type Mailbox } from "./jmap";

/** Every JMAP query key starts with this, then the account id. */
export const jmapKey = "jmap";

export interface Preferences {
  theme: "system" | "light" | "dark";
  time_zone: string;
  undo_send_seconds: number;
  keyboard_shortcuts: boolean;
  conversation_view: boolean;
}

export const defaultPreferences: Preferences = { theme: "system", time_zone: "", undo_send_seconds: 10, keyboard_shortcuts: true, conversation_view: true };

export function usePreferences() {
  return useQuery({ queryKey: ["preferences"], queryFn: () => api<Preferences>("GET", "/account/preferences"), staleTime: Infinity });
}

export function useJmapSession() {
  return useQuery({ queryKey: [jmapKey, "session"], queryFn: getSession, staleTime: 5 * 60_000 });
}

/** Reads again which mailboxes the user can open, after access to one changed. */
export function refreshAccounts(client: QueryClient) {
  return client.invalidateQueries({ queryKey: [jmapKey, "session"] });
}

/** Accounts in display order: personal first, then shared by name. */
export function useAccounts() {
  const session = useJmapSession();
  const accounts = Object.entries(session.data?.accounts ?? {})
    .map(([id, a]) => ({ id, ...a }))
    .sort((a, b) => Number(b.isPersonal) - Number(a.isPersonal) || a.name.localeCompare(b.name));
  return { ...session, accounts };
}

const roleOrder = ["inbox", "snoozed", "drafts", "scheduled", "sent", "archive", "junk", "trash"];

export function sortMailboxes(list: Mailbox[]): Mailbox[] {
  const rank = (m: Mailbox) => (m.role ? roleOrder.indexOf(m.role) : 100);
  return [...list].sort((a, b) => rank(a) - rank(b) || a.sortOrder - b.sortOrder || a.name.localeCompare(b.name));
}

export function useMailboxes(accountId: string | undefined) {
  return useQuery({
    queryKey: [jmapKey, accountId, "mailboxes"],
    enabled: !!accountId,
    queryFn: async () => sortMailboxes((await call<{ list: Mailbox[] }>("Mailbox/get", { accountId })).list),
  });
}

export function useAllMailboxes(accountIds: string[]) {
  return useQueries({
    queries: accountIds.map((accountId) => ({
      queryKey: [jmapKey, accountId, "mailboxes"],
      queryFn: async () => sortMailboxes((await call<{ list: Mailbox[] }>("Mailbox/get", { accountId })).list),
    })),
  });
}

/** Maps roles (inbox, sent, …) to mailbox ids. */
export function rolesOf(list: Mailbox[] | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const m of list ?? []) if (m.role) out[m.role] = m.id;
  return out;
}

export function useIdentities(accountId: string | undefined) {
  return useQuery({
    queryKey: [jmapKey, accountId, "identities"],
    enabled: !!accountId,
    queryFn: async () => (await call<{ list: Identity[] }>("Identity/get", { accountId })).list,
  });
}

export function useAllIdentities(accountIds: string[]) {
  const results = useQueries({
    queries: accountIds.map((accountId) => ({
      queryKey: [jmapKey, accountId, "identities"],
      queryFn: async () => (await call<{ list: Identity[] }>("Identity/get", { accountId })).list,
    })),
  });
  return accountIds.flatMap((accountId, i) => (results[i]?.data ?? []).map((identity) => ({ accountId, identity })));
}

export const listProperties = ["threadId", "mailboxIds", "keywords", "receivedAt", "from", "to", "subject", "preview", "hasAttachment"];
export const PAGE = 50;

interface ListPage {
  ids: string[];
  emails: Record<string, Email>;
  total: number;
}

async function fetchPage(accountId: string, filter: unknown, collapse: boolean, page: number): Promise<ListPage> {
  const res = await request([
    ["Email/query", { accountId, filter, sort: [{ property: "receivedAt", isAscending: false }], collapseThreads: collapse, position: page * PAGE, limit: PAGE, calculateTotal: true }, "q"],
    ["Email/get", { accountId, "#ids": { resultOf: "q", name: "Email/query", path: "/ids" }, properties: listProperties }, "g"],
  ]);
  const q = result<{ ids: string[]; total: number }>(res[0]!);
  const g = result<{ list: Email[] }>(res[1]!);
  const emails: Record<string, Email> = {};
  for (const e of g.list) emails[e.id] = e;
  return { ids: q.ids, emails, total: q.total };
}

/**
 * A message list loaded a page at a time: only the pages the virtual list
 * shows are fetched, so huge folders open as fast as small ones.
 */
export function useEmailList(accountId: string | undefined, filter: unknown, collapse: boolean, visible: { start: number; end: number }) {
  const key = [jmapKey, accountId, "list", JSON.stringify(filter), collapse];
  const first = Math.floor(visible.start / PAGE);
  const last = Math.max(first, Math.floor(Math.max(visible.end, 0) / PAGE));
  const pages = Array.from(new Set([0, ...Array.from({ length: last - first + 1 }, (_, i) => first + i)]));
  const results = useQueries({
    queries: pages.map((page) => ({
      queryKey: [...key, page],
      enabled: !!accountId,
      queryFn: () => fetchPage(accountId!, filter, collapse, page),
      placeholderData: (prev: ListPage | undefined) => prev,
    })),
  });
  const byPage = new Map<number, ListPage>();
  pages.forEach((p, i) => results[i]?.data && byPage.set(p, results[i].data));
  const head = byPage.get(0);
  return {
    total: head?.total ?? 0,
    isPending: results[0]?.isPending ?? true,
    isError: results.some((r) => r.isError),
    error: results.find((r) => r.error)?.error,
    /** The email at a position, or undefined while its page loads. */
    at(index: number): Email | undefined {
      const p = byPage.get(Math.floor(index / PAGE));
      const id = p?.ids[index % PAGE];
      return id ? p?.emails[id] : undefined;
    },
    ids(): string[] {
      return [...byPage.entries()].sort((a, b) => a[0] - b[0]).flatMap(([, p]) => p.ids);
    },
  };
}

export const readProperties = [...listProperties, "cc", "bcc", "replyTo", "sentAt", "messageId", "references", "inReplyTo", "attachments", "textBody", "htmlBody", "size", "avatar"];

/** The emails of a thread, oldest first. */
export function useThread(accountId: string | undefined, threadId: string | undefined) {
  return useQuery({
    queryKey: [jmapKey, accountId, "thread", threadId],
    enabled: !!accountId && !!threadId,
    queryFn: async () => {
      const res = await request([
        ["Thread/get", { accountId, ids: [threadId] }, "t"],
        ["Email/get", { accountId, "#ids": { resultOf: "t", name: "Thread/get", path: "/list/*/emailIds" }, properties: readProperties, fetchTextBodyValues: true, maxBodyValueBytes: 20000 }, "g"],
      ]);
      result(res[0]!);
      const list = result<{ list: Email[] }>(res[1]!).list;
      return list.sort((a, b) => a.receivedAt.localeCompare(b.receivedAt));
    },
  });
}

export function invalidateAccount(client: QueryClient, accountId: string) {
  void client.invalidateQueries({ queryKey: [jmapKey, accountId] });
}

/** Refreshes an account's data whenever the server says it changed. */
export function usePush() {
  const client = useQueryClient();
  useEffect(
    () =>
      subscribe((accounts) => {
        for (const a of accounts) invalidateAccount(client, a);
      }),
    [client],
  );
}
