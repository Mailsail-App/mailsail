// Lists, per language, the keys of en.json it has not translated yet (and any it should not have).
// Usage: pnpm i18n:missing [lang…]   Exits 1 when something is missing.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { compare } from "../src/locales/compare.ts";

const dir = join(import.meta.dirname, "../src/locales");
const read = (lang: string): object => JSON.parse(readFileSync(join(dir, `${lang}.json`), "utf8")) as object;

const en = read("en");
const wanted = process.argv.slice(2);
const langs = readdirSync(dir)
  .filter((f) => f.endsWith(".json") && f !== "en.json")
  .map((f) => f.replace(/\.json$/, ""))
  .filter((l) => wanted.length === 0 || wanted.includes(l))
  .sort();

let bad = 0;
for (const lang of langs) {
  const p = compare(en, read(lang), lang);
  const lines = [
    ...p.missing.map((k) => `  missing      ${k}`),
    ...p.placeholders.map((k) => `  placeholders ${k}`),
    ...p.empty.map((k) => `  empty        ${k}`),
    ...p.extra.map((k) => `  extra        ${k}`),
  ];
  if (lines.length === 0) {
    console.log(`${lang}: complete`);
    continue;
  }
  bad++;
  console.log(`${lang}: ${p.missing.length} missing`);
  console.log(lines.join("\n"));
}
process.exit(bad > 0 ? 1 : 0);
