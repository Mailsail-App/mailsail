import { useQueries, useQuery } from "@tanstack/react-query";
import { Building2, Check, ChevronDown, LogOut, Shield, ShieldCheck, UserPlus, UsersRound } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { matchPath, useLocation, useNavigate } from "react-router";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { api, switchAccount, type Session, type SignedInAccount } from "../api";
import { jmapKey, sortMailboxes, useAccounts } from "../mail/hooks";
import { call, type Identity, type Mailbox } from "../mail/jmap";
import { mailPath } from "../mail/paths";
import { cx } from "../ui";
import type { SettingsTab } from "./account/SettingsModal";

// Soft pastel tints with deep ink contrast — crisp in both light and dark surfaces.
const avatarTints: [string, string][] = [
  ["#c2e7ff", "#001d35"],
  ["#d3e3fd", "#041e49"],
  ["#c4eed0", "#072711"],
  ["#ffddb3", "#2b1700"],
  ["#e8def8", "#1d192b"],
  ["#e2e8f0", "#0f172a"],
];

function tintFor(seed: string, primary = false): [string, string] {
  if (primary) return avatarTints[0]!;
  let h = 0;
  for (const ch of seed) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return avatarTints[1 + (h % (avatarTints.length - 1))]!;
}

function initialOf(name: string, email: string): string {
  const s = (name || email).trim();
  return ([...s][0] ?? "?").toUpperCase();
}

function MailboxAvatar({
  name,
  email,
  primary,
  size = "sm",
}: {
  name: string;
  email: string;
  primary?: boolean;
  size?: "sm" | "md" | "lg";
}) {
  const [bg, fg] = tintFor(email || name, primary);
  const cls = size === "lg" ? "size-14 text-xl" : size === "md" ? "size-10 text-sm" : "size-9 text-sm";
  return (
    <span
      className={cx("flex shrink-0 items-center justify-center rounded-full font-semibold select-none", cls)}
      style={{ backgroundColor: bg, color: fg }}
      aria-hidden="true"
    >
      {initialOf(name, email)}
    </span>
  );
}

