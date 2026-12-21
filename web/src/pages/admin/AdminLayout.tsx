import { Archive, Building2, ClipboardList, DatabaseBackup, DoorOpen, Globe, KeyRound, Mail, Send, Server, ShieldCheck, Sparkles, Users, UsersRound, Webhook, type LucideIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { NavLink, Outlet } from "react-router";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useShell } from "../../layout";
import { cx } from "../../ui";

interface AdminNavGroup {
  labelKey: string;
  items: { to: string; key: string; Icon: LucideIcon }[];
}

const groups: AdminNavGroup[] = [
  {
    labelKey: "admin.groups.email",
    items: [
      { to: "mailboxes", key: "admin.nav.mailboxes", Icon: Mail },
      { to: "domains", key: "admin.nav.domains", Icon: Globe },
      { to: "relays", key: "admin.nav.relays", Icon: Server },
      { to: "sending", key: "admin.nav.sending", Icon: Send },
    ],
  },
  {
    labelKey: "admin.groups.administration",
    items: [
      { to: "workspace", key: "admin.nav.workspace", Icon: Building2 },
      { to: "members", key: "admin.nav.members", Icon: Users },
      { to: "groups", key: "admin.nav.groups", Icon: UsersRound },
      { to: "rooms", key: "admin.nav.rooms", Icon: DoorOpen },
      { to: "ai", key: "admin.nav.ai", Icon: Sparkles },
      { to: "webhooks", key: "admin.nav.webhooks", Icon: Webhook },
      { to: "backups", key: "admin.nav.backups", Icon: DatabaseBackup },
    ],
  },
  {
    labelKey: "admin.groups.security",
    items: [
      { to: "security", key: "admin.nav.security", Icon: ShieldCheck },
      { to: "sso", key: "admin.nav.sso", Icon: KeyRound },
      { to: "compliance", key: "admin.nav.compliance", Icon: Archive },
      { to: "audit-log", key: "admin.nav.auditLog", Icon: ClipboardList },
    ],
  },
];

export function AdminLayout({ hosted = false }: { hosted?: boolean }) {
  const { t } = useTranslation();
  const { navOpen } = useShell();
  const visibleGroups = groups.map((group) => ({
    ...group,
    items: group.items.filter((item) => !(hosted && item.to === "relays")),
  }));

  return (
    <div className="flex h-full min-h-0 flex-col md:flex-row">
      {navOpen ? (
        <nav
          aria-label={t("nav.admin")}
          className="flex shrink-0 gap-2 overflow-x-auto px-3 pb-2 pt-1 md:w-[240px] md:flex-col md:gap-5 md:overflow-x-visible md:overflow-y-auto md:overscroll-contain md:px-0 md:pb-4 md:pr-3"
        >
          {visibleGroups.map((group) => (
            <div key={group.labelKey} className="flex shrink-0 items-center gap-1 md:flex-col md:items-stretch md:gap-0.5">
              <p className="hidden pl-6 pb-1 text-[11px] font-semibold uppercase tracking-wider text-text2 md:block">{t(group.labelKey)}</p>
              <ul className="flex gap-1 md:flex-col md:gap-0.5">
                {group.items.map(({ to, key, Icon }) => (
                  <li key={to}>
                    <NavLink
                      to={to}
                      className={({ isActive }) =>
                        cx(
                          "flex h-8 items-center gap-3 whitespace-nowrap rounded-full px-3.5 text-[13.5px] transition-colors md:rounded-l-none md:rounded-r-full md:pl-6 md:pr-3",
                          isActive ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink/85 hover:bg-canvas-hover",
                        )
                      }
                    >
                      <Icon className="size-[17px] shrink-0" aria-hidden="true" />
                      <span className="truncate">{t(key)}</span>
                    </NavLink>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>
      ) : (
        <nav aria-label={t("nav.admin")} className="hidden w-16 shrink-0 flex-col items-center gap-1 overflow-y-auto overscroll-contain pb-3 pt-1 md:flex">
          {visibleGroups.flatMap((g) => g.items).map(({ to, key, Icon }) => (
            <Tooltip key={to}>
              <TooltipTrigger
                render={
                  <NavLink
                    to={to}
                    aria-label={t(key)}
                    className={({ isActive }) =>
                      cx(
                        "flex size-10 items-center justify-center rounded-full transition-colors",
                        isActive ? "bg-sail-soft text-sail-deep" : "text-text2 hover:bg-canvas-hover hover:text-ink",
                      )
                    }
                  />
                }
              >
                <Icon className="size-[17px]" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="right">{t(key)}</TooltipContent>
            </Tooltip>
          ))}
        </nav>
      )}
      <main className="min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-12 pt-3 sm:px-6 lg:px-8">
        <div className="mx-auto max-w-[1040px]">
          <Outlet />
        </div>
      </main>
    </div>
  );
}
