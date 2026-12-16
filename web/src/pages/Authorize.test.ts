import { describe, expect, it } from "vitest";

import { suggest } from "./Authorize";

describe("suggest", () => {
  it("never suggests sending or adding events", () => {
    expect(suggest(["mail:read", "mail:draft", "mail", "calendar:read", "calendar"])).toEqual({ mail: "mail:draft", calendar: "calendar:read" });
    expect(suggest(["mail"])).toEqual({ mail: "mail:draft", calendar: "" });
  });
  it("suggests no more than the app asked for", () => {
    expect(suggest(["mail:read"])).toEqual({ mail: "mail:read", calendar: "" });
    expect(suggest(["calendar"])).toEqual({ mail: "", calendar: "calendar:read" });
  });
  it("has a suggestion for apps that do not say", () => {
    expect(suggest([])).toEqual({ mail: "mail:draft", calendar: "calendar:read" });
  });
});
