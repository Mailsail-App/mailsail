import { useQueryClient } from "@tanstack/react-query";
import { CalendarClock, CaseSensitive, ChevronUp, FileText, Image as ImageIcon, LayoutTemplate, Maximize2, Minimize2, Minus, Paperclip, Send, Trash2, X } from "lucide-react";
import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Alert, Button, cx, IconButton, Select } from "../ui";
import { unwrapQuote } from "./compose-html";
import { emptyDraft, hasContent, repointFiles, swapSignature, toEmail, withoutFiles, type Draft } from "./compose-model";
import { defaultPreferences, invalidateAccount, rolesOf, useAccounts, useAllIdentities, useIdentities, useMailboxes, usePreferences } from "./hooks";
import { call, checkSet, JmapError, parseAddresses, request, result, upload, type Email, type Identity } from "./jmap";
import { TimePicker, useZone } from "./Later";
import { QuoteView } from "./QuoteView";
import type { RichEditorHandle } from "./RichEditor";
import { useTemplates } from "./templates";
import { sendPresets, utcDate } from "./when";

// The editor is large: it loads with the first message written.
const editorModule = () => import("./RichEditor");
const RichEditor = lazy(() => editorModule().then((m) => ({ default: m.RichEditor })));
const FormatBar = lazy(() => editorModule().then((m) => ({ default: m.FormatBar })));
const LinkButton = lazy(() => editorModule().then((m) => ({ default: m.LinkButton })));
const ImageBar = lazy(() => editorModule().then((m) => ({ default: m.ImageBar })));

const FORMAT_KEY = "mailsail-format-bar";

/** What every mail app can show in a message. */
const INLINE_TYPES = ["image/png", "image/jpeg", "image/gif"];

interface ComposeApi {
  /** Opens the compose window, with a draft or empty for an account. */
  open(draft: Draft | { accountId: string }): void;
}

const ComposeContext = createContext<ComposeApi>({ open: () => {} });

export function useCompose() {
  return useContext(ComposeContext);
}

interface Pending {
  accountId: string;
  submissionId: string;
  emailId: string;
  draft: Draft;
  until: number;
}

/** Holds the compose window and the "Sending… Undo" notice above everything. */
export function ComposeProvider({ children }: { children: ReactNode }) {
  const [draft, setDraft] = useState<Draft | { accountId: string } | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const open = useCallback((d: Draft | { accountId: string }) => setDraft(d), []);
  return (
    <ComposeContext.Provider value={{ open }}>
      {children}
      {draft && (
        <ComposeWindow
          key={"draftId" in draft ? (draft.draftId ?? "new") : draft.accountId}
          initial={draft}
          onClose={() => setDraft(null)}
          onSent={(p) => {
            setDraft(null);
            setPending(p);
          }}
          onScheduled={(msg) => {
            setDraft(null);
            setPending(null);
            setNotice(msg);
          }}
        />
      )}
      {pending && (
        <UndoToast
          pending={pending}
          onDone={() => setPending(null)}
          onUndone={(d) => {
            setPending(null);
            setDraft(d);
          }}
          onError={setNotice}
        />
      )}
      {notice && !pending && <Toast onClose={() => setNotice(null)}>{notice}</Toast>}
    </ComposeContext.Provider>
  );
}

function Toast({ children, onClose }: { children: ReactNode; onClose: () => void }) {
  const { t } = useTranslation();
  return (
    <div role="status" className="fixed bottom-6 left-6 z-50 flex items-center gap-4 rounded-xl bg-neutral-900 px-4 py-3 text-sm font-medium text-white shadow-xl">
      {children}
      <button type="button" className="rounded-md bg-white/15 px-2 py-0.5 text-xs font-semibold text-white hover:bg-white/25" onClick={onClose}>
        {t("common.close")}
      </button>
    </div>
  );
}

