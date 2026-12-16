import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ArrowRight, Calendar, FolderOpen, Mail, Menu, Settings, ShieldCheck, Users } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, Outlet, useLocation, useNavigate, useSearchParams } from "react-router";

import { AssistantButton, AssistantPanel, AssistantProvider } from "../ai/Assistant";
import { api, type Domain, type Session } from "../api";
import { useReminders } from "../calendar/reminders";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "../components/ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipTrigger } from "../components/ui/tooltip";
import { ShellContext } from "../layout";
import { usePreferences } from "../mail/hooks";
import { useWebPushUpkeep } from "../mail/webpush";
import { dropUserData, sessionKey } from "../session";
import { cx, Logo } from "../ui";
import { AccountMenu } from "./AccountMenu";
import { parseSettingsTab, SettingsModal, type SettingsTab } from "./account/SettingsModal";

const roundButton =
  "relative isolate flex size-9 shrink-0 items-center justify-center rounded-full text-text2 transition-colors " +
  "before:absolute before:inset-0 before:-z-10 before:scale-0 before:rounded-full before:bg-ink/6 before:opacity-0 " +
  "before:transition-[scale,opacity] before:duration-150 before:ease-out " +
  "hover:text-ink hover:before:scale-100 hover:before:opacity-100 " +
  "focus-visible:outline-2 focus-visible:outline-sail dark:before:bg-white/10";

function GridDots() {
  return (
    <svg viewBox="0 0 24 24" className="size-5" fill="currentColor" aria-hidden="true">
      <circle cx="5" cy="5" r="1.5" />
      <circle cx="12" cy="5" r="1.5" />
      <circle cx="19" cy="5" r="1.5" />
      <circle cx="5" cy="12" r="1.5" />
      <circle cx="12" cy="12" r="1.5" />
      <circle cx="19" cy="12" r="1.5" />
      <circle cx="5" cy="19" r="1.5" />
      <circle cx="12" cy="19" r="1.5" />
      <circle cx="19" cy="19" r="1.5" />
    </svg>
  );
}

const themeKey = "mailsail.theme";

