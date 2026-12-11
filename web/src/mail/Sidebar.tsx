import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, useNavigate } from "react-router";

import { useConfirm } from "../confirm";
import { useShell } from "../layout";
import { Alert, Button, cx, Modal, TextField } from "../ui";
import { useCompose } from "./Compose";
import { invalidateAccount, useAccounts, useMailboxes } from "./hooks";
import { Icon, icons, roleIcon } from "./icons";
import { call, checkSet, JmapError, type Mailbox } from "./jmap";
import { folderSlug, mailPath } from "./paths";

export function folderName(t: (k: string) => string, m: Mailbox) {
  return m.role ? t(`mail.roles.${m.role}`) : m.name;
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
  const account = accounts.find((a) => a.id === accountId);
  const defaultId = accounts[0]?.id;
  const [editing, setEditing] = useState<Mailbox | "new" | null>(null);
  const { navOpen } = useShell();

  const list = mailboxes.data ?? [];
  const standard = list.filter((m) => m.role);

  if (!navOpen) {
    // Icons only: compose and the standard folders, with an unread dot.
    const rail = (active: boolean) =>
      cx("relative flex size-10 items-center justify-center rounded-xl transition-colors", active ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-white/70 hover:text-ink dark:hover:bg-white/10");
    return (
      <aside className="flex w-16 shrink-0 flex-col items-center gap-1 overflow-y-auto pb-3" aria-label={t("mail.folders")}>
        <button
          type="button"
          disabled={!account || account.isReadOnly}
          onClick={() => compose.open({ accountId })}
          title={t("mail.compose.new")}
          aria-label={t("mail.compose.new")}
          className="mb-3 flex size-11 items-center justify-center rounded-2xl bg-sail-soft text-blue-900 shadow-sm transition-colors hover:bg-blue-200 disabled:opacity-50"
        >
          <Icon d={icons.compose} />
        </button>
        {standard.map((m) => (
          <NavLink key={m.id} to={mailPath(accountId, defaultId, folderSlug(m))} title={folderName(t, m)} aria-label={folderName(t, m)} className={() => rail(folder === m.id)}>
            <Icon d={roleIcon(m.role)} />
            {m.role !== "sent" && m.role !== "trash" && m.role !== "drafts" && m.unreadEmails > 0 && <span className="absolute right-2 top-2 size-2 rounded-full bg-sail ring-2 ring-rail" />}
          </NavLink>
        ))}
        <NavLink to={mailPath(accountId, defaultId, "starred")} title={t("mail.starred")} aria-label={t("mail.starred")} className={() => rail(folder === "starred")}>
          <Icon d={icons.star} />
        </NavLink>
      </aside>
    );
  }

  const item = (active: boolean) =>
    cx(
      "flex h-9 items-center gap-2.5 rounded-field px-2.5 text-sm transition-colors",
      active ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink hover:bg-white/70",
    );

  const custom = tree(list.filter((m) => !m.role));

  return (
    <aside className="flex w-[232px] shrink-0 flex-col gap-4 overflow-y-auto px-3 pb-4" aria-label={t("mail.folders")}>
      <button
        type="button"
        disabled={!account || account.isReadOnly}
        onClick={() => compose.open({ accountId })}
        className="flex h-12 items-center gap-2.5 rounded-card bg-sail-soft px-[18px] font-semibold text-blue-900 transition-colors hover:bg-blue-200 disabled:opacity-50"
      >
        <Icon d={icons.compose} />
        {t("mail.compose.new")}
      </button>
      <nav className="flex flex-col gap-0.5" aria-label={t("mail.folders")}>
        {standard.map((m) => (
          <NavLink key={m.id} to={mailPath(accountId, defaultId, folderSlug(m))} className={() => item(folder === m.id)}>
            <Icon d={roleIcon(m.role)} />
            <span className="flex-1 truncate">{folderName(t, m)}</span>
            <Count m={m} active={folder === m.id} />
          </NavLink>
        ))}
        <NavLink to={mailPath(accountId, defaultId, "starred")} className={() => item(folder === "starred")}>
          <Icon d={icons.star} />
          <span className="flex-1">{t("mail.starred")}</span>
        </NavLink>
        {custom.map(({ m, depth }) => (
          <div key={m.id} className="group relative">
            <NavLink to={mailPath(accountId, defaultId, folderSlug(m))} className={() => item(folder === m.id)} style={{ paddingLeft: 10 + depth * 14 }}>
              <Icon d={icons.folder} />
              <span className="flex-1 truncate">{m.name}</span>
              <Count m={m} active={folder === m.id} />
            </NavLink>
            {!account?.isReadOnly && (
              <button
                type="button"
                aria-label={t("mail.folder.edit", { name: m.name })}
                className="absolute right-1 top-1.5 hidden h-6 rounded px-1.5 text-xs text-text2 hover:bg-white group-hover:block focus:block"
                onClick={() => setEditing(m)}
              >
                ···
              </button>
            )}
          </div>
        ))}
        {!account?.isReadOnly && (
          <button type="button" className={cx(item(false), "text-text2")} onClick={() => setEditing("new")}>
            <Icon d={icons.plus} />
            {t("mail.folder.new")}
          </button>
        )}
      </nav>
      {accounts.length > 1 && (
        <div className="flex flex-col gap-0.5">
          <div className="px-2.5 pb-1 text-xs font-semibold text-text2">{t("mail.mailboxes")}</div>
          {accounts.map((a, i) => (
            <NavLink key={a.id} to={mailPath(a.id, defaultId)} className={() => item(a.id === accountId)}>
              <span className={cx("size-2 shrink-0 rounded-full", i === 0 ? "bg-sail" : "bg-amber-600")} />
              <span className="min-w-0 flex-1 truncate">{a.name}</span>
              {!a.isPersonal && <span className="rounded-md bg-line px-1.5 py-px text-[11px] text-slate-700">{t("mail.shared")}</span>}
            </NavLink>
          ))}
        </div>
      )}
      {editing && <FolderDialog accountId={accountId} folder={editing === "new" ? null : editing} folders={list} onClose={() => setEditing(null)} />}
    </aside>
  );
}

function Count({ m, active }: { m: Mailbox; active: boolean }) {
  // Drafts show how many there are; other folders how many are unread.
  const n = m.role === "drafts" ? m.totalEmails : m.role === "sent" || m.role === "trash" ? 0 : m.unreadEmails;
  if (!n) return null;
  return <span className={cx("rounded-full px-2 py-px text-xs font-semibold text-blue-900", active ? "bg-white" : "bg-sail-soft")}>{n > 9999 ? "9999+" : n}</span>;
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
        <label className="flex flex-col gap-1.5 text-sm font-semibold">
          {t("mail.folder.parent")}
          <select value={parent} onChange={(e) => setParent(e.target.value)} className="h-[46px] rounded-field border border-slate-300 bg-white px-3 text-[15px] font-normal">
            <option value="">{t("mail.folder.noParent")}</option>
            {folders
              .filter((m) => !m.role && m.id !== folder?.id)
              .map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
          </select>
        </label>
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
