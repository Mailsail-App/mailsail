import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";

import { api } from "../api";
import type { CalEvent } from "./api";

const window_ = 26 * 3_600_000;

/** When each reminder of the occurrences is due, soonest first. */
export function dueReminders(events: CalEvent[], now: number, until: number): { at: number; key: string; event: CalEvent }[] {
  const out: { at: number; key: string; event: CalEvent }[] = [];
  for (const e of events) {
    if (e.status === "CANCELLED") continue;
    const start = new Date(e.start).getTime();
    for (const m of e.alarms) {
      const at = start - m * 60_000;
      if (at > now - 60_000 && at <= until) out.push({ at, key: `${e.calendar_id}/${e.name}/${e.recurrence_id ?? ""}/${m}`, event: e });
    }
  }
  return out.sort((a, b) => a.at - b.at);
}

/**
 * Shows browser notifications for event reminders while the app is open
 * and the user allowed notifications.
 */
export function useReminders() {
  const { t, i18n } = useTranslation();
  const granted = typeof Notification !== "undefined" && Notification.permission === "granted";
  const upcoming = useQuery({
    queryKey: ["calendar-reminders"],
    enabled: granted,
    refetchInterval: 5 * 60_000,
    queryFn: () => {
      const from = new Date(Date.now() - 60_000);
      const to = new Date(Date.now() + window_ + 28 * 86_400_000); // reminders up to four weeks ahead of the event
      return api<CalEvent[]>("GET", `/calendars/events?from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}`);
    },
  });
  const shown = useRef(new Set<string>());

  useEffect(() => {
    if (!granted || !upcoming.data) return;
    const now = Date.now();
    const timers = dueReminders(upcoming.data, now, now + window_)
      .filter((r) => !shown.current.has(r.key))
      .map((r) =>
        setTimeout(() => {
          if (shown.current.has(r.key)) return;
          shown.current.add(r.key);
          const when = r.event.all_day
            ? t("calendar.allDay")
            : new Intl.DateTimeFormat(i18n.resolvedLanguage, { timeStyle: "short" }).format(new Date(r.event.start));
          new Notification(r.event.summary || t("calendar.untitled"), { body: [when, r.event.location].filter(Boolean).join(" · "), tag: r.key });
        }, Math.max(0, r.at - now)),
      );
    return () => timers.forEach(clearTimeout);
  }, [granted, upcoming.data, t, i18n.resolvedLanguage]);
}
