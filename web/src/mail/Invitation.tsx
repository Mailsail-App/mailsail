import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api, ApiError, errorText } from "../api";
import { refreshCalendar, type Invitation } from "../calendar/api";
import { Alert, Button, Chip, cx, type ChipTone } from "../ui";

const tones: Record<string, ChipTone> = { ACCEPTED: "pass", DECLINED: "missing", TENTATIVE: "mismatch" };

/** Whether a message's attachments include a calendar invitation. */
export function hasCalendarPart(parts: { type?: string; name?: string | null }[] | undefined): boolean {
  return (parts ?? []).some((p) => {
    const type = (p.type ?? "").toLowerCase();
    return type === "text/calendar" || type === "application/ics" || (p.name ?? "").toLowerCase().endsWith(".ics");
  });
}

/** The invitation, reply or cancellation in a message, with answer buttons. */
export function InvitationCard({ emailId, timeZone }: { emailId: string; timeZone: string }) {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const key = ["invitation", emailId];
  const inv = useQuery({
    queryKey: key,
    queryFn: () => api<Invitation>("GET", `/mail/messages/${emailId}/invitation`),
    retry: (n, err) => !(err instanceof ApiError && err.status === 404) && n < 2,
  });
  const answer = useMutation({
    mutationFn: (status: string) => api<Invitation>("POST", `/mail/messages/${emailId}/invitation`, { status }),
    onSuccess: (v) => {
      client.setQueryData(key, v);
      refreshCalendar(client);
    },
  });
  if (!inv.data) return null;
  const v = inv.data;

  const when = (() => {
    if (!v.start || !v.end) return "";
    const s = new Date(v.start);
    const e = new Date(v.end);
    if (v.all_day) {
      const f = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "full", timeZone: "UTC" });
      const last = new Date(e.getTime() - 86_400_000);
      return last > s ? `${f.format(s)} – ${f.format(last)}` : f.format(s);
    }
    const f = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "full", timeStyle: "short", timeZone: timeZone || undefined });
    const g = new Intl.DateTimeFormat(i18n.resolvedLanguage, { timeStyle: "short", timeZone: timeZone || undefined });
    return `${f.format(s)} – ${g.format(e)}`;
  })();

  const heading =
    v.method === "REPLY" && v.reply
      ? t(`invitation.replied.${(v.reply.status || "NEEDS-ACTION").replace("-", "_")}`, { name: v.reply.name || v.reply.email, defaultValue: v.reply.status })
      : v.cancelled
        ? t("invitation.cancelled")
        : t("invitation.invited", { name: v.organizer.name || v.organizer.email });
  const current = answer.data?.status ?? v.status;

  return (
    <section aria-label={t("invitation.label")} className={cx("flex flex-col gap-3 rounded-card border px-5 py-4", v.cancelled ? "border-red-200 bg-red-50/60 dark:border-red-500/30 dark:bg-red-500/10" : "border-blue-200 bg-sail-tint dark:border-blue-400/25 dark:bg-blue-500/10")}>
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex size-11 shrink-0 flex-col items-center justify-center rounded-button bg-white text-sail-deep shadow-sm" aria-hidden="true">
          <span className="text-[10px] font-bold uppercase leading-none">
            {v.start ? new Intl.DateTimeFormat(i18n.resolvedLanguage, { month: "short", timeZone: v.all_day ? "UTC" : timeZone || undefined }).format(new Date(v.start)) : ""}
          </span>
          <span className="text-lg font-bold leading-tight">
            {v.start ? new Intl.DateTimeFormat(i18n.resolvedLanguage, { day: "numeric", timeZone: v.all_day ? "UTC" : timeZone || undefined }).format(new Date(v.start)) : ""}
          </span>
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-[13px] text-text2">{heading}</p>
          <h3 className={cx("text-[17px] font-bold", v.cancelled && "line-through")}>{v.summary || t("calendar.untitled")}</h3>
          <p className="text-sm">
            {when}
            {v.recurring && <span className="text-text2"> · {t("invitation.repeats")}</span>}
          </p>
          {v.location && <p className="text-sm text-text2">{v.location}</p>}
        </div>
        {v.in_calendar && <Chip tone="info">{t("invitation.inCalendar")}</Chip>}
      </div>
      {v.outdated && <p className="text-[13px] text-text2">{t("invitation.outdated")}</p>}
      {v.method === "REQUEST" && !v.cancelled && v.me && (
        <div className="flex flex-wrap items-center gap-2">
          <span className="mr-1 text-sm font-semibold">{t("invitation.going")}</span>
          {(["ACCEPTED", "TENTATIVE", "DECLINED"] as const).map((s) => (
            <Button
              key={s}
              size="sm"
              variant={current === s ? "primary" : "secondary"}
              aria-pressed={current === s}
              busy={answer.isPending && answer.variables === s}
              disabled={answer.isPending}
              onClick={() => answer.mutate(s)}
            >
              {t(`invitation.answer.${s}`)}
            </Button>
          ))}
          {current && current !== "NEEDS-ACTION" && <Chip tone={tones[current] ?? "neutral"}>{t(`calendar.partstat.${current.replace("-", "_")}`, { defaultValue: current })}</Chip>}
        </div>
      )}
      {answer.isError && <Alert>{errorText(t, answer.error)}</Alert>}
    </section>
  );
}
