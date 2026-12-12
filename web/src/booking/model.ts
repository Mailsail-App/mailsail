import { pad, zoned } from "../calendar/model";
import type { Rule, TypeInput } from "./api";

/** The visitor's own time zone, as the browser knows it. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** A date's day in a zone, as "YYYY-MM-DD". */
export function dayKey(d: Date, tz: string): string {
  const p = zoned(d, tz);
  return `${p.year}-${pad(p.month)}-${pad(p.day)}`;
}

/** Start times grouped by their day in the visitor's zone, in order. */
export function groupByDay(slots: string[], tz: string): { day: string; slots: string[] }[] {
  const out: { day: string; slots: string[] }[] = [];
  for (const s of [...slots].sort()) {
    const day = dayKey(new Date(s), tz);
    const last = out[out.length - 1];
    if (last && last.day === day) last.slots.push(s);
    else out.push({ day, slots: [s] });
  }
  return out;
}

/** The time of an instant in a zone, such as "09:30" or "9:30 AM". */
export function timeIn(iso: string, tz: string, lang?: string): string {
  return new Intl.DateTimeFormat(lang, { timeZone: tz, hour: "numeric", minute: "2-digit" }).format(new Date(iso));
}

/** A day key ("2026-03-02") written out, such as "Monday, March 2". */
export function dayLabel(day: string, lang?: string): string {
  const [y, m, d] = day.split("-").map(Number);
  return new Intl.DateTimeFormat(lang, { timeZone: "UTC", weekday: "long", month: "long", day: "numeric" }).format(new Date(Date.UTC(y!, m! - 1, d!, 12)));
}

/** An instant's date and time in a zone, written out. */
export function whenIn(iso: string, tz: string, lang?: string): string {
  return new Intl.DateTimeFormat(lang, { timeZone: tz, weekday: "long", year: "numeric", month: "long", day: "numeric", hour: "numeric", minute: "2-digit" }).format(
    new Date(iso),
  );
}

/** The weekdays in display order, Monday first. */
export const weekdays = [1, 2, 3, 4, 5, 6, 0];

/** A weekday's name, 0 being Sunday. */
export function weekdayName(day: number, lang?: string): string {
  // 4 January 1970 was a Sunday.
  return new Intl.DateTimeFormat(lang, { timeZone: "UTC", weekday: "long" }).format(new Date(Date.UTC(1970, 0, 4 + day, 12)));
}

/** The rules of one weekday, in order. */
export function rulesOf(rules: Rule[], day: number): Rule[] {
  return rules.filter((r) => r.day === day).sort((a, b) => a.start.localeCompare(b.start));
}

/** Replaces one weekday's rules. */
export function setDay(rules: Rule[], day: number, next: Rule[]): Rule[] {
  return [...rules.filter((r) => r.day !== day), ...next.map((r) => ({ ...r, day }))].sort((a, b) => a.day - b.day || a.start.localeCompare(b.start));
}

/** Whether every rule has a start before its end. */
export function validRules(rules: Rule[]): boolean {
  return rules.every((r) => /^\d\d:\d\d$/.test(r.start) && /^\d\d:\d\d$/.test(r.end) && r.start < r.end);
}

/** A link handle from a name: "Intro call" → "intro-call". */
export function slugify(s: string): string {
  return s
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);
}

/** A new meeting type: half an hour, weekdays nine to five in the given zone. */
export function newType(tz: string): TypeInput {
  return {
    slug: "",
    name: "",
    description: "",
    location: "",
    duration: 30,
    interval: 0,
    time_zone: tz,
    availability: [1, 2, 3, 4, 5].map((day) => ({ day, start: "09:00", end: "17:00" })),
    buffer_before: 0,
    buffer_after: 0,
    min_notice: 240,
    max_days_ahead: 60,
    daily_limit: 0,
    questions: [],
    enabled: true,
  };
}
