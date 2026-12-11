import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useImperativeHandle, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../api";
import { cx } from "../ui";
import { destroy, inFolder, move, setKeyword } from "./actions";
import { formatSize, useCompose } from "./Compose";
import { replyDraft, type Draft } from "./compose-model";
import { invalidateAccount, rolesOf, useAccounts, useIdentities, useMailboxes, useThread } from "./hooks";
import { Icon, icons } from "./icons";
import { addressText, call, downloadUrl, renderUrl, type Email } from "./jmap";
import { hasCalendarPart, InvitationCard } from "./Invitation";
import { Avatar } from "./MessageList";

export type ReaderAction = "archive" | "trash" | "junk" | "block" | "star" | "unread" | "reply" | "replyAll" | "forward";

export interface ReaderHandle {
  run(action: ReaderAction): void;
}

interface Props {
  accountId: string;
  threadId: string;
  /** The folder being viewed, or null for search and Starred. */
  mailboxId: string | null;
  timeZone: string;
  onClose: () => void;
  /** Called after the thread left the folder (archived, deleted …). */
  onGone: () => void;
  handle: React.RefObject<ReaderHandle | null>;
}

export function Reader({ accountId, threadId, mailboxId, timeZone, onClose, onGone, handle }: Props) {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const compose = useCompose();
  const thread = useThread(accountId, threadId);
  const mailboxes = useMailboxes(accountId);
  const identities = useIdentities(accountId);
  const { accounts } = useAccounts();
  const readOnly = accounts.find((a) => a.id === accountId)?.isReadOnly ?? true;
  const roles = rolesOf(mailboxes.data);
  const [error, setError] = useState<string | null>(null);
  const emails = thread.data ?? [];
  const latest = emails[emails.length - 1];
  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short", timeZone: timeZone || undefined });

  // Opening a thread marks it read.
  const unreadIds = emails.filter((e) => !e.keywords.$seen).map((e) => e.id).join(",");
  useEffect(() => {
    if (!unreadIds || readOnly) return;
    const list = emails.filter((e) => unreadIds.includes(e.id));
    void setKeyword(accountId, list, "$seen", true).then(() => invalidateAccount(client, accountId));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [unreadIds, accountId, readOnly]);

  const mine = (identities.data ?? []).map((i) => i.email);
  const header = (e: Email) => t("mail.quoteHeader", { date: fmt.format(new Date(e.sentAt ?? e.receivedAt)), name: addressText(e.from) });

  const run = async (action: ReaderAction) => {
    if (!latest) return;
    const here = inFolder(emails, mailboxId);
    setError(null);
    try {
      switch (action) {
        case "reply":
        case "replyAll":
        case "forward": {
          // Reply to the latest message that is not a draft.
          const target = [...emails].reverse().find((e) => !e.keywords.$draft) ?? latest;
          const identity = identities.data?.find((i) => (target.to ?? []).concat(target.cc ?? []).some((a) => a.email.toLowerCase() === i.email.toLowerCase())) ?? identities.data?.[0];
          const full = await loadBody(accountId, target);
          compose.open(replyDraft(full, action, accountId, identity, mine, header));
          return;
        }
        case "star":
          if (emails.some((e) => e.keywords.$flagged)) await setKeyword(accountId, emails, "$flagged", false);
          else await setKeyword(accountId, [latest], "$flagged", true);
          break;
        case "unread":
          await setKeyword(accountId, [latest], "$seen", false);
          invalidateAccount(client, accountId);
          onClose();
          return;
        case "archive":
          if (roles.archive) await move(accountId, here, roles.archive);
          break;
        case "junk":
          if (roles.junk) await move(accountId, here, mailboxId === roles.junk ? roles.inbox! : roles.junk);
          break;
        case "block": {
          const sender = [...emails].reverse().find((e) => !e.keywords.$draft)?.from?.[0]?.email;
          if (!sender || !window.confirm(t("mail.confirmBlock", { address: sender }))) return;
          await api("POST", `/mail/mailboxes/${accountId}/blocked`, { address: sender });
          if (roles.junk && mailboxId !== roles.junk) await move(accountId, here, roles.junk);
          break;
        }
        case "trash":
          if (mailboxId && mailboxId === roles.trash) {
            if (!window.confirm(t("mail.confirmDeleteForever"))) return;
            await destroy(accountId, here);
          } else if (roles.trash) await move(accountId, here, roles.trash);
          break;
      }
      invalidateAccount(client, accountId);
      if (action === "archive" || action === "trash" || action === "junk" || (action === "block" && mailboxId !== roles.junk)) onGone();
    } catch {
      setError(t("mail.actionFailed"));
    }
  };

  useImperativeHandle(handle, () => ({ run: (a) => void run(a) }));

  if (thread.isPending) return <p className="p-8 text-sm text-text2">{t("common.loading")}</p>;
  if (thread.isError || !latest) return <p className="p-8 text-sm text-danger">{t("mail.loadFailed")}</p>;

  const starred = emails.some((e) => e.keywords.$flagged);
  const toolbarButton = "flex size-11 items-center justify-center rounded-field text-slate-700 hover:bg-sail-tint disabled:opacity-40";

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-1 border-b border-line px-6 py-2.5">
        <button type="button" aria-label={t("mail.actions.back")} title={t("mail.actions.back")} className={cx(toolbarButton, "lg:hidden")} onClick={onClose}>
          <Icon d={icons.back} />
        </button>
        {!readOnly && (
          <>
            {mailboxId !== roles.archive && (
              <button type="button" aria-label={t("mail.actions.archive")} title={`${t("mail.actions.archive")} (e)`} className={toolbarButton} onClick={() => void run("archive")}>
                <Icon d={icons.archive} />
              </button>
            )}
            <button type="button" aria-label={mailboxId === roles.trash ? t("mail.actions.deleteForever") : t("mail.actions.trash")} title={`${t("mail.actions.trash")} (#)`} className={toolbarButton} onClick={() => void run("trash")}>
              <Icon d={icons.trash} />
            </button>
            <button type="button" aria-label={mailboxId === roles.junk ? t("mail.actions.notJunk") : t("mail.actions.junk")} title={mailboxId === roles.junk ? t("mail.actions.notJunk") : t("mail.actions.junk")} className={toolbarButton} onClick={() => void run("junk")}>
              <Icon d={icons.junk} />
            </button>
            <button type="button" aria-label={t("mail.actions.block")} title={t("mail.actions.block")} className={toolbarButton} onClick={() => void run("block")}>
              <Icon d={icons.block} />
            </button>
            <button type="button" aria-pressed={starred} aria-label={starred ? t("mail.actions.unstar") : t("mail.actions.star")} title={`${t("mail.actions.star")} (s)`} className={toolbarButton} onClick={() => void run("star")}>
              <Icon d={icons.star} className={cx(starred && "fill-amber-400 text-amber-500")} />
            </button>
            <button type="button" aria-label={t("mail.actions.markUnread")} title={t("mail.actions.markUnread")} className={toolbarButton} onClick={() => void run("unread")}>
              <Icon d={icons.unread} />
            </button>
          </>
        )}
        <span className="ml-auto text-[13px] text-text2">{emails.length > 1 && t("mail.inConversation", { count: emails.length })}</span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <article className="flex max-w-[860px] flex-col gap-5 px-8 py-7">
          <h2 className="text-2xl font-bold leading-tight tracking-tight">{latest.subject || t("mail.noSubject")}</h2>
          {error && <p className="text-sm text-danger">{error}</p>}
          {emails.map((e, i) => (
            <Message
              key={e.id}
              accountId={accountId}
              email={e}
              expanded={i === emails.length - 1 || !e.keywords.$seen}
              date={fmt.format(new Date(e.receivedAt))}
              timeZone={timeZone}
              onEditDraft={readOnly ? undefined : () => void loadBody(accountId, e).then((full) => compose.open(draftFrom(full, accountId, identities.data?.[0]?.id ?? "")))}
            />
          ))}
          {!readOnly && (
            <div className="flex flex-wrap gap-2.5 pt-2">
              <button type="button" onClick={() => void run("reply")} className="flex h-11 items-center gap-2 rounded-button bg-sail px-[18px] font-semibold text-white hover:bg-sail-deep">
                <Icon d={icons.reply} />
                {t("mail.actions.reply")}
              </button>
              <button type="button" onClick={() => void run("replyAll")} className="flex h-11 items-center gap-2 rounded-button border border-slate-300 bg-white px-[18px] font-medium hover:bg-sail-tint">
                <Icon d={icons.replyAll} />
                {t("mail.actions.replyAll")}
              </button>
              <button type="button" onClick={() => void run("forward")} className="flex h-11 items-center gap-2 rounded-button border border-slate-300 bg-white px-[18px] font-medium hover:bg-sail-tint">
                <Icon d={icons.forward} />
                {t("mail.actions.forward")}
              </button>
            </div>
          )}
        </article>
      </div>
    </div>
  );
}

