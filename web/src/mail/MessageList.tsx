import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { cx } from "../ui";
import { useEmailList } from "./hooks";
import { Icon, icons } from "./icons";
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
  empty: string;
}

const ROW = 84;

export function MessageList({ accountId, filter, collapse, showTo, selected, timeZone, onOpen, onIds, onEmails, empty }: ListProps) {
  const { t } = useTranslation();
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

  if (list.isPending) return <p className="px-5 py-10 text-center text-sm text-text2">{t("common.loading")}</p>;
  if (list.isError) return <p className="px-5 py-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (list.total === 0) return <p className="px-5 py-10 text-center text-sm text-text2">{empty}</p>;

  return (
    <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto" role="list" aria-label={t("mail.messages")}>
      <div style={{ height: virtual.getTotalSize(), position: "relative" }}>
        {items.map((row) => {
          const e = list.at(row.index);
          return (
            <div key={row.key} role="listitem" style={{ position: "absolute", top: 0, left: 0, width: "100%", height: row.size, transform: `translateY(${row.start}px)` }}>
              {e ? <Row e={e} showTo={showTo} active={e.id === selected || e.threadId === selected} date={date(e.receivedAt)} onOpen={onOpen} /> : <div className="h-full border-t border-slate-100" />}
            </div>
          );
        })}
      </div>
    </div>
  );
}

function Row({ e, showTo, active, date, onOpen }: { e: Email; showTo: boolean; active: boolean; date: string; onOpen: (e: Email) => void }) {
  const { t } = useTranslation();
  const unread = !e.keywords.$seen;
  const who = showTo ? (e.to ?? []) : (e.from ?? []);
  const first = who[0];
  const label = showTo ? (who.length ? t("mail.toList", { names: addressText(who) }) : t("mail.noRecipients")) : addressText(who) || t("mail.unknownSender");
  return (
    <button
      type="button"
      onClick={() => onOpen(e)}
      aria-current={active ? "true" : undefined}
      className={cx(
        "flex h-full w-full gap-3 border-t border-l-[3px] border-t-slate-100 px-4 py-3 text-left transition-colors",
        active ? "border-l-sail bg-sail-tint" : "border-l-transparent bg-white hover:bg-slate-50",
      )}
    >
      <Avatar name={first?.name ?? ""} email={first?.email ?? "?"} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex items-baseline gap-2">
          <span className={cx("min-w-0 flex-1 truncate", unread && "font-semibold")}>{label}</span>
          {e.keywords.$flagged && <Icon d={icons.star} className="size-3.5 fill-amber-400 text-amber-500" />}
          {e.hasAttachment && <Icon d={icons.attach} className="size-3.5 text-text2" />}
          <span className="shrink-0 text-xs text-text2">{date}</span>
        </span>
        <span className={cx("truncate", unread && "font-semibold")}>
          {e.keywords.$draft && <span className="mr-1.5 text-danger">{t("mail.draft")}</span>}
          {e.subject || t("mail.noSubject")}
        </span>
        <span className="truncate text-[13px] text-text2">{e.preview}</span>
      </span>
      {unread && <span className="sr-only">{t("mail.unread")}</span>}
    </button>
  );
}
