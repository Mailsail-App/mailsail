/**
 * The days an auto-reply runs, in the reader's time zone. The server keeps
 * two moments: the start of the first day, and the end of the last, which is
 * the start of the day after.
 */

const day = (d: Date) => `${String(d.getFullYear()).padStart(4, "0")}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

export const firstDay = (iso: string | null) => (iso ? day(new Date(iso)) : "");

export const lastDay = (iso: string | null) => (iso ? day(new Date(new Date(iso).getTime() - 1)) : "");

/** Midnight at the start of a day ("2026-12-24"), or of one `later`, for the server. */
export function dayStart(value: string, later = 0): string | null {
  const [y, m, d] = value.split("-").map(Number);
  if (!y || !m || !d) return null;
  return new Date(y, m - 1, d + later).toISOString().replace(".000Z", "Z");
}
