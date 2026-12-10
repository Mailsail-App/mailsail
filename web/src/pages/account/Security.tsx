import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { QRCodeSVG } from "qrcode.react";
import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { api, ApiError, errorText, type Credential, type User } from "../../api";
import { passkeysSupported, registerPasskey } from "../../passkey";
import { sessionKey } from "../../session";
import { Alert, Button, Card, Chip, CopyButton, Modal, PageHeader, SelectField, TextField, useDateFormat } from "../../ui";

function Section({ title, description, aside, children }: { title: string; description: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-[17px] font-bold">{title}</h2>
          <p className="mt-1 max-w-xl text-sm text-text2">{description}</p>
        </div>
        {aside}
      </div>
      {children}
    </Card>
  );
}

export function Security({ user, minLength }: { user: User; minLength: number }) {
  const { t } = useTranslation();
  return (
    <main className="mx-auto flex max-w-[760px] flex-col gap-4 px-6 pb-10">
      <PageHeader title={t("security.title")} description={t("security.description", { email: user.email })} />
      <Password minLength={minLength} />
      <TwoStep user={user} />
      <Passkeys />
      <AppPasswords />
      <ApiKeys />
    </main>
  );
}

function Password({ minLength }: { minLength: number }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const change = useMutation({
    mutationFn: () => api("POST", "/account/password", { current_password: current, new_password: next }),
    onSuccess: () => {
      setCurrent("");
      setNext("");
      void client.invalidateQueries({ queryKey: ["app-passwords"] });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    change.mutate();
  };
  return (
    <Section title={t("security.password.title")} description={t("security.password.description")}>
      <form onSubmit={submit} className="flex max-w-sm flex-col gap-4">
        <TextField label={t("security.password.current")} type="password" value={current} onChange={(e) => setCurrent(e.target.value)} required autoComplete="current-password" />
        <TextField label={t("security.password.new")} hint={t("common.passwordHint", { count: minLength })} type="password" value={next} onChange={(e) => setNext(e.target.value)} required minLength={minLength} autoComplete="new-password" />
        {change.isError && <Alert>{errorText(t, change.error)}</Alert>}
        {change.isSuccess && <Alert tone="success">{t("security.password.done")}</Alert>}
        <Button type="submit" busy={change.isPending} className="self-start">
          {t("security.password.submit")}
        </Button>
      </form>
    </Section>
  );
}

function TwoStep({ user }: { user: User }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [disabling, setDisabling] = useState(false);
  const reload = () => client.invalidateQueries({ queryKey: sessionKey });

  const begin = useMutation({ mutationFn: () => api<{ secret: string; otpauth_url: string }>("POST", "/account/totp/begin") });
  const confirm = useMutation({
    mutationFn: () => api("POST", "/account/totp/confirm", { code }),
    onSuccess: () => {
      begin.reset();
      setCode("");
      void reload();
    },
  });
  const disable = useMutation({
    mutationFn: () => api("POST", "/account/totp/disable", { password }),
    onSuccess: () => {
      setDisabling(false);
      setPassword("");
      void reload();
    },
  });

  return (
    <Section title={t("security.totp.title")} description={t("security.totp.description")} aside={<Chip tone={user.totp_enabled ? "pass" : "neutral"}>{user.totp_enabled ? t("common.on") : t("common.off")}</Chip>}>
      {user.totp_enabled ? (
        <Button variant="danger" onClick={() => setDisabling(true)}>
          {t("security.totp.disable")}
        </Button>
      ) : begin.data ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            confirm.mutate();
          }}
          className="flex flex-col gap-4 sm:flex-row sm:items-start sm:gap-6"
        >
          <div className="self-start rounded-field border border-line bg-white p-3">
            <QRCodeSVG value={begin.data.otpauth_url} size={168} title={t("security.totp.qr")} />
          </div>
          <div className="flex min-w-0 flex-1 flex-col gap-4">
            <p className="text-sm text-text2">{t("security.totp.scan")}</p>
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 break-all rounded-field bg-ground px-2.5 py-2 font-mono text-[13px]">{begin.data.secret}</code>
              <CopyButton value={begin.data.secret} label={t("security.totp.copySecret")} />
            </div>
            <TextField label={t("signIn.code")} hint={t("signIn.codeHint")} value={code} onChange={(e) => setCode(e.target.value)} required inputMode="numeric" autoComplete="one-time-code" maxLength={7} className="max-w-[200px] font-mono tracking-[0.3em]" />
            {confirm.isError && <Alert>{errorText(t, confirm.error)}</Alert>}
            <Button type="submit" busy={confirm.isPending} className="self-start">
              {t("security.totp.confirm")}
            </Button>
          </div>
        </form>
      ) : (
        <>
          <Button busy={begin.isPending} onClick={() => begin.mutate()}>
            {t("security.totp.enable")}
          </Button>
          {begin.isError && (
            <div className="mt-3">
              <Alert>{errorText(t, begin.error)}</Alert>
            </div>
          )}
        </>
      )}

      {disabling && (
        <Modal title={t("security.totp.disable")} onClose={() => setDisabling(false)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              disable.mutate();
            }}
            className="flex flex-col gap-4"
          >
            <p className="text-[15px] text-text2">{t("security.totp.disableBody")}</p>
            <TextField label={t("common.password")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} required autoFocus autoComplete="current-password" />
            {disable.isError && <Alert>{errorText(t, disable.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setDisabling(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" variant="danger" busy={disable.isPending}>
                {t("security.totp.disable")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </Section>
  );
}

function CredentialList({ items, empty, onRemove, busy }: { items: Credential[] | undefined; empty: string; onRemove: (id: string) => void; busy: boolean }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  if (!items) return null;
  if (items.length === 0) return <p className="text-sm text-text2">{empty}</p>;
  return (
    <ul className="divide-y divide-line rounded-field border border-line">
      {items.map((c) => (
        <li key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3">
          <div className="min-w-0 flex-1">
            <p className="flex items-center gap-2 truncate text-sm font-semibold">
              {c.name || t("security.unnamed")}
              {c.scopes?.map((s) => (
                <Chip key={s} tone="neutral">
                  {t(`security.apiKeys.scopes.${s === "mail:read" ? "read" : "mail"}`)}
                </Chip>
              ))}
            </p>
            <p className="text-[13px] text-text2">
              {t("security.created", { when: date(c.created_at) })} · {c.last_used_at ? t("security.lastUsed", { when: date(c.last_used_at) }) : t("security.neverUsed")}
            </p>
          </div>
          <Button variant="danger" size="sm" disabled={busy} onClick={() => onRemove(c.id)}>
            {t("common.remove")}
          </Button>
        </li>
      ))}
    </ul>
  );
}

function Passkeys() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState("");
  const list = useQuery({ queryKey: ["passkeys"], queryFn: () => api<Credential[]>("GET", "/account/passkeys") });
  const refresh = () => client.invalidateQueries({ queryKey: ["passkeys"] });
  const add = useMutation({
    mutationFn: () => registerPasskey(name.trim()),
    onSuccess: () => setName(""),
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/passkeys/${id}`), onSettled: refresh });
  const cancelled = add.error instanceof DOMException && add.error.name === "NotAllowedError";

  return (
    <Section title={t("security.passkeys.title")} description={t("security.passkeys.description")}>
      <CredentialList items={list.data} empty={t("security.passkeys.empty")} busy={remove.isPending} onRemove={(id) => remove.mutate(id)} />
      {passkeysSupported() ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            add.mutate();
          }}
          className="mt-4 flex flex-wrap items-end gap-3"
        >
          <div className="min-w-[220px] flex-1">
            <TextField label={t("security.passkeys.name")} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("security.passkeys.namePlaceholder")} maxLength={100} />
          </div>
          <Button type="submit" busy={add.isPending} className="mb-px">
            {t("security.passkeys.add")}
          </Button>
        </form>
      ) : (
        <div className="mt-4">
          <Alert tone="info">{t("security.passkeys.unsupported")}</Alert>
        </div>
      )}
      {add.isError && !cancelled && (
        <div className="mt-3">
          <Alert>{add.error instanceof ApiError ? errorText(t, add.error) : t("security.passkeys.failed")}</Alert>
        </div>
      )}
    </Section>
  );
}

function AppPasswords() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState("");
  const [created, setCreated] = useState<(Credential & { secret: string }) | null>(null);
  const list = useQuery({ queryKey: ["app-passwords"], queryFn: () => api<Credential[]>("GET", "/account/app-passwords") });
  const refresh = () => client.invalidateQueries({ queryKey: ["app-passwords"] });
  const create = useMutation({
    mutationFn: () => api<Credential & { secret: string }>("POST", "/account/app-passwords", { name: name.trim() }),
    onSuccess: (c) => {
      setCreated(c);
      setName("");
    },
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/app-passwords/${id}`), onSettled: refresh });

  return (
    <Section title={t("security.appPasswords.title")} description={t("security.appPasswords.description")}>
      <CredentialList items={list.data} empty={t("security.appPasswords.empty")} busy={remove.isPending} onRemove={(id) => remove.mutate(id)} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
        className="mt-4 flex flex-wrap items-end gap-3"
      >
        <div className="min-w-[220px] flex-1">
          <TextField label={t("security.appPasswords.name")} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("security.appPasswords.namePlaceholder")} required maxLength={100} />
        </div>
        <Button type="submit" busy={create.isPending} className="mb-px">
          {t("security.appPasswords.add")}
        </Button>
      </form>
      {create.isError && (
        <div className="mt-3">
          <Alert>{errorText(t, create.error)}</Alert>
        </div>
      )}

      {created && (
        <Modal title={t("security.appPasswords.createdTitle")} onClose={() => setCreated(null)}>
          <p className="text-[15px] text-text2">{t("security.appPasswords.createdBody")}</p>
          <div className="mt-4 flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all rounded-field bg-ground px-3 py-2.5 font-mono text-sm">{created.secret}</code>
            <CopyButton value={created.secret} />
          </div>
          <div className="mt-6 flex justify-end">
            <Button onClick={() => setCreated(null)}>{t("common.done")}</Button>
          </div>
        </Modal>
      )}
    </Section>
  );
}

function ApiKeys() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState("");
  const [scope, setScope] = useState("mail");
  const [created, setCreated] = useState<(Credential & { secret: string }) | null>(null);
  const list = useQuery({ queryKey: ["api-keys"], queryFn: () => api<Credential[]>("GET", "/account/api-keys") });
  const refresh = () => client.invalidateQueries({ queryKey: ["api-keys"] });
  const create = useMutation({
    mutationFn: () => api<Credential & { secret: string }>("POST", "/account/api-keys", { name: name.trim(), scope }),
    onSuccess: (c) => {
      setCreated(c);
      setName("");
    },
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/api-keys/${id}`), onSettled: refresh });

  return (
    <Section title={t("security.apiKeys.title")} description={t("security.apiKeys.description", { url: `${window.location.origin}/.well-known/jmap` })}>
      <CredentialList items={list.data} empty={t("security.apiKeys.empty")} busy={remove.isPending} onRemove={(id) => remove.mutate(id)} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
        className="mt-4 flex flex-wrap items-end gap-3"
      >
        <div className="min-w-[200px] flex-1">
          <TextField label={t("security.apiKeys.name")} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("security.apiKeys.namePlaceholder")} required maxLength={100} />
        </div>
        <div className="w-44">
          <SelectField label={t("security.apiKeys.scope")} value={scope} onChange={(e) => setScope(e.target.value)}>
            <option value="mail">{t("security.apiKeys.scopes.mail")}</option>
            <option value="mail:read">{t("security.apiKeys.scopes.read")}</option>
          </SelectField>
        </div>
        <Button type="submit" busy={create.isPending} className="mb-px">
          {t("security.apiKeys.add")}
        </Button>
      </form>
      {create.isError && (
        <div className="mt-3">
          <Alert>{errorText(t, create.error)}</Alert>
        </div>
      )}
      {created && (
        <Modal title={t("security.apiKeys.createdTitle")} onClose={() => setCreated(null)}>
          <p className="text-[15px] text-text2">{t("security.apiKeys.createdBody")}</p>
          <div className="mt-4 flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all rounded-field bg-ground px-3 py-2.5 font-mono text-sm">{created.secret}</code>
            <CopyButton value={created.secret} />
          </div>
          <div className="mt-6 flex justify-end">
            <Button onClick={() => setCreated(null)}>{t("common.done")}</Button>
          </div>
        </Modal>
      )}
    </Section>
  );
}
