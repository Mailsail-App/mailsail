import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlarmClock, CalendarClock, Clock } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Button, cx, IconButton, inputClass } from "../ui";
import { Input } from "@/components/ui/input";
import { defaultPreferences, invalidateAccount, jmapKey, usePreferences } from "./hooks";
import { call, checkSet, JmapError, type Email } from "./jmap";
import { fromLocalInput, snoozePresets, toLocalInput, userZone, utcDate, type Preset } from "./when";

/** The user's time zone and a formatter for times in it. */
export function useZone() {
  const { i18n } = useTranslation();
  const prefs = usePreferences().data ?? defaultPreferences;
  const zone = userZone(prefs.time_zone);
  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", timeZone: zone });
  return { zone, format: (d: Date) => fmt.format(d) };
}

/**
 * A list of preset times and a custom date and time, for "Send later" and
 * "Snooze". onPick gets a time in the future.
 */
export function TimePicker({ title, presets, labels, action, onPick }: { title: string; presets: Preset[]; labels: string; action: string; onPick: (at: Date) => void }) {
  const { t } = useTranslation();
  const { zone, format } = useZone();
  const [custom, setCustom] = useState(() => toLocalInput(new Date(Date.now() + 3600_000), zone));
  const [error, setError] = useState(false);
  const pickCustom = () => {
    const at = fromLocalInput(custom, zone);
    if (!at || at.getTime() <= Date.now() + 30_000) return setError(true);
    onPick(at);
  };
  return (
    <div className="flex flex-col gap-1">
      <p className="px-2 pb-1 text-xs font-semibold text-text2">{title}</p>
      {presets.map((p) => (
        <button
          key={p.key}
          type="button"
          className="flex items-center justify-between gap-4 rounded-lg px-2 py-1.5 text-left text-sm text-ink transition-colors hover:bg-surface-muted"
          onClick={() => onPick(p.at)}
        >
          <span>{t(`${labels}.${p.key}`)}</span>
          <span className="text-xs tabular-nums text-text2">{format(p.at)}</span>
        </button>
      ))}
      <div className="mt-1 flex flex-col gap-1.5 border-t border-line-subtle px-2 pt-2">
        <label className="text-xs font-medium text-text2" htmlFor="later-custom">
          {t("mail.later.custom", { zone })}
        </label>
        <div className="flex items-center gap-1.5">
          <Input
            id="later-custom"
            type="datetime-local"
            className={cx(inputClass, "h-8 min-w-0 flex-1 text-sm")}
            value={custom}
            onChange={(e) => {
              setError(false);
              setCustom(e.target.value);
            }}
          />
          <Button size="sm" variant="secondary" onClick={pickCustom}>
            {action}
          </Button>
        </div>
        {error && <p className="text-xs text-danger">{t("mail.later.pastTime")}</p>}
      </div>
    </div>
  );
}

/** Snoozes emails until a time: they leave the folder until then. */
export async function snooze(accountId: string, emails: Email[], until: Date | null) {
  const update: Record<string, unknown> = {};
  for (const e of emails) update[e.id] = { snoozedUntil: until ? utcDate(until) : null };
  if (Object.keys(update).length) checkSet(await call("Email/set", { accountId, update }));
}

/** The reader's Snooze button: snoozes the thread's messages in this folder. */
export function SnoozeButton({ accountId, emails, onDone, onError }: { accountId: string; emails: Email[]; onDone: () => void; onError: (msg: string) => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { zone } = useZone();
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<IconButton aria-label={t("mail.snooze.action")} title={t("mail.snooze.action")} />}>
        <AlarmClock className="size-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80 rounded-xl border-line/80 p-2 shadow-lg">
        <TimePicker
          title={t("mail.snooze.until")}
          presets={snoozePresets(new Date(), zone)}
          labels="mail.snooze.presets"
          action={t("mail.snooze.action")}
          onPick={(at) => {
            setOpen(false);
            void snooze(accountId, emails, at)
              .then(() => {
                invalidateAccount(client, accountId);
                onDone();
              })
              .catch(() => onError(t("mail.actionFailed")));
          }}
        />
      </PopoverContent>
    </Popover>
  );
}

interface Pending {
  submissionId: string;
  emailId: string;
  sendAt: string;
}

/**
 * Notices above a thread: when its snoozed messages come back, and when
 * its scheduled messages go out, with ways to undo either.
 */
