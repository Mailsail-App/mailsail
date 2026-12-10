import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import en from "./en.json";

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx?$/.test(name) && !name.includes(".test.") ? [path] : [];
  });
}

function has(key: string): boolean {
  let node: unknown = en;
  for (const part of key.split(".")) {
    if (typeof node !== "object" || node === null) return false;
    const obj = node as Record<string, unknown>;
    node = obj[part] ?? obj[`${part}_other`];
  }
  return node !== undefined;
}

describe("translation keys used in the code", () => {
  const code = sources(join(__dirname, "..")).map((p) => [p, readFileSync(p, "utf8")] as const);

  it("all exist", () => {
    const missing: string[] = [];
    for (const [path, text] of code) {
      // t("a.b") and t(`a.b.${dynamic}`): check the static prefix.
      for (const m of text.matchAll(/\bt\(\s*(?:[\w.]+\s*\?\s*)?["`]([\w.]+)(\$\{)?/g)) {
        const literal = m[1] ?? "";
        const key = m[2] ? literal.replace(/\.$/, "") : literal;
        if (!has(key)) missing.push(`${path}: ${key}`);
      }
    }
    expect(missing).toEqual([]);
  });

  it("no user-facing text is hard-coded in JSX", () => {
    const offenders: string[] = [];
    for (const [path, text] of code) {
      if (!path.endsWith(".tsx")) continue;
      // Text between tags that contains a word of three or more letters.
      // ("=>" is an arrow function, not the end of a tag.)
      for (const m of text.matchAll(/(?<!=)>\s*([A-Za-z一-鿿][^<>{}]*[A-Za-z一-鿿]{2}[^<>{}]*)\s*</g)) {
        const found = m[1] ?? "";
        if (!/^[\s\w.,:;!?'"()@·—-]+$/.test(found) && !/[一-鿿]/.test(found)) continue;
        offenders.push(`${path}: ${found.trim()}`);
      }
    }
    expect(offenders).toEqual([]);
  });
});
