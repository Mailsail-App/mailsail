import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, Outlet } from "react-router";

import { api, type Session } from "../api";
import { dropUserData, sessionKey } from "../session";
import { cx, LanguageSwitch, Logo } from "../ui";

function Icon({ children }: { children: ReactNode }) {
  return (
    <svg viewBox="0 0 24 24" className="size-[22px]" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {children}
    </svg>
  );
}

const railItem = "flex size-11 items-center justify-center rounded-button text-text2 transition-colors hover:bg-white/70 focus-visible:outline-3 focus-visible:outline-blue-300";

function RailLink({ to, label, children }: { to: string; label: string; children: ReactNode }) {
  return (
    <NavLink to={to} title={label} aria-label={label} className={({ isActive }) => cx(railItem, isActive && "bg-white text-sail-deep shadow-sm")}>
      {children}
    </NavLink>
  );
}

export function Shell({ session }: { session: Session }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const user = session.user!;
  const logout = useMutation({
    mutationFn: () => api("POST", "/auth/logout"),
    onSettled: () => {
      dropUserData(client);
      void client.invalidateQueries({ queryKey: sessionKey });
    },
  });
  const initial = (user.display_name || user.email).trim().charAt(0).toUpperCase();

  return (
    <div className="flex h-full">
      <nav aria-label={t("nav.apps")} className="flex w-16 shrink-0 flex-col items-center gap-2 bg-rail py-3">
        <Logo className="mb-3 size-9" />
        {user.role !== "member" && (
          <RailLink to="/admin" label={t("nav.admin")}>
            <Icon>
              <path d="M12 3 4 6v6c0 4.5 3.2 7.7 8 9 4.8-1.3 8-4.5 8-9V6z" />
              <path d="m9 12 2 2 4-4" />
            </Icon>
          </RailLink>
        )}
        <div className="flex-1" />
        <button type="button" title={t("nav.signOut")} aria-label={t("nav.signOut")} className={railItem} onClick={() => logout.mutate()}>
          <Icon>
            <path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3" />
            <path d="M10 16l4-4-4-4M14 12H4" />
          </Icon>
        </button>
        <NavLink
          to="/account/security"
          title={t("nav.account", { email: user.email })}
          aria-label={t("nav.account", { email: user.email })}
          className={({ isActive }) => cx("flex size-9 items-center justify-center rounded-full bg-blue-200 text-sm font-bold text-blue-900 focus-visible:outline-3 focus-visible:outline-blue-300", isActive && "ring-2 ring-sail ring-offset-2 ring-offset-rail")}
        >
          {initial}
        </NavLink>
      </nav>
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex h-12 shrink-0 items-center justify-between gap-3 px-6 text-[13px] text-text2">
          <span className="truncate font-semibold text-ink">{session.workspace?.name}</span>
          <LanguageSwitch />
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          <Outlet />
        </div>
      </div>
    </div>
  );
}