async function loadBody(accountId: string, e: Email): Promise<Email> {
  const res = await call<{ list: Email[] }>("Email/get", {
    accountId,
    ids: [e.id],
    properties: ["subject", "from", "to", "cc", "bcc", "replyTo", "messageId", "references", "inReplyTo", "textBody", "bodyValues", "attachments", "preview", "keywords", "mailboxIds", "receivedAt", "sentAt", "threadId"],
    fetchTextBodyValues: true,
  });
  return { ...e, ...res.list[0] };
}

function draftFrom(e: Email, accountId: string, identityId: string): Draft {
  const part = e.textBody?.[0]?.partId;
  const list = (l: Email["to"]) => (l ?? []).map((a) => (a.name ? `${a.name} <${a.email}>` : a.email)).join(", ");
  return {
    accountId,
    identityId,
    to: list(e.to),
    cc: list(e.cc),
    bcc: list(e.bcc),
    subject: e.subject ?? "",
    body: (part && e.bodyValues?.[part]?.value) || "",
    attachments: (e.attachments ?? []).filter((a) => a.blobId).map((a) => ({ blobId: a.blobId!, name: a.name ?? "attachment", type: a.type, size: a.size })),
    inReplyTo: e.inReplyTo,
    references: e.references,
    draftId: e.id,
  };
}

