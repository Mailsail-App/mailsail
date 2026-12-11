import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router";

import { api, type Domain, type Session } from "../api";
import { useReminders } from "../calendar/reminders";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipTrigger } from "../components/ui/tooltip";
import { languages, setLanguage, type Language } from "../i18n";
import { ShellContext } from "../layout";
import { usePreferences } from "../mail/hooks";
import { dropUserData, sessionKey } from "../session";
import { cx, Logo } from "../ui";

function Icon({ children, className = "size-5" }: { children: ReactNode; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {children}
    </svg>
  );
}

const icons = {
  mail: (
    <>
      <rect x="3" y="5" width="18" height="14" rx="2" />
      <path d="m3 7 9 6 9-6" />
    </>
  ),
  calendar: (
    <>
      <rect x="4" y="5" width="16" height="15" rx="1.5" />
      <path d="M4 10h16M8 3v4M16 3v4" />
    </>
  ),
  contacts: (
    <>
      <circle cx="12" cy="8" r="4" />
      <path d="M4 20c.8-3.6 4-6 8-6s7.2 2.4 8 6" />
    </>
  ),
  drive: <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />,
  admin: (
    <>
      <path d="M12 3 4 6v6c0 4.5 3.2 7.7 8 9 4.8-1.3 8-4.5 8-9V6z" />
      <path d="m9 12 2 2 4-4" />
    </>
  ),
  settings: (
    <>
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z" />
    </>
  ),
  grid: (
    <>
      <circle cx="5" cy="5" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="12" cy="5" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="19" cy="5" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="5" cy="12" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="19" cy="12" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="5" cy="19" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="12" cy="19" r="1.4" fill="currentColor" stroke="none" />
      <circle cx="19" cy="19" r="1.4" fill="currentColor" stroke="none" />
    </>
  ),
  shield: (
    <>
      <rect x="5" y="11" width="14" height="9" rx="2" />
      <path d="M8 11V8a4 4 0 0 1 8 0v3" />
    </>
  ),
  signOut: (
    <>
      <path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3" />
      <path d="M10 16l4-4-4-4M14 12H4" />
    </>
  ),
  warning: (
    <>
      <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" />
      <path d="M12 9v4M12 17h.01" />
    </>
  ),
  arrow: <path d="M5 12h14M13 6l6 6-6 6" />,
};

const roundButton = "flex size-10 shrink-0 items-center justify-center rounded-full text-text2 transition-colors hover:bg-black/5 hover:text-ink focus-visible:outline-3 focus-visible:outline-blue-300 dark:hover:bg-white/10";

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

const navKey = "mailsail.nav";

/** Whether side menus show names; remembered per browser. */
function useNavOpen() {
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(navKey) !== "closed";
    } catch {
      return true;
    }
  });
  const toggle = useCallback(() => {
    setOpen((v) => {
      try {
        localStorage.setItem(navKey, v ? "closed" : "open");
      } catch {
        // private mode: remember for this page only
      }
      return !v;
    });
  }, []);
  return [open, toggle] as const;
}

/** The first of the workspace's domains whose DNS is not in place, for admins. */
function useDomainToFix(enabled: boolean) {
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains"), enabled, staleTime: 5 * 60_000 });
  return domains.data?.find((d) => d.status !== "active" && !d.hosted);
}