export function AccountMenu({
  session,
  isAdmin,
  onOpenSettings,
  onSignOut,
}: {
  session: Session;
  isAdmin: boolean;
  onOpenSettings: (tab: SettingsTab) => void;
  onSignOut: () => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const user = session.user!;
  const { accounts } = useAccounts();
  const [open, setOpen] = useState(false);
  const [inboxesOpen, setInboxesOpen] = useState(true);
  // Other accounts signed in on this browser, as with Google accounts.
  const signedIn = useQuery({
    queryKey: ["auth-accounts"],
    enabled: open,
    staleTime: 30_000,
    queryFn: () => api<SignedInAccount[]>("GET", "/auth/accounts"),
  });
  const others = (signedIn.data ?? []).filter((a) => !a.current && a.user_id !== user.id);

  const accountMatch = matchPath("/mail/a/:accountId/*", pathname) ?? matchPath("/mail/a/:accountId", pathname);
  const defaultId = accounts[0]?.id;
  const activeAccountId = accountMatch?.params.accountId ?? defaultId;
  const activeAccount = accounts.find((a) => a.id === activeAccountId) ?? accounts[0];
  const otherAccounts = accounts.filter((a) => a.id !== activeAccount?.id);

  // Fetch identities & inbox unread counts for accounts while the menu is open (reuses React Query cache).
  const identityQueries = useQueries({
    queries: accounts.map((a) => ({
      queryKey: [jmapKey, a.id, "identities"],
      enabled: open,
      staleTime: 5 * 60_000,
      queryFn: async () => (await call<{ list: Identity[] }>("Identity/get", { accountId: a.id })).list,
    })),
  });
  const mailboxQueries = useQueries({
    queries: otherAccounts.map((a) => ({
      queryKey: [jmapKey, a.id, "mailboxes"],
      enabled: open && inboxesOpen,
      staleTime: 60_000,
      queryFn: async () => sortMailboxes((await call<{ list: Mailbox[] }>("Mailbox/get", { accountId: a.id })).list),
    })),
  });

  const displayNameFor = (acct: (typeof accounts)[number] | undefined, idx: number): string => {
    if (!acct) return user.display_name || user.email;
    const identityName = identityQueries[idx]?.data?.[0]?.name?.trim();
    if (identityName) return identityName;
    if (acct.isPersonal && user.display_name) return user.display_name;
    const local = acct.name.split("@")[0];
    return local ? local.charAt(0).toUpperCase() + local.slice(1) : acct.name;
  };

  const activeIdx = activeAccount ? accounts.findIndex((a) => a.id === activeAccount.id) : -1;
  const activeName = displayNameFor(activeAccount, activeIdx);
  const activeEmail = activeAccount?.name ?? user.email;
  const activeIsPrimary = !activeAccount || activeAccount.id === defaultId;
  const adminActive = pathname.startsWith("/admin");

  const go = (to: string) => {
    setOpen(false);
    void navigate(to);
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label={t("nav.account", { email: user.email })}
            className="ml-1 flex size-9 shrink-0 items-center justify-center rounded-full transition-shadow hover:ring-4 hover:ring-ink/8 focus-visible:outline-2 focus-visible:outline-sail dark:hover:ring-white/10"
          />
        }
      >
        <MailboxAvatar name={activeName} email={activeEmail} primary={activeIsPrimary} size="sm" />
      </PopoverTrigger>
      <PopoverContent
        align="end"
        sideOffset={8}
        className="max-h-[82vh] w-[352px] max-w-[calc(100vw-1.5rem)] gap-0 overflow-y-auto rounded-[28px] border border-line/80 bg-[#eef3fb] p-3 shadow-2xl ring-0 dark:border-[#3c4043]/80 dark:bg-[#282a2c] dark:shadow-black/60"
      >
        {/* Active mailbox + collapsible other mailboxes */}
        <div className="rounded-[22px] bg-white p-2 shadow-2xs dark:bg-[#1e1f21]">
          <button
            type="button"
            onClick={() => go(activeAccount ? mailPath(activeAccount.id, defaultId, "inbox") : "/mail")}
            className="flex w-full items-center gap-3.5 rounded-2xl px-3 py-3 text-left transition-colors hover:bg-sail-tint/70 dark:hover:bg-white/[0.06]"
          >
            <MailboxAvatar name={activeName} email={activeEmail} primary={activeIsPrimary} size="lg" />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5">
                <p className="truncate text-[17px] font-semibold leading-snug tracking-tight text-ink">{activeName}</p>
                {activeAccount && !activeAccount.isPersonal && (
                  <Tooltip>
                    <TooltipTrigger render={<span className="shrink-0 text-sail dark:text-[#8ab4f8]" aria-label={t("shell.sharedInbox")} />}>
                      <UsersRound className="size-3.5" aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t("shell.sharedInbox")}</TooltipContent>
                  </Tooltip>
                )}
              </div>
              <p className="truncate text-[13px] text-text2">{activeEmail}</p>
            </div>
            <Check className="size-5 shrink-0 text-sail dark:text-[#8ab4f8]" aria-hidden="true" />
          </button>

          {otherAccounts.length > 0 && (
            <div className="mt-2 border-t border-line-subtle pt-2 dark:border-[#2e3034]">
              <button
                type="button"
                onClick={() => setInboxesOpen((v) => !v)}
                aria-expanded={inboxesOpen}
                className="flex w-full items-center justify-between rounded-xl px-3 py-2 text-xs font-semibold tracking-wide text-text2 transition-colors hover:bg-surface-subtle dark:hover:bg-white/[0.05]"
              >
                <span>{t("shell.inboxes", { count: otherAccounts.length })}</span>
                <ChevronDown className={cx("size-4 transition-transform duration-150", inboxesOpen && "rotate-180")} aria-hidden="true" />
              </button>
              {inboxesOpen && (
                <div className="mt-1 flex flex-col gap-0.5">
                  {otherAccounts.map((acct, otherIdx) => {
                    const idx = accounts.findIndex((a) => a.id === acct.id);
                    const name = displayNameFor(acct, idx);
                    const unread = mailboxQueries[otherIdx]?.data?.find((m) => m.role === "inbox")?.unreadEmails ?? 0;
                    return (
                      <button
                        key={acct.id}
                        type="button"
                        onClick={() => go(mailPath(acct.id, defaultId, "inbox"))}
                        className="flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left transition-colors hover:bg-sail-tint/70 dark:hover:bg-white/[0.06]"
                      >
                        <MailboxAvatar name={name} email={acct.name} size="md" />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <p className="truncate text-sm font-semibold text-ink">{name}</p>
                            {!acct.isPersonal && (
                              <Tooltip>
                                <TooltipTrigger render={<span className="shrink-0 text-sail dark:text-[#8ab4f8]" aria-label={t("shell.sharedInbox")} />}>
                                  <UsersRound className="size-3.5" aria-hidden="true" />
                                </TooltipTrigger>
                                <TooltipContent>{t("shell.sharedInbox")}</TooltipContent>
                              </Tooltip>
                            )}
                          </div>
                          <p className="truncate text-xs text-text2">{acct.name}</p>
                        </div>
                        {unread > 0 && (
                          <span className="rounded-full bg-sail-soft px-2 py-0.5 text-[11px] font-semibold tabular-nums text-sail-deep">
                            {unread > 99 ? "99+" : unread}
                          </span>
                        )}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </div>

        {/* Other accounts signed in on this browser */}
        <div className="mt-2.5 overflow-hidden rounded-[22px] bg-white shadow-2xs dark:bg-[#1e1f21]">
          {others.length > 0 && (
            <div className="border-b border-line-subtle p-2 dark:border-[#2e3034]">
              <p className="px-3 pt-1 pb-1.5 text-xs font-semibold tracking-wide text-text2">{t("shell.otherAccounts")}</p>
              {others.map((a) => (
                <button
                  key={a.user_id}
                  type="button"
                  onClick={() => void switchAccount(a.user_id)}
                  className="flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left transition-colors hover:bg-sail-tint/70 dark:hover:bg-white/[0.06]"
                >
                  <MailboxAvatar name={a.display_name} email={a.email} size="md" />
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-semibold text-ink">{a.display_name || a.email}</p>
                    <p className="truncate text-xs text-text2">
                      {a.email} · {a.workspace}
                    </p>
                  </div>
                </button>
              ))}
            </div>
          )}
          <button
            type="button"
            onClick={() => window.location.assign("/sign-in?add=1")}
            className="flex w-full items-center gap-3 px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:hover:bg-white/[0.06]"
          >
            <UserPlus className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
            <span>{t("shell.addAccount")}</span>
          </button>
          {session.signup_url && (
            <a
              href={session.signup_url}
              className="flex w-full items-center gap-3 border-t border-line-subtle px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:border-[#2e3034] dark:hover:bg-white/[0.06]"
            >
              <Building2 className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
              <span>{t("shell.newWorkspace")}</span>
            </a>
          )}
        </div>

        {/* Account & Admin actions */}
        <div className="mt-2.5 divide-y divide-line-subtle overflow-hidden rounded-[22px] bg-white shadow-2xs dark:divide-[#2e3034] dark:bg-[#1e1f21]">
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              onOpenSettings("security");
            }}
            className="flex w-full items-center gap-3 px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:hover:bg-white/[0.06]"
          >
            <Shield className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
            <span>{t("shell.accountSecurity")}</span>
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={() => go("/admin")}
              className={cx(
                "flex w-full items-center gap-3 px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:hover:bg-white/[0.06]",
                adminActive && "bg-sail-tint/50 dark:bg-white/[0.04]",
              )}
            >
              <ShieldCheck className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
              <span className="flex-1">{t("nav.admin")}</span>
              {adminActive && <Check className="size-4 shrink-0 text-sail dark:text-[#8ab4f8]" aria-hidden="true" />}
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              onSignOut();
            }}
            className="flex w-full items-center gap-3 px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:hover:bg-white/[0.06]"
          >
            <LogOut className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
            <span>{t("nav.signOut")}</span>
          </button>
          {others.length > 0 && (
            <button
              type="button"
              onClick={() => void api("POST", "/auth/logout-all").finally(() => window.location.assign("/sign-in"))}
              className="flex w-full items-center gap-3 px-4 py-3.5 text-left text-sm font-medium text-ink transition-colors hover:bg-sail-tint/60 dark:hover:bg-white/[0.06]"
            >
              <LogOut className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
              <span>{t("shell.signOutAll")}</span>
            </button>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
