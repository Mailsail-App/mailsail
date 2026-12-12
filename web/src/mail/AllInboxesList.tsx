import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { api } from "../api";
import { useConfirm } from "../confirm";
import { SkeletonRows } from "../ui";
import { destroy, move, setKeyword } from "./actions";
import { useCompose } from "./Compose";
import { replyDraft } from "./compose-model";
import { invalidateAccount, jmapKey, listProperties, PAGE, rolesOf, useAccounts, useAllIdentities, useAllMailboxes } from "./hooks";
import { addressText, request, result, type Email, type Mailbox } from "./jmap";
import { EmailContextMenu, Row, useShortDate, type QuickAction } from "./MessageList";
import { draftFrom, loadBody } from "./Reader";

export interface UnifiedEntry {
  accountId: string;
  accountName: string;
  readOnly: boolean;
  inboxId: string;
  mailboxes: Mailbox[];
  roles: Record<string, string>;
  email: Email;
}

const roleOrder: Record<string, number> = { inbox: 0, archive: 1, junk: 2, trash: 3 };

interface Props {
  unreadOnly: boolean;
  collapse: boolean;
  selectedThreadId: string | null;
  selectedAccountId: string | null;
  timeZone: string;
  onOpen: (entry: UnifiedEntry) => void;
  onSearchSender?: (accountId: string, senderEmail: string) => void;
  onRemoved?: (entry: UnifiedEntry) => void;
  onTotal?: (total: number) => void;
  empty: string;
}

