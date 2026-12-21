import { Ban, CalendarClock, CalendarPlus, KeyRound, LayoutTemplate, MailMinus, PenLine, Route, ShieldCheck, SlidersHorizontal, Smartphone, Upload, X, type LucideIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import type { Session } from "../../api";
import { BookingSettings } from "../../booking/BookingSettings";
import { cx, IconButton } from "../../ui";
import { Imports } from "./Import";
import { ApiKeys, AppPasswords, ConnectedApps, Devices, Passkeys, Password, RecoveryEmail, TwoStep } from "./Security";
import { AutoReply, Blocked, General, Rules, Subscriptions } from "./Settings";
import { Signature } from "./Signature";
import { Templates } from "./Templates";

export type SettingsTab = "general" | "signature" | "auto-reply" | "rules" | "templates" | "subscriptions" | "blocked" | "import" | "booking" | "security" | "devices" | "api-keys";

const validTabs = new Set<SettingsTab>(["general", "signature", "auto-reply", "rules", "templates", "subscriptions", "blocked", "import", "booking", "security", "devices", "api-keys"]);

export function parseSettingsTab(raw: string | null): SettingsTab | null {
  if (raw === null) return null;
  return validTabs.has(raw as SettingsTab) ? (raw as SettingsTab) : "general";
}

interface NavGroup {
  labelKey: string;
  items: { id: SettingsTab; labelKey: string; Icon: LucideIcon }[];
}

const navGroups: NavGroup[] = [
  {
    labelKey: "settings.groups.mail",
    items: [
      { id: "general", labelKey: "settings.general.title", Icon: SlidersHorizontal },
      { id: "signature", labelKey: "settings.signature.title", Icon: PenLine },
      { id: "auto-reply", labelKey: "settings.autoReply.title", Icon: CalendarClock },
      { id: "rules", labelKey: "settings.rules.title", Icon: Route },
      { id: "subscriptions", labelKey: "settings.subscriptions.title", Icon: MailMinus },
      { id: "templates", labelKey: "settings.templates.title", Icon: LayoutTemplate },
      { id: "blocked", labelKey: "settings.blocked.title", Icon: Ban },
      { id: "import", labelKey: "settings.import.title", Icon: Upload },
    ],
  },
  {
    labelKey: "settings.groups.calendar",
    items: [{ id: "booking", labelKey: "booking.settings.nav", Icon: CalendarPlus }],
  },
  {
    labelKey: "settings.groups.account",
    items: [
      { id: "security", labelKey: "settings.nav.security", Icon: ShieldCheck },
      { id: "devices", labelKey: "settings.nav.devices", Icon: Smartphone },
      { id: "api-keys", labelKey: "settings.nav.apiKeys", Icon: KeyRound },
    ],
  },
];

export function SettingsModal({
  tab,
  session,
  onSelect,
  onClose,
}: {
  tab: SettingsTab | null;
  session: Session;
  onSelect: (next: SettingsTab) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const user = session.user!;
  const open = tab !== null;
  const active = tab ?? "general";

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent
        showCloseButton={false}
        className="flex h-[min(86dvh,760px)] w-[min(980px,calc(100vw-2rem))] max-w-none flex-col gap-0 overflow-hidden rounded-3xl border border-line/80 bg-surface p-0 shadow-2xl sm:max-w-[980px]"
      >
        <DialogTitle className="sr-only">{t("settings.title")}</DialogTitle>
        <div className="flex min-h-0 flex-1 flex-col md:flex-row">
          <aside className="flex shrink-0 flex-col border-b border-line-subtle bg-surface md:w-56 md:border-b-0 md:border-r">
            <div className="flex items-center justify-between px-5 pt-4 md:pb-2">
              <span className="text-base font-semibold tracking-tight text-ink">{t("settings.title")}</span>
              <IconButton aria-label={t("common.close")} onClick={onClose} className="md:hidden">
                <X className="size-4" aria-hidden="true" />
              </IconButton>
            </div>
            <div className="flex gap-4 overflow-x-auto px-4 py-3 md:min-h-0 md:flex-1 md:flex-col md:gap-5 md:overflow-y-auto md:overscroll-contain md:px-3 md:py-3">
              {navGroups.map((group) => (
                <div key={group.labelKey} className="flex shrink-0 items-center gap-1 md:flex-col md:items-stretch md:gap-0.5">
                  <p className="hidden px-3 pb-1 text-[11px] font-semibold uppercase tracking-wider text-text2 md:block">{t(group.labelKey)}</p>
                  {group.items.map(({ id, labelKey, Icon }) => (
                    <button
                      key={id}
                      type="button"
                      onClick={() => onSelect(id)}
                      aria-current={active === id ? "page" : undefined}
                      className={cx(
                        "flex h-8 items-center gap-2.5 whitespace-nowrap rounded-full px-3 text-[13.5px] transition-colors",
                        active === id ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink/85 hover:bg-surface-muted",
                      )}
                    >
                      <Icon className="size-4 shrink-0" aria-hidden="true" />
                      <span>{t(labelKey)}</span>
                    </button>
                  ))}
                </div>
              ))}
            </div>
          </aside>

          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-ground/60">
            <div className="hidden items-center justify-end px-4 pt-3 md:flex">
              <IconButton aria-label={t("common.close")} onClick={onClose}>
                <X className="size-4" aria-hidden="true" />
              </IconButton>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pb-8 pt-4 md:px-7 md:pt-1">
              <div className="mx-auto flex max-w-2xl flex-col gap-4">
                {active === "general" && <General />}
                {active === "signature" && <Signature />}
                {active === "auto-reply" && <AutoReply />}
                {active === "rules" && <Rules />}
                {active === "subscriptions" && <Subscriptions />}
                {active === "templates" && <Templates />}
                {active === "blocked" && <Blocked />}
                {active === "import" && <Imports />}
                {active === "booking" && <BookingSettings />}
                {active === "security" && (
                  <>
                    <Password minLength={session.password_min_length} />
                    <RecoveryEmail />
                    <TwoStep user={user} />
                    <Passkeys />
                  </>
                )}
                {active === "devices" && (
                  <>
                    <Devices />
                    <AppPasswords />
                  </>
                )}
                {active === "api-keys" && (
                  <>
                    <ConnectedApps />
                    <ApiKeys />
                  </>
                )}
              </div>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
