import { describe, expect, it } from "vitest";

import { fromLocalInput, sendPresets, snoozePresets, toLocalInput, utcDate, wallClock, zonedTime } from "./when";

describe("zonedTime", () => {
  it("finds the instant a clock in a zone shows", () => {
    expect(utcDate(zonedTime("Asia/Shanghai", 2026, 12, 14, 9))).toBe("2026-12-14T01:00:00Z");
    expect(utcDate(zonedTime("America/New_York", 2026, 12, 14, 9))).toBe("2026-12-14T14:00:00Z");
    expect(utcDate(zonedTime("America/New_York", 2026, 7, 14, 9))).toBe("2026-07-14T13:00:00Z");
    expect(utcDate(zonedTime("UTC", 2026, 12, 32, 8))).toBe("2027-01-01T08:00:00Z");
  });

  it("moves a time skipped by daylight saving an hour on", () => {
    // 02:30 does not exist in New York on 8 March 2026.
    expect(wallClock(zonedTime("America/New_York", 2026, 3, 8, 2, 30), "America/New_York").hour).toBe(3);
  });
});

describe("presets", () => {
  // Saturday 12 December 2026, 10:00 in Shanghai.
  const saturday = new Date("2026-12-12T02:00:00Z");
  // Wednesday 9 December 2026, 15:00 in Shanghai.
  const wednesday = new Date("2026-12-09T07:00:00Z");

  it("offers snooze times in the user's zone", () => {
    expect(snoozePresets(wednesday, "Asia/Shanghai").map((p) => [p.key, toLocalInput(p.at, "Asia/Shanghai")])).toEqual([
      ["laterToday", "2026-12-09T18:00"],
      ["tomorrow", "2026-12-10T08:00"],
      ["weekend", "2026-12-12T08:00"],
      ["nextWeek", "2026-12-14T08:00"],
    ]);
    // On a Saturday there is no "this weekend".
    expect(snoozePresets(saturday, "Asia/Shanghai").map((p) => p.key)).toEqual(["laterToday", "tomorrow", "nextWeek"]);
  });

  it("offers send times, with Monday unless that is tomorrow", () => {
    expect(sendPresets(saturday, "Asia/Shanghai").map((p) => [p.key, toLocalInput(p.at, "Asia/Shanghai")])).toEqual([
      ["tomorrowMorning", "2026-12-13T08:00"],
      ["tomorrowAfternoon", "2026-12-13T13:00"],
      ["monday", "2026-12-14T09:00"],
    ]);
    const sunday = new Date("2026-12-13T02:00:00Z");
    expect(sendPresets(sunday, "Asia/Shanghai").map((p) => p.key)).toEqual(["tomorrowMorning", "tomorrowAfternoon"]);
  });
});

describe("datetime-local values", () => {
  it("round-trip in a zone", () => {
    const at = fromLocalInput("2026-12-24T17:45", "Europe/London");
    expect(at && utcDate(at)).toBe("2026-12-24T17:45:00Z");
    expect(toLocalInput(at!, "Asia/Tokyo")).toBe("2026-12-25T02:45");
    expect(fromLocalInput("", "UTC")).toBeNull();
  });
});
