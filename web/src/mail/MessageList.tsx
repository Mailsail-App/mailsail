import { useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import {
  Archive,
  Ban,
  ChevronRight,
  Copy,
  FileEdit,
  FolderInput,
  Forward,
  Mail,
  MailOpen,
  Paperclip,
  Reply,
  ReplyAll,
  Search,
  ShieldAlert,
  Star,
  Tag,
  Trash2,
} from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";

import { api } from "../api";
import { useConfirm } from "../confirm";
import { cx, SkeletonRows } from "../ui";
import { destroy, move, setKeyword } from "./actions";
import { useCompose } from "./Compose";
import { replyDraft } from "./compose-model";
import { type Label, LabelChips, LabelPicker, useLabels } from "./labels";
import { invalidateAccount, rolesOf, useAccounts, useEmailList, useIdentities, useMailboxes } from "./hooks";
import { Icon, roleIcon } from "./icons";
import { addressText, type Email, type Mailbox } from "./jmap";
import { draftFrom, loadBody } from "./Reader";
import { folderName } from "./Sidebar";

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

export function Avatar({ name, email, src, size = 36 }: { name: string; email: string; src?: string | null; size?: number }) {
  const a = avatar(name, email);
  // A picture that fails to load falls back to the initials.
  const [failed, setFailed] = useState<string | null>(null);
  if (src && failed !== src) {
    return (
      <img
        src={src}
        alt=""
        aria-hidden="true"
        className="shrink-0 rounded-full bg-white object-cover"
        style={{ width: size, height: size }}
        onError={() => setFailed(src)}
      />
    );
  }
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
  /** The folder currently being viewed, or null for search and Starred. */
  mailboxId?: string | null;
  filter: unknown;
  collapse: boolean;
  /** Shows recipients instead of senders (Sent, Drafts). */
  showTo: boolean;
  selected: string | null;
  timeZone: string;
  onOpen: (e: Email) => void;
  onSearchSender?: (senderEmail: string) => void;
  onRemoved?: (e: Email) => void;
  /** Receives the ids of the loaded rows, in order, for keyboard navigation. */
  onIds: (ids: string[]) => void;
  /** Receives the loaded rows by email id. */
  onEmails: (emails: Map<string, Email>) => void;
  /** Receives the total count of messages matching the filter. */
  onTotal?: (total: number) => void;
  empty: string;
}

type ContextMenuState = {
  email: Email;
  x: number;
  y: number;
};

export type QuickAction = "star" | "toggleRead" | "archive" | "trash" | "junk" | "block" | "reply" | "replyAll" | "forward" | "editDraft";

const ROW = 84;
const roleOrder: Record<string, number> = { inbox: 0, archive: 1, junk: 2, trash: 3 };

export function MessageList({
  accountId,
  mailboxId = null,
  filter,
  collapse,
  showTo,
  selected,
  timeZone,
  onOpen,
  onSearchSender,
  onRemoved,
  onIds,
  onEmails,
  onTotal,
  empty,
}: ListProps) {
  const { t, i18n } = useTranslation();
  const confirm = useConfirm();
  const compose = useCompose();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const mailboxes = useMailboxes(accountId);
  const identities = useIdentities(accountId);
  const roles = rolesOf(mailboxes.data);
  const readOnly = accounts.find((a) => a.id === accountId)?.isReadOnly ?? true;
  const scroller = useRef<HTMLDivElement>(null);
  const [range, setRange] = useState({ start: 0, end: 30 });
  const [menu, setMenu] = useState<ContextMenuState | null>(null);
  const list = useEmailList(accountId, filter, collapse, range);
  const labels = useLabels(accountId);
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

  // Close the context menu when scrolling the message list.
  useEffect(() => {
    if (!menu) return;
    const el = scroller.current;
    if (!el) return;
    const onScroll = () => setMenu(null);
    el.addEventListener("scroll", onScroll, { passive: true });
    return () => el.removeEventListener("scroll", onScroll);
  }, [menu]);

  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short", timeZone: timeZone || undefined });
  const mine = (identities.data ?? []).map((i) => i.email);
  const quoteHeader = (e: Email) => t("mail.quoteHeader", { date: fmt.format(new Date(e.sentAt ?? e.receivedAt)), name: addressText(e.from) });

  const moveEmail = async (e: Email, targetMailboxId: string) => {
    try {
      await move(accountId, [e], targetMailboxId);
      invalidateAccount(client, accountId);
      if (mailboxId && targetMailboxId !== mailboxId) onRemoved?.(e);
    } catch {
      // ignore transient errors; reader/list refresh handles recovery
    }
  };

  const runQuick = async (e: Email, action: QuickAction) => {
    try {
      switch (action) {
        case "reply":
        case "replyAll":
        case "forward": {
          const identity =
            identities.data?.find((i) => (e.to ?? []).concat(e.cc ?? []).some((a) => a.email.toLowerCase() === i.email.toLowerCase())) ??
            identities.data?.[0];
          const full = await loadBody(accountId, e);
          compose.open(replyDraft(full, action, accountId, identity, mine, quoteHeader));
          return;
        }
        case "editDraft": {
          const full = await loadBody(accountId, e);
          compose.open(draftFrom(full, accountId, identities.data?.[0]?.id ?? ""));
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
            onRemoved?.(e);
          }
          break;
        case "junk": {
          const inJunk = Boolean(roles.junk && (mailboxId === roles.junk || e.mailboxIds[roles.junk]));
          const target = inJunk ? roles.inbox : roles.junk;
          if (target) {
            await move(accountId, [e], target);
            onRemoved?.(e);
          }
          break;
        }
        case "block": {
          const sender = e.from?.[0]?.email;
          if (!sender || !(await confirm(t("mail.confirmBlock", { address: sender }), { action: t("mail.actions.block") }))) return;
          await api("POST", `/mail/mailboxes/${accountId}/blocked`, { address: sender });
          if (roles.junk && !e.mailboxIds[roles.junk]) {
            await move(accountId, [e], roles.junk);
            onRemoved?.(e);
          }
          break;
        }
        case "trash": {
          const inTrash = Boolean(roles.trash && (mailboxId === roles.trash || e.mailboxIds[roles.trash]));
          if (inTrash) {
            if (!(await confirm(t("mail.confirmDeleteForever")))) return;
            await destroy(accountId, [e]);
            onRemoved?.(e);
          } else if (roles.trash) {
            await move(accountId, [e], roles.trash);
            onRemoved?.(e);
          }
          break;
        }
      }
      invalidateAccount(client, accountId);
    } catch {
      // ignore transient errors; reader/list refresh handles recovery
    }
  };

  // Folders available as "Move to" targets (exclude Drafts/Sent system folders).
  const moveTargets: Mailbox[] = (mailboxes.data ?? [])
    .filter((m) => m.role !== "drafts" && m.role !== "sent")
    .sort((a, b) => {
      const ra = a.role && a.role in roleOrder ? roleOrder[a.role]! : 10;
      const rb = b.role && b.role in roleOrder ? roleOrder[b.role]! : 10;
      return ra - rb || a.sortOrder - b.sortOrder || a.name.localeCompare(b.name);
    });

  if (list.isPending) return <SkeletonRows count={8} />;
  if (list.isError) return <p className="px-5 py-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (list.total === 0) return <p className="px-5 py-12 text-center text-sm text-text2">{empty}</p>;

  return (
    <>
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
                    labels={labels.data}
                    active={e.id === selected || e.threadId === selected}
                    contextOpen={menu?.email.id === e.id}
                    date={date(e.receivedAt)}
                    readOnly={readOnly}
                    canArchive={Boolean(roles.archive && !e.mailboxIds[roles.archive])}
                    canTrash={Boolean(roles.trash && !e.mailboxIds[roles.trash])}
                    onOpen={onOpen}
                    onContextMenu={(ev) => {
                      ev.preventDefault();
                      setMenu({ email: e, x: ev.clientX, y: ev.clientY });
                    }}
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

      {menu && (
        <EmailContextMenu
          accountId={accountId}
          email={menu.email}
          x={menu.x}
          y={menu.y}
          readOnly={readOnly}
          mailboxId={mailboxId}
          roles={roles}
          moveTargets={moveTargets}
          onClose={() => setMenu(null)}
          onAction={(action) => {
            const target = menu.email;
            setMenu(null);
            void runQuick(target, action);
          }}
          onMoveTo={(targetMailboxId) => {
            const target = menu.email;
            setMenu(null);
            void moveEmail(target, targetMailboxId);
          }}
          onSearchSender={
            onSearchSender
              ? (sender) => {
                  setMenu(null);
                  onSearchSender(sender);
                }
              : undefined
          }
        />
      )}
    </>
  );
}

export function EmailContextMenu({
  accountId,
  email,
  x,
  y,
  readOnly,
  mailboxId,
  roles,
  moveTargets,
  onClose,
  onAction,
  onMoveTo,
  onSearchSender,
}: {
  /** The account of the message; with it, the menu can label the conversation. */
  accountId?: string;
  email: Email;
  x: number;
  y: number;
  readOnly: boolean;
  mailboxId: string | null;
  roles: Record<string, string>;
  moveTargets: Mailbox[];
  onClose: () => void;
  onAction: (action: QuickAction) => void;
  onMoveTo: (targetMailboxId: string) => void;
  onSearchSender?: (senderEmail: string) => void;
}) {
  const { t } = useTranslation();
  const menuRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: x, top: y });
  const [moveOpen, setMoveOpen] = useState(false);
  const [labelOpen, setLabelOpen] = useState(false);
  const [flipSubmenuLeft, setFlipSubmenuLeft] = useState(false);

  // Keep the menu fully within the viewport.
  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const pad = 8;
    const left = Math.max(pad, Math.min(x, window.innerWidth - rect.width - pad));
    const top = Math.max(pad, Math.min(y, window.innerHeight - rect.height - pad));
    setPos({ left, top });
    setFlipSubmenuLeft(left + rect.width + 216 > window.innerWidth);
  }, [x, y]);

  useEffect(() => {
    const onPointerDown = (ev: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(ev.target as Node)) onClose();
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        onClose();
      }
    };
    const onResize = () => onClose();
    window.addEventListener("mousedown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("mousedown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("resize", onResize);
    };
  }, [onClose]);

  const unread = !email.keywords.$seen;
  const starred = !!email.keywords.$flagged;
  const isDraft = !!email.keywords.$draft;
  const inArchive = Boolean(roles.archive && (mailboxId === roles.archive || email.mailboxIds[roles.archive]));
  const inJunk = Boolean(roles.junk && (mailboxId === roles.junk || email.mailboxIds[roles.junk]));
  const inTrash = Boolean(roles.trash && (mailboxId === roles.trash || email.mailboxIds[roles.trash]));
  const senderEmail = email.from?.[0]?.email ?? "";
  const availableTargets = moveTargets.filter((m) => !email.mailboxIds[m.id]);

  const copyText = (text: string) => {
    void navigator.clipboard.writeText(text);
    onClose();
  };

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      aria-label={t("mail.messages")}
      style={{ left: pos.left, top: pos.top }}
      onContextMenu={(ev) => ev.preventDefault()}
      className="fixed z-50 min-w-[232px] rounded-2xl border border-line/80 bg-popover p-1.5 text-ink shadow-xl backdrop-blur-sm"
    >
      {readOnly && <p className="px-3 py-2 text-[13px] text-text2">{t("mail.errors.accountReadOnly")}</p>}
      {!readOnly && (
        <>
          {isDraft ? (
            <MenuItem icon={<FileEdit className="size-4" />} label={t("mail.editDraft")} onClick={() => onAction("editDraft")} />
          ) : (
            <>
              <MenuItem icon={<Reply className="size-4" />} label={t("mail.actions.reply")} shortcut="r" onClick={() => onAction("reply")} />
              <MenuItem icon={<ReplyAll className="size-4" />} label={t("mail.actions.replyAll")} shortcut="a" onClick={() => onAction("replyAll")} />
              <MenuItem icon={<Forward className="size-4" />} label={t("mail.actions.forward")} shortcut="f" onClick={() => onAction("forward")} />
            </>
          )}

          <MenuSeparator />

          <MenuItem
            icon={unread ? <MailOpen className="size-4" /> : <Mail className="size-4" />}
            label={unread ? t("mail.actions.markRead") : t("mail.actions.markUnread")}
            onClick={() => onAction("toggleRead")}
          />
          <MenuItem
            icon={<Star className={cx("size-4", starred && "fill-amber-400 text-amber-500")} />}
            label={starred ? t("mail.actions.unstar") : t("mail.actions.star")}
            shortcut="s"
            onClick={() => onAction("star")}
          />

          <MenuSeparator />

          {roles.archive && !inArchive && (
            <MenuItem icon={<Archive className="size-4" />} label={t("mail.actions.archive")} shortcut="e" onClick={() => onAction("archive")} />
          )}

          {availableTargets.length > 0 && (
            <div
              className="relative"
              onMouseEnter={() => setMoveOpen(true)}
              onMouseLeave={() => setMoveOpen(false)}
            >
              <button
                type="button"
                role="menuitem"
                aria-haspopup="menu"
                aria-expanded={moveOpen}
                onClick={() => setMoveOpen((v) => !v)}
                className={cx(
                  "flex w-full items-center gap-2.5 rounded-xl px-3 py-2 text-left text-[13px] text-ink transition-colors hover:bg-surface-muted",
                  moveOpen && "bg-surface-muted",
                )}
              >
                <span className="shrink-0 text-text2" aria-hidden="true">
                  <FolderInput className="size-4" />
                </span>
                <span className="min-w-0 flex-1 truncate">{t("mail.actions.moveTo")}</span>
                <ChevronRight className="size-3.5 shrink-0 text-text2" aria-hidden="true" />
              </button>

              {moveOpen && (
                <div
                  role="menu"
                  className={cx(
                    "absolute top-0 z-50 max-h-72 min-w-[200px] overflow-y-auto overscroll-contain rounded-2xl border border-line/80 bg-popover p-1.5 shadow-xl",
                    flipSubmenuLeft ? "right-full mr-1" : "left-full ml-1",
                  )}
                >
                  {availableTargets.map((m) => (
                    <MenuItem
                      key={m.id}
                      icon={<Icon d={roleIcon(m.role)} className="size-4" />}
                      label={folderName(t, m)}
                      onClick={() => onMoveTo(m.id)}
                    />
                  ))}
                </div>
              )}
            </div>
          )}

          {accountId && (
            <div className="relative" onMouseEnter={() => setLabelOpen(true)} onMouseLeave={() => setLabelOpen(false)}>
              <button
                type="button"
                role="menuitem"
                aria-haspopup="menu"
                aria-expanded={labelOpen}
                onClick={() => setLabelOpen(true)}
                className={cx(
                  "flex w-full items-center gap-2.5 rounded-xl px-3 py-2 text-left text-[13px] text-ink transition-colors hover:bg-surface-muted",
                  labelOpen && "bg-surface-muted",
                )}
              >
                <span className="shrink-0 text-text2" aria-hidden="true">
                  <Tag className="size-4" />
                </span>
                <span className="min-w-0 flex-1 truncate">{t("mail.labels.action")}</span>
                <ChevronRight className="size-3.5 shrink-0 text-text2" aria-hidden="true" />
              </button>
              {labelOpen && (
                <div
                  className={cx(
                    "absolute top-0 z-50 w-60 rounded-2xl border border-line/80 bg-popover p-1.5 shadow-xl",
                    flipSubmenuLeft ? "right-full mr-1" : "left-full ml-1",
                  )}
                >
                  <LabelPicker accountId={accountId} threadId={email.threadId} emails={[email]} />
                </div>
              )}
            </div>
          )}

          {roles.junk && (
            <MenuItem
              icon={<ShieldAlert className="size-4" />}
              label={inJunk ? t("mail.actions.notJunk") : t("mail.actions.junk")}
              shortcut="!"
              onClick={() => onAction("junk")}
            />
          )}

          {senderEmail && !isDraft && (
            <MenuItem icon={<Ban className="size-4" />} label={t("mail.actions.block")} onClick={() => onAction("block")} />
          )}
        </>
      )}

      {(senderEmail || email.subject) && (
        <>
          <MenuSeparator />
          {senderEmail && onSearchSender && (
            <MenuItem icon={<Search className="size-4" />} label={t("mail.actions.findFromSender")} onClick={() => onSearchSender(senderEmail)} />
          )}
          {senderEmail && (
            <MenuItem icon={<Copy className="size-4" />} label={t("mail.actions.copySender")} onClick={() => copyText(senderEmail)} />
          )}
          {email.subject && (
            <MenuItem icon={<Copy className="size-4" />} label={t("mail.actions.copySubject")} onClick={() => copyText(email.subject ?? "")} />
          )}
        </>
      )}

      {!readOnly && roles.trash && (
        <>
          <MenuSeparator />
          <MenuItem
            icon={<Trash2 className="size-4" />}
            label={inTrash ? t("mail.actions.deleteForever") : t("mail.actions.trash")}
            shortcut="#"
            danger
            onClick={() => onAction("trash")}
          />
        </>
      )}
    </div>,
    document.body,
  );
}

