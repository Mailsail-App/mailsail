import { useQueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { Alert, Button, cx } from "../ui";
import { emptyDraft, toEmail, type Draft } from "./compose-model";
import { defaultPreferences, invalidateAccount, rolesOf, useAccounts, useIdentities, useMailboxes, usePreferences } from "./hooks";
import { Icon, icons } from "./icons";
import { call, checkSet, JmapError, parseAddresses, request, result, upload, type Identity } from "./jmap";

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
    <div role="status" className="fixed bottom-6 left-24 z-50 flex items-center gap-4 rounded-button bg-ink px-4 py-3 text-sm text-white shadow-xl">
      {children}
      <button type="button" className="font-semibold text-blue-200 hover:text-white" onClick={onClose}>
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
    <div role="status" className="fixed bottom-6 left-24 z-50 flex items-center gap-4 rounded-button bg-ink px-4 py-3 text-sm text-white shadow-xl">
      {left > 0 ? t("mail.undo.sending", { count: left }) : t("mail.undo.sent")}
      {left > 0 && (
        <button type="button" disabled={busy} className="font-semibold text-blue-200 hover:text-white disabled:opacity-60" onClick={() => void undo()}>
          {t("mail.undo.undo")}
        </button>
      )}
    </div>
  );
}

function ComposeWindow({ initial, onClose, onSent }: { initial: Draft | { accountId: string }; onClose: () => void; onSent: (p: Pending) => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const writable = accounts.filter((a) => !a.isReadOnly);
  const prefs = usePreferences().data ?? defaultPreferences;
  const [d, setD] = useState<Draft | null>("identityId" in initial ? initial : null);
  const accountId = d?.accountId ?? initial.accountId;
  const identities = useIdentities(accountId);
  const mailboxes = useMailboxes(accountId);
  const roles = rolesOf(mailboxes.data);
  const [showCc, setShowCc] = useState(!!(d?.cc || d?.bcc));
  const [error, setError] = useState<string | null>(null);
  const [savedAt, setSavedAt] = useState<Date | null>(null);
  const [busy, setBusy] = useState(false);
  const [uploading, setUploading] = useState(0);
  const dirty = useRef(false);
  const saving = useRef<Promise<void> | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  // A new message starts once the account's identities are known.
  if (!d && identities.data) setD(emptyDraft(accountId, identities.data[0]));

  const identity: Identity | undefined = identities.data?.find((i) => i.id === d?.identityId) ?? identities.data?.[0];

  const update = (patch: Partial<Draft>) => {
    dirty.current = true;
    setD((cur) => (cur ? { ...cur, ...patch } : cur));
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
      setD((cur) => (cur ? { ...cur, draftId: id } : cur));
      dirty.current = false;
      setSavedAt(new Date());
    },
    [identity, roles.drafts],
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
    if (d && dirty.current && (d.body.trim() || d.subject.trim() || d.to.trim())) {
      await saving.current;
      await save(d).catch(() => {});
      invalidateAccount(client, d.accountId);
    }
    onClose();
  };

  const discard = async () => {
    await saving.current;
    if (d?.draftId) {
      await call("Email/set", { accountId: d.accountId, destroy: [d.draftId] }).catch(() => {});
      invalidateAccount(client, d.accountId);
    }
    onClose();
  };

  const attach = async (files: FileList | null) => {
    if (!d || !files) return;
    setError(null);
    for (const file of Array.from(files)) {
      setUploading((n) => n + 1);
      try {
        const up = await upload(d.accountId, file);
        update({}); // mark dirty
        setD((cur) => (cur ? { ...cur, attachments: [...cur.attachments, { blobId: up.blobId, name: file.name, type: up.type, size: up.size }] } : cur));
      } catch (e) {
        setError(e instanceof JmapError && e.type === "tooLarge" ? t("mail.compose.tooLarge", { name: file.name }) : t("mail.compose.uploadFailed", { name: file.name }));
      } finally {
        setUploading((n) => n - 1);
      }
    }
  };

  const send = async () => {
    if (!d || !identity || !roles.drafts || !roles.sent) return;
    const a = addresses(d);
    if (a.invalid.length) return setError(t("mail.compose.invalidAddress", { address: a.invalid[0] }));
    if (a.to.length + a.cc.length + a.bcc.length === 0) return setError(t("mail.compose.noRecipients"));
    setBusy(true);
    setError(null);
    await saving.current;
    try {
      const hold = prefs.undo_send_seconds;
      const envelope = hold
        ? { mailFrom: { email: identity.email, parameters: { HOLDFOR: String(hold) } }, rcptTo: [...a.to, ...a.cc, ...a.bcc].map((r) => ({ email: r.email })) }
        : undefined;
      const res = await request([
        ["Email/set", { accountId: d.accountId, create: { d: toEmail(d, identity, roles.drafts, a.to, a.cc, a.bcc) }, destroy: d.draftId ? [d.draftId] : undefined }, "0"],
        [
          "EmailSubmission/set",
          {
            accountId: d.accountId,
            create: { s: { identityId: identity.id, emailId: "#d", envelope } },
            onSuccessUpdateEmail: { "#s": { [`mailboxIds/${roles.drafts}`]: null, [`mailboxIds/${roles.sent}`]: true, "keywords/$draft": null } },
          },
          "1",
        ],
      ]);
      const set = checkSet(result(res[0]!)) as { created: Record<string, { id: string }> };
      const sub = checkSet(result(res[1]!)) as { created: Record<string, { id: string }> };
      const emailId = set.created.d!.id;
      invalidateAccount(client, d.accountId);
      onSent({ accountId: d.accountId, submissionId: sub.created.s!.id, emailId, draft: { ...d, draftId: emailId }, until: Date.now() + hold * 1000 });
    } catch (e) {
      setError(e instanceof JmapError ? t(`mail.errors.${e.type}`, { defaultValue: t("mail.compose.sendFailed") }) : t("mail.compose.sendFailed"));
      setBusy(false);
    }
  };

  const field = "min-w-0 flex-1 h-9 border-0 bg-transparent text-ink outline-none";
  const row = "flex min-h-12 flex-wrap items-center gap-x-3 border-b border-slate-100 px-5";
  const label = "w-16 text-text2";

  return (
    <div className="fixed inset-x-0 bottom-0 z-40 flex justify-end p-4 sm:left-auto sm:right-4 sm:bottom-0 sm:w-[640px]">
      <form
        aria-label={t("mail.compose.title")}
        className="flex max-h-[85vh] w-full flex-col overflow-hidden rounded-card border border-line bg-white shadow-[0_16px_40px_rgba(15,23,42,0.16)]"
        onSubmit={(e) => {
          e.preventDefault();
          void send();
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            void send();
          }
          if (e.key === "Escape") void close();
        }}
      >
        <div className="flex items-center gap-3 border-b border-line bg-[#eef3fb] py-2 pl-5 pr-3">
          <h2 className="flex-1 text-[15px] font-semibold">{d?.subject.trim() || t("mail.compose.title")}</h2>
          {savedAt && <span className="text-[13px] text-text2">{t("mail.compose.saved", { time: savedAt.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) })}</span>}
          <button type="button" aria-label={t("common.close")} className="flex size-11 items-center justify-center rounded-field text-slate-700 hover:bg-white/70" onClick={() => void close()}>
            <Icon d={icons.close} />
          </button>
        </div>
        {!d ? (
          <p className="p-6 text-sm text-text2">{t("common.loading")}</p>
        ) : (
          <>
            <div className={row}>
              <label htmlFor="compose-from" className={label}>
                {t("mail.compose.from")}
              </label>
              <select
                id="compose-from"
                className={field}
                value={`${d.accountId}|${identity?.id ?? ""}`}
                onChange={(e) => {
                  const [acct, ident] = e.target.value.split("|");
                  update({ accountId: acct!, identityId: ident!, draftId: acct === d.accountId ? d.draftId : null, attachments: acct === d.accountId ? d.attachments : [] });
                }}
              >
                {writable.map((a) => (
                  <IdentityOptions key={a.id} accountId={a.id} />
                ))}
              </select>
            </div>
            <div className={row}>
              <label htmlFor="compose-to" className={label}>
                {t("mail.compose.to")}
              </label>
              <input id="compose-to" className={field} value={d.to} onChange={(e) => update({ to: e.target.value })} placeholder="name@company.com" autoFocus={!d.to} />
              {!showCc && (
                <button type="button" className="px-1 py-2 text-text2 hover:text-ink" onClick={() => setShowCc(true)}>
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
              <input id="compose-subject" className={cx(field, "font-semibold")} value={d.subject} onChange={(e) => update({ subject: e.target.value })} />
            </div>
            <textarea
              aria-label={t("mail.compose.body")}
              rows={12}
              className="min-h-48 flex-1 resize-none border-0 p-5 text-[15px] leading-relaxed text-slate-800 outline-none"
              value={d.body}
              onChange={(e) => update({ body: e.target.value })}
              autoFocus={!!d.to}
              onFocus={(e) => {
                // Replies start above the quote.
                if (d.inReplyTo && !dirty.current) e.currentTarget.setSelectionRange(0, 0);
              }}
            />
            {(d.attachments.length > 0 || uploading > 0) && (
              <ul className="flex flex-wrap gap-2.5 px-5 pb-4">
                {d.attachments.map((a, i) => (
                  <li key={`${a.blobId}-${i}`} className="flex items-center gap-2.5 rounded-button border border-line py-2 pl-3 pr-1">
                    <Icon d={icons.file} className="text-sail" />
                    <span>
                      <span className="block max-w-56 truncate font-medium">{a.name}</span>
                      <span className="text-xs text-text2">{formatSize(a.size)}</span>
                    </span>
                    <button
                      type="button"
                      aria-label={t("mail.compose.removeAttachment", { name: a.name })}
                      className="flex size-8 items-center justify-center text-text2 hover:text-ink"
                      onClick={() => update({ attachments: d.attachments.filter((_, j) => j !== i) })}
                    >
                      <Icon d={icons.close} />
                    </button>
                  </li>
                ))}
                {uploading > 0 && <li className="self-center text-sm text-text2">{t("mail.compose.uploading")}</li>}
              </ul>
            )}
            {error && (
              <div className="px-5 pb-3">
                <Alert>{error}</Alert>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2 border-t border-line px-5 py-3.5">
              <Button type="submit" busy={busy} disabled={uploading > 0}>
                <Icon d={icons.send} />
                {t("mail.compose.send")}
              </Button>
              <input ref={fileInput} type="file" multiple hidden onChange={(e) => void attach(e.target.files).then(() => (e.target.value = ""))} />
              <button type="button" aria-label={t("mail.compose.attach")} title={t("mail.compose.attach")} className="flex size-11 items-center justify-center rounded-field text-slate-700 hover:bg-sail-tint" onClick={() => fileInput.current?.click()}>
                <Icon d={icons.attach} />
              </button>
              <span className="flex-1" />
              {prefs.undo_send_seconds > 0 && <span className="text-[13px] text-text2">{t("mail.compose.undoHint", { count: prefs.undo_send_seconds })}</span>}
              <button type="button" aria-label={t("mail.compose.discard")} title={t("mail.compose.discard")} className="flex size-11 items-center justify-center rounded-field text-slate-700 hover:bg-red-50 hover:text-danger" onClick={() => void discard()}>
                <Icon d={icons.trash} />
              </button>
            </div>
          </>
        )}
      </form>
    </div>
  );
}

function IdentityOptions({ accountId }: { accountId: string }) {
  const identities = useIdentities(accountId);
  return (
    <>
      {(identities.data ?? []).map((i) => (
        <option key={i.id} value={`${accountId}|${i.id}`}>
          {i.name ? `${i.name} <${i.email}>` : i.email}
        </option>
      ))}
    </>
  );
}

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
