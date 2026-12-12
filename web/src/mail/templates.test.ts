import { describe, expect, it } from "vitest";

import { applyTemplate } from "./templates";

const tpl = { subject: "Welcome aboard", body: "Glad to have you." };

describe("applyTemplate", () => {
  it("fills an empty message", () => {
    expect(applyTemplate("", "  ", 0, tpl)).toEqual({ subject: "Welcome aboard", body: "Glad to have you.", cursor: 17 });
  });

  it("keeps a subject and inserts at the cursor", () => {
    expect(applyTemplate("Re: hi", "Hi,\n\n> quoted", 4, tpl)).toEqual({ subject: "Re: hi", body: "Hi,\nGlad to have you.\n> quoted", cursor: 21 });
    expect(applyTemplate("x", "abc", 99, tpl).body).toBe("abcGlad to have you.");
  });
});
