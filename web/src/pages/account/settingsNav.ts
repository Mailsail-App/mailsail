import { Ban, CalendarClock, CalendarPlus, KeyRound, LayoutTemplate, MailMinus, MonitorSmartphone, PenLine, Route, ShieldCheck, SlidersHorizontal, Smartphone, Upload, UsersRound, type LucideIcon } from "lucide-react";

export type SettingsTab =
  | "general"
  | "signature"
  | "auto-reply"
  | "delegation"
  | "rules"
  | "templates"
  | "subscriptions"
  | "blocked"
  | "import"
  | "booking"
  | "security"
  | "devices"
  | "mail-apps"
  | "api-keys";

const validTabs = new Set<SettingsTab>([
  "general",
  "signature",
  "auto-reply",
  "delegation",
  "rules",
  "templates",
  "subscriptions",
  "blocked",
  "import",
  "booking",
  "security",
  "devices",
  "mail-apps",
  "api-keys",
]);

export function parseSettingsTab(raw: string | null): SettingsTab | null {
  if (raw === null) return null;
  return validTabs.has(raw as SettingsTab) ? (raw as SettingsTab) : "general";
}

export interface NavGroup {
  labelKey: string;
  items: { id: SettingsTab; labelKey: string; Icon: LucideIcon }[];
}

/**
 * The settings dialog's navigation. Tabs that would be empty for this person
 * are left out: delegation needs a mailbox of their own, and mail apps need
 * the server's IMAP to be on.
 */
export function settingsNav({ delegation, mailApps }: { delegation: boolean; mailApps: boolean }): NavGroup[] {
  const mail: NavGroup["items"] = [
    { id: "general", labelKey: "settings.general.title", Icon: SlidersHorizontal },
    { id: "signature", labelKey: "settings.signature.title", Icon: PenLine },
    { id: "auto-reply", labelKey: "settings.autoReply.title", Icon: CalendarClock },
  ];
  if (delegation) mail.push({ id: "delegation", labelKey: "settings.nav.delegation", Icon: UsersRound });
  mail.push(
    { id: "rules", labelKey: "settings.rules.title", Icon: Route },
    { id: "subscriptions", labelKey: "settings.subscriptions.title", Icon: MailMinus },
    { id: "templates", labelKey: "settings.templates.title", Icon: LayoutTemplate },
    { id: "blocked", labelKey: "settings.blocked.title", Icon: Ban },
    { id: "import", labelKey: "settings.import.title", Icon: Upload },
  );

  const account: NavGroup["items"] = [
    { id: "security", labelKey: "settings.nav.security", Icon: ShieldCheck },
    { id: "devices", labelKey: "settings.nav.devices", Icon: Smartphone },
  ];
  if (mailApps) account.push({ id: "mail-apps", labelKey: "settings.nav.mailApps", Icon: MonitorSmartphone });
  account.push({ id: "api-keys", labelKey: "settings.nav.apiKeys", Icon: KeyRound });

  return [
    { labelKey: "settings.groups.mail", items: mail },
    { labelKey: "settings.groups.calendar", items: [{ id: "booking", labelKey: "booking.settings.nav", Icon: CalendarPlus }] },
    { labelKey: "settings.groups.account", items: account },
  ];
}
