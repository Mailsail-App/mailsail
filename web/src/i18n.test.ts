import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { detectLanguage, languages, weekStartOf } from "./i18n";
import { compare, flatten } from "./locales/compare";
import en from "./locales/en.json";

const dir = join(__dirname, "locales");
const locales = readdirSync(dir)
  .filter((f) => f.endsWith(".json"))
  .map((f) => f.replace(/\.json$/, ""));

function read(lang: string): object {
  return JSON.parse(readFileSync(join(dir, `${lang}.json`), "utf8")) as object;
}

describe("translations", () => {
  it("every language in the picker has a file, and every file is in the picker", () => {
    expect([...locales].sort()).toEqual([...languages].sort());
  });

  it("every language names every language", () => {
    for (const lang of languages) {
      expect(Object.keys(en.language)).toContain(lang);
    }
  });

  it("English has no blank text", () => {
    for (const v of flatten(en).values()) expect(v.trim()).not.toBe("");
  });

  // A new key in en.json fails here until every language has it: run `pnpm i18n:missing`.
  for (const lang of locales.filter((l) => l !== "en")) {
    it(`${lang} has exactly the keys of en.json, with the same placeholders`, () => {
      expect(compare(en, read(lang), lang)).toEqual({ missing: [], extra: [], placeholders: [], empty: [] });
    });
  }
});

describe("detectLanguage", () => {
  it("prefers the stored choice", () => {
    expect(detectLanguage("zh", ["en-US"])).toBe("zh");
    expect(detectLanguage("en", ["zh-CN"])).toBe("en");
    expect(detectLanguage("pt-BR", ["en-US"])).toBe("pt-BR");
  });

  it("falls back to the browser languages in order", () => {
    expect(detectLanguage(null, ["zh-CN", "en"])).toBe("zh");
    expect(detectLanguage(null, ["fr-FR", "en-GB"])).toBe("fr");
    expect(detectLanguage(null, ["nl-NL", "de-AT"])).toBe("de");
    expect(detectLanguage(null, ["ja"])).toBe("ja");
    expect(detectLanguage(null, ["ko-KR"])).toBe("ko");
    expect(detectLanguage(null, ["ru-RU"])).toBe("ru");
    expect(detectLanguage(null, ["tr-TR"])).toBe("tr");
    expect(detectLanguage(null, ["es-MX"])).toBe("es");
    expect(detectLanguage(null, ["it-IT"])).toBe("it");
  });

  it("maps Traditional Chinese and Portuguese variants", () => {
    expect(detectLanguage(null, ["zh-TW"])).toBe("zh-TW");
    expect(detectLanguage(null, ["zh-Hant-HK"])).toBe("zh-TW");
    expect(detectLanguage(null, ["zh-HK"])).toBe("zh-TW");
    expect(detectLanguage(null, ["zh-Hans-SG"])).toBe("zh");
    expect(detectLanguage(null, ["pt-BR"])).toBe("pt-BR");
    expect(detectLanguage(null, ["pt-PT"])).toBe("pt-BR");
  });

  it("defaults to English", () => {
    expect(detectLanguage(null, ["nl-NL", "sv"])).toBe("en");
    expect(detectLanguage("klingon", [])).toBe("en");
  });
});

describe("weekStartOf", () => {
  it("starts the week on Sunday or Monday by language", () => {
    expect(weekStartOf("en")).toBe(0);
    expect(weekStartOf("ja")).toBe(0);
    expect(weekStartOf("zh")).toBe(1);
    expect(weekStartOf("de")).toBe(1);
  });
});
