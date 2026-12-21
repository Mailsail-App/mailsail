/**
 * Calendar date arithmetic in the viewer's time zone. Days are "YYYY-MM-DD"
 * keys in that zone; instants are Dates.
 */

export type View = "day" | "week" | "month";

export interface Parts {
  year: number;
  month: number; // 1-12
  day: number;
  hour: number;
  minute: number;
}

const partsCache = new Map<string, Intl.DateTimeFormat>();

function formatter(tz: string): Intl.DateTimeFormat {
  let f = partsCache.get(tz);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: tz || undefined,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
    });
    partsCache.set(tz, f);
  }
  return f;
}

/** The wall-clock parts of an instant in a zone ("" = the browser's). */
export function zoned(d: Date, tz: string): Parts {
  const out: Record<string, number> = {};
  for (const p of formatter(tz).formatToParts(d)) {
    if (p.type !== "literal") out[p.type] = Number(p.value);
  }
  return { year: out.year!, month: out.month!, day: out.day!, hour: out.hour! % 24, minute: out.minute! };
}

/** The instant a wall-clock time in a zone names (the earlier one in a fold). */
export function fromZoned(p: Parts, tz: string): Date {
  const want = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute);
  let guess = want;
  for (let i = 0; i < 3; i++) {
    const got = zoned(new Date(guess), tz);
    const diff = want - Date.UTC(got.year, got.month - 1, got.day, got.hour, got.minute);
    if (diff === 0) break;
    guess += diff;
  }
  return new Date(guess);
}

export function pad(n: number): string {
  return String(n).padStart(2, "0");
}

export function dayKey(p: { year: number; month: number; day: number }): string {
  return `${p.year}-${pad(p.month)}-${pad(p.day)}`;
}

export function parseDay(key: string): { year: number; month: number; day: number } {
  const [y, m, d] = key.split("-").map(Number);
  return { year: y!, month: m!, day: d! };
}

/** The day key of an instant in a zone. */
export function dayOf(d: Date, tz: string): string {
  return dayKey(zoned(d, tz));
}

export function addDays(key: string, n: number): string {
  const { year, month, day } = parseDay(key);
  const t = new Date(Date.UTC(year, month - 1, day + n));
  return dayKey({ year: t.getUTCFullYear(), month: t.getUTCMonth() + 1, day: t.getUTCDate() });
}

export function addMonths(key: string, n: number): string {
  const { year, month } = parseDay(key);
  const t = new Date(Date.UTC(year, month - 1 + n, 1));
  return dayKey({ year: t.getUTCFullYear(), month: t.getUTCMonth() + 1, day: 1 });
}

/** 0 = Sunday. */
export function weekday(key: string): number {
  const { year, month, day } = parseDay(key);
  return new Date(Date.UTC(year, month - 1, day)).getUTCDay();
}

export function daysBetween(a: string, b: string): number {
  const x = parseDay(a);
  const y = parseDay(b);
  return Math.round((Date.UTC(y.year, y.month - 1, y.day) - Date.UTC(x.year, x.month - 1, x.day)) / 86_400_000);
}

export function startOfWeek(key: string, weekStart: number): string {
  return addDays(key, -((weekday(key) - weekStart + 7) % 7));
}

/** The days a view shows around a day. */
export function viewDays(view: View, key: string, weekStart: number): string[] {
  if (view === "day") return [key];
  if (view === "week") {
    const s = startOfWeek(key, weekStart);
    return Array.from({ length: 7 }, (_, i) => addDays(s, i));
  }
  const first = { ...parseDay(key), day: 1 };
  const s = startOfWeek(dayKey(first), weekStart);
  return Array.from({ length: 42 }, (_, i) => addDays(s, i));
}

/** The instant range [from, to) covering the given days in a zone. */
export function rangeOf(days: string[], tz: string): { from: Date; to: Date } {
  const first = parseDay(days[0]!);
  const after = parseDay(addDays(days[days.length - 1]!, 1));
  return { from: fromZoned({ ...first, hour: 0, minute: 0 }, tz), to: fromZoned({ ...after, hour: 0, minute: 0 }, tz) };
}

export function step(view: View, key: string, n: number): string {
  if (view === "day") return addDays(key, n);
  if (view === "week") return addDays(key, 7 * n);
  return addMonths(key, n);
}

/** What the calendar needs of an event occurrence. */
export interface Occurrence {
  start: string;
  end: string;
  all_day: boolean;
}

/**
 * The days an occurrence covers in the zone. All-day events carry their
 * dates in UTC; timed ones that end exactly at midnight do not spill into
 * the next day.
 */
export function daysCovered(o: Occurrence, tz: string): string[] {
  let first: string;
  let last: string;
  if (o.all_day) {
    first = o.start.slice(0, 10);
    last = addDays(o.end.slice(0, 10), -1);
    if (daysBetween(first, last) < 0) last = first;
  } else {
    const s = new Date(o.start);
    const e = new Date(o.end);
    first = dayOf(s, tz);
    const endParts = zoned(e, tz);
    last = dayKey(endParts);
    if (e > s && endParts.hour === 0 && endParts.minute === 0) last = addDays(last, -1);
    if (daysBetween(first, last) < 0) last = first;
  }
  const out: string[] = [];
  for (let k = first; daysBetween(k, last) >= 0 && out.length < 400; k = addDays(k, 1)) out.push(k);
  return out;
}

