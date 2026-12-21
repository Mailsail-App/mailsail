import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";

import { api, ApiError, errorText, switchAccount, type Session, type SignedInAccount } from "../api";
import { passkeysSupported, signInWithPasskey } from "../passkey";
import { useAcceptSession, useSession } from "../session";
import { Alert, Button, LanguageSwitch, Logo, TextField } from "../ui";

/** onDone, when given, is where a sign-in leads instead of to the mail. */
export function SignIn({ onDone }: { onDone?: () => void } = {}) {
  const { t } = useTranslation();
  const accept = useAcceptSession();
  const session = useSession();
  const hostWorkspace = session.data?.host_workspace;
  // Signed in already, adding another account to switch between.
  const adding = !!session.data?.user && !onDone;
  // Accounts still signed in on this browser, to go back to in one click.
  const signedIn = useQuery({ queryKey: ["auth-accounts"], enabled: !adding && !onDone, queryFn: () => api<SignedInAccount[]>("GET", "/auth/accounts") });
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);

  const finish = (s: Session) => {
    if (adding) return window.location.assign("/mail");
    accept(s);
    onDone?.();
  };

  const login = useMutation({
    mutationFn: () => api<Session>("POST", "/auth/login", { email, password, totp_code: needsCode ? code : undefined }),
    // A new account starts from a clean page, so nothing of the other stays.
    onSuccess: finish,
    onError: (err) => {
      if (err instanceof ApiError && err.code === "totp_required") setNeedsCode(true);
      // The workspace signs people in through its identity provider.
      if (err instanceof ApiError && err.code === "sso_required") sso.mutate();
    },
  });
  const passkey = useMutation({ mutationFn: signInWithPasskey, onSuccess: finish });
  // Single sign-on leaves for the workspace's identity provider, which
  // sends the browser back signed in (or here with ?sso_error=).
  const sso = useMutation({
    mutationFn: () => api<{ url: string }>("POST", "/auth/sso/start", { email }),
    onSuccess: (r) => window.location.assign(r.url),
  });
  const ssoError = new URLSearchParams(useLocation().search).get("sso_error");

  const submit = (e: FormEvent) => {
    e.preventDefault();
    passkey.reset();
    login.mutate();
  };
  // Asking for the code is the next step, not a failure.
  const askingForCode = login.error instanceof ApiError && login.error.code === "totp_required";
  // Dismissing the browser's passkey sheet is not worth an error message.
  const passkeyError = passkey.isError && !(passkey.error instanceof DOMException && passkey.error.name === "NotAllowedError");

  return (
    <AuthLayout>
      <h1 className="text-[28px] font-bold tracking-tight">{adding ? t("signIn.addTitle") : t("signIn.title")}</h1>
      <p className="mt-1.5 text-[15px] text-text2">
        {adding ? t("signIn.addSubtitle") : hostWorkspace ? t("signIn.subtitleWorkspace", { name: hostWorkspace }) : t("signIn.subtitle")}
      </p>
      {adding && (
        <a href="/mail" className="mt-2 inline-block text-[13px] font-semibold text-sail-deep hover:underline">
          ← {t("signIn.cancel")}
        </a>
      )}
      {!adding && (signedIn.data?.length ?? 0) > 0 && (
        <div className="mt-6">
          <p className="mb-2 text-sm font-semibold text-ink">{t("signIn.chooseTitle")}</p>
          <div className="flex flex-col gap-1.5">
            {signedIn.data!.map((a) => (
              <button
                key={a.user_id}
                type="button"
                onClick={() => void switchAccount(a.user_id)}
                className="flex w-full items-center gap-3 rounded-xl border border-line px-3.5 py-2.5 text-left transition-colors hover:bg-sail-tint/60"
              >
                <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-sail-tint text-sm font-semibold text-sail-deep" aria-hidden="true">
                  {([...(a.display_name || a.email)][0] ?? "?").toUpperCase()}
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-semibold text-ink">{a.display_name || a.email}</span>
                  <span className="block truncate text-xs text-text2">
                    {a.email} · {a.workspace}
                  </span>
                </span>
              </button>
            ))}
          </div>
          <p className="mt-4 text-xs text-text2">{t("signIn.chooseHint")}</p>
        </div>
      )}

      <form onSubmit={submit} className="mt-7 flex flex-col gap-4">
        <TextField label={t("common.email")} type="email" value={email} onChange={(e) => setEmail(e.target.value)} required autoFocus autoComplete="username webauthn" />
        <TextField label={t("common.password")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} required autoComplete="current-password" />
        {needsCode && (
          <TextField
            label={t("signIn.code")}
            hint={t("signIn.codeHint")}
            value={code}
            onChange={(e) => setCode(e.target.value)}
            required
            autoFocus
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={7}
            className="font-mono tracking-[0.3em]"
          />
        )}
        {ssoError && !login.isError && !sso.isError && <Alert>{t(`errors.${ssoError}`, { defaultValue: t("errors.sso_failed") })}</Alert>}
        {login.isError && !askingForCode && <Alert tone={login.error instanceof ApiError && login.error.code === "sso_required" ? "info" : "danger"}>{errorText(t, login.error)}</Alert>}
        {sso.isError && <Alert>{errorText(t, sso.error)}</Alert>}
        {askingForCode && <Alert tone="info">{t("errors.totp_required")}</Alert>}
        <Button type="submit" size="lg" busy={login.isPending}>
          {t("signIn.submit")}
        </Button>
        <Button
          variant="ghost"
          size="lg"
          busy={sso.isPending}
          onClick={() => {
            if (!email.trim()) {
              document.querySelector<HTMLInputElement>("input[type=email]")?.reportValidity();
              return;
            }
            login.reset();
            sso.mutate();
          }}
        >
          {t("signIn.sso")}
        </Button>
      </form>

      {passkeysSupported() && session.data?.passkeys !== false && (
        <>
          <div className="my-5 flex items-center gap-3 text-[13px] text-text2">
            <span className="h-px flex-1 bg-line" />
            {t("signIn.or")}
            <span className="h-px flex-1 bg-line" />
          </div>
          <Button variant="secondary" size="lg" busy={passkey.isPending} onClick={() => passkey.mutate()}>
            {t("signIn.passkey")}
          </Button>
          {passkeyError && (
            <div className="mt-4">
              <Alert>{passkey.error instanceof ApiError ? errorText(t, passkey.error) : t("signIn.passkeyFailed")}</Alert>
            </div>
          )}
        </>
      )}
      <p className="mt-8 text-[13px] text-text2">
        <Link to="/forgot" className="font-semibold text-sail hover:underline">
          {t("signIn.forgotLink")}
        </Link>{" "}
        {t("signIn.forgotHint")}
      </p>
    </AuthLayout>
  );
}