export function AllInboxesList({
  unreadOnly,
  collapse,
  selectedThreadId,
  selectedAccountId,
  timeZone,
  onOpen,
  onSearchSender,
  onRemoved,
  onTotal,
  empty,
}: Props) {
  const { t, i18n } = useTranslation();
  const confirm = useConfirm();
  const compose = useCompose();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const accountIds = accounts.map((a) => a.id);
  const mailboxQueries = useAllMailboxes(accountIds);
  const allIdentities = useAllIdentities(accountIds);
  const date = useShortDate(timeZone);
  const [menu, setMenu] = useState<{ entry: UnifiedEntry; x: number; y: number } | null>(null);

  const accountInfos = accounts.map((a, i) => {
    const boxes = mailboxQueries[i]?.data ?? [];
    const roles = rolesOf(boxes);
    return {
      accountId: a.id,
      accountName: a.name,
      readOnly: a.isReadOnly,
      mailboxes: boxes,
      roles,
      inboxId: roles.inbox ?? "",
    };
  });

  const emailQueries = useQueries({
    queries: accountInfos.map((info) => {
      const filter = unreadOnly
        ? { operator: "AND", conditions: [{ inMailbox: info.inboxId }, { notKeyword: "$seen" }] }
        : { inMailbox: info.inboxId };
      return {
        queryKey: [jmapKey, info.accountId, "all-inboxes-page", unreadOnly, collapse],
        enabled: !!info.inboxId,
        queryFn: async () => {
          const res = await request([
            [
              "Email/query",
              {
                accountId: info.accountId,
                filter,
                sort: [{ property: "receivedAt", isAscending: false }],
                collapseThreads: collapse,
                position: 0,
                limit: PAGE,
                calculateTotal: true,
              },
              "q",
            ],
            [
              "Email/get",
              {
                accountId: info.accountId,
                "#ids": { resultOf: "q", name: "Email/query", path: "/ids" },
                properties: listProperties,
              },
              "g",
            ],
          ]);
          const q = result<{ ids: string[]; total: number }>(res[0]!);
          const g = result<{ list: Email[] }>(res[1]!);
          const byId = new Map(g.list.map((e) => [e.id, e]));
          return {
            emails: q.ids.map((id) => byId.get(id)).filter((e): e is Email => !!e),
            total: q.total,
          };
        },
      };
    }),
  });

  const entries: UnifiedEntry[] = accountInfos
    .flatMap((info, i) =>
      (emailQueries[i]?.data?.emails ?? []).map((email) => ({
        accountId: info.accountId,
        accountName: info.accountName,
        readOnly: info.readOnly,
        inboxId: info.inboxId,
        mailboxes: info.mailboxes,
        roles: info.roles,
        email,
      })),
    )
    .sort((a, b) => Date.parse(b.email.receivedAt) - Date.parse(a.email.receivedAt));

  const totalCount = emailQueries.reduce((sum, q) => sum + (q.data?.total ?? 0), 0);
  useEffect(() => {
    onTotal?.(totalCount);
  }, [totalCount, onTotal]);

  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short", timeZone: timeZone || undefined });
  const quoteHeader = (e: Email) => t("mail.quoteHeader", { date: fmt.format(new Date(e.sentAt ?? e.receivedAt)), name: addressText(e.from) });

  const moveEmail = async (entry: UnifiedEntry, targetMailboxId: string) => {
    try {
      await move(entry.accountId, [entry.email], targetMailboxId);
      invalidateAccount(client, entry.accountId);
      if (targetMailboxId !== entry.inboxId) onRemoved?.(entry);
    } catch {
      // ignore transient errors
    }
  };

  const runQuick = async (entry: UnifiedEntry, action: QuickAction) => {
    const { accountId, email: e, roles } = entry;
    const acctIdentities = allIdentities.filter((x) => x.accountId === accountId).map((x) => x.identity);
    const mine = acctIdentities.map((i) => i.email);
    try {
      switch (action) {
        case "reply":
        case "replyAll":
        case "forward": {
          const identity =
            acctIdentities.find((i) => (e.to ?? []).concat(e.cc ?? []).some((a) => a.email.toLowerCase() === i.email.toLowerCase())) ??
            acctIdentities[0];
          const full = await loadBody(accountId, e);
          compose.open(replyDraft(full, action, accountId, identity, mine, quoteHeader));
          return;
        }
        case "editDraft": {
          const full = await loadBody(accountId, e);
          compose.open(draftFrom(full, accountId, acctIdentities[0]?.id ?? ""));
          return;
        }
        case "star":
          await setKeyword(accountId, [e], "$flagged", !e.keywords.$flagged);
          break;
        case "toggleRead":
          await setKeyword(accountId, [e], "$seen", !e.keywords.$seen);
          break;
        case "archive":
          if (roles.archive) {
            await move(accountId, [e], roles.archive);
            onRemoved?.(entry);
          }
          break;
        case "junk":
          if (roles.junk) {
            await move(accountId, [e], roles.junk);
            onRemoved?.(entry);
          }
          break;
        case "block": {
          const sender = e.from?.[0]?.email;
          if (!sender || !(await confirm(t("mail.confirmBlock", { address: sender }), { action: t("mail.actions.block") }))) return;
          await api("POST", `/mail/mailboxes/${accountId}/blocked`, { address: sender });
          if (roles.junk) {
            await move(accountId, [e], roles.junk);
            onRemoved?.(entry);
          }
          break;
        }
        case "trash": {
          if (roles.trash) {
            await move(accountId, [e], roles.trash);
            onRemoved?.(entry);
          } else {
            if (!(await confirm(t("mail.confirmDeleteForever")))) return;
            await destroy(accountId, [e]);
            onRemoved?.(entry);
          }
          break;
        }
      }
      invalidateAccount(client, accountId);
    } catch {
      // ignore transient errors
    }
  };

  const isPending =
    (mailboxQueries.length > 0 && mailboxQueries.every((q) => q.isPending)) ||
    (emailQueries.length > 0 && emailQueries.every((q) => q.isPending) && entries.length === 0);
  const isError = emailQueries.length > 0 && emailQueries.every((q) => q.isError);

  if (isPending) return <SkeletonRows count={8} />;
  if (isError) return <p className="px-5 py-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (entries.length === 0) return <p className="px-5 py-12 text-center text-sm text-text2">{empty}</p>;

  const menuTargets: Mailbox[] = menu
    ? menu.entry.mailboxes
        .filter((m) => m.role !== "drafts" && m.role !== "sent")
        .sort((a, b) => {
          const ra = a.role && a.role in roleOrder ? roleOrder[a.role]! : 10;
          const rb = b.role && b.role in roleOrder ? roleOrder[b.role]! : 10;
          return ra - rb || a.sortOrder - b.sortOrder || a.name.localeCompare(b.name);
        })
    : [];

  return (
    <>
      <div
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
        role="list"
        aria-label={t("mail.allInboxes")}
        onScroll={() => menu && setMenu(null)}
      >
        {entries.map((entry) => {
          const e = entry.email;
          const active =
            (e.id === selectedThreadId || e.threadId === selectedThreadId) &&
            (!selectedAccountId || selectedAccountId === entry.accountId);
          return (
            <div key={`${entry.accountId}-${e.id}`} role="listitem" className="h-[84px]">
              <Row
                e={e}
                showTo={false}
                active={active}
                contextOpen={menu?.entry.accountId === entry.accountId && menu?.entry.email.id === e.id}
                accountBadge={accounts.length > 1 ? entry.accountName : undefined}
                date={date(e.receivedAt)}
                readOnly={entry.readOnly}
                canArchive={Boolean(entry.roles.archive && !e.mailboxIds[entry.roles.archive])}
                canTrash={Boolean(entry.roles.trash && !e.mailboxIds[entry.roles.trash])}
                onOpen={() => onOpen(entry)}
                onContextMenu={(ev) => {
                  ev.preventDefault();
                  setMenu({ entry, x: ev.clientX, y: ev.clientY });
                }}
                onQuick={(_, action) => runQuick(entry, action)}
              />
            </div>
          );
        })}
      </div>

      {menu && (
        <EmailContextMenu
          accountId={menu.entry.accountId}
          email={menu.entry.email}
          x={menu.x}
          y={menu.y}
          readOnly={menu.entry.readOnly}
          mailboxId={menu.entry.inboxId}
          roles={menu.entry.roles}
          moveTargets={menuTargets}
          onClose={() => setMenu(null)}
          onAction={(action) => {
            const target = menu.entry;
            setMenu(null);
            void runQuick(target, action);
          }}
          onMoveTo={(targetMailboxId) => {
            const target = menu.entry;
            setMenu(null);
            void moveEmail(target, targetMailboxId);
          }}
          onSearchSender={
            onSearchSender
              ? (sender) => {
                  const acctId = menu.entry.accountId;
                  setMenu(null);
                  onSearchSender(acctId, sender);
                }
              : undefined
          }
        />
      )}
    </>
  );
}
