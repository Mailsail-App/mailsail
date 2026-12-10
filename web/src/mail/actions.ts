import { call, checkSet, type Email } from "./jmap";

/** Sets or clears a keyword on emails. */
export async function setKeyword(accountId: string, emails: Email[], keyword: string, on: boolean) {
  const update: Record<string, unknown> = {};
  for (const e of emails) if (!!e.keywords[keyword] !== on) update[e.id] = { [`keywords/${keyword}`]: on ? true : null };
  if (Object.keys(update).length === 0) return;
  checkSet(await call("Email/set", { accountId, update }));
}

/** Moves emails out of `from` (or wherever they are) into `to`. */
export async function move(accountId: string, emails: Email[], to: string) {
  const update: Record<string, unknown> = {};
  for (const e of emails) if (!e.mailboxIds[to]) update[e.id] = { mailboxIds: { [to]: true } };
  if (Object.keys(update).length === 0) return;
  checkSet(await call("Email/set", { accountId, update }));
}

/** Deletes emails for good. */
export async function destroy(accountId: string, emails: Email[]) {
  if (emails.length === 0) return;
  checkSet(await call("Email/set", { accountId, destroy: emails.map((e) => e.id) }));
}

/**
 * The emails of a thread an action in a folder applies to: those in the
 * folder, or all of them when viewing search results.
 */
export function inFolder(thread: Email[], mailboxId: string | null): Email[] {
  if (!mailboxId) return thread;
  const here = thread.filter((e) => e.mailboxIds[mailboxId]);
  return here.length ? here : thread;
}
