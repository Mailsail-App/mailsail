import { useMutation } from "@tanstack/react-query";
import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { api, ApiError, errorText, type Session } from "../api";
import { passkeysSupported, signInWithPasskey } from "../passkey";
import { useAcceptSession, useSession } from "../session";
import { Alert, Button, LanguageSwitch, Logo, TextField } from "../ui";

export function SignIn() {
  const { t } = useTranslation();
  const accept = useAcceptSession();
  const session = useSession();
  const hostWorkspace = session.data?.host_workspace;
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);

  const login = useMutation({
    mutationFn: () => api<Session>("POST", "/auth/login", { email, password, totp_code: needsCode ? code : undefined }),
    onSuccess: accept,
    onError: (err) => {
      if (err instanceof ApiError && err.code === "totp_required") setNeedsCode(true);
    },
  });
  const passkey = useMutation({ mutationFn: signInWithPasskey, onSuccess: accept });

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
      <h1 className="text-[28px] font-bold tracking-tight">{t("signIn.title")}</h1>
      <p className="mt-1.5 text-[15px] text-text2">{hostWorkspace ? t("signIn.subtitleWorkspace", { name: hostWorkspace }) : t("signIn.subtitle")}</p>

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
        {login.isError && !askingForCode && <Alert>{errorText(t, login.error)}</Alert>}
        {askingForCode && <Alert tone="info">{t("errors.totp_required")}</Alert>}
        <Button type="submit" size="lg" busy={login.isPending}>
          {t("signIn.submit")}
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
