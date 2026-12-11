import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Navigate, useNavigate, useParams, useSearchParams } from "react-router";

import { TopSearch } from "../layout";
import { cx, Loading } from "../ui";
import { useCompose } from "./Compose";
import { defaultPreferences, rolesOf, useAccounts, useMailboxes, usePreferences, usePush } from "./hooks";
import { Icon, icons } from "./icons";
import type { Email } from "./jmap";
import { MessageList } from "./MessageList";
import { Reader, type ReaderAction, type ReaderHandle } from "./Reader";
import { folderSlug, mailPath } from "./paths";
import { parseSearch } from "./search";
import { folderName, Sidebar } from "./Sidebar";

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
  const navigate = useNavigate();
  const compose = useCompose();
  const { accountId: accountParam, folder: folderParam = "", threadId } = useParams();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const { accounts, isPending } = useAccounts();
  const defaultId = accounts[0]?.id;
  const accountId = accountParam ?? defaultId ?? "";
  const mailboxes = useMailboxes(accountId);
  const prefs = usePreferences().data ?? defaultPreferences;
  const roles = rolesOf(mailboxes.data);
  // The path names a folder by role (inbox, sent, …) or by id.
  const folder = roles[folderParam] ?? folderParam;
  const [query, setQuery] = useState(q);
  const [unreadOnly, setUnreadOnly] = useState(false);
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
  if (folder === "search") {
    filter = parseSearch(q, roles).filter ?? {};
    title = t("mail.searchResults");
  } else if (folder === "starred") {
    filter = { hasKeyword: "$flagged" };
    title = t("mail.starred");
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
  const step = useCallback(
    (by: number) => {
      const list = ids.current;
      if (!list.length) return;
      const cur = threadIndex.current;
      const next = Math.min(list.length - 1, Math.max(0, cur < 0 ? 0 : cur + by));
      const id = list[next];
      if (id) {
        threadIndex.current = next;
        openById.current(id);
      }
    },
    [],
  );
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
  if (folder !== "search" && folder !== "starred" && mailboxes.data && !mailbox) return <Navigate to={mailPath(accountId, defaultId)} replace />;

  const collapse = prefs.conversation_view && folder !== roles.drafts;
  const showTo = folder === roles.sent || folder === roles.drafts;
  const unread = mailbox && mailbox.role !== "sent" && mailbox.role !== "drafts" ? mailbox.unreadEmails : 0;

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
            className="flex h-11 items-center gap-3 rounded-full bg-white px-5 text-text2 shadow-[0_1px_2px_rgba(15,23,42,0.04)] ring-1 ring-black/5 transition-shadow focus-within:shadow-md focus-within:ring-blue-200 dark:ring-white/10"
          >
            <Icon d={icons.search} />
            <input
              ref={search}
              type="search"
              aria-label={t("mail.search")}
              placeholder={t("mail.searchPlaceholder")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="min-w-0 flex-1 border-0 bg-transparent text-[15px] text-ink outline-none placeholder:text-text2"
            />
            <kbd className="hidden shrink-0 rounded-md bg-rail px-1.5 py-0.5 font-sans text-[11px] text-text2 sm:block">/</kbd>
          </form>
      </TopSearch>
      <div className="mb-3 mr-3 flex min-w-0 flex-1 overflow-hidden rounded-2xl bg-white shadow-[0_1px_2px_rgba(15,23,42,0.04)]">
      <section className={cx("flex min-w-0 flex-col overflow-hidden border-r border-line", threadId ? "hidden lg:flex lg:w-[380px] lg:shrink-0" : "flex-1 lg:max-w-[420px]")} aria-label={title}>
        <div className="flex flex-col gap-2 border-b border-line px-4 pb-3 pt-4">
          <div className="flex items-baseline gap-2">
            <h1 className="truncate text-xl font-bold tracking-tight">{title}</h1>
            {unread > 0 && <span className="shrink-0 text-[13px] text-text2">{t("mail.unreadCount", { count: unread })}</span>}
            <button type="button" aria-pressed={unreadOnly} className={cx("ml-auto shrink-0 text-[13px] font-medium", unreadOnly ? "text-sail-deep underline" : "text-sail")} onClick={() => setUnreadOnly((v) => !v)}>
              {t("mail.unreadOnly")}
            </button>
          </div>
          {folder === "search" && (
            <button type="button" className="self-start text-[13px] text-sail" onClick={() => setParams({})}>
              {t("mail.clearSearch")}
            </button>
          )}
        </div>
        {filter !== null && (
          <MessageList
            key={`${accountId}-${folder}-${q}-${unreadOnly}`}
            accountId={accountId}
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
            onIds={onIds}
            onEmails={onEmails}
          />
        )}
      </section>
      <main className={cx("min-w-0 flex-1 flex-col overflow-hidden", threadId ? "flex" : "hidden lg:flex")}>
        {threadId ? (
          <Reader
            key={threadId}
            accountId={accountId}
            threadId={threadId}
            mailboxId={mailbox?.id ?? null}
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
            <Icon d={icons.inbox} />
            {t("mail.selectMessage")}
          </div>
        )}
      </main>
      </div>
    </div>
  );
}
