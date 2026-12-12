import { useQueryClient } from "@tanstack/react-query";
import { AlarmClock, Archive, CalendarClock, FileText, Folder, Inbox, Layers, MoreHorizontal, Pencil, Plus, Send, ShieldAlert, Star, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, useNavigate } from "react-router";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useConfirm } from "../confirm";
import { useShell } from "../layout";
import { Alert, Button, cx, Modal, SelectField, TextField } from "../ui";
import { useCompose } from "./Compose";
import { invalidateAccount, useAccounts, useAllMailboxes, useMailboxes } from "./hooks";
import { call, checkSet, JmapError, type Mailbox } from "./jmap";
import { type Label, LabelDialog, LabelDot, labelSlug, useLabels } from "./labels";
import { folderSlug, mailPath } from "./paths";

export function folderName(t: (k: string) => string, m: Mailbox) {
  if (m.role) return t(`mail.roles.${m.role}`);
  // The folder the built-in Promotions rule makes.
  return m.name === "Promotions" && !m.parentId ? t("mail.promotions") : m.name;
}

function RoleIcon({ role, active }: { role: string | null; active?: boolean }) {
  const cls = cx("size-[17px] shrink-0", active ? "text-sail-deep" : "text-text2");
  switch (role) {
    case "inbox":
      return <Inbox className={cls} aria-hidden="true" />;
    case "drafts":
      return <FileText className={cls} aria-hidden="true" />;
    case "sent":
      return <Send className={cls} aria-hidden="true" />;
    case "archive":
      return <Archive className={cls} aria-hidden="true" />;
    case "junk":
      return <ShieldAlert className={cls} aria-hidden="true" />;
    case "trash":
      return <Trash2 className={cls} aria-hidden="true" />;
    case "scheduled":
      return <CalendarClock className={cls} aria-hidden="true" />;
    case "snoozed":
      return <AlarmClock className={cls} aria-hidden="true" />;
    default:
      return <Folder className={cls} aria-hidden="true" />;
  }
}

/** Folders as a tree: each folder followed by its children, with depth. */
function tree(list: Mailbox[]): { m: Mailbox; depth: number }[] {
  const out: { m: Mailbox; depth: number }[] = [];
  const walk = (parent: string | null, depth: number) => {
    for (const m of list.filter((x) => x.parentId === parent)) {
      out.push({ m, depth });
      walk(m.id, depth + 1);
    }
  };
  walk(null, 0);
  return out;
}

