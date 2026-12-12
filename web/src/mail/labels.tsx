import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Plus, Tag } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { api, errorText } from "../api";
import { useConfirm } from "../confirm";
import { Alert, Button, cx, IconButton, Modal, TextField } from "../ui";
import { invalidateAccount, jmapKey } from "./hooks";
import { call, checkSet, type Email } from "./jmap";

/** A mailbox's label: a name and colour for a keyword its messages carry. */
export interface Label {
  id: string;
  name: string;
  keyword: string;
  color: LabelColor;
  unread: number;
}

export const labelColors = ["gray", "red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"] as const;
export type LabelColor = (typeof labelColors)[number];

const dotClass: Record<LabelColor, string> = {
  gray: "bg-zinc-400",
  red: "bg-red-500",
  orange: "bg-orange-500",
  yellow: "bg-amber-400",
  green: "bg-emerald-500",
  teal: "bg-teal-500",
  blue: "bg-blue-500",
  purple: "bg-violet-500",
  pink: "bg-pink-500",
};

const chipClass: Record<LabelColor, string> = {
  gray: "bg-zinc-100 text-zinc-700 dark:bg-zinc-500/20 dark:text-zinc-300",
  red: "bg-red-100 text-red-800 dark:bg-red-500/20 dark:text-red-300",
  orange: "bg-orange-100 text-orange-800 dark:bg-orange-500/20 dark:text-orange-300",
  yellow: "bg-amber-100 text-amber-800 dark:bg-amber-400/20 dark:text-amber-200",
  green: "bg-emerald-100 text-emerald-800 dark:bg-emerald-500/20 dark:text-emerald-300",
  teal: "bg-teal-100 text-teal-800 dark:bg-teal-500/20 dark:text-teal-300",
  blue: "bg-blue-100 text-blue-800 dark:bg-blue-500/20 dark:text-blue-300",
  purple: "bg-violet-100 text-violet-800 dark:bg-violet-500/20 dark:text-violet-300",
  pink: "bg-pink-100 text-pink-800 dark:bg-pink-500/20 dark:text-pink-300",
};

/** The path part of a label's view: /mail/label-<id>. */
export const labelSlug = (l: Label) => `label-${l.id}`;

/** A mailbox's labels, refreshed with the rest of its mail. */
export function useLabels(accountId: string | undefined) {
  return useQuery({
    queryKey: [jmapKey, accountId, "labels"],
    queryFn: () => api<Label[]>("GET", `/mail/mailboxes/${accountId}/labels`),
    enabled: !!accountId,
    staleTime: 30_000,
  });
}

export function LabelDot({ color, className }: { color: LabelColor; className?: string }) {
  return <span className={cx("inline-block size-2.5 shrink-0 rounded-full", dotClass[color] ?? dotClass.gray, className)} aria-hidden="true" />;
}

/** The labels on a message, as small coloured chips. */
export function LabelChips({ keywords, labels, max = 3, className }: { keywords: Record<string, boolean>; labels: Label[] | undefined; max?: number; className?: string }) {
  const on = (labels ?? []).filter((l) => keywords[l.keyword]);
  if (on.length === 0) return null;
  return (
    <span className={cx("flex min-w-0 shrink items-center gap-1", className)}>
      {on.slice(0, max).map((l) => (
        <span key={l.id} className={cx("max-w-[120px] truncate rounded px-1.5 py-px text-[10.5px] font-medium leading-4", chipClass[l.color] ?? chipClass.gray)}>
          {l.name}
        </span>
      ))}
      {on.length > max && <span className="text-[10.5px] text-text2">+{on.length - max}</span>}
    </span>
  );
}

/** Puts a label on every message of a conversation, or takes it off. */
export async function labelThread(accountId: string, threadId: string, keyword: string, on: boolean) {
  const res = await call<{ list: { emailIds: string[] }[] }>("Thread/get", { accountId, ids: [threadId] });
  const ids = res.list[0]?.emailIds ?? [];
  const update: Record<string, unknown> = {};
  // A patch path is a JSON pointer: "~" and "/" in the keyword are escaped.
  const path = `keywords/${keyword.replaceAll("~", "~0").replaceAll("/", "~1")}`;
  for (const id of ids) update[id] = { [path]: on ? true : null };
  if (ids.length) checkSet(await call("Email/set", { accountId, update }));
}

/**
 * A list of the mailbox's labels to tick for a conversation, with a box
 * that finds a label or makes a new one.
 */
