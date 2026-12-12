/**
 * Times for "Send later" and "Snooze", worked out in the user's time zone
 * rather than the browser's.
 */

export interface WallClock {
  year: number;
  month: number; // 1-12
  day: number;
  hour: number;
  minute: number;
  second: number;
  /** 0 = Sunday … 6 = Saturday */
  weekday: number;
}

const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const formatters = new Map<string, Intl.DateTimeFormat>();

/** The user's time zone: the one in their settings, else the browser's. */
export function userZone(pref: string | undefined): string {
  return pref || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

/** The date and time an instant shows on a clock in a time zone. */
export function wallClock(at: Date, zone: string): WallClock {
  let f = formatters.get(zone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: zone,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
      weekday: "short",
    });
    formatters.set(zone, f);
  }
  const parts: Record<string, string> = {};
  for (const p of f.formatToParts(at)) parts[p.type] = p.value;
  return {
    year: Number(parts.year),
    month: Number(parts.month),
    day: Number(parts.day),
    hour: Number(parts.hour) % 24,
    minute: Number(parts.minute),
    second: Number(parts.second),
    weekday: weekdays.indexOf(parts.weekday ?? "Sun"),
  };
}

/** How far a time zone is ahead of UTC at an instant, in milliseconds. */
function offset(at: number, zone: string): number {
  const w = wallClock(new Date(at), zone);
  return Date.UTC(w.year, w.month - 1, w.day, w.hour, w.minute, w.second) - Math.floor(at / 1000) * 1000;
}

/**
 * The instant a clock in a time zone shows a date and time. Day and month
 * may overflow (day 32 is the 1st of the next month). A time skipped by a
 * daylight-saving change comes out an hour later.
 */
export function zonedTime(zone: string, year: number, month: number, day: number, hour: number, minute = 0): Date {
  const guess = Date.UTC(year, month - 1, day, hour, minute);
  const first = offset(guess, zone);
  let at = guess - first;
  const second = offset(at, zone);
  // Near a change the first guess used the wrong side's offset; in a
  // skipped hour neither side fits, and the earlier offset moves it on.
  if (second !== first && offset(guess - second, zone) === second) at = guess - second;
  return new Date(at);
}

/** A day some days from the one an instant falls on, at a time of day. */
function dayAt(now: Date, zone: string, days: number, hour: number): Date {
  const w = wallClock(now, zone);
  return zonedTime(zone, w.year, w.month, w.day + days, hour);
}

export interface Preset {
  key: string;
  at: Date;
}

/** Choices for snoozing: later today, tomorrow, the weekend and next week. */
export function snoozePresets(now: Date, zone: string): Preset[] {
  const w = wallClock(now, zone);
  const out: Preset[] = [];
  if (w.hour < 17) out.push({ key: "laterToday", at: dayAt(now, zone, 0, 18) });
  out.push({ key: "tomorrow", at: dayAt(now, zone, 1, 8) });
  // Saturday morning, unless it is already the weekend.
  if (w.weekday >= 1 && w.weekday <= 4) out.push({ key: "weekend", at: dayAt(now, zone, 6 - w.weekday, 8) });
  out.push({ key: "nextWeek", at: dayAt(now, zone, ((8 - w.weekday) % 7) || 7, 8) });
  return out;
}

/** Choices for sending later: tomorrow morning or afternoon, and Monday. */
export function sendPresets(now: Date, zone: string): Preset[] {
  const w = wallClock(now, zone);
  const out: Preset[] = [
    { key: "tomorrowMorning", at: dayAt(now, zone, 1, 8) },
    { key: "tomorrowAfternoon", at: dayAt(now, zone, 1, 13) },
  ];
  // Next Monday, when that is not tomorrow.
  const toMonday = ((8 - w.weekday) % 7) || 7;
  if (toMonday > 1) out.push({ key: "monday", at: dayAt(now, zone, toMonday, 9) });
  return out;
}

const pad = (n: number) => String(n).padStart(2, "0");

/** The value of a datetime-local input showing an instant in a time zone. */
export function toLocalInput(at: Date, zone: string): string {
  const w = wallClock(at, zone);
  return `${w.year}-${pad(w.month)}-${pad(w.day)}T${pad(w.hour)}:${pad(w.minute)}`;
}

/** The instant a datetime-local input's value means in a time zone. */
export function fromLocalInput(value: string, zone: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value);
  if (!m) return null;
  return zonedTime(zone, Number(m[1]), Number(m[2]), Number(m[3]), Number(m[4]), Number(m[5]));
}

/** An instant as a JMAP UTCDate, to the second. */
export function utcDate(at: Date): string {
  return at.toISOString().replace(/\.\d{3}Z$/, "Z");
}
