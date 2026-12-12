import i18n from "i18next";
import { initReactI18next } from "react-i18next";

import en from "./locales/en.json";

/** Interface languages, in the order the picker lists them. */
export const languages = ["en", "zh", "zh-TW", "ja", "ko", "de", "es", "fr", "it", "pt-BR", "ru", "tr"] as const;
export type Language = (typeof languages)[number];

const storageKey = "mailsail.lang";

// English ships in the main bundle; every other language is fetched when chosen.
const loaders = import.meta.glob<{ default: object }>(["./locales/*.json", "!./locales/en.json"]);

function isLanguage(tag: string | null): tag is Language {
  return (languages as readonly (string | null)[]).includes(tag);
}

/** Maps one browser language tag to an interface language, if there is one. */
function match(tag: string): Language | undefined {
  const lower = tag.toLowerCase();
  const exact = languages.find((l) => l.toLowerCase() === lower);
  if (exact) return exact;
  const [base, ...rest] = lower.split("-");
  if (base === "zh") {
    // Traditional script, or a region that writes it.
    return rest.some((p) => ["hant", "tw", "hk", "mo"].includes(p)) ? "zh-TW" : "zh";
  }
  if (base === "pt") return "pt-BR";
  return languages.find((l) => l === base);
}

export function detectLanguage(stored: string | null, browser: readonly string[]): Language {
  if (isLanguage(stored)) return stored;
  for (const tag of browser) {
    const lang = match(tag);
    if (lang) return lang;
  }
  return "en";
}

/** 0 for Sunday, 1 for Monday: the usual first day of the week for the language's main audience. */
export function weekStartOf(lang: string | undefined): 0 | 1 {
  return lang === "en" || lang === "ja" || lang === "ko" || lang === "zh-TW" || lang === "pt-BR" ? 0 : 1;
}

async function load(lang: Language) {
  if (lang === "en" || i18n.hasResourceBundle(lang, "translation")) return;
  const loader = loaders[`./locales/${lang}.json`];
  if (!loader) return;
  const mod = await loader();
  i18n.addResourceBundle(lang, "translation", mod.default);
}

export async function setLanguage(lang: Language) {
  localStorage.setItem(storageKey, lang);
  await load(lang);
  document.documentElement.lang = lang;
  await i18n.changeLanguage(lang);
}

export async function initI18n() {
  const lng = detectLanguage(localStorage.getItem(storageKey), navigator.languages);
  await i18n.use(initReactI18next).init({
    resources: { en: { translation: en } },
    lng: "en",
    fallbackLng: "en",
    // "zh-TW" falls back to English, not to Simplified Chinese.
    load: "currentOnly",
    interpolation: { escapeValue: false },
  });
  try {
    await load(lng);
  } catch {
    // Offline or a stale deploy: stay in English rather than show nothing.
    return;
  }
  document.documentElement.lang = lng;
  await i18n.changeLanguage(lng);
}
