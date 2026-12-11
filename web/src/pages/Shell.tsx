import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useEffect } from "react";
import { NavLink, Outlet, useLocation } from "react-router";

import { api, type Session } from "../api";
import { useReminders } from "../calendar/reminders";
import { usePreferences } from "../mail/hooks";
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

/** Applies the theme preference to the page. */
function useTheme(theme: string | undefined) {
  useEffect(() => {
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    const apply = () => document.documentElement.classList.toggle("dark", theme === "dark" || (theme !== "light" && !!media?.matches));
    apply();
    media?.addEventListener("change", apply);
    return () => media?.removeEventListener("change", apply);
  }, [theme]);
}

export function Shell({ session }: { session: Session }) {
  const { t } = useTranslation();
  const prefs = usePreferences();
  useTheme(prefs.data?.theme);
  useReminders();
  const path = useLocation().pathname;
  const inMail = path.startsWith("/mail") || path.startsWith("/calendar") || path.startsWith("/contacts") || path.startsWith("/drive");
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
        <RailLink to="/mail" label={t("nav.mail")}>
          <Icon>
            <rect x="3" y="5" width="18" height="14" rx="2" />
            <path d="m3 7 9 6 9-6" />
          </Icon>
        </RailLink>
        <RailLink to="/calendar" label={t("nav.calendar")}>
          <Icon>
            <rect x="4" y="5" width="16" height="15" rx="1.5" />
            <path d="M4 10h16M8 3v4M16 3v4" />
          </Icon>
        </RailLink>
        <RailLink to="/contacts" label={t("nav.contacts")}>
          <Icon>
            <circle cx="12" cy="8" r="4" />
            <path d="M4 20c.8-3.6 4-6 8-6s7.2 2.4 8 6" />
          </Icon>
        </RailLink>
        <RailLink to="/drive" label={t("nav.drive")}>
          <Icon>
            <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
          </Icon>
        </RailLink>
        {user.role !== "member" && (
          <RailLink to="/admin" label={t("nav.admin")}>
            <Icon>
              <path d="M12 3 4 6v6c0 4.5 3.2 7.7 8 9 4.8-1.3 8-4.5 8-9V6z" />
              <path d="m9 12 2 2 4-4" />
            </Icon>
          </RailLink>
        )}
        <div className="flex-1" />
        <RailLink to="/settings" label={t("nav.settings")}>
          <Icon>
            <circle cx="12" cy="12" r="3" />
            <path d="M12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1" />
          </Icon>
        </RailLink>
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
        {session.workspace?.read_only && (
          <div role="status" className="shrink-0 border-y border-amber-200 bg-amber-50 px-6 py-2 text-[13px] text-amber-900">
            {t("shell.readOnly")}
          </div>
        )}
        <div className={cx("min-h-0 flex-1", inMail ? "overflow-hidden" : "overflow-y-auto")}>
          <Outlet />
        </div>
      </div>
    </div>
  );
}