function MenuItem({
  icon,
  label,
  shortcut,
  danger = false,
  onClick,
}: {
  icon: ReactNode;
  label: string;
  shortcut?: string;
  danger?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      onClick={onClick}
      className={cx(
        "flex w-full items-center gap-2.5 rounded-xl px-3 py-2 text-left text-[13px] transition-colors",
        danger ? "text-danger hover:bg-red-50 dark:hover:bg-red-500/15" : "text-ink hover:bg-surface-muted",
      )}
    >
      <span className={cx("shrink-0", danger ? "text-danger" : "text-text2")} aria-hidden="true">
        {icon}
      </span>
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {shortcut && (
        <kbd className="shrink-0 font-mono text-[11px] text-text2/80" aria-hidden="true">
          {shortcut}
        </kbd>
      )}
    </button>
  );
}

function MenuSeparator() {
  return <div role="separator" className="my-1.5 h-px bg-line-subtle" />;
}

export function Row({
  e,
  showTo,
  labels,
  active,
  contextOpen,
  accountBadge,
  date,
  readOnly,
  canArchive,
  canTrash,
  onOpen,
  onContextMenu,
  onQuick,
}: {
  e: Email;
  showTo: boolean;
  /** The account's labels, to show the ones the message has. */
  labels?: Label[];
  active: boolean;
  contextOpen: boolean;
  accountBadge?: string;
  date: string;
  readOnly: boolean;
  canArchive: boolean;
  canTrash: boolean;
  onOpen: (e: Email) => void;
  onContextMenu: (ev: React.MouseEvent) => void;
  onQuick: (e: Email, action: QuickAction) => Promise<void>;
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
      onContextMenu={onContextMenu}
      className={cx(
        "group relative flex h-full w-full items-stretch border-b border-l-2 border-b-line-subtle transition-colors",
        active ? "border-l-sail bg-sail-tint" : "border-l-transparent bg-surface hover:bg-surface-subtle",
        contextOpen && "ring-1 ring-inset ring-sail/55",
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
          <LabelChips keywords={e.keywords} labels={labels} max={2} className="max-w-[45%]" />
          {unread && <span className="size-2 shrink-0 rounded-full bg-sail" aria-hidden="true" />}
        </span>
        <span className="flex items-center gap-1.5">
          <span className="min-w-0 flex-1 truncate text-xs leading-4 text-text2">{e.preview}</span>
          {accountBadge && (
            <span className="max-w-[140px] shrink-0 truncate rounded-full bg-surface-muted px-2 py-px text-[10px] font-medium text-text2">
              {accountBadge}
            </span>
          )}
        </span>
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
