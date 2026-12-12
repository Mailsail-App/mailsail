import { useQueryClient } from "@tanstack/react-query";
import { CalendarPlus, Loader2, PenLine, Send, Sparkles, Square, Trash2, X } from "lucide-react";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../api";
import { refreshCalendar } from "../calendar/api";
import { useCompose } from "../mail/Compose";
import { emptyDraft, replyDraft, type Draft } from "../mail/compose-model";
import { addressText, call, type Email, type Identity } from "../mail/jmap";
import { Tooltip, TooltipContent, TooltipTrigger } from "../components/ui/tooltip";
import { Alert, Button, cx, IconButton, textareaClass, useDateFormat } from "../ui";
import { streamChat, useAIStatus, type ChatTurn, type EventProposal, type Proposal } from "./api";

interface AssistantApi {
  /** Whether the workspace has a model; the assistant is hidden otherwise. */
  enabled: boolean;
  open: boolean;
  toggle(): void;
  /** Opens the panel and asks a question, optionally about one message. */
  ask(text: string, messageId?: string): void;
}

const AssistantContext = createContext<AssistantApi>({ enabled: false, open: false, toggle: () => {}, ask: () => {} });

export function useAssistant() {
  return useContext(AssistantContext);
}

interface Entry {
  role: "user" | "assistant";
  text: string;
  tools: string[];
  proposals: Proposal[];
  error?: string;
  pending?: boolean;
}

interface Ask {
  text: string;
  messageId?: string;
  seq: number;
}

/** Provides the assistant to the app; the panel itself is AssistantPanel. */
export function AssistantProvider({ children }: { children: ReactNode }) {
  const status = useAIStatus();
  const enabled = !!status.data?.enabled;
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState<Ask | null>(null);
  const seq = useRef(0);
  const value = useMemo<AssistantApi & { pending: Ask | null; setOpen: (v: boolean) => void }>(
    () => ({
      enabled,
      open: enabled && open,
      toggle: () => setOpen((v) => !v),
      ask: (text, messageId) => {
        setOpen(true);
        seq.current += 1;
        setPending({ text, messageId, seq: seq.current });
      },
      pending,
      setOpen,
    }),
    [enabled, open, pending],
  );
  return <AssistantContext.Provider value={value}>{children}</AssistantContext.Provider>;
}

/** The header button that shows and hides the panel; nothing without a model. */
export function AssistantButton({ className }: { className: string }) {
  const { t } = useTranslation();
  const { enabled, open, toggle } = useAssistant();
  if (!enabled) return null;
  return (
    <Tooltip>
      <TooltipTrigger render={<button type="button" onClick={toggle} aria-label={t("ai.title")} aria-pressed={open} className={cx(className, open && "text-sail")} />}>
        <Sparkles className="size-[19px]" aria-hidden="true" />
      </TooltipTrigger>
      <TooltipContent>{t("ai.title")}</TooltipContent>
    </Tooltip>
  );
}

const toolKeys: Record<string, string> = {
  search_mail: "ai.tools.search_mail",
  read_message: "ai.tools.read_message",
  read_thread: "ai.tools.read_thread",
  list_mailboxes: "ai.tools.list_mailboxes",
  list_calendars: "ai.tools.list_calendars",
  list_events: "ai.tools.list_events",
  propose_reply_draft: "ai.tools.propose_reply_draft",
  propose_event: "ai.tools.propose_event",
};

