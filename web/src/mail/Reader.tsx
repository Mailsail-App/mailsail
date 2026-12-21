import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Archive, ArrowLeft, Inbox, Ban, Check, ChevronDown, FileText, Forward, HardDriveDownload, ImageOff, Mail, Reply, ReplyAll, ShieldAlert, Sparkles, Star, Trash2 } from "lucide-react";
import { useEffect, useImperativeHandle, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useAssistant } from "../ai/Assistant";
import { api, errorText } from "../api";
import { useConfirm } from "../confirm";
import { Button, cx, IconButton, Skeleton } from "../ui";
import { destroy, inFolder, move, setKeyword } from "./actions";
import { formatSize, useCompose } from "./Compose";
import { replyDraft, type Draft } from "./compose-model";
import { invalidateAccount, rolesOf, useAccounts, useIdentities, useMailboxes, useThread } from "./hooks";
import { hasCalendarPart, InvitationCard } from "./Invitation";
import { LabelButton, LabelChips, useLabels } from "./labels";
import { addressText, call, downloadUrl, renderUrl, type Email } from "./jmap";
import { SnoozeButton, ThreadNotices } from "./Later";
import { Avatar } from "./MessageList";
import { folderName } from "./Sidebar";

export type ReaderAction = "inbox" | "archive" | "trash" | "junk" | "block" | "star" | "unread" | "reply" | "replyAll" | "forward";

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
  const confirm = useConfirm();
  const client = useQueryClient();
  const compose = useCompose();
  const assistant = useAssistant();
  const thread = useThread(accountId, threadId);
  const mailboxes = useMailboxes(accountId);
  const labels = useLabels(accountId);
  const identities = useIdentities(accountId);
  const { accounts } = useAccounts();
  const readOnly = accounts.find((a) => a.id === accountId)?.isReadOnly ?? true;
  const roles = rolesOf(mailboxes.data);
  const currentMailbox = mailboxes.data?.find((m) => m.id === mailboxId);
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
        case "inbox":
          if (roles.inbox) await move(accountId, here, roles.inbox);
          break;
        case "junk":
          if (roles.junk) await move(accountId, here, mailboxId === roles.junk ? roles.inbox! : roles.junk);
          break;
        case "block": {
          const sender = [...emails].reverse().find((e) => !e.keywords.$draft)?.from?.[0]?.email;
          if (!sender || !(await confirm(t("mail.confirmBlock", { address: sender }), { action: t("mail.actions.block") }))) return;
          await api("POST", `/mail/mailboxes/${accountId}/blocked`, { address: sender });
          if (roles.junk && mailboxId !== roles.junk) await move(accountId, here, roles.junk);
          break;
        }
        case "trash":
          if (mailboxId && mailboxId === roles.trash) {
            if (!(await confirm(t("mail.confirmDeleteForever")))) return;
            await destroy(accountId, here);
          } else if (roles.trash) await move(accountId, here, roles.trash);
          break;
      }
      invalidateAccount(client, accountId);
      if (action === "archive" || action === "inbox" || action === "trash" || action === "junk" || (action === "block" && mailboxId !== roles.junk)) onGone();
    } catch {
      setError(t("mail.actionFailed"));
    }
  };

  useImperativeHandle(handle, () => ({ run: (a) => void run(a) }));

  if (thread.isPending)
    return (
      <div className="flex flex-col gap-5 p-8">
        <Skeleton className="h-7 w-2/3" />
        <div className="flex items-center gap-3">
          <Skeleton className="size-10 rounded-full" />
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-3 w-56" />
          </div>
        </div>
        <div className="flex flex-col gap-2 pt-2">
          <Skeleton className="h-3.5 w-full" />
          <Skeleton className="h-3.5 w-5/6" />
          <Skeleton className="h-3.5 w-2/3" />
        </div>
      </div>
    );
  if (thread.isError || !latest) return <p className="p-8 text-sm text-danger">{t("mail.loadFailed")}</p>;

  const starred = emails.some((e) => e.keywords.$flagged);
  const threadKeywords: Record<string, boolean> = Object.assign({}, ...emails.map((e) => e.keywords));

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-ground">
      <div className="flex h-14 shrink-0 items-center gap-2 px-4">
        <Tooltip>
          <TooltipTrigger
            render={<IconButton aria-label={t("mail.actions.back")} className="rounded-full border border-line-subtle bg-surface shadow-2xs lg:hidden" onClick={onClose} />}
          >
            <ArrowLeft className="size-4" aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent>{t("mail.actions.back")}</TooltipContent>
        </Tooltip>
        {accounts.some((a) => a.id === accountId && a.isReadOnly) && (
          <span className="truncate text-xs text-text2">{t("mail.errors.accountReadOnly")}</span>
        )}
        {/* The actions in one rounded pill, as in the phone apps. */}
        <div className="flex min-w-0 items-center gap-0.5 overflow-x-auto rounded-full border border-line-subtle bg-surface px-1.5 py-1 shadow-2xs">
        {!readOnly && (
          <>
            {roles.inbox && mailboxId && (mailboxId === roles.archive || mailboxId === roles.trash) && (
              <Tooltip>
                <TooltipTrigger render={<IconButton aria-label={t("mail.actions.moveToInbox")} onClick={() => void run("inbox")} />}>
                  <Inbox className="size-4" aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent>{t("mail.actions.moveToInbox")}</TooltipContent>
              </Tooltip>
            )}
            {mailboxId !== roles.archive && (
              <Tooltip>
                <TooltipTrigger render={<IconButton aria-label={t("mail.actions.archive")} onClick={() => void run("archive")} />}>
                  <Archive className="size-4" aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent>{`${t("mail.actions.archive")} (e)`}</TooltipContent>
              </Tooltip>
            )}
            <Tooltip>
              <TooltipTrigger
                render={<IconButton aria-label={mailboxId === roles.junk ? t("mail.actions.notJunk") : t("mail.actions.junk")} onClick={() => void run("junk")} />}
              >
                <ShieldAlert className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{mailboxId === roles.junk ? t("mail.actions.notJunk") : t("mail.actions.junk")}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={
                  <IconButton
                    aria-label={mailboxId === roles.trash ? t("mail.actions.deleteForever") : t("mail.actions.trash")}
                    onClick={() => void run("trash")}
                    className="hover:text-danger"
                  />
                }
              >
                <Trash2 className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{`${mailboxId === roles.trash ? t("mail.actions.deleteForever") : t("mail.actions.trash")} (#)`}</TooltipContent>
            </Tooltip>
            <span className="mx-1.5 h-4 w-px bg-line" aria-hidden="true" />
            <Tooltip>
              <TooltipTrigger render={<IconButton aria-label={t("mail.actions.markUnread")} onClick={() => void run("unread")} />}>
                <Mail className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t("mail.actions.markUnread")}</TooltipContent>
            </Tooltip>
            <LabelButton accountId={accountId} threadId={threadId} emails={emails} onError={setError} />
            <Tooltip>
              <TooltipTrigger render={<IconButton aria-label={t("mail.actions.block")} onClick={() => void run("block")} />}>
                <Ban className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t("mail.actions.block")}</TooltipContent>
            </Tooltip>
            {roles.snoozed && mailboxId !== roles.snoozed && mailboxId !== roles.scheduled && <SnoozeButton accountId={accountId} emails={inFolder(emails, mailboxId)} onDone={onGone} onError={setError} />}
          </>
        )}
        {assistant.enabled && (
          <Tooltip>
            <TooltipTrigger render={<IconButton aria-label={t("ai.summarize")} onClick={() => assistant.ask(t("ai.summarizePrompt"), latest.id)} />}>
              <Sparkles className="size-4" aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent>{t("ai.summarize")}</TooltipContent>
          </Tooltip>
        )}
        </div>
        <span className="ml-auto text-xs text-text2">{emails.length > 1 && t("mail.inConversation", { count: emails.length })}</span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <article className="mx-auto flex min-h-full max-w-[880px] flex-col gap-4 px-3 pt-2 pb-4 sm:px-5">
          <div className="flex items-start gap-3 px-3">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2.5">
              <h2 className="min-w-0 text-xl leading-snug text-ink sm:text-2xl">{latest.subject || t("mail.noSubject")}</h2>
              {currentMailbox && (
                <span className="inline-flex items-center rounded-md bg-sail-tint px-2 py-0.5 text-xs font-medium text-sail-deep">{folderName(t, currentMailbox)}</span>
              )}
              <LabelChips keywords={threadKeywords} labels={labels.data} max={20} className="flex-wrap" />
            </div>
            {!readOnly && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <IconButton
                      aria-pressed={starred}
                      aria-label={starred ? t("mail.actions.unstar") : t("mail.actions.star")}
                      className="shrink-0 rounded-full"
                      onClick={() => void run("star")}
                    />
                  }
                >
                  <Star className={cx("size-5", starred && "fill-amber-400 text-amber-500")} aria-hidden="true" />
                </TooltipTrigger>
                <TooltipContent>{`${starred ? t("mail.actions.unstar") : t("mail.actions.star")} (s)`}</TooltipContent>
              </Tooltip>
            )}
          </div>
          {error && <p className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-danger">{error}</p>}
          <ThreadNotices accountId={accountId} emails={emails} roles={roles} readOnly={readOnly} onGone={onGone} onEdit={(e) => void loadBody(accountId, e).then((full) => compose.open(draftFrom(full, accountId, identities.data?.[0]?.id ?? "")))} />
          <div className="flex-1 divide-y divide-line-subtle rounded-[28px] border border-line-subtle bg-surface px-4 py-2 shadow-2xs sm:px-6">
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
          </div>
          {!readOnly && (
            // Floating at the bottom of the reader while the message scrolls.
            // On a phone Reply is a round icon, so the three fit on one line.
            <div className="sticky bottom-3 z-10 flex justify-center gap-2 pt-1">
              <Button onClick={() => void run("reply")} aria-label={t("mail.actions.reply")} className="h-11 w-11 shrink-0 rounded-full px-0 shadow-lg sm:w-auto sm:px-5">
                <Reply className="size-4" aria-hidden="true" />
                <span className="hidden sm:inline">{t("mail.actions.reply")}</span>
              </Button>
              <Button onClick={() => void run("replyAll")} className="h-11 rounded-full px-5 shadow-lg">
                <ReplyAll className="size-4" aria-hidden="true" />
                {t("mail.actions.replyAll")}
              </Button>
              <Button onClick={() => void run("forward")} className="h-11 rounded-full px-5 shadow-lg">
                <Forward className="size-4" aria-hidden="true" />
                {t("mail.actions.forward")}
              </Button>
            </div>
          )}
        </article>
      </div>
    </div>
  );
}

