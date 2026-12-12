import { describe, expect, it } from "vitest";

import { parseLine } from "./api";

describe("parseLine", () => {
  it("reads data lines as events", () => {
    expect(parseLine('data: {"type":"text","text":"Hi"}')).toEqual({ type: "text", text: "Hi" });
    expect(parseLine('data:{"type":"done"}')).toEqual({ type: "done" });
  });

  it("skips everything else", () => {
    expect(parseLine("")).toBeNull();
    expect(parseLine(": keep-alive")).toBeNull();
    expect(parseLine("event: text")).toBeNull();
    expect(parseLine("data: not json")).toBeNull();
    expect(parseLine('data: {"text":"no type"}')).toBeNull();
  });
});