function UndoToast({ pending, onDone, onUndone, onError }: { pending: Pending; onDone: () => void; onUndone: (d: Draft) => void; onError: (msg: string) => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [left, setLeft] = useState(() => Math.max(0, Math.ceil((pending.until - Date.now()) / 1000)));
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const timer = setInterval(() => {
      const s = Math.ceil((pending.until - Date.now()) / 1000);
      setLeft(s);
      if (s <= -3) onDone();
    }, 250);
    return () => clearInterval(timer);
  }, [pending.until, onDone]);

  const undo = async () => {
    setBusy(true);
    try {
      const res = await call("EmailSubmission/set", { accountId: pending.accountId, update: { [pending.submissionId]: { undoStatus: "canceled" } } });
      checkSet(res);
      // Back to Drafts, where the compose window picks it up again.
      const mbs = await call<{ list: { id: string; role: string | null }[] }>("Mailbox/get", { accountId: pending.accountId, properties: ["role"] });
      const drafts = mbs.list.find((m) => m.role === "drafts")?.id;
      if (drafts) checkSet(await call("Email/set", { accountId: pending.accountId, update: { [pending.emailId]: { mailboxIds: { [drafts]: true }, "keywords/$draft": true } } }));
      invalidateAccount(client, pending.accountId);
      onUndone({ ...pending.draft, draftId: pending.emailId });
    } catch (e) {
      onError(e instanceof JmapError && e.type === "cannotUnsend" ? t("mail.undo.tooLate") : t("mail.undo.failed"));
      onDone();
    }
  };

  return (
    <div role="status" className="fixed bottom-6 left-6 z-50 flex items-center gap-4 rounded-xl bg-neutral-900 px-4 py-3 text-sm font-medium text-white shadow-xl">
      {left > 0 ? t("mail.undo.sending", { count: left }) : t("mail.undo.sent")}
      {left > 0 && (
        <button type="button" disabled={busy} className="rounded-md bg-white/15 px-2.5 py-0.5 text-xs font-semibold text-white hover:bg-white/25 disabled:opacity-60" onClick={() => void undo()}>
          {t("mail.undo.undo")}
        </button>
      )}
    </div>
  );
}

