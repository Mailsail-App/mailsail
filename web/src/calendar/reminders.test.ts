import { describe, expect, it } from "vitest";

import type { CalEvent } from "./api";
import { dueReminders } from "./reminders";

const ev = (start: string, alarms: number[], extra: Partial<CalEvent> = {}): CalEvent => ({
  calendar_id: "c",
  name: "e.ics",
  uid: "u",
  etag: "x",
  start,
  end: start,
  all_day: false,
  time_zone: "",
  summary: "S",
  location: "",
  description: "",
  status: "",
  recurring: false,
  attendees: [],
  alarms,
  read_only: false,
  ...extra,
});

describe("dueReminders", () => {
  it("lists reminders in the window, soonest first", () => {
    const now = Date.parse("2025-03-01T10:00:00Z");
    const out = dueReminders(
      [ev("2025-03-01T12:00:00Z", [10, 180]), ev("2025-03-01T10:30:00Z", [15]), ev("2025-03-03T10:00:00Z", [5]), ev("2025-03-01T11:00:00Z", [5], { status: "CANCELLED" })],
      now,
      now + 26 * 3_600_000,
    );
    expect(out.map((r) => new Date(r.at).toISOString())).toEqual(["2025-03-01T10:15:00.000Z", "2025-03-01T11:50:00.000Z"]);
  });
});
