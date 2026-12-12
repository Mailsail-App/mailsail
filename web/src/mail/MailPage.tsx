import { useQueryClient } from "@tanstack/react-query";
import { Inbox, ListFilter, RefreshCw, Search, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Navigate, useNavigate, useParams, useSearchParams } from "react-router";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { TopSearch } from "../layout";
import { cx, IconButton, Loading, ResizeHandle } from "../ui";
import { AllInboxesList } from "./AllInboxesList";
import { useCompose } from "./Compose";
import { defaultPreferences, invalidateAccount, rolesOf, useAccounts, useAllMailboxes, useMailboxes, usePreferences, usePush } from "./hooks";
import type { Email } from "./jmap";
import { labelSlug, useLabels } from "./labels";
import { MessageList } from "./MessageList";
import { folderSlug, mailPath } from "./paths";
import { Reader, type ReaderAction, type ReaderHandle } from "./Reader";
import { parseSearch } from "./search";
import { folderName, Sidebar } from "./Sidebar";

const listWidthKey = "mailsail.mail.listWidth";

function readListWidth(): number {
  try {
    const n = Number(localStorage.getItem(listWidthKey));
    if (Number.isFinite(n) && n >= 280 && n <= 620) return n;
  } catch {
    // ignore storage errors
  }
  return 368;
}

/** /mail and /mail/<folder>: the first account, which needs no id in the path. */
export function MailHome() {
  const { t } = useTranslation();
  const { accounts, isPending, isError } = useAccounts();
  if (isPending) return <Loading />;
  if (isError) return <p className="p-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (accounts.length === 0)
    return (
      <div className="mx-auto max-w-md p-10 text-center">
        <h1 className="text-xl font-bold">{t("mail.noMailbox.title")}</h1>
        <p className="mt-2 text-sm text-text2">{t("mail.noMailbox.body")}</p>
      </div>
    );
  return <MailPage />;
}

