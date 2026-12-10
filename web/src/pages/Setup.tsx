import { useMutation } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Session } from "../api";
import { useAcceptSession, useSession } from "../session";
import { Alert, Button, Card, LanguageSwitch, Logo, TextField } from "../ui";

export function Setup() {
  const { t } = useTranslation();
  const minLength = useSession().data?.password_min_length ?? 10;
  const accept = useAcceptSession();
  const [form, setForm] = useState({ workspace_name: "", display_name: "", email: "", password: "" });
  const [confirm, setConfirm] = useState("");
  const set = (key: keyof typeof form) => (e: { target: { value: string } }) => setForm({ ...form, [key]: e.target.value });

  const setup = useMutation({ mutationFn: () => api<Session>("POST", "/setup", form), onSuccess: accept });
  const mismatch = confirm !== "" && confirm !== form.password;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (form.password === confirm) setup.mutate();
  };

  return (
    <main className="mx-auto flex min-h-full max-w-[520px] flex-col justify-center gap-6 px-5 py-10">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-3">
          <Logo className="size-10" />
          <span className="text-xl font-bold tracking-tight">{t("app.name")}</span>
        </div>
        <LanguageSwitch />
      </div>
      <Card className="p-7">
        <h1 className="text-2xl font-bold tracking-tight">{t("setup.title")}</h1>
        <p className="mt-2 text-[15px] text-text2">{t("setup.intro")}</p>
        <form onSubmit={submit} className="mt-6 flex flex-col gap-4">
          <TextField label={t("setup.workspace")} hint={t("setup.workspaceHint")} value={form.workspace_name} onChange={set("workspace_name")} required maxLength={100} autoFocus />
          <TextField label={t("setup.name")} value={form.display_name} onChange={set("display_name")} autoComplete="name" />
          <TextField label={t("common.email")} hint={t("setup.emailHint")} type="email" value={form.email} onChange={set("email")} required autoComplete="username" />
          <TextField label={t("common.password")} hint={t("common.passwordHint", { count: minLength })} type="password" value={form.password} onChange={set("password")} required minLength={minLength} autoComplete="new-password" />
          <TextField label={t("setup.confirm")} type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)} required autoComplete="new-password" />
          {mismatch && <Alert>{t("setup.mismatch")}</Alert>}
          {setup.isError && <Alert>{errorText(t, setup.error)}</Alert>}
          <Button type="submit" size="lg" busy={setup.isPending} disabled={mismatch}>
            {t("setup.submit")}
          </Button>
        </form>
      </Card>
      <p className="text-center text-[13px] text-text2">{t("setup.once")}</p>
    </main>
  );
}
