import { describe, expect, it } from "vitest";

import { dayKey, groupByDay, rulesOf, setDay, slugify, validRules, weekdayName } from "./model";

describe("booking slots", () => {
  it("groups start times by the visitor's day", () => {
    const slots = ["2026-03-02T23:30:00Z", "2026-03-02T14:00:00Z", "2026-03-03T01:00:00Z"];
    expect(groupByDay(slots, "UTC")).toEqual([
      { day: "2026-03-02", slots: ["2026-03-02T14:00:00Z", "2026-03-02T23:30:00Z"] },
      { day: "2026-03-03", slots: ["2026-03-03T01:00:00Z"] },
    ]);
    // In Shanghai (UTC+8) the late one moves to 3 March.
    expect(groupByDay(slots, "Asia/Shanghai")).toEqual([
      { day: "2026-03-02", slots: ["2026-03-02T14:00:00Z"] },
      { day: "2026-03-03", slots: ["2026-03-02T23:30:00Z", "2026-03-03T01:00:00Z"] },
    ]);
    // Across a DST change the day boundary moves with the zone.
    expect(dayKey(new Date("2026-03-09T04:30:00Z"), "America/New_York")).toBe("2026-03-09");
    expect(dayKey(new Date("2026-03-02T04:30:00Z"), "America/New_York")).toBe("2026-03-01");
  });
});

describe("availability rules", () => {
  it("edits one weekday at a time", () => {
    const rules = [
      { day: 1, start: "09:00", end: "12:00" },
      { day: 2, start: "09:00", end: "17:00" },
    ];
    const next = setDay(rules, 1, [
      { day: 1, start: "13:00", end: "17:00" },
      { day: 1, start: "08:00", end: "11:00" },
    ]);
    expect(rulesOf(next, 1).map((r) => r.start)).toEqual(["08:00", "13:00"]);
    expect(rulesOf(next, 2)).toHaveLength(1);
    expect(validRules(next)).toBe(true);
    expect(validRules([{ day: 3, start: "12:00", end: "09:00" }])).toBe(false);
    expect(weekdayName(0, "en")).toBe("Sunday");
    expect(weekdayName(1, "en")).toBe("Monday");
  });

  it("makes link handles", () => {
    expect(slugify("Intro call")).toBe("intro-call");
    expect(slugify("  Café — 30 min!  ")).toBe("cafe-30-min");
  });
});