export function Shell({ session }: { session: Session }) {
  const { t, i18n } = useTranslation();
  const prefs = usePreferences();
  useTheme(prefs.data?.theme);
  useReminders();
  const navigate = useNavigate();
  const path = useLocation().pathname;
  const inApp = path.startsWith("/mail") || path.startsWith("/calendar") || path.startsWith("/contacts") || path.startsWith("/drive");
  const client = useQueryClient();
  const user = session.user!;
  const isAdmin = user.role !== "member";
  const [navOpen, toggleNav] = useNavOpen();
  const [searchSlot, setSearchSlot] = useState<HTMLElement | null>(null);
  const frame = useMemo(() => ({ navOpen, toggleNav, searchSlot }), [navOpen, toggleNav, searchSlot]);
  const toFix = useDomainToFix(isAdmin);
  const logout = useMutation({
    mutationFn: () => api("POST", "/auth/logout"),
    onSettled: () => {
      dropUserData(client);
      void client.invalidateQueries({ queryKey: sessionKey });
    },
  });
  const initial = (user.display_name || user.email).trim().charAt(0).toUpperCase();

  const apps = [
    { to: "/mail", label: t("nav.mail"), icon: icons.mail, tint: "bg-blue-100 text-blue-700" },
    { to: "/calendar", label: t("nav.calendar"), icon: icons.calendar, tint: "bg-emerald-100 text-emerald-700" },
    { to: "/contacts", label: t("nav.contacts"), icon: icons.contacts, tint: "bg-amber-100 text-amber-700" },
    { to: "/drive", label: t("nav.drive"), icon: icons.drive, tint: "bg-violet-100 text-violet-700" },
    ...(isAdmin ? [{ to: "/admin", label: t("nav.admin"), icon: icons.admin, tint: "bg-slate-200 text-slate-700" }] : []),
  ];
  const current = apps.find((a) => path.startsWith(a.to));

  return (
    <ShellContext.Provider value={frame}>
      <div className="flex h-full flex-col bg-rail">
        <header className="flex h-16 shrink-0 items-center gap-2 pl-3 pr-4">
          <Tooltip>
            <TooltipTrigger
              render={
                <button type="button" onClick={toggleNav} aria-label={navOpen ? t("shell.collapseMenu") : t("shell.expandMenu")} aria-expanded={navOpen} className="flex size-10 shrink-0 items-center justify-center rounded-xl transition-transform hover:scale-105 focus-visible:outline-3 focus-visible:outline-blue-300" />
              }
            >
              <Logo className="size-9" />
            </TooltipTrigger>
            <TooltipContent side="right">{navOpen ? t("shell.collapseMenu") : t("shell.expandMenu")}</TooltipContent>
          </Tooltip>
          {current && <span className="hidden w-[150px] shrink-0 truncate pl-1 text-[17px] font-semibold tracking-tight text-ink xl:block">{current.label}</span>}
          <div ref={setSearchSlot} className="min-w-0 flex-1" />
          <div className="ml-2 flex shrink-0 items-center gap-1">
            <Tooltip>
              <TooltipTrigger render={<Link to="/settings" aria-label={t("nav.settings")} className={roundButton} />}>
                <Icon>{icons.settings}</Icon>
              </TooltipTrigger>
              <TooltipContent>{t("nav.settings")}</TooltipContent>
            </Tooltip>
            <DropdownMenu>
              <DropdownMenuTrigger render={<button type="button" aria-label={t("nav.apps")} className={roundButton} />}>
                <Icon>{icons.grid}</Icon>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-auto p-2">
                <div className="grid grid-cols-3 gap-1">
                  {apps.map((a) => (
                    <DropdownMenuItem key={a.to} onClick={() => void navigate(a.to)} className="flex w-[88px] flex-col items-center gap-1.5 rounded-xl px-2 py-3 text-[13px]">
                      <span className={cx("flex size-10 items-center justify-center rounded-xl", a.tint)}>
                        <Icon>{a.icon}</Icon>
                      </span>
                      {a.label}
                    </DropdownMenuItem>
                  ))}
                </div>
              </DropdownMenuContent>
            </DropdownMenu>
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <button type="button" aria-label={t("nav.account", { email: user.email })} className="ml-1 flex size-10 shrink-0 items-center justify-center rounded-full bg-sail-soft text-[15px] font-bold text-blue-900 transition-shadow hover:ring-4 hover:ring-black/5 focus-visible:outline-3 focus-visible:outline-blue-300" />
                }
              >
                {initial}
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-64 p-1.5">
                <DropdownMenuGroup>
                  <DropdownMenuLabel className="px-2 py-2">
                    <span className="block truncate text-sm font-semibold text-ink">{user.display_name || user.email}</span>
                    <span className="block truncate text-[13px] font-normal text-text2">{user.email}</span>
                    {session.workspace && <span className="mt-0.5 block truncate text-[12px] font-normal text-text2">{session.workspace.name}</span>}
                  </DropdownMenuLabel>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => void navigate("/account/security")} className="gap-2.5 px-2 py-2">
                  <Icon className="size-4">{icons.shield}</Icon>
                  {t("shell.accountSecurity")}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => void navigate("/settings")} className="gap-2.5 px-2 py-2">
                  <Icon className="size-4">{icons.settings}</Icon>
                  {t("nav.settings")}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuLabel className="px-2">{t("language.label")}</DropdownMenuLabel>
                  <DropdownMenuRadioGroup value={i18n.resolvedLanguage} onValueChange={(v) => setLanguage(v as Language)}>
                    {languages.map((lang) => (
                      <DropdownMenuRadioItem key={lang} value={lang} className="px-2 py-1.5">
                        {t(`language.${lang}`)}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => logout.mutate()} className="gap-2.5 px-2 py-2">
                  <Icon className="size-4">{icons.signOut}</Icon>
                  {t("nav.signOut")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </header>
        {session.workspace?.read_only && (
          <div role="status" className="mx-3 mb-2 flex shrink-0 items-center gap-2.5 rounded-xl border border-amber-200 bg-amber-50 px-4 py-2.5 text-[13px] text-amber-900">
            <Icon className="size-4 shrink-0">{icons.warning}</Icon>
            {t("shell.readOnly")}
          </div>
        )}
        {toFix && !path.startsWith("/admin/domains") && (
          <div role="status" className="mx-3 mb-2 flex shrink-0 items-center gap-2.5 rounded-xl border border-amber-200 bg-amber-50 py-2 pl-4 pr-2 text-[13px] text-amber-900">
            <Icon className="size-4 shrink-0">{icons.warning}</Icon>
            <span className="min-w-0 flex-1">{t("shell.dnsMissing", { name: toFix.name })}</span>
            <NavLink to={`/admin/domains/${toFix.id}`} className="flex shrink-0 items-center gap-1.5 rounded-lg border border-amber-300 bg-white/70 px-3 py-1.5 font-semibold hover:bg-white">
              {t("shell.reviewDns")}
              <Icon className="size-3.5">{icons.arrow}</Icon>
            </NavLink>
          </div>
        )}
        <div className={cx("min-h-0 flex-1", inApp ? "overflow-hidden" : "overflow-y-auto")}>
          <Outlet />
        </div>
      </div>
    </ShellContext.Provider>
  );
}
