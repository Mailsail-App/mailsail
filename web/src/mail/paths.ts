import type { Mailbox } from "./jmap";

/**
 * The address of a mail view. The first (own) mailbox has short paths such
 * as /mail/inbox and /mail/inbox/<thread>; other mailboxes keep their id:
 * /mail/a/<id>/inbox.
 */
export function mailPath(accountId: string, defaultId: string | undefined, folder?: string, threadId?: string) {
  const parts = accountId && accountId !== defaultId ? ["/mail/a", accountId] : ["/mail"];
  if (folder) parts.push(folder);
  if (folder && threadId) parts.push(threadId);
  return parts.join("/");
}

/** A folder's part of the path: its role (inbox, sent, …) or, for one of your own folders, its id. */
export const folderSlug = (m: Mailbox) => m.role ?? m.id;
