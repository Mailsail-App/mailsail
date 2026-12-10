import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Navigate, useNavigate, useParams, useSearchParams } from "react-router";

import { cx } from "../ui";
import { useCompose } from "./Compose";
import { defaultPreferences, rolesOf, useAccounts, useMailboxes, usePreferences, usePush } from "./hooks";
import { Icon, icons } from "./icons";
import type { Email } from "./jmap";
import { MessageList } from "./MessageList";
import { Reader, type ReaderAction, type ReaderHandle } from "./Reader";
import { parseSearch } from "./search";
import { folderName, Sidebar } from "./Sidebar";

/** /mail: the first account's inbox. */
export function MailHome() {
  const { t } = useTranslation();
  const { accounts, isPending, isError } = useAccounts();
  if (isPending) return <p className="p-10 text-center text-sm text-text2">{t("common.loading")}</p>;
  if (isError) return <p className="p-10 text-center text-sm text-danger">{t("mail.loadFailed")}</p>;
  if (accounts.length === 0)
    return (
      <div className="mx-auto max-w-md p-10 text-center">
        <h1 className="text-xl font-bold">{t("mail.noMailbox.title")}</h1>
        <p className="mt-2 text-sm text-text2">{t("mail.noMailbox.body")}</p>
      </div>
    );
  return <Navigate to={`/mail/${accounts[0]!.id}`} replace />;
}

export function MailPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const compose = useCompose();
  const { accountId = "", folder = "", threadId } = useParams();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const { accounts, isPending } = useAccounts();
  const mailboxes = useMailboxes(accountId);
  const prefs = usePreferences().data ?? defaultPreferences;
  const roles = rolesOf(mailboxes.data);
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
  const base = `/mail/${accountId}/${folder}`;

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

  if (isPending) return <p className="p-10 text-center text-sm text-text2">{t("common.loading")}</p>;
  if (!account) return <Navigate to="/mail" replace />;
  if (!folder) return roles.inbox ? <Navigate to={`/mail/${accountId}/${roles.inbox}`} replace /> : <p className="p-10 text-center text-sm text-text2">{t("common.loading")}</p>;
  if (folder !== "search" && folder !== "starred" && mailboxes.data && !mailbox) return <Navigate to={`/mail/${accountId}`} replace />;

  const collapse = prefs.conversation_view && folder !== roles.drafts;
  const showTo = folder === roles.sent || folder === roles.drafts;
  const unread = mailbox && mailbox.role !== "sent" && mailbox.role !== "drafts" ? mailbox.unreadEmails : 0;

  return (
    <div className="flex h-full min-h-0">
      <Sidebar accountId={accountId} folder={folder} />
      <section className={cx("my-3 flex min-w-0 flex-col overflow-hidden rounded-l-2xl border-r border-line bg-white", threadId ? "hidden lg:flex lg:w-[400px] lg:shrink-0" : "flex-1 lg:max-w-[440px]")} aria-label={title}>
        <div className="flex flex-col gap-3.5 px-4 pb-3 pt-4">
          <form
            role="search"
            onSubmit={(e) => {
              e.preventDefault();
              const text = query.trim();
              if (text) navigate(`/mail/${accountId}/search?q=${encodeURIComponent(text)}`);
              else if (folder === "search") navigate(`/mail/${accountId}`);
            }}
            className="flex h-10 items-center gap-2 rounded-full bg-[#eef3fb] px-4 text-text2 focus-within:outline-3 focus-within:outline-blue-200"
          >
            <Icon d={icons.search} />
            <input
              ref={search}
              type="search"
              aria-label={t("mail.search")}
              placeholder={t("mail.searchPlaceholder")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="min-w-0 flex-1 border-0 bg-transparent text-ink outline-none"
            />
          </form>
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
      <main className={cx("my-3 mr-3 min-w-0 flex-1 flex-col overflow-hidden rounded-r-2xl bg-white", threadId ? "flex rounded-l-2xl lg:rounded-l-none" : "hidden lg:flex")}>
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
          <div className="flex flex-1 items-center justify-center p-10 text-sm text-text2">{t("mail.selectMessage")}</div>
        )}
      </main>
    </div>
  );
}