export function LabelPicker({ accountId, threadId, emails, onError }: { accountId: string; threadId: string; emails: Email[]; onError?: (msg: string) => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const labels = useLabels(accountId);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  // What was ticked here, until the refreshed messages arrive.
  const [ticked, setTicked] = useState<Record<string, boolean>>({});
  const has = (l: Label) => ticked[l.keyword] ?? emails.some((e) => e.keywords[l.keyword]);

  const toggle = async (l: Label, on: boolean) => {
    setTicked((x) => ({ ...x, [l.keyword]: on }));
    try {
      await labelThread(accountId, threadId, l.keyword, on);
      invalidateAccount(client, accountId);
    } catch {
      setTicked((x) => ({ ...x, [l.keyword]: !on }));
      onError?.(t("mail.actionFailed"));
    }
  };
  const create = async () => {
    setBusy(true);
    try {
      const l = await api<Label>("POST", `/mail/mailboxes/${accountId}/labels`, { name: text.trim() });
      setText("");
      await toggle(l, true);
    } catch (e) {
      onError?.(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };

  const q = text.trim().toLowerCase();
  const list = (labels.data ?? []).filter((l) => !q || l.name.toLowerCase().includes(q));
  const exact = (labels.data ?? []).some((l) => l.name.toLowerCase() === q);
  return (
    <div className="flex flex-col gap-1">
      <input
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && q && !exact && !busy) {
            e.preventDefault();
            void create();
          }
        }}
        placeholder={t("mail.labels.search")}
        aria-label={t("mail.labels.search")}
        maxLength={100}
        autoFocus
        className="mb-1 h-8 rounded-lg border border-line bg-surface px-2.5 text-[13px] text-ink outline-none placeholder:text-text2 focus:border-sail"
      />
      <div className="flex max-h-64 flex-col overflow-y-auto overscroll-contain" role="group" aria-label={t("mail.labels.title")}>
        {list.map((l) => {
          const on = has(l);
          return (
            <button
              key={l.id}
              type="button"
              role="menuitemcheckbox"
              aria-checked={on}
              onClick={() => void toggle(l, !on)}
              className="flex items-center gap-2.5 rounded-lg px-2 py-1.5 text-left text-[13px] text-ink hover:bg-surface-muted"
            >
              <span className={cx("flex size-4 shrink-0 items-center justify-center rounded border", on ? "border-sail bg-sail text-white" : "border-line")}>
                {on && <Check className="size-3" aria-hidden="true" />}
              </span>
              <LabelDot color={l.color} />
              <span className="min-w-0 flex-1 truncate">{l.name}</span>
            </button>
          );
        })}
        {list.length === 0 && !q && <p className="px-2 py-1.5 text-[13px] text-text2">{t("mail.labels.none")}</p>}
      </div>
      {q && !exact && (
        <button
          type="button"
          disabled={busy}
          onClick={() => void create()}
          className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-[13px] text-sail-deep hover:bg-surface-muted disabled:opacity-50"
        >
          <Plus className="size-4 shrink-0" aria-hidden="true" />
          <span className="min-w-0 flex-1 truncate">{t("mail.labels.create", { name: text.trim() })}</span>
        </button>
      )}
    </div>
  );
}

/** The reader's button for a conversation's labels. */
export function LabelButton({ accountId, threadId, emails, onError }: { accountId: string; threadId: string; emails: Email[]; onError: (msg: string) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<IconButton aria-label={t("mail.labels.action")} title={t("mail.labels.action")} />}>
        <Tag className="size-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="start" className="w-64 rounded-xl border-line/80 p-2 shadow-lg">
        {open && <LabelPicker accountId={accountId} threadId={threadId} emails={emails} onError={onError} />}
      </PopoverContent>
    </Popover>
  );
}

/** Makes a label, or renames, recolours or deletes one. */
export function LabelDialog({ accountId, label, onClose, onDeleted }: { accountId: string; label: Label | null; onClose: () => void; onDeleted?: () => void }) {
  const { t } = useTranslation();
  const confirm = useConfirm();
  const client = useQueryClient();
  const [name, setName] = useState(label?.name ?? "");
  const [color, setColor] = useState<LabelColor>(label?.color ?? "gray");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const base = `/mail/mailboxes/${accountId}/labels`;

  const run = async (fn: () => Promise<unknown>, after?: () => void) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      invalidateAccount(client, accountId);
      after?.();
      onClose();
    } catch (e) {
      setError(errorText(t, e));
      setBusy(false);
    }
  };
  const save = () => {
    const body = { name: name.trim(), color };
    void run(() => (label ? api("PUT", `${base}/${label.id}`, body) : api("POST", base, body)));
  };
  const remove = async () => {
    if (!label || !(await confirm(t("mail.labels.confirmDelete", { name: label.name })))) return;
    void run(() => api("DELETE", `${base}/${label.id}`), onDeleted);
  };

  return (
    <Modal title={label ? t("mail.labels.editTitle") : t("mail.labels.newTitle")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <TextField label={t("mail.labels.name")} value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} autoFocus />
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-sm font-medium text-ink">{t("mail.labels.color")}</legend>
          <div className="flex flex-wrap gap-2" role="radiogroup">
            {labelColors.map((c) => (
              <button
                key={c}
                type="button"
                role="radio"
                aria-checked={color === c}
                aria-label={t(`mail.labels.colors.${c}`)}
                title={t(`mail.labels.colors.${c}`)}
                onClick={() => setColor(c)}
                className={cx("flex size-8 items-center justify-center rounded-full ring-offset-2 ring-offset-surface", color === c && "ring-2 ring-sail")}
              >
                <span className={cx("flex size-6 items-center justify-center rounded-full", dotClass[c])}>
                  {color === c && <Check className="size-3.5 text-white" aria-hidden="true" />}
                </span>
              </button>
            ))}
          </div>
        </fieldset>
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          {label && (
            <Button variant="danger" onClick={() => void remove()} disabled={busy} className="mr-auto">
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
