import { useMutation } from "@tanstack/react-query";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";

import { api, errorText, type RecoveryInfo } from "../api";
import { useSession } from "../session";
import { Alert, Button, Loading, TextField } from "../ui";
import { AuthLayout } from "./SignIn";

function BackToSignIn() {
  const { t } = useTranslation();
  return (
    <p className="mt-8 text-[13px]">
      <Link to="/sign-in" className="font-semibold text-sail hover:underline">
        {t("recovery.backToSignIn")}
      </Link>
    </p>
  );
}

// ForgotPassword asks for the workspace address and sends a reset link to
// its confirmed recovery address. The answer is the same for any address.
export function ForgotPassword() {
  const { t } = useTranslation();
  const [email, setEmail] = useState("");
  const send = useMutation({ mutationFn: () => api("POST", "/auth/forgot", { email }) });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    send.mutate();
  };
  return (
    <AuthLayout>
      <h1 className="text-[28px] font-bold tracking-tight">{t("recovery.forgot.title")}</h1>
      <p className="mt-1.5 text-[15px] text-text2">{t("recovery.forgot.subtitle")}</p>
      {send.isSuccess ? (
        <div className="mt-7">
          <Alert tone="success">{t("recovery.forgot.sent", { email })}</Alert>
        </div>
      ) : (
        <form onSubmit={submit} className="mt-7 flex flex-col gap-4">
          <TextField label={t("common.email")} type="email" value={email} onChange={(e) => setEmail(e.target.value)} required autoFocus autoComplete="username" />
          {send.isError && <Alert>{errorText(t, send.error)}</Alert>}
          <Button type="submit" size="lg" busy={send.isPending}>
            {t("recovery.forgot.submit")}
          </Button>
        </form>
      )}
      <p className="mt-6 text-[13px] text-text2">{t("recovery.forgot.noRecovery")}</p>
      <BackToSignIn />
    </AuthLayout>
  );
}

// ResetPassword sets a new password from the link in a reset email.
export function ResetPassword() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const minLength = useSession().data?.password_min_length ?? 12;
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const reset = useMutation({ mutationFn: () => api("POST", "/auth/reset", { token, password }) });
  const mismatch = confirm !== "" && confirm !== password;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!mismatch) reset.mutate();
  };
  return (
    <AuthLayout>
      <h1 className="text-[28px] font-bold tracking-tight">{t("recovery.reset.title")}</h1>
      {reset.isSuccess ? (
        <div className="mt-7 flex flex-col gap-4">
          <Alert tone="success">{t("recovery.reset.done")}</Alert>
          <BackToSignIn />
        </div>
      ) : !token ? (
        <div className="mt-7">
          <Alert>{t("errors.invalid_link")}</Alert>
          <BackToSignIn />
        </div>
      ) : (
        <>
          <p className="mt-1.5 text-[15px] text-text2">{t("recovery.reset.subtitle")}</p>
          <form onSubmit={submit} className="mt-7 flex flex-col gap-4">
            <TextField
              label={t("security.password.new")}
              hint={t("common.passwordHint", { count: minLength })}
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
              minLength={minLength}
              autoFocus
              autoComplete="new-password"
            />
            <TextField label={t("setup.confirm")} type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)} required autoComplete="new-password" />
            {mismatch && <Alert>{t("setup.mismatch")}</Alert>}
            {reset.isError && <Alert>{errorText(t, reset.error)}</Alert>}
            <Button type="submit" size="lg" busy={reset.isPending} disabled={mismatch}>
              {t("recovery.reset.submit")}
            </Button>
          </form>
          <BackToSignIn />
        </>
      )}
    </AuthLayout>
  );
}

// ConfirmRecovery confirms a recovery address from the link sent to it.
// It works signed in or not, since the link opens wherever it is clicked.
export function ConfirmRecovery() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const signedIn = !!useSession().data?.user;
  const confirm = useMutation({ mutationFn: () => api<RecoveryInfo>("POST", "/auth/recovery/confirm", { token }) });
  const started = useRef(false);
  useEffect(() => {
    // The link works once; React's double effects in development must not
    // spend it twice.
    if (started.current || !token) return;
    started.current = true;
    confirm.mutate();
  }, [token, confirm]);
  return (
    <AuthLayout>
      <h1 className="text-[28px] font-bold tracking-tight">{t("recovery.confirm.title")}</h1>
      <div className="mt-7 flex flex-col gap-4">
        {!token ? (
          <Alert>{t("errors.invalid_link")}</Alert>
        ) : confirm.isSuccess ? (
          <Alert tone="success">{t("recovery.confirm.done", { email: confirm.data.email })}</Alert>
        ) : confirm.isError ? (
          <Alert>{errorText(t, confirm.error)}</Alert>
        ) : (
          <Loading />
        )}
        <p className="text-[13px]">
          <Link to={signedIn ? "/account/security" : "/sign-in"} className="font-semibold text-sail hover:underline">
            {signedIn ? t("recovery.confirm.toSecurity") : t("recovery.backToSignIn")}
          </Link>
        </p>
      </div>
    </AuthLayout>
  );
}
