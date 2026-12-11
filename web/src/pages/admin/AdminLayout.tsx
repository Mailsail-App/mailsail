import { useTranslation } from "react-i18next";
import { NavLink, Outlet } from "react-router";

import { cx } from "../../ui";

const items = [
  ["workspace", "admin.nav.workspace"],
  ["members", "admin.nav.members"],
  ["domains", "admin.nav.domains"],
  ["mailboxes", "admin.nav.mailboxes"],
  ["relays", "admin.nav.relays"],
  ["sending", "admin.nav.sending"],
  ["audit-log", "admin.nav.auditLog"],
] as const;

export function AdminLayout() {
  const { t } = useTranslation();
  return (
    <div className="flex min-h-full flex-col gap-4 px-6 pb-10 md:flex-row md:gap-8">
      <nav aria-label={t("nav.admin")} className="shrink-0 md:w-[232px]">
        <p className="mb-2 px-3 text-xs font-semibold uppercase tracking-wider text-text2">{t("nav.admin")}</p>
        <ul className="flex gap-1 overflow-x-auto md:flex-col">
          {items.map(([to, key]) => (
            <li key={to}>
              <NavLink
                to={to}
                className={({ isActive }) =>
                  cx(
                    "flex h-10 items-center whitespace-nowrap rounded-field px-3 text-sm font-medium focus-visible:outline-3 focus-visible:outline-blue-300",
                    isActive ? "bg-sail-soft font-semibold text-sail-deep" : "text-ink hover:bg-white",
                  )
                }
              >
                {t(key)}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <main className="min-w-0 max-w-[1080px] flex-1">
        <Outlet />
      </main>
    </div>
  );
}