function ComposeWindow({
  initial,
  onClose,
  onSent,
  onScheduled,
}: {
  initial: Draft | { accountId: string };
  onClose: () => void;
  onSent: (p: Pending) => void;
  onScheduled: (notice: string) => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const writable = accounts.filter((a) => !a.isReadOnly);
  const allIdentities = useAllIdentities(writable.map((a) => a.id));
  const prefs = usePreferences().data ?? defaultPreferences;
  const [d, setD] = useState<Draft | null>("identityId" in initial ? initial : null);
  const accountId = d?.accountId ?? initial.accountId;
  const identities = useIdentities(accountId);
  const mailboxes = useMailboxes(accountId);
  const roles = rolesOf(mailboxes.data);
  const [showCc, setShowCc] = useState(!!(d?.cc || d?.bcc));
  const [minimized, setMinimized] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [savedAt, setSavedAt] = useState<Date | null>(null);
  const [busy, setBusy] = useState(false);
  const [uploading, setUploading] = useState(0);
  const dirty = useRef(false);
  const saving = useRef<Promise<void> | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const imageInput = useRef<HTMLInputElement>(null);
  const [editor, setEditor] = useState<RichEditorHandle | null>(null);
  const [format, setFormat] = useState(() => localStorage.getItem(FORMAT_KEY) !== "off");
  const [menuOpen, setMenuOpen] = useState(false);
  const { zone, format: formatTime } = useZone();
  const [laterOpen, setLaterOpen] = useState(false);
  const [templatesOpen, setTemplatesOpen] = useState(false);
  const templates = useTemplates(templatesOpen);

  // The draft as it is now, for what goes on after a save or an upload.
  const latest = useRef(d);
  const change = useCallback((next: (cur: Draft) => Draft) => {
    if (!latest.current) return;
    latest.current = next(latest.current);
    setD(latest.current);
  }, []);

  // A new message starts once the account's identities are known.
  const first = identities.data;
  useEffect(() => {
    if (latest.current || !first) return;
    latest.current = emptyDraft(accountId, first[0]);
    setD(latest.current);
  }, [accountId, first]);

  const identity: Identity | undefined = identities.data?.find((i) => i.id === d?.identityId) ?? identities.data?.[0];

  const update = (patch: Partial<Draft>) => {
    dirty.current = true;
    change((cur) => ({ ...cur, ...patch }));
  };

  const addresses = (draft: Draft) => {
    const to = parseAddresses(draft.to);
    const cc = parseAddresses(draft.cc);
    const bcc = parseAddresses(draft.bcc);
    return { to: to.list, cc: cc.list, bcc: bcc.list, invalid: [...to.invalid, ...cc.invalid, ...bcc.invalid] };
  };

  /** Saves the draft, replacing the previous copy. */
  const save = useCallback(
    async (draft: Draft) => {
      if (!identity || !roles.drafts) return;
      const a = addresses(draft);
      const res = await call<{ created?: Record<string, { id: string }> }>("Email/set", {
        accountId: draft.accountId,
        create: { d: toEmail(draft, identity, roles.drafts, a.to, a.cc, a.bcc) },
        destroy: draft.draftId ? [draft.draftId] : undefined,
      });
      checkSet(res);
      const id = res.created?.d?.id ?? null;
      let parts: Email["attachments"] = [];
      if (id && draft.attachments.length + draft.inline.length > 0) {
        const got = await call<{ list: Email[] }>("Email/get", { accountId: draft.accountId, ids: [id], properties: ["attachments"] }).catch(() => null);
        parts = got?.list[0]?.attachments ?? [];
      }
      // Changes made while it was being saved are still to be saved.
      dirty.current = latest.current !== draft;
      change((cur) => ({ ...cur, draftId: id, ...repointFiles(cur, parts) }));
      setSavedAt(new Date());
    },
    [identity, roles.drafts, change],
  );

  // Save a few seconds after the last change.
  useEffect(() => {
    if (!d || !dirty.current) return;
    const timer = setTimeout(() => {
      if (saving.current) return;
      saving.current = save(d)
        .catch(() => {})
        .finally(() => {
          saving.current = null;
        });
    }, 3000);
    return () => clearTimeout(timer);
  }, [d, save]);

  const close = async () => {
    if (d && dirty.current && hasContent(d)) {
      await saving.current;
      // The save just waited for may have given it a new id.
      await save(latest.current ?? d).catch(() => {});
      invalidateAccount(client, d.accountId);
    }
    onClose();
  };

  const discard = async () => {
    await saving.current;
    const id = latest.current?.draftId;
    if (d && id) {
      await call("Email/set", { accountId: d.accountId, destroy: [id] }).catch(() => {});
      invalidateAccount(client, d.accountId);
    }
    onClose();
  };

  /** Images go into the text when `inline`, the rest below it. */
  const attach = async (files: File[], inline = false) => {
    if (!d) return;
    setError(null);
    for (const file of files) {
      setUploading((n) => n + 1);
      try {
        const up = await upload(d.accountId, file);
        if (inline && editor && INLINE_TYPES.includes(file.type)) {
          const image = { cid: `${crypto.randomUUID()}@web.mailsail`, blobId: up.blobId, name: file.name || "image.png", type: file.type, size: up.size };
          change((cur) => ({ ...cur, inline: [...cur.inline, image] }));
          editor.insertImage(image, d.accountId);
          continue;
        }
        update({}); // mark dirty
        change((cur) => ({ ...cur, attachments: [...cur.attachments, { blobId: up.blobId, name: file.name, type: up.type, size: up.size }] }));
      } catch (e) {
        setError(e instanceof JmapError && e.type === "tooLarge" ? t("mail.compose.tooLarge", { name: file.name }) : t("mail.compose.uploadFailed", { name: file.name }));
      } finally {
        setUploading((n) => n - 1);
      }
    }
  };

  /** Sends now (after the undo delay), or at a time with "Send later". */
  const send = async (at?: Date) => {
    if (!d || !identity || !roles.drafts || !roles.sent || uploading > 0) return;
    if (at && !roles.scheduled) return;
    const a = addresses(d);
    if (a.invalid.length) return setError(t("mail.compose.invalidAddress", { address: a.invalid[0] }));
    if (a.to.length + a.cc.length + a.bcc.length === 0) return setError(t("mail.compose.noRecipients"));
    setBusy(true);
    setError(null);
    await saving.current;
    // As that save left it: its id, and where its files are now.
    const m = latest.current ?? d;
    try {
      const hold = prefs.undo_send_seconds;
      const rcptTo = [...a.to, ...a.cc, ...a.bcc].map((r) => ({ email: r.email }));
      // A scheduled message waits in Scheduled, dated when it goes out;
      // the server moves it to Sent then.
      const envelope = at
        ? { mailFrom: { email: identity.email, parameters: { HOLDUNTIL: utcDate(at) } }, rcptTo }
        : hold
          ? { mailFrom: { email: identity.email, parameters: { HOLDFOR: String(hold) } }, rcptTo }
          : undefined;
      const email = { ...toEmail(m, identity, roles.drafts, a.to, a.cc, a.bcc), ...(at ? { sentAt: utcDate(at), receivedAt: utcDate(at) } : {}) };
      const res = await request([
        ["Email/set", { accountId: m.accountId, create: { d: email }, destroy: m.draftId ? [m.draftId] : undefined }, "0"],
        [
          "EmailSubmission/set",
          {
            accountId: d.accountId,
            create: { s: { identityId: identity.id, emailId: "#d", envelope } },
            onSuccessUpdateEmail: { "#s": { [`mailboxIds/${roles.drafts}`]: null, [`mailboxIds/${at ? roles.scheduled : roles.sent}`]: true, "keywords/$draft": null } },
          },
          "1",
        ],
      ]);
      const set = checkSet(result(res[0]!)) as { created: Record<string, { id: string }> };
      const sub = checkSet(result(res[1]!)) as { created: Record<string, { id: string }> };
      const emailId = set.created.d!.id;
      invalidateAccount(client, d.accountId);
      if (at) return onScheduled(t("mail.later.scheduled", { time: formatTime(at) }));
      onSent({ accountId: d.accountId, submissionId: sub.created.s!.id, emailId, draft: { ...m, draftId: emailId }, until: Date.now() + hold * 1000 });
    } catch (e) {
      setError(e instanceof JmapError ? t(`mail.errors.${e.type}`, { defaultValue: t("mail.compose.sendFailed") }) : t("mail.compose.sendFailed"));
      setBusy(false);
    }
  };

  const toggleFormat = () => {
    localStorage.setItem(FORMAT_KEY, format ? "off" : "on");
    setFormat(!format);
  };

  const field = "min-w-0 flex-1 h-8 border-0 bg-transparent text-sm text-ink outline-none placeholder:text-text2/60";
  const row = "flex min-h-10 flex-wrap items-center gap-x-2 border-b border-line-subtle px-4 py-1";
  const label = "w-14 shrink-0 text-xs font-medium text-text2";

  const frameClass = minimized
    ? "fixed bottom-0 right-6 z-40 flex h-10 w-[min(280px,calc(100vw-2rem))] flex-col overflow-hidden rounded-t-xl border border-b-0 border-line bg-surface shadow-2xl"
    : expanded
      ? "fixed left-1/2 top-1/2 z-50 flex h-[84vh] w-[min(860px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-2xl"
      : "fixed bottom-0 right-4 z-40 flex h-[min(560px,calc(100vh-84px))] w-[min(640px,calc(100vw-2rem))] flex-col overflow-hidden rounded-t-xl border border-b-0 border-line bg-surface shadow-2xl sm:right-8";

  const headerBtn =
    "flex size-6 items-center justify-center rounded text-neutral-300 transition-colors hover:bg-neutral-700 hover:text-white dark:text-text2 dark:hover:bg-white/10 dark:hover:text-ink";

  return (
    <>
      {expanded && !minimized && <div className="fixed inset-0 z-40 bg-black/50 backdrop-blur-[1px]" aria-hidden="true" onClick={() => setExpanded(false)} />}
      <form
        aria-label={t("mail.compose.title")}
        className={frameClass}
        onSubmit={(e) => {
          e.preventDefault();
          void send();
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            void send();
          }
          if (e.key === "Escape") {
            // Escape in an open menu closes only the menu.
            if (laterOpen || templatesOpen || menuOpen) return;
            if (expanded) setExpanded(false);
            else void close();
          }
        }}
      >
        <div
          onClick={
            minimized
              ? (e) => {
                  if (!(e.target as HTMLElement).closest("button")) setMinimized(false);
                }
              : undefined
          }
          className={cx(
            "flex h-10 shrink-0 items-center gap-2 bg-neutral-800 px-4 text-sm font-medium text-white dark:bg-[#35363a] dark:text-ink",
            minimized && "cursor-pointer",
          )}
        >
          <h2 className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{d?.subject.trim() || t("mail.compose.title")}</h2>
          {savedAt && !minimized && <span className="hidden text-[11px] text-neutral-400 sm:inline dark:text-neutral-500">{t("mail.compose.saved", { time: savedAt.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) })}</span>}
          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              aria-label={minimized ? t("mail.compose.restore") : t("mail.compose.minimize")}
              title={minimized ? t("mail.compose.restore") : t("mail.compose.minimize")}
              onClick={() => setMinimized((v) => !v)}
              className={headerBtn}
            >
              {minimized ? <ChevronUp className="size-3.5" aria-hidden="true" /> : <Minus className="size-3.5" aria-hidden="true" />}
            </button>
            <button
              type="button"
              aria-label={expanded ? t("mail.compose.shrink") : t("mail.compose.expand")}
              title={expanded ? t("mail.compose.shrink") : t("mail.compose.expand")}
              onClick={() => {
                if (minimized) setMinimized(false);
                setExpanded((v) => !v);
              }}
              className={cx("hidden sm:flex", headerBtn)}
            >
              {expanded ? <Minimize2 className="size-3.5" aria-hidden="true" /> : <Maximize2 className="size-3.5" aria-hidden="true" />}
            </button>
            <button type="button" aria-label={t("common.close")} title={t("common.close")} onClick={() => void close()} className={headerBtn}>
              <X className="size-3.5" aria-hidden="true" />
            </button>
          </div>
        </div>
        <div className={cx("flex min-h-0 flex-1 flex-col", minimized && "hidden")}>
          {!d ? (
            <p className="p-6 text-sm text-text2">{t("common.loading")}</p>
          ) : (
            <>
              <div className={row}>
                <label htmlFor="compose-from" className={label}>
                  {t("mail.compose.from")}
                </label>
                <Select
                  id="compose-from"
                  className="h-8 flex-1 border-0 bg-transparent px-0 text-sm hover:border-transparent focus-visible:ring-0"
                  value={`${d.accountId}|${identity?.id ?? ""}`}
                  onChange={(e) => {
                    const [acct, ident] = e.target.value.split("|");
                    const next = allIdentities.find((x) => x.accountId === acct && x.identity.id === ident)?.identity;
                    const here = acct === d.accountId;
                    const kept = here ? d : { ...d, ...withoutFiles(d) };
                    const body = swapSignature(kept.body, identity, next);
                    update({ body, quote: kept.quote, inline: kept.inline, attachments: kept.attachments, accountId: acct!, identityId: ident!, draftId: here ? d.draftId : null });
                    if (body !== d.body) editor?.setHtml(body, kept.inline, acct!);
                  }}
                >
                  {allIdentities.map(({ accountId: acctId, identity: ident }) => (
                    <option key={`${acctId}|${ident.id}`} value={`${acctId}|${ident.id}`}>
                      {ident.name ? `${ident.name} <${ident.email}>` : ident.email}
                    </option>
                  ))}
                </Select>
              </div>
              <div className={row}>
                <label htmlFor="compose-to" className={label}>
                  {t("mail.compose.to")}
                </label>
                <input id="compose-to" className={field} value={d.to} onChange={(e) => update({ to: e.target.value })} placeholder="name@company.com" autoFocus={!d.to} />
                {!showCc && (
                  <button type="button" className="rounded px-1.5 py-0.5 text-xs text-text2 transition-colors hover:bg-surface-muted hover:text-ink" onClick={() => setShowCc(true)}>
                    {t("mail.compose.ccBcc")}
                  </button>
                )}
              </div>
              {showCc && (
                <>
                  <div className={row}>
                    <label htmlFor="compose-cc" className={label}>
                      {t("mail.compose.cc")}
                    </label>
                    <input id="compose-cc" className={field} value={d.cc} onChange={(e) => update({ cc: e.target.value })} />
                  </div>
                  <div className={row}>
                    <label htmlFor="compose-bcc" className={label}>
                      {t("mail.compose.bcc")}
                    </label>
                    <input id="compose-bcc" className={field} value={d.bcc} onChange={(e) => update({ bcc: e.target.value })} />
                  </div>
                </>
              )}
              <div className={row}>
                <label htmlFor="compose-subject" className={label}>
                  {t("mail.compose.subject")}
                </label>
                <input id="compose-subject" className={cx(field, "font-medium")} value={d.subject} onChange={(e) => update({ subject: e.target.value })} />
              </div>
              <div
                className="flex min-h-32 flex-1 cursor-text flex-col overflow-y-auto"
                onMouseDown={(e) => {
                  // A click below the text goes to its end.
                  if (e.target !== e.currentTarget) return;
                  e.preventDefault();
                  editor?.editor.commands.focus("end");
                }}
              >
                <Suspense fallback={<p className="px-4 py-3.5 text-sm text-text2">{t("common.loading")}</p>}>
                  <RichEditor
                    label={t("mail.compose.body")}
                    html={d.body}
                    accountId={d.accountId}
                    files={d.inline}
                    autoFocus={!!d.to}
                    className="min-h-28 px-4 py-3.5 text-sm leading-relaxed text-ink"
                    onChange={(body) => update({ body })}
                    onReady={setEditor}
                    onFiles={(files) => void attach(files, true)}
                  />
                </Suspense>
                {d.quote && (
                  <QuoteView
                    accountId={d.accountId}
                    emailId={d.quote.emailId ?? d.draftId}
                    own={!d.quote.emailId}
                    onRemove={() => update({ quote: null })}
                    onEdit={() => {
                      const body = d.body + unwrapQuote(d.quote!);
                      update({ body, quote: null });
                      editor?.setHtml(body, d.inline, d.accountId);
                    }}
                  />
                )}
              </div>
              {(d.attachments.length > 0 || uploading > 0) && (
                <ul className="flex flex-wrap gap-1.5 px-4 pb-3">
                  {d.attachments.map((a, i) => (
                    <li key={`${a.blobId}-${i}`} className="flex items-center gap-1.5 rounded-lg bg-surface-muted py-1 pl-2.5 pr-1 text-xs">
                      <FileText className="size-3.5 shrink-0 text-text2" aria-hidden="true" />
                      <span className="max-w-44 truncate font-medium text-ink">{a.name}</span>
                      <span className="text-text2">{formatSize(a.size)}</span>
                      <button
                        type="button"
                        aria-label={t("mail.compose.removeAttachment", { name: a.name })}
                        className="flex size-5 items-center justify-center rounded-full text-text2 hover:bg-surface hover:text-ink"
                        onClick={() => update({ attachments: d.attachments.filter((_, j) => j !== i) })}
                      >
                        <X className="size-3" aria-hidden="true" />
                      </button>
                    </li>
                  ))}
                  {uploading > 0 && <li className="self-center text-xs text-text2">{t("mail.compose.uploading")}</li>}
                </ul>
              )}
              {error && (
                <div className="px-4 pb-2.5">
                  <Alert>{error}</Alert>
                </div>
              )}
              {editor && (
                <Suspense fallback={null}>
                  <div className="flex flex-col gap-1.5 px-3 pb-2 empty:hidden">
                    <ImageBar
                      editor={editor.editor}
                      onAttach={(cid) => {
                        const file = d.inline.find((f) => f.cid === cid);
                        if (!file) return;
                        editor.editor.chain().focus().deleteSelection().run();
                        change((cur) => ({ ...cur, attachments: [...cur.attachments, { blobId: file.blobId, name: file.name, type: file.type, size: file.size }] }));
                      }}
                    />
                    {format && <FormatBar editor={editor.editor} onMenu={setMenuOpen} />}
                  </div>
                </Suspense>
              )}
              <div className="flex flex-wrap items-center gap-1.5 border-t border-line-subtle px-4 py-2.5">
                <Button type="submit" size="sm" busy={busy} disabled={uploading > 0} className="h-9 rounded-full px-5">
                  <Send className="size-3.5" aria-hidden="true" />
                  {t("mail.compose.send")}
                </Button>
                {roles.scheduled && (
                  <Popover open={laterOpen} onOpenChange={setLaterOpen}>
                    <PopoverTrigger render={<IconButton aria-label={t("mail.later.action")} title={t("mail.later.action")} disabled={busy || uploading > 0} />}>
                      <CalendarClock className="size-4" aria-hidden="true" />
                    </PopoverTrigger>
                    <PopoverContent align="start" side="top" className="w-80 rounded-xl border-line/80 p-2 shadow-lg">
                      <TimePicker
                        title={t("mail.later.title")}
                        presets={sendPresets(new Date(), zone)}
                        labels="mail.later.presets"
                        action={t("mail.later.schedule")}
                        onPick={(at) => {
                          setLaterOpen(false);
                          void send(at);
                        }}
                      />
                    </PopoverContent>
                  </Popover>
                )}
                <input ref={fileInput} type="file" multiple hidden onChange={(e) => {
                  void attach(Array.from(e.target.files ?? []));
                  e.target.value = "";
                }} />
                <input ref={imageInput} type="file" multiple hidden accept={INLINE_TYPES.join(",")} onChange={(e) => {
                  void attach(Array.from(e.target.files ?? []), true);
                  e.target.value = "";
                }} />
                <IconButton aria-label={t("mail.format.show")} title={t("mail.format.show")} aria-pressed={format} className={cx(format && "bg-surface-muted text-ink")} onClick={toggleFormat}>
                  <CaseSensitive className="size-5" aria-hidden="true" />
                </IconButton>
                <IconButton aria-label={t("mail.compose.attach")} title={t("mail.compose.attach")} onClick={() => fileInput.current?.click()}>
                  <Paperclip className="size-4" aria-hidden="true" />
                </IconButton>
                {editor && (
                  <Suspense fallback={null}>
                    <LinkButton editor={editor.editor} onMenu={setMenuOpen} className="flex size-8 shrink-0 items-center justify-center rounded-full text-text2 transition-colors hover:bg-ink/6 hover:text-ink dark:hover:bg-white/10" />
                  </Suspense>
                )}
                <IconButton aria-label={t("mail.format.insertImage")} title={t("mail.format.insertImage")} disabled={!editor} onClick={() => imageInput.current?.click()}>
                  <ImageIcon className="size-4" aria-hidden="true" />
                </IconButton>
                <Popover open={templatesOpen} onOpenChange={setTemplatesOpen}>
                  <PopoverTrigger render={<IconButton aria-label={t("mail.templates.insert")} title={t("mail.templates.insert")} />}>
                    <LayoutTemplate className="size-4" aria-hidden="true" />
                  </PopoverTrigger>
                  <PopoverContent align="start" side="top" className="max-h-80 w-72 overflow-y-auto rounded-xl border-line/80 p-2 shadow-lg">
                    <p className="px-2 pb-1 text-xs font-semibold text-text2">{t("mail.templates.insert")}</p>
                    {templates.isPending && <p className="px-2 py-1.5 text-sm text-text2">{t("common.loading")}</p>}
                    {templates.data?.length === 0 && <p className="px-2 py-1.5 text-sm text-text2">{t("mail.templates.none")}</p>}
                    {templates.data?.map((tpl) => (
                      <button
                        key={tpl.id}
                        type="button"
                        className="flex w-full flex-col rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-surface-muted"
                        onClick={() => {
                          setTemplatesOpen(false);
                          // Its subject when the message has none, and its body at the cursor.
                          if (!d.subject.trim() && tpl.subject) update({ subject: tpl.subject });
                          if (tpl.body) editor?.insertText(tpl.body);
                        }}
                      >
                        <span className="truncate text-sm font-medium text-ink">
                          {tpl.name}
                          {tpl.shared && <span className="ml-1.5 text-xs font-normal text-text2">{t("mail.templates.sharedTag")}</span>}
                        </span>
                        {(tpl.subject || tpl.body) && <span className="truncate text-xs text-text2">{tpl.subject || tpl.body}</span>}
                      </button>
                    ))}
                  </PopoverContent>
                </Popover>
                <span className="min-w-0 flex-1 basis-0 truncate text-right text-xs text-text2">
                  {prefs.undo_send_seconds > 0 && <span className="hidden sm:inline">{t("mail.compose.undoHint", { count: prefs.undo_send_seconds })}</span>}
                </span>
                <IconButton aria-label={t("mail.compose.discard")} title={t("mail.compose.discard")} className="hover:text-danger" onClick={() => void discard()}>
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </div>
            </>
          )}
        </div>
      </form>
    </>
  );
}

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
