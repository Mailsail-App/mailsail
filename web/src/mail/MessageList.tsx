import { useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Archive, Mail, MailOpen, Paperclip, Star, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { cx, SkeletonRows } from "../ui";
import { move, setKeyword } from "./actions";
import { invalidateAccount, rolesOf, useAccounts, useEmailList, useMailboxes } from "./hooks";
import { addressText, type Email } from "./jmap";

const tints: [string, string][] = [
  ["#dbeafe", "#1e3a8a"],
  ["#fef3c7", "#78350f"],
  ["#dcfce7", "#14532d"],
  ["#fce7f3", "#831843"],
  ["#e2e8f0", "#1e293b"],
];

export function avatar(name: string, email: string) {
  const label = (name || email).trim();
  const initials =
    label
      .split(/[\s@._-]+/)
      .filter(Boolean)
      .map((w) => [...w][0]!)
      .slice(0, 2)
      .join("")
      .toUpperCase() || "?";
  let h = 0;
  for (const ch of email) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  const [bg, fg] = tints[h % tints.length]!;
  return { initials, bg, fg };
}

export function Avatar({ name, email, size = 36 }: { name: string; email: string; size?: number }) {
  const a = avatar(name, email);
  return (
    <span className="flex shrink-0 items-center justify-center rounded-full text-[13px] font-semibold" style={{ width: size, height: size, background: a.bg, color: a.fg }} aria-hidden="true">
      {a.initials}
    </span>
  );
}

/** Short dates for the list: time today, day this year, full date before. */
export function useShortDate(timeZone: string) {
  const { i18n } = useTranslation();
  const lang = i18n.resolvedLanguage;
  const tz = timeZone || undefined;
  const time = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", timeZone: tz });
  const dayFmt = new Intl.DateTimeFormat(lang, { month: "short", day: "numeric", timeZone: tz });
  const full = new Intl.DateTimeFormat(lang, { year: "numeric", month: "short", day: "numeric", timeZone: tz });
  const key = new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit", timeZone: tz });
  return (iso: string) => {
    const d = new Date(iso);
    const now = new Date();
    if (key.format(d) === key.format(now)) return time.format(d);
    if (key.format(d).slice(0, 4) === key.format(now).slice(0, 4)) return dayFmt.format(d);
    return full.format(d);
  };
}

export interface ListProps {
  accountId: string;
  filter: unknown;
  collapse: boolean;
  /** Shows recipients instead of senders (Sent, Drafts). */
  showTo: boolean;
  selected: string | null;
  timeZone: string;
  onOpen: (e: Email) => void;
  /** Receives the ids of the loaded rows, in order, for keyboard navigation. */
  onIds: (ids: string[]) => void;
  /** Receives the loaded rows by email id. */
  onEmails: (emails: Map<string, Email>) => void;
  /** Receives the total count of messages matching the filter. */
  onTotal?: (total: number) => void;
  empty: string;
}

const ROW = 84;

export function MessageList({ accountId, filter, collapse, showTo, selected, timeZone, onOpen, onIds, onEmails, onTotal, empty }: ListProps) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const mailboxes = useMailboxes(accountId);
  const roles = rolesOf(mailboxes.data);
  const readOnly = accounts.find((a) => a.id === accountId)?.isReadOnly ?? true;
  const scroller = useRef<HTMLDivElement>(null);
  const [range, setRange] = useState({ start: 0, end: 30 });
  const list = useEmailList(accountId, filter, collapse, range);
  const date = useShortDate(timeZone);
  const virtual = useVirtualizer({ count: list.total, getScrollElement: () => scroller.current, estimateSize: () => ROW, overscan: 10 });
  const items = virtual.getVirtualItems();
  const start = items[0]?.index ?? 0;
  const end = items[items.length - 1]?.index ?? 30;

  useEffect(() => {
    setRange((r) => (r.start === start && r.end === end ? r : { start, end }));
  }, [start, end]);

  useEffect(() => {
    onTotal?.(list.total);
  }, [list.total, onTotal]);

  const ids = list.ids().join(",");
  useEffect(() => {
    const all = ids ? ids.split(",") : [];
    onIds(all);
    const map = new Map<string, Email>();
    all.forEach((_, i) => {
      const e = list.at(i);
      if (e) map.set(e.id, e);
    });
    onEmails(map);
    // list changes identity every render; ids says when its rows did.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ids, onIds, onEmails]);

  // Keep the selected message in view when moving with j/k.
  useEffect(() => {
    if (!selected) return;
    const i = list.ids().indexOf(selected);
    if (i >= 0) virtual.scrollToIndex(i, { align: "auto" });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected]);

  const runQuick = async (e: Email, action: "star" | "toggleRead" | "archive" | "trash") => {
    try {
      if (action === "star") await setKeyword(accountId, [e], "$flagged", !e.keywords.$flagged);
      else if (action === "toggleRead") await setKeyword(accountId, [e], "$seen", !e.keywords.$seen);
      else if (action === "archive" && roles.archive) await move(accountId, [e], roles.archive);
      else if (action === "trash" && roles.trash) await move(accountId, [e], roles.trash);
      invalidateAccount(client, accountId);
    } catch {
      // ignore transient errors; reader/list refresh handles recovery
    }
  };

  if (list.isPending) return <SkeletonRows count={8} />;
  if (list.isError) return <p className="px-5 py-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (list.total === 0) return <p className="px-5 py-12 text-center text-sm text-text2">{empty}</p>;

  return (
    <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto overscroll-contain" role="list" aria-label={t("mail.messages")}>
      <div style={{ height: virtual.getTotalSize(), position: "relative" }}>
        {items.map((row) => {
          const e = list.at(row.index);
          return (
            <div key={row.key} role="listitem" style={{ position: "absolute", top: 0, left: 0, width: "100%", height: row.size, transform: `translateY(${row.start}px)` }}>
              {e ? (
                <Row
                  e={e}
                  showTo={showTo}
                  active={e.id === selected || e.threadId === selected}
                  date={date(e.receivedAt)}
                  readOnly={readOnly}
                  canArchive={Boolean(roles.archive && !e.mailboxIds[roles.archive])}
                  canTrash={Boolean(roles.trash && !e.mailboxIds[roles.trash])}
                  onOpen={onOpen}
                  onQuick={runQuick}
                />
              ) : (
                <div className="h-full border-b border-line-subtle" />
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

function Row({
  e,
  showTo,
  active,
  date,
  readOnly,
  canArchive,
  canTrash,
  onOpen,
  onQuick,
}: {
  e: Email;
  showTo: boolean;
  active: boolean;
  date: string;
  readOnly: boolean;
  canArchive: boolean;
  canTrash: boolean;
  onOpen: (e: Email) => void;
  onQuick: (e: Email, action: "star" | "toggleRead" | "archive" | "trash") => Promise<void>;
}) {
  const { t } = useTranslation();
  const [hovered, setHovered] = useState(false);
  const unread = !e.keywords.$seen;
  const starred = !!e.keywords.$flagged;
  const who = showTo ? (e.to ?? []) : (e.from ?? []);
  const label = showTo ? (who.length ? t("mail.toList", { names: addressText(who) }) : t("mail.noRecipients")) : addressText(who) || t("mail.unknownSender");

  return (
    <div
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      className={cx(
        "group relative flex h-full w-full items-stretch border-b border-l-2 border-b-line-subtle transition-colors",
        active ? "border-l-sail bg-sail-tint" : "border-l-transparent bg-surface hover:bg-surface-subtle",
      )}
    >
      {!readOnly && (
        <div className="flex shrink-0 items-start pl-3 pt-3.5">
          <button
            type="button"
            aria-label={starred ? t("mail.actions.unstar") : t("mail.actions.star")}
            aria-pressed={starred}
            onClick={(ev) => {
              ev.stopPropagation();
              void onQuick(e, "star");
            }}
            className={cx(
              "flex size-6 items-center justify-center rounded-full transition-colors hover:bg-surface-muted",
              starred ? "text-amber-400" : "text-text2/35 opacity-60 hover:text-text2 group-hover:opacity-100",
            )}
          >
            <Star className={cx("size-3.5", starred && "fill-amber-400 text-amber-500")} aria-hidden="true" />
          </button>
        </div>
      )}
      <button
        type="button"
        onClick={() => onOpen(e)}
        aria-current={active ? "true" : undefined}
        className={cx("flex min-w-0 flex-1 flex-col justify-center gap-0.5 py-2.5 pr-4 text-left outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-sail", readOnly ? "pl-4" : "pl-2")}
      >
        <span className="flex items-baseline gap-2">
          <span className={cx("min-w-0 flex-1 truncate text-[13.5px]", unread ? "font-semibold text-ink" : "font-medium text-ink/85")}>{label}</span>
          {e.hasAttachment && <Paperclip className="size-3 shrink-0 text-text2" aria-hidden="true" />}
          <span className={cx("shrink-0 text-[11px] tabular-nums transition-opacity group-hover:opacity-0", unread ? "font-semibold text-ink" : "text-text2")}>{date}</span>
        </span>
        <span className="flex items-center gap-2">
          <span className={cx("min-w-0 flex-1 truncate text-[13px]", unread ? "font-semibold text-ink" : "text-ink/80")}>
            {e.keywords.$draft && <span className="mr-1.5 font-medium text-danger">{t("mail.draft")}</span>}
            {e.subject || t("mail.noSubject")}
          </span>
          {unread && <span className="size-2 shrink-0 rounded-full bg-sail" aria-hidden="true" />}
        </span>
        <span className="truncate text-xs leading-4 text-text2">{e.preview}</span>
        {unread && <span className="sr-only">{t("mail.unread")}</span>}
      </button>

      {!readOnly && hovered && (
        <div className="absolute right-2.5 top-2.5 flex items-center gap-0.5 rounded-full bg-surface/95 p-0.5 shadow-xs ring-1 ring-line/80">
          {canArchive && (
            <button
              type="button"
              title={t("mail.actions.archive")}
              aria-label={t("mail.actions.archive")}
              onClick={(ev) => {
                ev.stopPropagation();
                void onQuick(e, "archive");
              }}
              className="flex size-7 items-center justify-center rounded-full text-text2 transition-colors hover:bg-surface-muted hover:text-ink"
            >
              <Archive className="size-3.5" aria-hidden="true" />
            </button>
          )}
          {canTrash && (
            <button
              type="button"
              title={t("mail.actions.trash")}
              aria-label={t("mail.actions.trash")}
              onClick={(ev) => {
                ev.stopPropagation();
                void onQuick(e, "trash");
              }}
              className="flex size-7 items-center justify-center rounded-full text-text2 transition-colors hover:bg-red-50 hover:text-danger"
            >
              <Trash2 className="size-3.5" aria-hidden="true" />
            </button>
          )}
          <button
            type="button"
            title={unread ? t("mail.actions.markRead") : t("mail.actions.markUnread")}
            aria-label={unread ? t("mail.actions.markRead") : t("mail.actions.markUnread")}
            onClick={(ev) => {
              ev.stopPropagation();
              void onQuick(e, "toggleRead");
            }}
            className="flex size-7 items-center justify-center rounded-full text-text2 transition-colors hover:bg-surface-muted hover:text-ink"
          >
            {unread ? <MailOpen className="size-3.5" aria-hidden="true" /> : <Mail className="size-3.5" aria-hidden="true" />}
          </button>
        </div>
      )}
    </div>
  );
}