export function MailPage() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const navigate = useNavigate();
  const compose = useCompose();
  const { accountId: accountParam, folder: folderParam = "", threadId } = useParams();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const { accounts, isPending } = useAccounts();
  const defaultId = accounts[0]?.id;
  const accountId = accountParam ?? defaultId ?? "";
  const mailboxes = useMailboxes(accountId);
  const allMailboxQueries = useAllMailboxes(accounts.map((a) => a.id));
  const prefs = usePreferences().data ?? defaultPreferences;
  const roles = rolesOf(mailboxes.data);
  // The path names a folder by role (inbox, sent, …) or by id.
  const folder = roles[folderParam] ?? folderParam;
  const isAllInboxes = folder === "all-inboxes";
  const labels = useLabels(accountId);
  const isLabel = folder.startsWith("label-");
  const label = isLabel ? labels.data?.find((l) => labelSlug(l) === folder) : undefined;
  const allInboxesAccountParam = params.get("a");
  const [query, setQuery] = useState(q);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [totalCount, setTotalCount] = useState<number | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [listWidth, setListWidth] = useState(readListWidth);
  const dragStartWidth = useRef(listWidth);
  const ids = useRef<string[]>([]);
  const reader = useRef<ReaderHandle | null>(null);
  const search = useRef<HTMLInputElement>(null);
  usePush();

  // A new ?q= (back button, a link) replaces what is typed.
  const [shownQ, setShownQ] = useState(q);
  if (q !== shownQ) {
    setShownQ(q);
    setQuery(q);
  }

  const account = accounts.find((a) => a.id === accountId);
  const mailbox = mailboxes.data?.find((m) => m.id === folder);
  const base = mailPath(accountId, defaultId, folderParam);

  // Which messages to list.
  let filter: unknown = null;
  let title = "";
  if (folder === "all-inboxes") {
    title = t("mail.allInboxes");
  } else if (folder === "search") {
    filter = parseSearch(q, roles).filter ?? {};
    title = t("mail.searchResults");
  } else if (folder === "starred") {
    filter = { hasKeyword: "$flagged" };
    title = t("mail.starred");
  } else if (label) {
    // A label's conversations, outside Trash and Junk.
    const away = [roles.trash, roles.junk].filter(Boolean);
    filter = { operator: "AND", conditions: [{ hasKeyword: label.keyword }, ...(away.length ? [{ inMailboxOtherThan: away }] : [])] };
    title = label.name;
  } else if (mailbox) {
    filter = { inMailbox: mailbox.id };
    title = folderName(t, mailbox);
  }
  if (unreadOnly && filter) filter = { operator: "AND", conditions: [filter, { notKeyword: "$seen" }] };

  const open = useCallback(
    (e: Email) => {
      navigate(`${base}/${e.threadId}${q ? `?q=${encodeURIComponent(q)}` : ""}`);
    },
    [navigate, base, q],
  );
  const close = useCallback(() => navigate(`${base}${q ? `?q=${encodeURIComponent(q)}` : ""}`), [navigate, base, q]);

  const threadIndex = useRef(-1);
  const emailsById = useRef<Map<string, Email>>(new Map());
  const openById = useRef<(id: string) => void>(() => {});
  useEffect(() => {
    openById.current = (id: string) => {
      const e = emailsById.current.get(id);
      if (e) open(e);
    };
  }, [open]);
  const onIds = useCallback((list: string[]) => {
    ids.current = list;
  }, []);
  const onEmails = useCallback((map: Map<string, Email>) => {
    emailsById.current = map;
  }, []);

  // j/k move through the rows the list has loaded.
  const step = useCallback((by: number) => {
    const list = ids.current;
    if (!list.length) return;
    const cur = threadIndex.current;
    const next = Math.min(list.length - 1, Math.max(0, cur < 0 ? 0 : cur + by));
    const id = list[next];
    if (id) {
      threadIndex.current = next;
      openById.current(id);
    }
  }, []);

  // Keyboard shortcuts.
  useEffect(() => {
    if (!prefs.keyboard_shortcuts) return;
    const onKey = (ev: KeyboardEvent) => {
      const target = ev.target as HTMLElement | null;
      if (ev.metaKey || ev.ctrlKey || ev.altKey) return;
      if (target && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))) return;
      const act = (a: ReaderAction) => reader.current?.run(a);
      switch (ev.key) {
        case "j":
          step(1);
          break;
        case "k":
          step(-1);
          break;
        case "c":
          if (account && !account.isReadOnly) compose.open({ accountId });
          break;
        case "/":
          search.current?.focus();
          break;
        case "u":
        case "Escape":
          close();
          break;
        case "e":
          act("archive");
          break;
        case "#":
          act("trash");
          break;
        case "!":
          act("junk");
          break;
        case "s":
          act("star");
          break;
        case "r":
          act("reply");
          break;
        case "a":
          act("replyAll");
          break;
        case "f":
          act("forward");
          break;
        default:
          return;
      }
      ev.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [prefs.keyboard_shortcuts, step, close, compose, account, accountId]);

  if (isPending) return <Loading />;
  if (!account) return <Navigate to="/mail" replace />;
  // An old address, /mail/<account id>/<folder id>/…, moves to the new one.
  if (!accountParam && accounts.some((a) => a.id === folderParam)) return <Navigate to={mailPath(folderParam, defaultId)} replace />;
  if (!folder) {
    const first = mailboxes.data?.find((m) => m.role === "inbox") ?? mailboxes.data?.[0];
    return first ? <Navigate to={mailPath(accountId, defaultId, folderSlug(first))} replace /> : <Loading />;
  }
  if (isLabel && labels.isSuccess && !label) return <Navigate to={mailPath(accountId, defaultId)} replace />;
  if (!isLabel && folder !== "search" && folder !== "starred" && folder !== "all-inboxes" && mailboxes.data && !mailbox) return <Navigate to={mailPath(accountId, defaultId)} replace />;

  const collapse = prefs.conversation_view && folder !== roles.drafts && folder !== roles.scheduled;
  const showTo = folder === roles.sent || folder === roles.drafts || folder === roles.scheduled;
  const allInboxesUnread = allMailboxQueries.reduce(
    (sum, q) => sum + (q.data?.find((m) => m.role === "inbox")?.unreadEmails ?? 0),
    0,
  );
  const unread = isAllInboxes ? allInboxesUnread : label ? label.unread : mailbox && mailbox.role !== "sent" && mailbox.role !== "drafts" ? mailbox.unreadEmails : 0;

  const readerAccountId = isAllInboxes && allInboxesAccountParam ? allInboxesAccountParam : accountId;
  const readerAccountIdx = accounts.findIndex((a) => a.id === readerAccountId);
  const readerMailboxId = isAllInboxes
    ? (allMailboxQueries[readerAccountIdx]?.data?.find((m) => m.role === "inbox")?.id ?? null)
    : (mailbox?.id ?? null);

  const refresh = () => {
    setRefreshing(true);
    if (isAllInboxes) {
      for (const a of accounts) invalidateAccount(client, a.id);
    } else {
      invalidateAccount(client, accountId);
    }
    setTimeout(() => setRefreshing(false), 500);
  };

  return (
    <div className="flex h-full min-h-0">
      <Sidebar accountId={accountId} folder={folder} />
      <TopSearch>
        <form
          role="search"
          onSubmit={(e) => {
            e.preventDefault();
            const text = query.trim();
            if (text) navigate(`${mailPath(accountId, defaultId, "search")}?q=${encodeURIComponent(text)}`);
            else if (folder === "search") navigate(mailPath(accountId, defaultId));
          }}
          className="flex h-11 items-center gap-2.5 rounded-full bg-accent-surface px-4 text-text2 transition-all focus-within:bg-surface focus-within:shadow-sm focus-within:ring-2 focus-within:ring-sail/25"
        >
          <Search className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
          <input
            ref={search}
            type="search"
            aria-label={t("mail.search")}
            placeholder={t("mail.searchPlaceholder")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="min-w-0 flex-1 border-0 bg-transparent text-sm text-ink outline-none placeholder:text-text2/80"
          />
          {query ? (
            <button
              type="button"
              aria-label={t("mail.clearSearch")}
              onClick={() => {
                setQuery("");
                if (folder === "search") navigate(mailPath(accountId, defaultId));
              }}
              className="flex size-6 items-center justify-center rounded-full text-text2 hover:bg-surface-muted hover:text-ink"
            >
              <X className="size-3.5" aria-hidden="true" />
            </button>
          ) : (
            <kbd className="hidden shrink-0 rounded-md border border-line/80 bg-surface/80 px-1.5 py-0.5 font-mono text-[11px] text-text2 sm:block">/</kbd>
          )}
        </form>
      </TopSearch>
      <div className="mx-2 mb-2 flex min-w-0 flex-1 overflow-hidden rounded-2xl bg-surface shadow-[0_1px_3px_rgba(15,23,42,0.05)] ring-1 ring-line/70 sm:mb-3 sm:ml-0 sm:mr-3 sm:rounded-3xl">
        <section
          className={cx(
            "relative flex min-w-0 flex-col overflow-hidden border-r border-line-subtle lg:w-(--list-w) lg:flex-none lg:shrink-0",
            threadId ? "hidden lg:flex" : "flex-1",
          )}
          style={{ "--list-w": `${listWidth}px` } as React.CSSProperties}
          aria-label={title}
        >
          <div className="flex h-full min-h-0 flex-col">
            <div className="flex h-12 shrink-0 items-center gap-1.5 border-b border-line-subtle px-3.5">
              <h1 className="min-w-0 truncate pl-1 text-[15px] font-semibold tracking-tight text-ink">{title}</h1>
              {unread > 0 && (
                <span className="shrink-0 rounded-full bg-sail-tint px-2 py-0.5 text-[11px] font-semibold text-sail-deep">
                  {t("mail.unreadCount", { count: unread })}
                </span>
              )}
              <div className="ml-auto flex shrink-0 items-center gap-1">
                {totalCount !== null && totalCount > 0 && (
                  <span className="hidden pr-1 text-xs tabular-nums text-text2 sm:inline">{t("mail.totalCount", { count: totalCount })}</span>
                )}
                <Tooltip>
                  <TooltipTrigger render={<IconButton aria-label={t("mail.refresh")} onClick={refresh} />}>
                    <RefreshCw className={cx("size-4", refreshing && "animate-spin")} aria-hidden="true" />
                  </TooltipTrigger>
                  <TooltipContent>{t("mail.refresh")}</TooltipContent>
                </Tooltip>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <IconButton
                        aria-label={t("mail.unreadOnly")}
                        aria-pressed={unreadOnly}
                        onClick={() => setUnreadOnly((v) => !v)}
                        className={cx(unreadOnly && "text-sail-deep before:scale-100 before:bg-sail-soft before:opacity-100")}
                      />
                    }
                  >
                    <ListFilter className="size-4" aria-hidden="true" />
                  </TooltipTrigger>
                  <TooltipContent>{t("mail.unreadOnly")}</TooltipContent>
                </Tooltip>
              </div>
            </div>
            {folder === "search" && (
              <div className="flex items-center justify-between border-b border-line-subtle bg-surface-subtle px-4 py-1.5 text-xs">
                <span className="truncate text-text2">{q}</span>
                <button type="button" className="shrink-0 font-medium text-sail hover:underline" onClick={() => setParams({})}>
                  {t("mail.clearSearch")}
                </button>
              </div>
            )}
            {isAllInboxes ? (
              <AllInboxesList
                unreadOnly={unreadOnly}
                collapse={collapse}
                selectedThreadId={threadId ?? null}
                selectedAccountId={allInboxesAccountParam}
                timeZone={prefs.time_zone}
                empty={t("mail.empty")}
                onOpen={(entry) => {
                  navigate(`${base}/${entry.email.threadId}?a=${encodeURIComponent(entry.accountId)}`);
                }}
                onSearchSender={(targetAccountId, sender) => {
                  const nextQ = `from:${sender}`;
                  setQuery(nextQ);
                  navigate(`${mailPath(targetAccountId, defaultId, "search")}?q=${encodeURIComponent(nextQ)}`);
                }}
                onRemoved={(entry) => {
                  if (entry.email.threadId === threadId && (!allInboxesAccountParam || allInboxesAccountParam === entry.accountId)) {
                    close();
                  }
                }}
                onTotal={setTotalCount}
              />
            ) : (
              filter !== null && (
                <MessageList
                  key={`${accountId}-${folder}-${q}-${unreadOnly}`}
                  accountId={accountId}
                  mailboxId={mailbox?.id ?? null}
                  filter={filter}
                  collapse={collapse}
                  showTo={showTo}
                  selected={threadId ?? null}
                  timeZone={prefs.time_zone}
                  empty={folder === "search" ? t("mail.noResults") : t("mail.empty")}
                  onOpen={(e) => {
                    threadIndex.current = ids.current.indexOf(e.id);
                    open(e);
                  }}
                  onSearchSender={(sender) => {
                    const nextQ = `from:${sender}`;
                    setQuery(nextQ);
                    navigate(`${mailPath(accountId, defaultId, "search")}?q=${encodeURIComponent(nextQ)}`);
                  }}
                  onRemoved={(e) => {
                    if (e.threadId !== threadId && e.id !== threadId) return;
                    const list = ids.current;
                    const i = list.indexOf(e.id);
                    const next = list[i + 1] ?? list[i - 1];
                    const nextEmail = next ? emailsById.current.get(next) : undefined;
                    if (nextEmail && nextEmail.threadId !== threadId) open(nextEmail);
                    else close();
                  }}
                  onIds={onIds}
                  onEmails={onEmails}
                  onTotal={setTotalCount}
                />
              )
            )}
          </div>
          <ResizeHandle
            label={t("mail.resizeList")}
            onResizeStart={() => {
              dragStartWidth.current = listWidth;
            }}
            onResize={(delta) => {
              const next = Math.max(280, Math.min(620, dragStartWidth.current + delta));
              setListWidth(next);
            }}
            onResizeEnd={() => {
              try {
                localStorage.setItem(listWidthKey, String(listWidth));
              } catch {
                // ignore storage errors
              }
            }}
          />
        </section>
        <main className={cx("min-w-0 flex-1 flex-col overflow-hidden bg-surface", threadId ? "flex" : "hidden lg:flex")}>
          {threadId ? (
            <Reader
              key={`${readerAccountId}-${threadId}`}
              accountId={readerAccountId}
              threadId={threadId}
              mailboxId={readerMailboxId}
              timeZone={prefs.time_zone}
              onClose={close}
              onGone={() => {
                // Move on to the next message, as mail clients do.
                const list = ids.current;
                const i = threadIndex.current;
                const next = list[i + 1] ?? list[i - 1];
                const e = next ? emailsById.current.get(next) : undefined;
                if (e && e.threadId !== threadId) open(e);
                else close();
              }}
              handle={reader}
            />
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 p-10 text-sm text-text2">
              <span className="flex size-12 items-center justify-center rounded-2xl bg-surface-muted text-text2/70">
                <Inbox className="size-6" aria-hidden="true" />
              </span>
              {t("mail.selectMessage")}
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