export function Sidebar({ accountId, folder }: { accountId: string; folder: string }) {
  const { t } = useTranslation();
  const compose = useCompose();
  const { accounts } = useAccounts();
  const mailboxes = useMailboxes(accountId);
  const allMailboxQueries = useAllMailboxes(accounts.map((a) => a.id));
  const allInboxesUnread = allMailboxQueries.reduce(
    (sum, q) => sum + (q.data?.find((m) => m.role === "inbox")?.unreadEmails ?? 0),
    0,
  );
  const account = accounts.find((a) => a.id === accountId);
  const defaultId = accounts[0]?.id;
  const [editing, setEditing] = useState<Mailbox | "new" | null>(null);
  const [editingLabel, setEditingLabel] = useState<Label | "new" | null>(null);
  const labels = useLabels(accountId);
  const navigate = useNavigate();
  const { navOpen } = useShell();

  const list = mailboxes.data ?? [];
  const standard = list.filter((m) => m.role);

  if (!navOpen) {
    const rail = (active: boolean) =>
      cx(
        "relative flex size-10 items-center justify-center rounded-full transition-colors",
        active ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-canvas-hover hover:text-ink",
      );
    return (
      <aside className="flex w-16 shrink-0 flex-col items-center gap-1 overflow-y-auto overscroll-contain pb-3 pt-1" aria-label={t("mail.folders")}>
        <Tooltip>
          <TooltipTrigger
            render={
              <button
                type="button"
                disabled={!account || account.isReadOnly}
                onClick={() => compose.open({ accountId })}
                aria-label={t("mail.compose.new")}
                className="mb-3 flex size-11 items-center justify-center rounded-2xl bg-sail-soft text-blue-950 shadow-xs transition-colors hover:bg-blue-200 disabled:opacity-50"
              />
            }
          >
            <Pencil className="size-[18px]" aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent side="right">{t("mail.compose.new")}</TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger
            render={
              <NavLink
                to={mailPath(accountId, defaultId, "all-inboxes")}
                aria-label={t("mail.allInboxes")}
                className={() => rail(folder === "all-inboxes")}
              />
            }
          >
            <Layers className={cx("size-[17px]", folder === "all-inboxes" ? "text-sail-deep" : "text-text2")} aria-hidden="true" />
            {allInboxesUnread > 0 && <span className="absolute right-2 top-2 size-2 rounded-full bg-sail ring-2 ring-rail" />}
          </TooltipTrigger>
          <TooltipContent side="right">{t("mail.allInboxes")}</TooltipContent>
        </Tooltip>
        {standard.map((m) => (
          <Tooltip key={m.id}>
            <TooltipTrigger
              render={
                <NavLink to={mailPath(accountId, defaultId, folderSlug(m))} aria-label={folderName(t, m)} className={() => rail(folder === m.id)} />
              }
            >
              <RoleIcon role={m.role} active={folder === m.id} />
              {m.role !== "sent" && m.role !== "trash" && m.role !== "drafts" && m.unreadEmails > 0 && (
                <span className="absolute right-2 top-2 size-2 rounded-full bg-sail ring-2 ring-rail" />
              )}
            </TooltipTrigger>
            <TooltipContent side="right">{folderName(t, m)}</TooltipContent>
          </Tooltip>
        ))}
        <Tooltip>
          <TooltipTrigger
            render={<NavLink to={mailPath(accountId, defaultId, "starred")} aria-label={t("mail.starred")} className={() => rail(folder === "starred")} />}
          >
            <Star className={cx("size-[17px]", folder === "starred" ? "fill-sail-deep text-sail-deep" : "text-text2")} aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent side="right">{t("mail.starred")}</TooltipContent>
        </Tooltip>
      </aside>
    );
  }

  const item = (active: boolean) =>
    cx(
      "flex h-8 items-center gap-3.5 rounded-r-full pl-6 pr-3 text-[13.5px] transition-colors",
      active ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink/85 hover:bg-canvas-hover",
    );

  const custom = tree(list.filter((m) => !m.role));

  return (
    <aside className="flex w-[240px] shrink-0 flex-col pb-3 pr-3 pt-1" aria-label={t("mail.folders")}>
      <div className="mb-3 pl-3">
        <button
          type="button"
          disabled={!account || account.isReadOnly}
          onClick={() => compose.open({ accountId })}
          className="flex h-12 w-fit items-center gap-3 rounded-2xl bg-sail-soft px-5 text-sm font-semibold text-blue-950 shadow-xs transition-all hover:bg-blue-200 hover:shadow-sm disabled:opacity-50"
        >
          <Pencil className="size-[17px]" aria-hidden="true" />
          {t("mail.compose.new")}
        </button>
      </div>
      <div className="sidebar-scroll-fade flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain py-2">
        <nav className="flex flex-col gap-0.5" aria-label={t("mail.folders")}>
          <NavLink to={mailPath(accountId, defaultId, "all-inboxes")} className={() => item(folder === "all-inboxes")}>
            <Layers className={cx("size-[17px] shrink-0", folder === "all-inboxes" ? "text-sail-deep" : "text-text2")} aria-hidden="true" />
            <span className="flex-1 truncate">{t("mail.allInboxes")}</span>
            {allInboxesUnread > 0 && (
              <span className={cx("text-xs tabular-nums", folder === "all-inboxes" ? "font-semibold text-sail-deep" : "font-medium text-text2")}>
                {allInboxesUnread}
              </span>
            )}
          </NavLink>
          {standard.map((m) => (
            <NavLink key={m.id} to={mailPath(accountId, defaultId, folderSlug(m))} className={() => item(folder === m.id)}>
              <RoleIcon role={m.role} active={folder === m.id} />
              <span className="flex-1 truncate">{folderName(t, m)}</span>
              <Count m={m} active={folder === m.id} />
            </NavLink>
          ))}
          <NavLink to={mailPath(accountId, defaultId, "starred")} className={() => item(folder === "starred")}>
            <Star className={cx("size-[17px] shrink-0", folder === "starred" ? "fill-sail-deep text-sail-deep" : "text-text2")} aria-hidden="true" />
            <span className="flex-1">{t("mail.starred")}</span>
          </NavLink>
        </nav>

        {(custom.length > 0 || !account?.isReadOnly) && (
          <div className="flex flex-col gap-0.5">
            <div className="mb-0.5 flex items-center justify-between pl-6 pr-2">
              <span className="text-[11px] font-semibold uppercase tracking-wider text-text2">{t("mail.folders")}</span>
              {!account?.isReadOnly && (
                <button
                  type="button"
                  onClick={() => setEditing("new")}
                  aria-label={t("mail.folder.new")}
                  title={t("mail.folder.new")}
                  className="flex size-6 items-center justify-center rounded-full text-text2 transition-colors hover:bg-canvas-hover hover:text-ink"
                >
                  <Plus className="size-3.5" aria-hidden="true" />
                </button>
              )}
            </div>
            {custom.map(({ m, depth }) => (
              <div key={m.id} className="group relative">
                <NavLink
                  to={mailPath(accountId, defaultId, folderSlug(m))}
                  className={() => item(folder === m.id)}
                  style={{ paddingLeft: 24 + depth * 14 }}
                >
                  <Folder className={cx("size-[17px] shrink-0", folder === m.id ? "text-sail-deep" : "text-text2")} aria-hidden="true" />
                  <span className="flex-1 truncate">{folderName(t, m)}</span>
                  <Count m={m} active={folder === m.id} />
                </NavLink>
                {!account?.isReadOnly && (
                  <button
                    type="button"
                    aria-label={t("mail.folder.edit", { name: folderName(t, m) })}
                    className="absolute right-1.5 top-1 hidden size-6 items-center justify-center rounded-full text-text2 hover:bg-surface hover:text-ink group-hover:flex focus:flex"
                    onClick={() => setEditing(m)}
                  >
                    <MoreHorizontal className="size-3.5" aria-hidden="true" />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}

        {((labels.data?.length ?? 0) > 0 || !account?.isReadOnly) && (
          <div className="flex flex-col gap-0.5">
            <div className="mb-0.5 flex items-center justify-between pl-6 pr-2">
              <span className="text-[11px] font-semibold uppercase tracking-wider text-text2">{t("mail.labels.title")}</span>
              {!account?.isReadOnly && (
                <button
                  type="button"
                  onClick={() => setEditingLabel("new")}
                  aria-label={t("mail.labels.new")}
                  title={t("mail.labels.new")}
                  className="flex size-6 items-center justify-center rounded-full text-text2 transition-colors hover:bg-canvas-hover hover:text-ink"
                >
                  <Plus className="size-3.5" aria-hidden="true" />
                </button>
              )}
            </div>
            {(labels.data ?? []).map((l) => {
              const active = folder === labelSlug(l);
              return (
                <div key={l.id} className="group relative">
                  <NavLink to={mailPath(accountId, defaultId, labelSlug(l))} className={() => item(active)}>
                    <span className="flex size-[17px] shrink-0 items-center justify-center">
                      <LabelDot color={l.color} />
                    </span>
                    <span className="flex-1 truncate">{l.name}</span>
                    {l.unread > 0 && (
                      <span className={cx("text-xs tabular-nums group-hover:invisible", active ? "font-semibold text-sail-deep" : "font-medium text-text2")}>
                        {l.unread > 999 ? "999+" : l.unread}
                      </span>
                    )}
                  </NavLink>
                  {!account?.isReadOnly && (
                    <button
                      type="button"
                      aria-label={t("mail.labels.edit", { name: l.name })}
                      className="absolute right-1.5 top-1 hidden size-6 items-center justify-center rounded-full text-text2 hover:bg-surface hover:text-ink group-hover:flex focus:flex"
                      onClick={() => setEditingLabel(l)}
                    >
                      <MoreHorizontal className="size-3.5" aria-hidden="true" />
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
      {editingLabel && (
        <LabelDialog
          accountId={accountId}
          label={editingLabel === "new" ? null : editingLabel}
          onClose={() => setEditingLabel(null)}
          onDeleted={() => {
            if (editingLabel !== "new" && folder === labelSlug(editingLabel)) navigate(mailPath(accountId, defaultId));
          }}
        />
      )}
      {editing && <FolderDialog accountId={accountId} folder={editing === "new" ? null : editing} folders={list} onClose={() => setEditing(null)} />}
    </aside>
  );
}

function Count({ m, active }: { m: Mailbox; active: boolean }) {
  // Drafts show how many there are; other folders how many are unread.
  const n = m.role === "drafts" || m.role === "scheduled" ? m.totalEmails : m.role === "sent" || m.role === "trash" ? 0 : m.unreadEmails;
  if (!n) return null;
  return (
    <span className={cx("text-xs tabular-nums", active ? "font-semibold text-sail-deep" : "font-medium text-text2")}>
      {n > 999 ? "999+" : n}
    </span>
  );
}

function FolderDialog({ accountId, folder, folders, onClose }: { accountId: string; folder: Mailbox | null; folders: Mailbox[]; onClose: () => void }) {
  const { t } = useTranslation();
  const confirm = useConfirm();
  const client = useQueryClient();
  const navigate = useNavigate();
  const { accounts } = useAccounts();
  const [name, setName] = useState(folder?.name ?? "");
  const [parent, setParent] = useState(folder?.parentId ?? "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const run = async (args: Record<string, unknown>, after?: () => void) => {
    setBusy(true);
    setError(null);
    try {
      checkSet(await call("Mailbox/set", { accountId, ...args }));
      invalidateAccount(client, accountId);
      after?.();
      onClose();
    } catch (e) {
      const type = e instanceof JmapError ? e.type : "";
      setError(t(`mail.folder.errors.${type}`, { defaultValue: t("mail.folder.errors.failed") }));
      setBusy(false);
    }
  };
  const save = () => {
    const props = { name: name.trim(), parentId: parent || null };
    void run(folder ? { update: { [folder.id]: props } } : { create: { f: props } });
  };
  const remove = async () => {
    if (!folder) return;
    if (!(await confirm(t("mail.folder.confirmDelete", { name: folder.name })))) return;
    void run({ destroy: [folder.id], onDestroyRemoveEmails: false }, () => navigate(mailPath(accountId, accounts[0]?.id)));
  };

  return (
    <Modal title={folder ? t("mail.folder.editTitle") : t("mail.folder.newTitle")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <TextField label={t("mail.folder.name")} value={name} onChange={(e) => setName(e.target.value)} required maxLength={255} autoFocus />
        <SelectField label={t("mail.folder.parent")} value={parent} onChange={(e) => setParent(e.target.value)}>
          <option value="">{t("mail.folder.noParent")}</option>
          {folders
            .filter((m) => !m.role && m.id !== folder?.id)
            .map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
        </SelectField>
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          {folder && (
            <Button variant="danger" onClick={remove} disabled={busy} className="mr-auto">
              {t("common.delete")}
            </Button>
          )}
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={busy}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