/** The assistant's side panel: a conversation, tool activity and proposals to confirm. */
export function AssistantPanel() {
  const { t } = useTranslation();
  const ctx = useContext(AssistantContext) as AssistantApi & { pending: Ask | null; setOpen: (v: boolean) => void };
  const [entries, setEntries] = useState<Entry[]>([]);
  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const abort = useRef<AbortController | null>(null);
  const bottom = useRef<HTMLDivElement>(null);
  const timeZone = useMemo(() => Intl.DateTimeFormat().resolvedOptions().timeZone, []);

  useEffect(() => bottom.current?.scrollIntoView({ block: "end" }), [entries]);
  useEffect(() => () => abort.current?.abort(), []);

  const send = useCallback(
    async (text: string, messageId?: string) => {
      const q = text.trim();
      if (!q || busy) return;
      const history: ChatTurn[] = entries.filter((e) => e.text.trim() && !e.error).map((e) => ({ role: e.role, text: e.text }));
      history.push({ role: "user", text: q });
      setEntries((list) => [...list, { role: "user", text: q, tools: [], proposals: [] }, { role: "assistant", text: "", tools: [], proposals: [], pending: true }]);
      setInput("");
      setBusy(true);
      const ctrl = new AbortController();
      abort.current = ctrl;
      const update = (f: (e: Entry) => Entry) =>
        setEntries((list) => {
          const next = [...list];
          next[next.length - 1] = f(next[next.length - 1]!);
          return next;
        });
      try {
        await streamChat(
          { messages: history, message_id: messageId, time_zone: timeZone },
          (ev) => {
            switch (ev.type) {
              case "text":
                update((e) => ({ ...e, text: e.text + (ev.text ?? "") }));
                break;
              case "tool":
                if (ev.tool) update((e) => ({ ...e, tools: [...e.tools, ev.tool!] }));
                break;
              case "proposal":
                if (ev.proposal) update((e) => ({ ...e, proposals: [...e.proposals, ev.proposal!] }));
                break;
              case "error":
                update((e) => ({ ...e, error: ev.error || t("ai.failed") }));
                break;
            }
          },
          ctrl.signal,
        );
      } catch (err) {
        if (!ctrl.signal.aborted) update((e) => ({ ...e, error: errorText(t, err) }));
      } finally {
        update((e) => ({ ...e, pending: false }));
        setBusy(false);
        abort.current = null;
      }
    },
    [busy, entries, t, timeZone],
  );

  // A question from elsewhere in the app, such as Summarize in the reader.
  const handled = useRef(0);
  useEffect(() => {
    const p = ctx.pending;
    if (!p || p.seq === handled.current || busy) return;
    handled.current = p.seq;
    void send(p.text, p.messageId);
  }, [ctx.pending, busy, send]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    void send(input);
  };

  if (!ctx.open) return null;
  return (
    <aside aria-label={t("ai.title")} className="fixed inset-0 z-40 flex flex-col bg-surface md:static md:z-auto md:h-full md:w-[380px] md:shrink-0 md:rounded-tl-2xl md:border-l md:border-line-subtle">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-line-subtle px-4">
        <Sparkles className="size-4 text-sail" aria-hidden="true" />
        <h2 className="flex-1 text-[14px] font-semibold">{t("ai.title")}</h2>
        {entries.length > 0 && (
          <IconButton aria-label={t("ai.clear")} title={t("ai.clear")} disabled={busy} onClick={() => setEntries([])}>
            <Trash2 className="size-4" aria-hidden="true" />
          </IconButton>
        )}
        <IconButton aria-label={t("common.close")} title={t("common.close")} onClick={() => ctx.setOpen(false)}>
          <X className="size-4" aria-hidden="true" />
        </IconButton>
      </div>
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain px-4 py-4" aria-live="polite">
        {entries.length === 0 && (
          <div className="space-y-3 text-[13px] text-text2">
            <p>{t("ai.intro")}</p>
            <ul className="space-y-1.5">
              {(["example1", "example2", "example3"] as const).map((k) => (
                <li key={k}>
                  <button type="button" className="text-left text-sail-deep hover:underline" onClick={() => void send(t(`ai.${k}`))}>
                    {t(`ai.${k}`)}
                  </button>
                </li>
              ))}
            </ul>
            <p className="text-xs">{t("ai.privacy")}</p>
          </div>
        )}
        {entries.map((e, i) => (
          <EntryView key={i} entry={e} />
        ))}
        <div ref={bottom} />
      </div>
      <form onSubmit={submit} className="shrink-0 border-t border-line-subtle p-3">
        <div className="flex items-end gap-2">
          <textarea
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void send(input);
              }
            }}
            rows={2}
            maxLength={8000}
            aria-label={t("ai.placeholder")}
            placeholder={t("ai.placeholder")}
            className={cx(textareaClass, "min-h-0 flex-1 resize-none text-[13px]")}
          />
          {busy ? (
            <IconButton aria-label={t("ai.stop")} title={t("ai.stop")} onClick={() => abort.current?.abort()}>
              <Square className="size-4" aria-hidden="true" />
            </IconButton>
          ) : (
            <IconButton type="submit" aria-label={t("ai.send")} title={t("ai.send")} disabled={!input.trim()}>
              <Send className="size-4" aria-hidden="true" />
            </IconButton>
          )}
        </div>
      </form>
    </aside>
  );
}

function EntryView({ entry }: { entry: Entry }) {
  const { t } = useTranslation();
  if (entry.role === "user")
    return <p className="ml-8 whitespace-pre-wrap rounded-2xl rounded-br-md bg-sail-soft px-3.5 py-2 text-[13px] text-ink">{entry.text}</p>;
  return (
    <div className="space-y-2">
      {entry.tools.length > 0 && (
        <ul className="space-y-0.5 text-xs text-text2">
          {entry.tools.map((tool, i) => (
            <li key={i}>{t(toolKeys[tool] ?? "ai.tools.other")}</li>
          ))}
        </ul>
      )}
      {entry.text && <p className="whitespace-pre-wrap text-[13px] leading-relaxed text-ink">{entry.text}</p>}
      {entry.pending && !entry.text && (
        <p className="flex items-center gap-2 text-xs text-text2">
          <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
          {t("ai.thinking")}
        </p>
      )}
      {entry.proposals.map((p) => (
        <ProposalCard key={p.id} proposal={p} />
      ))}
      {entry.error && <Alert>{entry.error}</Alert>}
    </div>
  );
}