// AuthLayout is the signed-out frame: the brand panel and a narrow column.
export function AuthLayout({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const host = useSession().data?.host;
  return (
    <div className="grid min-h-full lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
      <aside className="hidden flex-col justify-between bg-sail p-12 text-white lg:flex">
        <div className="flex items-center gap-3">
          <Logo className="size-10 rounded-[10px] ring-1 ring-white/30" />
          <span className="text-xl font-bold tracking-tight">{t("app.name")}</span>
        </div>
        <div>
          <p className="max-w-md text-[40px] font-bold leading-[1.1] tracking-tight">{t("signIn.headline")}</p>
          <p className="mt-5 max-w-md text-[17px] text-blue-100">{t("app.tagline")}</p>
        </div>
        <p className="font-mono text-[13px] text-blue-200">{host}</p>
      </aside>

      <main className="flex flex-col bg-white px-6 py-8">
        <div className="flex items-center justify-between lg:justify-end">
          <div className="flex items-center gap-2.5 lg:hidden">
            <Logo className="size-8" />
            <span className="text-lg font-bold">{t("app.name")}</span>
          </div>
          <LanguageSwitch />
        </div>
        <div className="mx-auto flex w-full max-w-[380px] flex-1 flex-col justify-center py-8">{children}</div>
      </main>
    </div>
  );
}