/** Whether an occurrence goes in the all-day row (all day, or a day or more long). */
export function inAllDayRow(o: Occurrence, tz: string): boolean {
  return o.all_day || daysCovered(o, tz).length > 1;
}

/** Minutes since midnight of an instant in the zone, on a given day (clamped). */
export function minuteOn(d: Date, key: string, tz: string): number {
  const k = dayOf(d, tz);
  if (daysBetween(k, key) > 0) return 0;
  if (daysBetween(k, key) < 0) return 24 * 60;
  const p = zoned(d, tz);
  return p.hour * 60 + p.minute;
}

export interface Placed<T> {
  item: T;
  top: number; // minutes
  height: number; // minutes
  column: number;
  columns: number;
}

/** Lays out one day's timed occurrences side by side where they overlap. */
export function layoutDay<T extends Occurrence>(items: T[], key: string, tz: string): Placed<T>[] {
  const spans = items
    .map((item) => {
      const top = minuteOn(new Date(item.start), key, tz);
      const bottom = Math.max(top + 20, minuteOn(new Date(item.end), key, tz));
      return { item, top, bottom };
    })
    .sort((a, b) => a.top - b.top || b.bottom - a.bottom);
  const out: Placed<T>[] = [];
  let cluster: { item: T; top: number; bottom: number; column: number }[] = [];
  let clusterEnd = -1;
  const flush = () => {
    const columns = Math.max(1, ...cluster.map((c) => c.column + 1));
    for (const c of cluster) out.push({ item: c.item, top: c.top, height: c.bottom - c.top, column: c.column, columns });
    cluster = [];
  };
  for (const s of spans) {
    if (s.top >= clusterEnd && cluster.length) flush();
    const used = new Set(cluster.filter((c) => c.bottom > s.top).map((c) => c.column));
    let column = 0;
    while (used.has(column)) column++;
    cluster.push({ ...s, column });
    clusterEnd = Math.max(clusterEnd, s.bottom);
  }
  if (cluster.length) flush();
  return out;
}

export type Repeat = "" | "DAILY" | "WEEKLY" | "MONTHLY" | "YEARLY" | "WEEKDAYS" | "custom";

/** The simple repeat choice a rule corresponds to. */
export function repeatOf(rrule: string): Repeat {
  if (!rrule) return "";
  if (rrule === "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR") return "WEEKDAYS";
  const m = /^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)$/.exec(rrule);
  return m ? (m[1] as Repeat) : "custom";
}

export function ruleOf(repeat: Repeat, current: string): string {
  if (repeat === "custom") return current;
  if (repeat === "WEEKDAYS") return "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR";
  return repeat ? `FREQ=${repeat}` : "";
}

/** "YYYY-MM-DDTHH:MM" for a datetime-local input. */
export function localInput(d: Date, tz: string): string {
  const p = zoned(d, tz);
  return `${dayKey(p)}T${pad(p.hour)}:${pad(p.minute)}`;
}

export function fromLocalInput(v: string, tz: string): Date {
  const [date, time = "00:00"] = v.split("T");
  const [h, m] = time.split(":").map(Number);
  return fromZoned({ ...parseDay(date!), hour: h ?? 0, minute: m ?? 0 }, tz);
}

/** The browser's zone, or UTC when it cannot say. */
export function browserZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

/** A busy stretch, as free/busy answers give it. */
export interface Busy {
  start: string;
  end: string;
}

/** Whether [start, end) overlaps any busy stretch. */
export function overlaps(busy: Busy[], start: Date, end: Date): boolean {
  return busy.some((b) => new Date(b.start) < end && new Date(b.end) > start);
}

/**
 * The first slot of a meeting's length, on a working day between the
 * working hours in the zone, when nobody is busy: from `after`, in steps of
 * half an hour, up to `until`. Null when there is none.
 */
export function findSlot(
  busy: Busy[],
  after: Date,
  until: Date,
  minutes: number,
  tz: string,
  hours: { from: number; to: number } = { from: 8, to: 18 },
): Date | null {
  const stepMs = 30 * 60_000;
  let t = new Date(Math.ceil(after.getTime() / stepMs) * stepMs);
  for (; t < until; t = new Date(t.getTime() + stepMs)) {
    const p = zoned(t, tz);
    const day = weekday(dayKey(p));
    if (day === 0 || day === 6) continue;
    const begin = p.hour * 60 + p.minute;
    if (begin < hours.from * 60 || begin + minutes > hours.to * 60) continue;
    const end = new Date(t.getTime() + minutes * 60_000);
    if (end > until) break;
    if (!overlaps(busy, t, end)) return t;
  }
  return null;
}