/** Applies the theme preference to the page and remembers it for pre-paint splash. */
function useTheme(theme: string | undefined) {
  useEffect(() => {
    if (theme === undefined) return;
    try {
      localStorage.setItem(themeKey, theme);
    } catch {
      // ignore storage errors
    }
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    const apply = () => {
      const dark = theme === "dark" || (theme !== "light" && !!media?.matches);
      document.documentElement.classList.toggle("dark", dark);
      document.documentElement.classList.toggle("light", theme === "light");
    };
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
  return domains.data?.find((d) => d.status !== "active" && !d.verifying && !d.hosted);
}

export function Shell({ session }: { session: Session }) {
  const { t } = useTranslation();
  const prefs = usePreferences();
  useTheme(prefs.data?.theme);
  useReminders();
  useWebPushUpkeep();
  const navigate = useNavigate();
  const path = useLocation().pathname;
  const [searchParams, setSearchParams] = useSearchParams();
  const settingsTab = parseSettingsTab(searchParams.get("settings"));
  const openSettings = useCallback(
    (tab: SettingsTab) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("settings", tab);
          return next;
        },
        { replace: settingsTab !== null },
      );
    },
    [setSearchParams, settingsTab],
  );
  const closeSettings = useCallback(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete("settings");
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams]);
  const inApp = path.startsWith("/mail") || path.startsWith("/calendar") || path.startsWith("/contacts") || path.startsWith("/drive") || path.startsWith("/admin");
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

  const apps = [
    { to: "/mail", label: t("nav.mail"), Icon: Mail, tint: "bg-blue-100 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300" },
    { to: "/calendar", label: t("nav.calendar"), Icon: Calendar, tint: "bg-emerald-100 text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300" },
    { to: "/contacts", label: t("nav.contacts"), Icon: Users, tint: "bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300" },
    { to: "/drive", label: t("nav.drive"), Icon: FolderOpen, tint: "bg-violet-100 text-violet-700 dark:bg-violet-500/20 dark:text-violet-300" },
    ...(isAdmin ? [{ to: "/admin", label: t("nav.admin"), Icon: ShieldCheck, tint: "bg-slate-200 text-slate-700 dark:bg-white/10 dark:text-ink" }] : []),
  ];
  const current = apps.find((a) => path.startsWith(a.to));

  return (
    <ShellContext.Provider value={frame}>
      <AssistantProvider>
      <div className="flex h-dvh flex-col overflow-hidden bg-rail">
        <header className="flex h-16 shrink-0 items-center gap-2 pl-3 pr-4">
          <div className={cx("flex shrink-0 items-center gap-2 transition-[width] duration-200", navOpen ? "md:w-[228px]" : "w-auto")}>
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    onClick={toggleNav}
                    aria-label={navOpen ? t("shell.collapseMenu") : t("shell.expandMenu")}
                    aria-expanded={navOpen}
                    className={roundButton}
                  />
                }
              >
                <Menu className="size-5" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="right">{navOpen ? t("shell.collapseMenu") : t("shell.expandMenu")}</TooltipContent>
            </Tooltip>
            <Link to={current?.to ?? "/mail"} className="flex min-w-0 items-center gap-2.5 rounded-lg px-1 py-1 text-ink transition-opacity hover:opacity-90">
              <Logo className="size-7 shrink-0" />
              <span className="hidden truncate text-[17px] font-semibold tracking-tight sm:block">{current?.label ?? t("app.name")}</span>
            </Link>
          </div>
          <div ref={setSearchSlot} className="min-w-0 max-w-2xl flex-1" />
          <div className="ml-auto flex shrink-0 items-center gap-1">
            <AssistantButton className={roundButton} />
            <Tooltip>
              <TooltipTrigger render={<button type="button" onClick={() => openSettings("general")} aria-label={t("nav.settings")} aria-haspopup="dialog" aria-expanded={settingsTab !== null} className={roundButton} />}>
                <Settings className="size-[19px]" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t("nav.settings")}</TooltipContent>
            </Tooltip>
            <DropdownMenu>
              <DropdownMenuTrigger render={<button type="button" aria-label={t("nav.apps")} className={roundButton} />}>
                <GridDots />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-auto rounded-2xl border-line/80 p-2 shadow-lg">
                <div className="grid grid-cols-3 gap-1">
                  {apps.map((a) => (
                    <DropdownMenuItem key={a.to} onClick={() => void navigate(a.to)} className="flex w-[84px] flex-col items-center gap-1.5 rounded-xl px-2 py-2.5 text-xs font-medium">
                      <span className={cx("flex size-10 items-center justify-center rounded-xl", a.tint)}>
                        <a.Icon className="size-5" aria-hidden="true" />
                      </span>
                      {a.label}
                    </DropdownMenuItem>
                  ))}
                </div>
              </DropdownMenuContent>
            </DropdownMenu>
            <AccountMenu session={session} isAdmin={isAdmin} onOpenSettings={openSettings} onSignOut={() => logout.mutate()} />
          </div>
        </header>
        {session.workspace?.read_only && (
          <div role="status" className="mx-3 mb-2 flex shrink-0 items-center gap-2.5 rounded-xl border border-amber-200 bg-amber-50 px-4 py-2 text-[13px] text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            <AlertTriangle className="size-4 shrink-0" aria-hidden="true" />
            {t("shell.readOnly")}
          </div>
        )}
        {toFix && !path.startsWith("/admin/domains") && (
          <div role="status" className="mx-3 mb-2 flex shrink-0 items-center gap-2.5 rounded-xl border border-amber-200 bg-amber-50 py-1.5 pl-4 pr-2 text-[13px] text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            <AlertTriangle className="size-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0 flex-1">{t("shell.dnsMissing", { name: toFix.name })}</span>
            <NavLink to={`/admin/domains/${toFix.id}`} className="flex shrink-0 items-center gap-1.5 rounded-lg border border-amber-300 bg-white/80 px-3 py-1 text-xs font-semibold hover:bg-white dark:border-amber-500/35 dark:bg-amber-500/15 dark:text-amber-100 dark:hover:bg-amber-500/25">
              {t("shell.reviewDns")}
              <ArrowRight className="size-3.5" aria-hidden="true" />
            </NavLink>
          </div>
        )}
        <div className="flex min-h-0 flex-1">
          <div className={cx("min-h-0 min-w-0 flex-1", inApp ? "overflow-hidden" : "overflow-y-auto overscroll-contain")}>
            <Outlet />
          </div>
          <AssistantPanel />
        </div>
        <SettingsModal tab={settingsTab} session={session} onSelect={openSettings} onClose={closeSettings} />
      </div>
      </AssistantProvider>
    </ShellContext.Provider>
  );
}