export function ThreadNotices({
  accountId,
  emails,
  roles,
  readOnly,
  onGone,
  onEdit,
}: {
  accountId: string;
  emails: Email[];
  roles: Record<string, string>;
  readOnly: boolean;
  onGone: () => void;
  onEdit: (e: Email) => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { format } = useZone();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const snoozed = emails.filter((e) => roles.snoozed && e.mailboxIds[roles.snoozed]);
  const scheduled = emails.filter((e) => roles.scheduled && e.mailboxIds[roles.scheduled]);
  const snoozedIds = snoozed.map((e) => e.id);
  const scheduledIds = scheduled.map((e) => e.id);

  const until = useQuery({
    queryKey: [jmapKey, accountId, "snoozedUntil", snoozedIds.join(",")],
    enabled: snoozedIds.length > 0,
    queryFn: async () => {
      const res = await call<{ list: { id: string; snoozedUntil: string | null }[] }>("Email/get", { accountId, ids: snoozedIds, properties: ["snoozedUntil"] });
      const times = res.list.map((e) => e.snoozedUntil).filter((x): x is string => !!x).sort();
      return times[0] ?? null;
    },
  });
  const pending = useQuery({
    queryKey: [jmapKey, accountId, "scheduled", scheduledIds.join(",")],
    enabled: scheduledIds.length > 0,
    queryFn: async () => {
      const q = await call<{ ids: string[] }>("EmailSubmission/query", { accountId, filter: { emailIds: scheduledIds, undoStatus: "pending" } });
      if (q.ids.length === 0) return [];
      const g = await call<{ list: { id: string; emailId: string; sendAt: string }[] }>("EmailSubmission/get", { accountId, ids: q.ids, properties: ["emailId", "sendAt"] });
      return g.list.map((s): Pending => ({ submissionId: s.id, emailId: s.emailId, sendAt: s.sendAt }));
    },
  });

  const act = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      invalidateAccount(client, accountId);
    } catch (e) {
      setError(e instanceof JmapError && e.type === "cannotUnsend" ? t("mail.undo.tooLate") : t("mail.actionFailed"));
    } finally {
      setBusy(false);
    }
  };
  const cancel = async (p: Pending) => {
    // The server puts the message back in Drafts.
    checkSet(await call("EmailSubmission/set", { accountId, update: { [p.submissionId]: { undoStatus: "canceled" } } }));
  };

  if (snoozed.length === 0 && scheduled.length === 0) return null;
  const box = "flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border border-line-subtle bg-surface-subtle px-4 py-2.5 text-sm text-ink";
  return (
    <div className="flex flex-col gap-2">
      {snoozed.length > 0 && (
        <div className={box}>
          <Clock className="size-4 shrink-0 text-text2" aria-hidden="true" />
          <span className="min-w-0 flex-1">{until.data ? t("mail.snooze.notice", { time: format(new Date(until.data)) }) : t("mail.snooze.noticeNoTime")}</span>
          {!readOnly && (
            <Button
              size="sm"
              variant="secondary"
              busy={busy}
              onClick={() =>
                void act(async () => {
                  await snooze(accountId, snoozed, null);
                  onGone();
                })
              }
            >
              {t("mail.snooze.unsnooze")}
            </Button>
          )}
        </div>
      )}
      {(pending.data ?? []).map((p) => {
        const email = scheduled.find((e) => e.id === p.emailId);
        return (
          <div key={p.submissionId} className={box}>
            <CalendarClock className="size-4 shrink-0 text-text2" aria-hidden="true" />
            <span className="min-w-0 flex-1">{t("mail.scheduled.notice", { time: format(new Date(p.sendAt)) })}</span>
            {!readOnly && (
              <>
                <Button
                  size="sm"
                  variant="secondary"
                  busy={busy}
                  onClick={() =>
                    void act(async () => {
                      await cancel(p);
                      if (email) onEdit(email);
                      onGone();
                    })
                  }
                >
                  {t("mail.scheduled.edit")}
                </Button>
                <Button size="sm" variant="ghost" busy={busy} onClick={() => void act(async () => cancel(p).then(onGone))}>
                  {t("mail.scheduled.cancel")}
                </Button>
              </>
            )}
          </div>
        );
      })}
      {error && <p className="text-sm text-danger">{error}</p>}
    </div>
  );
}
