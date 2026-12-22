import { expect, test } from "vitest";

import { dayStart, firstDay, lastDay } from "./autoReplyDays";

test("the last day is covered whole", () => {
  const until = dayStart("2026-12-31", 1)!;
  expect(new Date(until)).toEqual(new Date(2027, 0, 1));
  expect(lastDay(until)).toBe("2026-12-31");
});

test("days come back as they were picked, over a clock change too", () => {
  for (const d of ["2026-01-01", "2026-03-29", "2026-10-25", "2028-02-29"]) {
    expect(firstDay(dayStart(d))).toBe(d);
    expect(lastDay(dayStart(d, 1))).toBe(d);
  }
});

test("no day is no moment", () => {
  expect(dayStart("")).toBeNull();
  expect(firstDay(null)).toBe("");
  expect(lastDay(null)).toBe("");
});
