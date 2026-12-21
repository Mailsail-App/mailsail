import { describe, expect, it } from "vitest";

import en from "../../locales/en.json";
import { parseSettingsTab, settingsNav } from "./settingsNav";

const ids = (nav: ReturnType<typeof settingsNav>) => nav.map((g) => g.items.map((i) => i.id));

function label(key: string): unknown {
  return key.split(".").reduce<unknown>((node, part) => (node as Record<string, unknown> | undefined)?.[part], en);
}

describe("settingsNav", () => {
  it("lists delegation with the mail settings and mail apps with the account settings", () => {
    expect(ids(settingsNav({ delegation: true, mailApps: true }))).toEqual([
      ["general", "signature", "auto-reply", "delegation", "rules", "subscriptions", "templates", "blocked", "import"],
      ["booking"],
      ["security", "devices", "mail-apps", "api-keys"],
    ]);
  });

  it("leaves out tabs that would be empty", () => {
    const flat = ids(settingsNav({ delegation: false, mailApps: false })).flat();
    expect(flat).not.toContain("delegation");
    expect(flat).not.toContain("mail-apps");
  });

  it("has a label for every tab", () => {
    const nav = settingsNav({ delegation: true, mailApps: true });
    for (const key of [...nav.map((g) => g.labelKey), ...nav.flatMap((g) => g.items.map((i) => i.labelKey))]) {
      expect(typeof label(key), key).toBe("string");
    }
  });

  it("every tab it lists opens from the address", () => {
    for (const id of ids(settingsNav({ delegation: true, mailApps: true })).flat()) {
      expect(parseSettingsTab(id)).toBe(id);
    }
    expect(parseSettingsTab("nope")).toBe("general");
    expect(parseSettingsTab(null)).toBeNull();
  });
});
