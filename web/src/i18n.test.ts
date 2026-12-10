import { describe, expect, it } from "vitest";

import { detectLanguage } from "./i18n";
import en from "./locales/en.json";
import zh from "./locales/zh.json";

function keys(obj: object, prefix = ""): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === "object" && v !== null ? keys(v, `${prefix}${k}.`) : [`${prefix}${k}`],
  );
}

function values(obj: object): string[] {
  return Object.values(obj).flatMap((v) => (typeof v === "object" && v !== null ? values(v) : [String(v)]));
}

describe("translations", () => {
  it("English and Chinese define exactly the same keys", () => {
    // Plural forms differ by language (Chinese has only "other").
    const base = (obj: object) => [...new Set(keys(obj).map((k) => k.replace(/_(one|other)$/, "")))].sort();
    expect(base(zh)).toEqual(base(en));
  });

  it("no translation is empty", () => {
    for (const v of [...values(en), ...values(zh)]) {
      expect(v.trim()).not.toBe("");
    }
  });
});

describe("detectLanguage", () => {
  it("prefers the stored choice", () => {
    expect(detectLanguage("zh", ["en-US"])).toBe("zh");
    expect(detectLanguage("en", ["zh-CN"])).toBe("en");
  });

  it("falls back to the browser languages in order", () => {
    expect(detectLanguage(null, ["zh-TW", "en"])).toBe("zh");
    expect(detectLanguage(null, ["fr-FR", "en-GB"])).toBe("en");
  });

  it("defaults to English", () => {
    expect(detectLanguage(null, ["fr-FR"])).toBe("en");
    expect(detectLanguage("klingon", [])).toBe("en");
  });
});
