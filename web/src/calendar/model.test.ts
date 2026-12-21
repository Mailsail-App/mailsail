import { describe, expect, it } from "vitest";

import { addDays, addMonths, daysCovered, findSlot, fromLocalInput, fromZoned, inAllDayRow, layoutDay, localInput, overlaps, rangeOf, repeatOf, ruleOf, startOfWeek, viewDays, zoned } from "./model";

describe("zones", () => {
  it("converts wall-clock times both ways, across DST", () => {
    const ny = "America/New_York";
    expect(fromZoned({ year: 2025, month: 3, day: 3, hour: 9, minute: 0 }, ny).toISOString()).toBe("2025-03-03T14:00:00.000Z");
    expect(fromZoned({ year: 2025, month: 3, day: 10, hour: 9, minute: 0 }, ny).toISOString()).toBe("2025-03-10T13:00:00.000Z");
    expect(zoned(new Date("2025-03-10T13:00:00Z"), ny)).toEqual({ year: 2025, month: 3, day: 10, hour: 9, minute: 0 });
    expect(zoned(new Date("2025-01-01T00:30:00Z"), "Asia/Shanghai").hour).toBe(8);
    // 02:30 does not exist on the spring-forward day: it lands an hour on.
    expect(fromZoned({ year: 2025, month: 3, day: 9, hour: 2, minute: 30 }, ny).toISOString()).toBe("2025-03-09T07:30:00.000Z");
    expect(localInput(fromLocalInput("2025-06-01T18:45", "Europe/Berlin"), "Europe/Berlin")).toBe("2025-06-01T18:45");
  });

  it("covers a view's days with instants in the zone", () => {
    const r = rangeOf(["2025-03-09", "2025-03-10"], "America/New_York");
    expect(r.from.toISOString()).toBe("2025-03-09T05:00:00.000Z");
    expect(r.to.toISOString()).toBe("2025-03-11T04:00:00.000Z");
  });
});

describe("days", () => {
  it("adds days and months", () => {
    expect(addDays("2024-02-28", 1)).toBe("2024-02-29");
    expect(addDays("2025-01-01", -1)).toBe("2024-12-31");
    expect(addMonths("2025-01-31", 1)).toBe("2025-02-01");
  });

  it("lays out views", () => {
    expect(startOfWeek("2025-03-12", 0)).toBe("2025-03-09");
    expect(startOfWeek("2025-03-12", 1)).toBe("2025-03-10");
    expect(viewDays("week", "2025-03-12", 1)[6]).toBe("2025-03-16");
    const month = viewDays("month", "2025-03-12", 0);
    expect(month).toHaveLength(42);
    expect(month[0]).toBe("2025-02-23");
  });

  it("knows which days an occurrence covers", () => {
    const tz = "Europe/Berlin";
    expect(daysCovered({ start: "2025-03-20T00:00:00Z", end: "2025-03-22T00:00:00Z", all_day: true }, tz)).toEqual(["2025-03-20", "2025-03-21"]);
    expect(daysCovered({ start: "2025-03-20T21:00:00Z", end: "2025-03-20T23:00:00Z", all_day: false }, tz)).toEqual(["2025-03-20"]);
    expect(daysCovered({ start: "2025-03-20T22:00:00Z", end: "2025-03-21T01:00:00Z", all_day: false }, tz)).toEqual(["2025-03-20", "2025-03-21"]);
    expect(inAllDayRow({ start: "2025-03-20T08:00:00Z", end: "2025-03-20T09:00:00Z", all_day: false }, tz)).toBe(false);
  });
});

describe("layoutDay", () => {
  it("puts overlapping events side by side", () => {
    const ev = (s: string, e: string) => ({ start: `2025-03-20T${s}:00Z`, end: `2025-03-20T${e}:00Z`, all_day: false });
    const out = layoutDay([ev("09:00", "10:00"), ev("09:30", "11:00"), ev("10:00", "10:30"), ev("12:00", "13:00")], "2025-03-20", "UTC");
    expect(out.map((p) => [p.top, p.column, p.columns])).toEqual([
      [540, 0, 2],
      [570, 1, 2],
      [600, 0, 2],
      [720, 0, 1],
    ]);
  });
});

describe("repeat", () => {
  it("maps rules to choices", () => {
    expect(repeatOf("")).toBe("");
    expect(repeatOf("FREQ=WEEKLY")).toBe("WEEKLY");
    expect(repeatOf("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR")).toBe("WEEKDAYS");
    expect(repeatOf("FREQ=WEEKLY;COUNT=3")).toBe("custom");
    expect(ruleOf("custom", "FREQ=WEEKLY;COUNT=3")).toBe("FREQ=WEEKLY;COUNT=3");
    expect(ruleOf("MONTHLY", "")).toBe("FREQ=MONTHLY");
  });
});

describe("finding a time", () => {
  const tz = "Europe/Berlin";
  const at = (v: string) => fromLocalInput(v, tz);
  const busy = (a: string, b: string) => ({ start: at(a).toISOString(), end: at(b).toISOString() });

  it("skips busy stretches, evenings and weekends", () => {
    const list = [busy("2025-06-06T09:00", "2025-06-06T12:15"), busy("2025-06-06T13:00", "2025-06-06T17:00")];
    // Friday 9:00 is taken until 12:15; the hour from 12:30 is too long before 13:00.
    expect(localInput(findSlot(list, at("2025-06-06T09:00"), at("2025-06-20T00:00"), 30, tz)!, tz)).toBe("2025-06-06T12:30");
    // A full hour fits on Friday only from 17:00; an hour and a half not at all.
    expect(localInput(findSlot(list, at("2025-06-06T09:00"), at("2025-06-20T00:00"), 60, tz)!, tz)).toBe("2025-06-06T17:00");
    expect(localInput(findSlot(list, at("2025-06-06T09:00"), at("2025-06-20T00:00"), 90, tz)!, tz)).toBe("2025-06-09T08:00");
    expect(findSlot(list, at("2025-06-06T09:00"), at("2025-06-06T12:00"), 30, tz)).toBeNull();
  });

  it("rounds up to the half hour", () => {
    expect(localInput(findSlot([], at("2025-06-10T10:05"), at("2025-06-11T00:00"), 30, tz)!, tz)).toBe("2025-06-10T10:30");
  });

  it("tells overlap from touching", () => {
    const list = [busy("2025-06-10T10:00", "2025-06-10T11:00")];
    expect(overlaps(list, at("2025-06-10T11:00"), at("2025-06-10T12:00"))).toBe(false);
    expect(overlaps(list, at("2025-06-10T10:59"), at("2025-06-10T12:00"))).toBe(true);
  });
});
