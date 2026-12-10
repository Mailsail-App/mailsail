import { describe, expect, it } from "vitest";

import { parseAddresses } from "./jmap";
import { parseSearch, tokenize } from "./search";

describe("search syntax", () => {
  it("keeps quoted phrases together", () => {
    expect(tokenize('subject:"q3 plan" hello "two words"')).toEqual(["subject:q3 plan", "hello", "two words"]);
  });

  it("turns operators into filter conditions", () => {
    const { filter } = parseSearch("from:ana to:team@northquay.co has:attachment is:unread budget 预算");
    expect(filter).toEqual({
      operator: "AND",
      conditions: [{ from: "ana" }, { to: "team@northquay.co" }, { hasAttachment: true }, { notKeyword: "$seen" }, { text: "budget 预算" }],
    });
  });

  it("reads date ranges as whole days", () => {
    expect(parseSearch("after:2026-11-01 before:2026-12-01").filter).toEqual({
      operator: "AND",
      conditions: [{ after: "2026-11-02T00:00:00Z" }, { before: "2026-12-01T00:00:00Z" }],
    });
  });

  it("uses a single condition alone, and nothing for an empty query", () => {
    expect(parseSearch("is:starred").filter).toEqual({ hasKeyword: "$flagged" });
    expect(parseSearch("   ").filter).toBeNull();
  });

  it("searches unknown operators and bad dates as text", () => {
    expect(parseSearch("label:x before:soon").filter).toEqual({ text: "label:x before:soon" });
  });

  it("limits to a folder with in:", () => {
    const r = parseSearch("in:archive invoice", { archive: "m1" });
    expect(r.role).toBe("archive");
    expect(r.filter).toEqual({ operator: "AND", conditions: [{ inMailbox: "m1" }, { text: "invoice" }] });
  });
});

describe("address parsing", () => {
  it("reads names, quotes and plain addresses", () => {
    expect(parseAddresses('Ana <ana@example.org>, "Lee, Sam" <sam@example.org>; bob@example.org, nope')).toEqual({
      list: [
        { name: "Ana", email: "ana@example.org" },
        { name: "Lee, Sam", email: "sam@example.org" },
        { name: null, email: "bob@example.org" },
      ],
      invalid: ["nope"],
    });
  });
});