function ProposalCard({ proposal }: { proposal: Proposal }) {
  if (proposal.kind === "reply_draft" && proposal.draft) return <DraftCard proposal={proposal} />;
  if (proposal.kind === "event" && proposal.event) return <EventCard event={proposal.event} />;
  return null;
}

function DraftCard({ proposal }: { proposal: Proposal }) {
  const { t, i18n } = useTranslation();
  const compose = useCompose();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const d = proposal.draft!;

  const openDraft = async () => {
    setError(null);
    setBusy(true);
    try {
      const accountId = d.mailbox_id;
      const identities = (await call<{ list: Identity[] }>("Identity/get", { accountId })).list;
      const identity = identities[0];
      let draft: Draft;
      if (d.in_reply_to) {
        const res = await call<{ list: Email[] }>("Email/get", {
          accountId,
          ids: [d.in_reply_to],
          properties: ["subject", "from", "to", "cc", "replyTo", "messageId", "references", "inReplyTo", "textBody", "bodyValues", "receivedAt", "sentAt", "threadId"],
          fetchTextBodyValues: true,
        });
        const original = res.list[0];
        if (!original) throw new Error("gone");
        const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short" });
        const header = (e: Email) => t("mail.quoteHeader", { date: fmt.format(new Date(e.sentAt ?? e.receivedAt)), name: addressText(e.from) });
        draft = replyDraft(original, "reply", accountId, identity, identities.map((i) => i.email), header);
        draft.body = d.text + draft.body;
      } else {
        draft = emptyDraft(accountId, identity);
        draft.body = d.text + draft.body;
      }
      if (d.to.length) draft.to = d.to.join(", ");
      if (d.cc.length) draft.cc = d.cc.join(", ");
      if (d.subject) draft.subject = d.subject;
      compose.open(draft);
    } catch (err) {
      setError(err instanceof Error && err.message === "gone" ? t("ai.messageGone") : errorText(t, err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-xl border border-line bg-surface-subtle p-3 text-[13px]">
      <p className="flex items-center gap-1.5 text-xs font-semibold text-text2">
        <PenLine className="size-3.5" aria-hidden="true" />
        {t("ai.draftProposal")}
      </p>
      {d.to.length > 0 && <p className="mt-1.5 truncate text-xs text-text2">{t("ai.to", { list: d.to.join(", ") })}</p>}
      {d.subject && <p className="mt-1 font-medium">{d.subject}</p>}
      <p className="mt-1 line-clamp-6 whitespace-pre-wrap text-text2">{d.text}</p>
      {error && (
        <div className="mt-2">
          <Alert>{error}</Alert>
        </div>
      )}
      <div className="mt-2.5 flex justify-end">
        <Button variant="secondary" busy={busy} onClick={() => void openDraft()}>
          {t("ai.openInComposer")}
        </Button>
      </div>
    </div>
  );
}

function EventCard({ event }: { event: EventProposal }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const date = useDateFormat();
  const [state, setState] = useState<"idle" | "busy" | "done">("idle");
  const [error, setError] = useState<string | null>(null);
  const attendees = event.attendees ?? [];

  const create = async () => {
    setError(null);
    setState("busy");
    try {
      await api("POST", `/calendars/${event.calendar_id}/events`, {
        summary: event.summary,
        start: event.start,
        end: event.end,
        all_day: event.all_day,
        time_zone: event.time_zone ?? "",
        location: event.location ?? "",
        description: event.description ?? "",
        attendees: attendees.map((email) => ({ email })),
      });
      refreshCalendar(client);
      setState("done");
    } catch (err) {
      setError(errorText(t, err));
      setState("idle");
    }
  };

  return (
    <div className="rounded-xl border border-line bg-surface-subtle p-3 text-[13px]">
      <p className="flex items-center gap-1.5 text-xs font-semibold text-text2">
        <CalendarPlus className="size-3.5" aria-hidden="true" />
        {t("ai.eventProposal")}
      </p>
      <p className="mt-1.5 font-medium">{event.summary}</p>
      <p className="mt-0.5 text-xs text-text2">{event.all_day ? event.start.slice(0, 10) : `${date(event.start)} – ${date(event.end)}`}</p>
      {event.location && <p className="mt-0.5 text-xs text-text2">{event.location}</p>}
      {attendees.length > 0 && (
        <div className="mt-2">
          <Alert tone="warning">{t("ai.invites", { list: attendees.join(", ") })}</Alert>
        </div>
      )}
      {error && (
        <div className="mt-2">
          <Alert>{error}</Alert>
        </div>
      )}
      <div className="mt-2.5 flex justify-end">
        {state === "done" ? (
          <p className="text-xs font-medium text-emerald-700 dark:text-emerald-300">{t("ai.eventCreated")}</p>
        ) : (
          <Button variant="secondary" busy={state === "busy"} onClick={() => void create()}>
            {attendees.length > 0 ? t("ai.createAndInvite") : t("ai.createEvent")}
          </Button>
        )}
      </div>
    </div>
  );
}