export async function loadBody(accountId: string, e: Email): Promise<Email> {
  const res = await call<{ list: Email[] }>("Email/get", {
    accountId,
    ids: [e.id],
    properties: ["subject", "from", "to", "cc", "bcc", "replyTo", "messageId", "references", "inReplyTo", "textBody", "bodyValues", "attachments", "preview", "keywords", "mailboxIds", "receivedAt", "sentAt", "threadId", "avatar"],
    fetchTextBodyValues: true,
  });
  return { ...e, ...res.list[0] };
}

export function draftFrom(e: Email, accountId: string, identityId: string): Draft {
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
      <button
        type="button"
        className="flex w-full items-center gap-3 rounded-xl px-2 py-3 text-left transition-colors hover:bg-surface-subtle"
        onClick={() => setExpanded(true)}
      >
        <Avatar name={from?.name ?? ""} email={from?.email ?? "?"} src={email.avatar} size={32} />
        <span className="w-36 shrink-0 truncate text-sm font-semibold text-ink">{addressText(email.from)}</span>
        <span className="min-w-0 flex-1 truncate text-[13px] text-text2">{email.preview}</span>
        <span className="shrink-0 text-xs tabular-nums text-text2">{date}</span>
      </button>
    );
  }
  return (
    <section className="flex flex-col gap-4 py-4 first:pt-0" aria-label={t("mail.messageFrom", { name: addressText(email.from) })}>
      <div className="flex flex-wrap items-start gap-3">
        <Avatar name={from?.name ?? ""} email={from?.email ?? "?"} src={email.avatar} size={38} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline gap-x-1.5">
            <span className="text-sm font-semibold text-ink">{from?.name || from?.email}</span>
            {from?.name && <span className="text-xs font-normal text-text2">&lt;{from.email}&gt;</span>}
          </div>
          <div className="mt-0.5 flex items-center gap-1 text-xs text-text2">
            <span className="truncate">
              {recipients.length > 0 && t("mail.toList", { names: addressText(recipients) })}
              {email.bcc?.length ? ` · ${t("mail.bccList", { names: addressText(email.bcc) })}` : ""}
            </span>
            <Popover>
              <PopoverTrigger
                render={
                  <button
                    type="button"
                    aria-label={t("mail.details")}
                    title={t("mail.details")}
                    className="inline-flex size-4 shrink-0 items-center justify-center rounded text-text2 transition-colors hover:bg-surface-muted hover:text-ink"
                  />
                }
              >
                <ChevronDown className="size-3" aria-hidden="true" />
              </PopoverTrigger>
              <PopoverContent align="start" className="w-[min(28rem,calc(100vw-2rem))] rounded-xl border-line/80 p-4 text-xs shadow-lg">
                <dl className="space-y-1.5">
                  <div className="grid grid-cols-[68px_minmax(0,1fr)] gap-2">
                    <dt className="text-right text-text2">{t("mail.compose.from")}:</dt>
                    <dd className="break-words text-ink">
                      {from?.name ? (
                        <>
                          <span className="font-medium">{from.name}</span> <span className="text-text2">&lt;{from.email}&gt;</span>
                        </>
                      ) : (
                        from?.email || "—"
                      )}
                    </dd>
                  </div>
                  {email.to && email.to.length > 0 && (
                    <div className="grid grid-cols-[68px_minmax(0,1fr)] gap-2">
                      <dt className="text-right text-text2">{t("mail.compose.to")}:</dt>
                      <dd className="break-words text-ink">{email.to.map((a) => (a.name ? `${a.name} <${a.email}>` : a.email)).join(", ")}</dd>
                    </div>
                  )}
                  {email.cc && email.cc.length > 0 && (
                    <div className="grid grid-cols-[68px_minmax(0,1fr)] gap-2">
                      <dt className="text-right text-text2">{t("mail.compose.cc")}:</dt>
                      <dd className="break-words text-ink">{email.cc.map((a) => (a.name ? `${a.name} <${a.email}>` : a.email)).join(", ")}</dd>
                    </div>
                  )}
                  <div className="grid grid-cols-[68px_minmax(0,1fr)] gap-2">
                    <dt className="text-right text-text2">{t("mail.detailsDate")}:</dt>
                    <dd className="text-ink">{date}</dd>
                  </div>
                  <div className="grid grid-cols-[68px_minmax(0,1fr)] gap-2">
                    <dt className="text-right text-text2">{t("mail.compose.subject")}:</dt>
                    <dd className="break-words text-ink">{email.subject || t("mail.noSubject")}</dd>
                  </div>
                </dl>
              </PopoverContent>
            </Popover>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <span className="text-xs tabular-nums text-text2">{date}</span>
          {email.keywords.$draft && onEditDraft && (
            <Button variant="secondary" size="sm" onClick={onEditDraft}>
              {t("mail.editDraft")}
            </Button>
          )}
        </div>
      </div>
      {invitation && <InvitationCard emailId={email.id} timeZone={timeZone} />}
      <Body accountId={accountId} emailId={email.id} images={images} onShowImages={() => setImages(true)} />
      {files.length > 0 && (
        <ul className="flex flex-wrap gap-2">
          {files.map((a) => (
            <li key={a.partId ?? a.blobId} className="flex items-stretch overflow-hidden rounded-xl border border-line bg-surface-subtle/60 transition-colors hover:bg-surface-muted/60">
              <a
                href={downloadUrl(accountId, a.blobId!, a.name ?? "attachment", a.type)}
                download={a.name ?? "attachment"}
                className="flex items-center gap-2.5 px-3 py-2 text-ink no-underline"
              >
                <FileText className="size-4 shrink-0 text-sail" aria-hidden="true" />
                <span>
                  <span className="block max-w-56 truncate text-[13px] font-medium">{a.name || t("mail.attachment")}</span>
                  <span className="text-[11px] text-text2">{formatSize(a.size)}</span>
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

const BG_PROP_RE = /\bbackground(?:-color)?\s*:\s*([^;}"']+)/gi;
const TRANSPARENT_BG_RE = /^(?:transparent|none|inherit|initial|unset|rgba\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,\s*0(?:\.0+)?\s*\))$/i;

function hasExplicitBackground(cssText: string): boolean {
  BG_PROP_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = BG_PROP_RE.exec(cssText))) {
    const val = (match[1] ?? "").trim().replace(/\s*!important$/i, "").trim();
    if (val && !TRANSPARENT_BG_RE.test(val)) return true;
  }
  return false;
}

/**
 * Returns true when an email body declares its own visual canvas (explicit
 * backgrounds, styled email `<style>` blocks, or layout tables) so dark mode
 * preserves it on a clean paper card instead of breaking its contrast.
 */
function hasRichHtmlStyling(doc: Document): boolean {
  const body = doc.body;
  if (!body) return false;
  if (body.children.length === 1 && body.firstElementChild?.classList.contains("ms-text")) return false;
  for (const styleEl of body.querySelectorAll("style")) {
    if (hasExplicitBackground(styleEl.textContent ?? "")) return true;
  }
  for (const el of body.querySelectorAll("[bgcolor]")) {
    const bg = (el.getAttribute("bgcolor") ?? "").trim();
    if (bg && !TRANSPARENT_BG_RE.test(bg)) return true;
  }
  for (const el of body.querySelectorAll("[style]")) {
    if (hasExplicitBackground(el.getAttribute("style") ?? "")) return true;
  }
  if (body.querySelector("table table, table[width]")) return true;
  return false;
}

function parseRgb(color: string): [number, number, number] | null {
  const m = color.match(/rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/);
  if (!m) return null;
  return [Number(m[1]), Number(m[2]), Number(m[3])];
}

function syncInlineTextColors(doc: Document, adaptDark: boolean) {
  const body = doc.body;
  const view = doc.defaultView;
  if (!body || !view) return;
  const nodes = body.querySelectorAll<HTMLElement>("[style*='color'], font[color]");
  for (const el of nodes) {
    if (adaptDark) {
      if (el.dataset.msOrigColor === undefined) {
        el.dataset.msOrigColor = el.style.color || "";
      }
      const rgb = parseRgb(view.getComputedStyle(el).color);
      if (!rgb) continue;
      const [r, g, b] = rgb;
      const lum = (0.299 * r + 0.587 * g + 0.114 * b) / 255;
      const chroma = Math.max(r, g, b) - Math.min(r, g, b);
      // Lighten dark neutral text (black/charcoal/dark gray) so Gmail/Outlook
      // replies remain crisp on the dark reading surface while keeping accents.
      if (chroma <= 45 && lum < 0.48) {
        el.style.color = lum < 0.25 ? "#e8eaed" : "#b0b5bc";
      }
    } else if (el.dataset.msOrigColor !== undefined) {
      el.style.color = el.dataset.msOrigColor;
      delete el.dataset.msOrigColor;
    }
  }
}

function useDocumentDarkMode() {
  const [dark, setDark] = useState(() => typeof document !== "undefined" && document.documentElement.classList.contains("dark"));
  useEffect(() => {
    const root = document.documentElement;
    const sync = () => setDark(root.classList.contains("dark"));
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ["class"] });
    return () => obs.disconnect();
  }, []);
  return dark;
}

/** The message body in a sandboxed frame: no scripts, and the server strips them too. */
function Body({ accountId, emailId, images, onShowImages }: { accountId: string; emailId: string; images: boolean; onShowImages: () => void }) {
  const { t } = useTranslation();
  const dark = useDocumentDarkMode();
  const darkRef = useRef(dark);
  useEffect(() => {
    darkRef.current = dark;
  }, [dark]);
  const frame = useRef<HTMLIFrameElement>(null);
  const observer = useRef<ResizeObserver | null>(null);
  const [height, setHeight] = useState(24);
  const [ready, setReady] = useState(false);
  const [richHtml, setRichHtml] = useState(false);
  const [blocked, setBlocked] = useState(0);

  // Another message starts unmeasured (reset while rendering, not in an effect).
  const [shownId, setShownId] = useState(emailId);
  if (shownId !== emailId) {
    setShownId(emailId);
    setReady(false);
    setRichHtml(false);
    setHeight(24);
  }

  useEffect(() => () => observer.current?.disconnect(), []);

  const applyThemeAndMeasure = (isDark: boolean) => {
    const doc = frame.current?.contentDocument;
    if (!doc || !doc.body) return;

    const isRich = hasRichHtmlStyling(doc);
    setRichHtml(isRich);
    const adaptDark = isDark && !isRich;
    const surfaceBg =
      getComputedStyle(document.documentElement).getPropertyValue("--color-surface").trim() ||
      (isDark ? "#292a2d" : "#ffffff");

    let styleEl = doc.getElementById("mailsail-theme") as HTMLStyleElement | null;
    if (!styleEl) {
      styleEl = doc.createElement("style");
      styleEl.id = "mailsail-theme";
      doc.head.appendChild(styleEl);
    }

    if (adaptDark) {
      styleEl.textContent = `
        html { color-scheme: dark !important; background: ${surfaceBg} !important; height: auto !important; overflow-y: hidden !important; }
        body { display: block !important; overflow-y: hidden !important; overflow-x: auto; height: auto !important; min-height: 0 !important; margin: 0 !important; padding: 2px 0 !important; background: ${surfaceBg} !important; color: #e8eaed !important; }
        a { color: #8ab4f8 !important; }
        blockquote { border-left-color: #3c4043 !important; color: #9aa0a6 !important; }
        hr { border-color: #3c4043 !important; }
      `;
    } else if (isDark && isRich) {
      styleEl.textContent = `
        html { color-scheme: light !important; background: #ffffff !important; height: auto !important; overflow-y: hidden !important; }
        body { display: block !important; overflow-y: hidden !important; overflow-x: auto; height: auto !important; min-height: 0 !important; margin: 0 !important; padding: 16px !important; background: #ffffff !important; color: #1f2328 !important; }
      `;
    } else {
      styleEl.textContent = `
        html { color-scheme: light !important; background: ${surfaceBg} !important; height: auto !important; overflow-y: hidden !important; }
        body { display: block !important; overflow-y: hidden !important; overflow-x: auto; height: auto !important; min-height: 0 !important; margin: 0 !important; padding: ${isRich ? "8px 0" : "2px 0"} !important; background: ${surfaceBg} !important; color: #1f2328 !important; }
      `;
    }

    syncInlineTextColors(doc, adaptDark);

    const rectH = Math.ceil(doc.body.getBoundingClientRect().height);
    const scrollH = doc.body.scrollHeight > doc.body.clientHeight ? doc.body.scrollHeight : rectH;
    setHeight(Math.max(24, Math.max(rectH, scrollH) + 2));

    const meta = doc.querySelector('meta[name="mailsail-blocked-images"]');
    setBlocked(Number(meta?.getAttribute("content") ?? 0));
    setReady(true);
  };

  useEffect(() => {
    if (ready) applyThemeAndMeasure(dark);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dark]);

  const attachObserver = () => {
    observer.current?.disconnect();
    const doc = frame.current?.contentDocument;
    if (!doc?.body || typeof ResizeObserver === "undefined") return;
    let raf = 0;
    const ro = new ResizeObserver(() => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        const body = frame.current?.contentDocument?.body;
        if (!body) return;
        const rectH = Math.ceil(body.getBoundingClientRect().height);
        const scrollH = body.scrollHeight > body.clientHeight ? body.scrollHeight : rectH;
        setHeight(Math.max(24, Math.max(rectH, scrollH) + 2));
      });
    });
    ro.observe(doc.body);
    observer.current = ro;
  };

  const showLightPaper = dark && richHtml;

  return (
    <>
      {blocked > 0 && !images && (
        <div className="flex flex-wrap items-center gap-2.5 rounded-xl border border-blue-200/70 bg-sail-tint px-3.5 py-2 text-xs text-blue-900 dark:border-blue-400/25 dark:bg-blue-500/10 dark:text-blue-200">
          <ImageOff className="size-4 shrink-0 text-sail" aria-hidden="true" />
          <span className="flex-1">{t("mail.imagesBlocked")}</span>
          <button type="button" className="font-semibold text-sail-deep hover:underline" onClick={onShowImages}>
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
        scrolling="no"
        className={cx(
          "block w-full overflow-hidden",
          showLightPaper ? "rounded-xl border border-line/60 bg-[#ffffff]" : "border-0 bg-surface",
        )}
        style={{ height }}
        onLoad={() => {
          applyThemeAndMeasure(darkRef.current);
          attachObserver();
          // Images and fonts can change the height after load.
          setTimeout(() => applyThemeAndMeasure(darkRef.current), 400);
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
      className={cx("flex items-center gap-1 border-l border-line px-2.5 text-xs font-medium hover:bg-surface disabled:cursor-default", save.isError ? "text-danger" : "text-sail-deep")}
    >
      {save.isSuccess ? <Check className="size-3.5 text-success" aria-hidden="true" /> : save.isError ? "!" : <HardDriveDownload className="size-3.5" aria-hidden="true" />}
      <span>{save.isSuccess ? "" : save.isError ? "" : t("mail.toDrive")}</span>
    </button>
  );
}