function Message({ accountId, email, expanded: initial, date, timeZone, onEditDraft }: { accountId: string; email: Email; expanded: boolean; date: string; timeZone: string; onEditDraft?: () => void }) {
  const invitation = hasCalendarPart(email.attachments);
  // The invitation's inline text/calendar part is shown as the card, not as a file.
  const files = (email.attachments ?? []).filter((a) => !(invitation && !a.name && (a.type ?? "").toLowerCase() === "text/calendar"));
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(initial);
  const [images, setImages] = useState(false);
  const from = email.from?.[0];
  const recipients = [...(email.to ?? []), ...(email.cc ?? [])];

  if (!expanded) {
    return (
      <button type="button" className="flex items-center gap-3 rounded-button border border-line px-4 py-3 text-left hover:bg-slate-50" onClick={() => setExpanded(true)}>
        <Avatar name={from?.name ?? ""} email={from?.email ?? "?"} size={32} />
        <span className="w-40 shrink-0 truncate font-semibold">{addressText(email.from)}</span>
        <span className="min-w-0 flex-1 truncate text-sm text-text2">{email.preview}</span>
        <span className="shrink-0 text-xs text-text2">{date}</span>
      </button>
    );
  }
  return (
    <section className="flex flex-col gap-4" aria-label={t("mail.messageFrom", { name: addressText(email.from) })}>
      <div className="flex flex-wrap items-center gap-3">
        <Avatar name={from?.name ?? ""} email={from?.email ?? "?"} size={40} />
        <div className="min-w-0 flex-1">
          <div className="font-semibold">
            {from?.name || from?.email}
            {from?.name && <span className="ml-1.5 text-[13px] font-normal text-text2">&lt;{from.email}&gt;</span>}
          </div>
          <div className="truncate text-[13px] text-text2">
            {recipients.length > 0 && t("mail.toList", { names: addressText(recipients) })}
            {email.bcc?.length ? ` · ${t("mail.bccList", { names: addressText(email.bcc) })}` : ""} · {date}
          </div>
        </div>
        {email.keywords.$draft && onEditDraft && (
          <button type="button" className="rounded-button border border-slate-300 px-3 py-1.5 text-sm font-medium hover:bg-sail-tint" onClick={onEditDraft}>
            {t("mail.editDraft")}
          </button>
        )}
      </div>
      {invitation && <InvitationCard emailId={email.id} timeZone={timeZone} />}
      <Body accountId={accountId} emailId={email.id} images={images} onShowImages={() => setImages(true)} />
      {files.length > 0 && (
        <ul className="flex flex-wrap gap-2.5">
          {files.map((a) => (
            <li key={a.partId ?? a.blobId} className="flex items-stretch overflow-hidden rounded-button border border-line bg-white">
              <a
                href={downloadUrl(accountId, a.blobId!, a.name ?? "attachment", a.type)}
                download={a.name ?? "attachment"}
                className="flex items-center gap-2.5 px-3.5 py-2.5 text-ink no-underline hover:bg-sail-tint"
              >
                <Icon d={icons.file} className="text-sail" />
                <span>
                  <span className="block max-w-60 truncate font-medium">{a.name || t("mail.attachment")}</span>
                  <span className="text-xs text-text2">{formatSize(a.size)}</span>
                </span>
              </a>
              {!email.keywords.$draft && <SaveToDrive emailId={email.id} blobId={a.blobId!} name={a.name || ""} />}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** The message body in a sandboxed frame: no scripts, and the server strips them too. */
function Body({ accountId, emailId, images, onShowImages }: { accountId: string; emailId: string; images: boolean; onShowImages: () => void }) {
  const { t } = useTranslation();
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(120);
  const [blocked, setBlocked] = useState(0);
  const measure = () => {
    const doc = frame.current?.contentDocument;
    if (!doc) return;
    setHeight(Math.max(60, doc.documentElement.scrollHeight));
    const meta = doc.querySelector('meta[name="mailsail-blocked-images"]');
    setBlocked(Number(meta?.getAttribute("content") ?? 0));
  };
  return (
    <>
      {blocked > 0 && !images && (
        <div className="flex flex-wrap items-center gap-3 rounded-button bg-sail-tint px-3.5 py-2.5 text-[13px] text-blue-900">
          <span className="flex-1">{t("mail.imagesBlocked")}</span>
          <button type="button" className="font-semibold text-sail-deep" onClick={onShowImages}>
            {t("mail.loadImages")}
          </button>
        </div>
      )}
      <iframe
        ref={frame}
        title={t("mail.body")}
        src={renderUrl(accountId, emailId, images)}
        sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
        referrerPolicy="no-referrer"
        className="w-full rounded-field border-0 bg-white"
        style={{ height }}
        onLoad={() => {
          measure();
          // Images and fonts can change the height after load.
          setTimeout(measure, 400);
        }}
      />
    </>
  );
}

/** Copies an attachment into the top of the user's drive. */
function SaveToDrive({ emailId, blobId, name }: { emailId: string; blobId: string; name: string }) {
  const { t } = useTranslation();
  const save = useMutation({ mutationFn: () => api("POST", "/drive/attachments", { email_id: emailId, blob_id: blobId, name: name || undefined }) });
  const label = save.isSuccess ? t("mail.savedToDrive") : save.isError ? errorText(t, save.error) : t("mail.saveToDrive");
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      disabled={save.isPending || save.isSuccess}
      onClick={() => save.mutate()}
      className={cx("border-l border-line px-2.5 text-xs font-semibold hover:bg-sail-tint disabled:cursor-default", save.isError ? "text-danger" : "text-sail-deep")}
    >
      {save.isSuccess ? "✓" : save.isError ? "!" : t("mail.toDrive")}
    </button>
  );
}
