// Compares a translation with en.json. Shared by i18n.test.ts and scripts/i18n-missing.ts,
// so it must stay plain enough for Node to run with its type stripping (no enums, no imports).

type Tree = { [key: string]: string | Tree };

export type Problems = {
  /** Keys en.json (or the language's plural rules) needs that the translation lacks. */
  missing: string[];
  /** Keys the translation has that nothing needs. */
  extra: string[];
  /** Keys whose {{placeholders}} differ from English. */
  placeholders: string[];
  /** Keys whose translation is blank. */
  empty: string[];
};

const pluralSuffix = /_(zero|one|two|few|many|other)$/;

export function flatten(tree: object, prefix = ""): Map<string, string> {
  const out = new Map<string, string>();
  for (const [k, v] of Object.entries(tree as Tree)) {
    if (typeof v === "object" && v !== null) {
      for (const [kk, vv] of flatten(v, `${prefix}${k}.`)) out.set(kk, vv);
    } else {
      out.set(`${prefix}${k}`, String(v));
    }
  }
  return out;
}

/** The names inside {{…}}, without formats: "{{count, number}}" is "count". */
export function placeholders(text: string): string[] {
  return [...new Set([...text.matchAll(/\{\{\s*([\w.]+)[^}]*\}\}/g)].map((m) => m[1] ?? ""))].sort();
}

/** Every key lang needs, mapped to the English text it translates. */
export function required(en: object, lang: string): Map<string, string> {
  const flat = flatten(en);
  const categories = new Intl.PluralRules(lang).resolvedOptions().pluralCategories;
  const out = new Map<string, string>();
  for (const [key, text] of flat) {
    const base = key.replace(pluralSuffix, "");
    if (base !== key && flat.has(`${base}_other`)) {
      // A plural: lang needs its own categories, whatever English has.
      if (!key.endsWith("_other")) continue;
      // Placeholders are checked against English's own form of the
      // category when it has one ("Last day" for _one), else _other.
      for (const c of categories) out.set(`${base}_${c}`, flat.get(`${base}_${c}`) ?? text);
    } else {
      out.set(key, text);
    }
  }
  return out;
}

export function compare(en: object, translation: object, lang: string): Problems {
  const want = required(en, lang);
  const have = flatten(translation);
  const problems: Problems = { missing: [], extra: [], placeholders: [], empty: [] };
  for (const [key, english] of want) {
    const text = have.get(key);
    if (text === undefined) {
      problems.missing.push(key);
      continue;
    }
    if (text.trim() === "") problems.empty.push(key);
    if (placeholders(text).join() !== placeholders(english).join()) problems.placeholders.push(key);
  }
  for (const key of have.keys()) if (!want.has(key)) problems.extra.push(key);
  return problems;
}
