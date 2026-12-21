import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { QRCodeSVG } from "qrcode.react";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { api, ApiError, errorText, type Credential, type MailAppServer, type MailAppsInfo, type RecoveryInfo, type User } from "../../api";
import { passkeysSupported, registerPasskey } from "../../passkey";
import { sessionKey } from "../../session";
import { useConfirm } from "../../confirm";
import { Checkbox } from "@/components/ui/checkbox";
import { useAccounts } from "../../mail/hooks";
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
      <RecoveryEmail />
      <TwoStep user={user} />
      <Passkeys />
      <Devices />
      <AppPasswords />
      <MailApps />
      <ConnectedApps />
      <ApiKeys />
    </main>
  );
}

export function Password({ minLength }: { minLength: number }) {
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

export function RecoveryEmail() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const info = useQuery({ queryKey: ["recovery"], queryFn: () => api<RecoveryInfo>("GET", "/account/recovery") });
  const [editing, setEditing] = useState(false);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const save = useMutation({
    mutationFn: (address: string) => api<RecoveryInfo>("PUT", "/account/recovery", { email: address, password }),
    onSuccess: (v) => {
      client.setQueryData(["recovery"], v);
      setEditing(false);
      setPassword("");
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(email);
  };
  const current = info.data;
  const chip = current?.email ? <Chip tone={current.verified ? "pass" : "mismatch"}>{current.verified ? t("security.recovery.confirmed") : t("security.recovery.unconfirmed")}</Chip> : undefined;
  return (
    <Section title={t("security.recovery.title")} description={t("security.recovery.description")} aside={chip}>
      {info.isError && <Alert>{errorText(t, info.error)}</Alert>}
      {current && !editing && (
        <div className="flex flex-col gap-3">
          {current.email ? <p className="font-mono text-sm">{current.email}</p> : <p className="text-sm text-text2">{t("security.recovery.none")}</p>}
          {save.isSuccess && save.data.email && !save.data.verified && (
            <Alert tone={save.data.sent ? "info" : "warning"}>{save.data.sent ? t("security.recovery.sent", { email: save.data.email }) : t("security.recovery.notSent")}</Alert>
          )}
          {current.email && !current.verified && !save.isSuccess && <Alert tone="info">{t("security.recovery.pending")}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="secondary"
              onClick={() => {
                save.reset();
                setEmail(current.email);
                setEditing(true);
              }}
            >
              {current.email ? t("security.recovery.change") : t("security.recovery.add")}
            </Button>
          </div>
        </div>
      )}
      {editing && (
        <form onSubmit={submit} className="flex max-w-sm flex-col gap-4">
          <TextField label={t("security.recovery.email")} hint={t("security.recovery.emailHint")} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus autoComplete="email" />
          <TextField label={t("security.password.current")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} required autoComplete="current-password" />
          {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" busy={save.isPending && save.variables !== ""}>
              {t("security.recovery.save")}
            </Button>
            {current?.email && (
              <Button type="button" variant="secondary" busy={save.isPending && save.variables === ""} onClick={() => password && save.mutate("")}>
                {t("security.recovery.remove")}
              </Button>
            )}
            <Button type="button" variant="ghost" onClick={() => setEditing(false)}>
              {t("common.cancel")}
            </Button>
          </div>
        </form>
      )}
    </Section>
  );
}

export function TwoStep({ user }: { user: User }) {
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

const scopeLabels: Record<string, string> = {
  mail: "security.apiKeys.scopes.mail",
  "mail:read": "security.apiKeys.scopes.read",
  "mail:draft": "security.apiKeys.scopes.draft",
  calendar: "security.apiKeys.calendarScopes.calendar",
  "calendar:read": "security.apiKeys.calendarScopes.read",
};

/** What a key may do, as chips: its mail and calendar access, and how many mailboxes it is limited to. */
function scopeChips(scopes: string[] | undefined): { key: string; count?: number }[] {
  if (!scopes) return [];
  const out: { key: string; count?: number }[] = scopes.filter((s) => scopeLabels[s]).map((s) => ({ key: scopeLabels[s]! }));
  const boxes = scopes.filter((s) => s.startsWith("mailbox:")).length;
  if (boxes) out.push({ key: "security.apiKeys.limitedTo", count: boxes });
  return out;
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
              {scopeChips(c.scopes).map((label) => (
                <Chip key={label.key} tone="neutral">
                  {label.key.includes(".calendarScopes.") && `${t("security.apiKeys.calendar")}: `}
                  {t(label.key, { count: label.count })}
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

export function Passkeys() {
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

interface Device {
  id: string;
  name: string;
  platform: string;
  model: string;
  app_version: string;
  push: boolean;
  created_at: string;
  last_used_at: string | null;
}

interface Pairing {
  code: string;
  url: string;
  expires_at: string;
}

export function Devices() {
  const { t } = useTranslation();
  const confirm = useConfirm();
  const date = useDateFormat();
  const client = useQueryClient();
  const [pairing, setPairing] = useState(false);
  const list = useQuery({ queryKey: ["devices"], queryFn: () => api<Device[]>("GET", "/account/devices") });
  const refresh = () => client.invalidateQueries({ queryKey: ["devices"] });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/devices/${id}`), onSettled: refresh });
  const devices = list.data;

  return (
    <Section
      title={t("security.devices.title")}
      description={t("security.devices.description")}
      aside={<Button onClick={() => setPairing(true)}>{t("security.devices.add")}</Button>}
    >
      {devices && devices.length === 0 && <p className="text-sm text-text2">{t("security.devices.empty")}</p>}
      {devices && devices.length > 0 && (
        <ul className="divide-y divide-line rounded-field border border-line" aria-label={t("security.devices.title")}>
          {devices.map((d) => (
            <li key={d.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3">
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 truncate text-sm font-semibold">
                  {d.name}
                  <Chip tone="neutral">{t(`security.devices.platforms.${d.platform}`, { defaultValue: d.platform })}</Chip>
                  {d.push && <Chip tone="info">{t("security.devices.push")}</Chip>}
                </p>
                <p className="text-[13px] text-text2">
                  {[d.model, d.app_version && t("security.devices.version", { version: d.app_version })].filter(Boolean).join(" · ")}
                  {(d.model || d.app_version) && " · "}
                  {t("security.created", { when: date(d.created_at) })} · {d.last_used_at ? t("security.lastUsed", { when: date(d.last_used_at) }) : t("security.neverUsed")}
                </p>
              </div>
              <Button
                variant="danger"
                size="sm"
                disabled={remove.isPending}
                onClick={async () => (await confirm(t("security.devices.confirmSignOut", { name: d.name }), { action: t("security.devices.signOut") })) && remove.mutate(d.id)}
              >
                {t("security.devices.signOut")}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {pairing && (
        <PairDevice
          onClose={() => {
            setPairing(false);
            void refresh();
          }}
        />
      )}
    </Section>
  );
}

function PairDevice({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const pairing = useMutation({ mutationFn: () => api<Pairing>("POST", "/account/devices/pairing") });
  const [now, setNow] = useState(() => Date.now());
  const { mutate } = pairing;
  useEffect(() => {
    mutate();
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [mutate]);
  const left = pairing.data ? Math.max(0, Math.round((Date.parse(pairing.data.expires_at) - now) / 1000)) : 0;

  return (
    <Modal title={t("security.devices.pairTitle")} onClose={onClose}>
      <p className="text-[15px] text-text2">{t("security.devices.pairBody")}</p>
      {pairing.isError && (
        <div className="mt-3">
          <Alert>{errorText(t, pairing.error)}</Alert>
        </div>
      )}
      {pairing.data && (
        <div className="mt-5 flex flex-col items-center gap-3">
          {left > 0 ? (
            <div className="rounded-card bg-white p-3">
              <QRCodeSVG value={pairing.data.url} size={208} title={t("security.devices.qr")} />
            </div>
          ) : (
            <p className="py-10 text-sm text-text2">{t("security.devices.expired")}</p>
          )}
          {left > 0 && (
            <a href={pairing.data.url} className="text-sm font-medium text-sail hover:underline">
              {t("security.devices.openOnMac")}
            </a>
          )}
          <p className="text-[13px] text-text2" aria-live="polite">
            {left > 0 ? t("security.devices.expiresIn", { time: `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}` }) : ""}
          </p>
        </div>
      )}
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" onClick={() => pairing.mutate()} disabled={pairing.isPending}>
          {t("security.devices.newCode")}
        </Button>
        <Button onClick={onClose}>{t("common.done")}</Button>
      </div>
    </Modal>
  );
}

export function AppPasswords() {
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

/** The address AI tools connect to, and the ones that signed in there. */
export function ConnectedApps() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const list = useQuery({ queryKey: ["apps"], queryFn: () => api<Credential[]>("GET", "/account/apps") });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/apps/${id}`), onSettled: () => client.invalidateQueries({ queryKey: ["apps"] }) });
  const address = `${window.location.origin}/mcp`;
  return (
    <Section title={t("security.apps.title")} description={t("security.apps.description")}>
      <div className="mb-4 flex items-center gap-2">
        <code className="min-w-0 flex-1 break-all rounded-field bg-ground px-3 py-2.5 font-mono text-sm">{address}</code>
        <CopyButton value={address} />
      </div>
      <CredentialList items={list.data} empty={t("security.apps.empty")} busy={remove.isPending} onRemove={(id) => remove.mutate(id)} />
      {(list.isError || remove.isError) && (
        <div className="mt-3">
          <Alert>{errorText(t, list.error ?? remove.error)}</Alert>
        </div>
      )}
    </Section>
  );
}

/** The server names and user names that IMAP and SMTP apps sign in with. */
export function useMailAppsInfo(enabled = true) {
  return useQuery({ queryKey: ["mail-apps"], queryFn: () => api<MailAppsInfo>("GET", "/account/mail-apps"), enabled });
}

/** Settings for Apple Mail, Outlook, Thunderbird and other IMAP apps. */
export function MailApps() {
  const { t } = useTranslation();
  const info = useMailAppsInfo();
  const d = info.data;
  if (!d?.enabled) return null;
  const server = (s: MailAppServer) => (
    <div key={`${s.protocol}-${s.port}`} className="flex flex-wrap items-baseline gap-x-2">
      <code className="font-mono text-ink">
        {s.host}:{s.port}
      </code>
      <span className="text-xs text-text2">{t(`security.mailApps.sockets.${s.socket}`)}</span>
    </div>
  );
  const users = d.addresses.length > 0 ? d.addresses : [d.username];
  const row = (label: string, value: ReactNode) => (
    <div className="flex flex-col gap-1 border-t border-line py-3 first:border-t-0 sm:flex-row sm:gap-4">
      <div className="text-sm font-medium text-text2 sm:w-40 sm:shrink-0">{label}</div>
      <div className="min-w-0 flex-1 text-sm">{value}</div>
    </div>
  );
  return (
    <Section title={t("security.mailApps.title")} description={t("security.mailApps.description")}>
      <div className="rounded-field bg-ground px-4 py-1">
        {row(t("security.mailApps.incoming"), d.incoming.map(server))}
        {d.outgoing.length > 0 && row(t("security.mailApps.outgoing"), d.outgoing.map(server))}
        {row(
          t("security.mailApps.username"),
          users.map((u) => (
            <code key={u} className="block break-all font-mono text-ink">
              {u}
            </code>
          )),
        )}
        {row(t("security.mailApps.password"), t("security.mailApps.passwordValue"))}
      </div>
      {d.outgoing.length === 0 && <p className="mt-3 text-sm text-text2">{t("security.mailApps.noSending")}</p>}
      {d.addresses.length > 0 && (
        <div className="mt-4">
          <p className="text-sm text-text2">{t("security.mailApps.apple")}</p>
          <div className="mt-2 flex flex-wrap gap-2">
            {d.addresses.map((a) => (
              <a
                key={a}
                href={`/api/v1/account/mail-apps/apple-profile?address=${encodeURIComponent(a)}`}
                download
                className="inline-flex items-center rounded-field px-3 py-2 text-sm font-medium text-ink ring-1 ring-line hover:bg-ground"
              >
                {d.addresses.length > 1 ? t("security.mailApps.appleProfileFor", { address: a }) : t("security.mailApps.appleProfile")}
              </a>
            ))}
          </div>
        </div>
      )}
    </Section>
  );
}

export function ApiKeys() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { accounts } = useAccounts();
  const [name, setName] = useState("");
  const [scope, setScope] = useState("mail");
  const [calendar, setCalendar] = useState("");
  const [limit, setLimit] = useState(false);
  const [mailboxes, setMailboxes] = useState<string[]>([]);
  const [created, setCreated] = useState<(Credential & { secret: string }) | null>(null);
  const list = useQuery({ queryKey: ["api-keys"], queryFn: () => api<Credential[]>("GET", "/account/api-keys") });
  const refresh = () => client.invalidateQueries({ queryKey: ["api-keys"] });
  const create = useMutation({
    mutationFn: () =>
      api<Credential & { secret: string }>("POST", "/account/api-keys", {
        name: name.trim(),
        scope,
        calendar,
        mailboxes: scope && limit ? mailboxes : [],
      }),
    onSuccess: (c) => {
      setCreated(c);
      setName("");
      setLimit(false);
      setMailboxes([]);
    },
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/account/api-keys/${id}`), onSettled: refresh });
  const origin = window.location.origin;

  return (
    <Section title={t("security.apiKeys.title")} description={t("security.apiKeys.description", { url: `${origin}/.well-known/jmap`, mcp: `${origin}/mcp` })}>
      <CredentialList items={list.data} empty={t("security.apiKeys.empty")} busy={remove.isPending} onRemove={(id) => remove.mutate(id)} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
        className="mt-4 flex flex-col gap-3"
      >
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-[200px] flex-1">
            <TextField label={t("security.apiKeys.name")} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("security.apiKeys.namePlaceholder")} required maxLength={100} />
          </div>
          <div className="w-44">
            <SelectField label={t("security.apiKeys.scope")} value={scope} onChange={(e) => setScope(e.target.value)}>
              <option value="mail">{t("security.apiKeys.scopes.mail")}</option>
              <option value="mail:draft">{t("security.apiKeys.scopes.draft")}</option>
              <option value="mail:read">{t("security.apiKeys.scopes.read")}</option>
              <option value="">{t("security.apiKeys.scopes.none")}</option>
            </SelectField>
          </div>
          <div className="w-44">
            <SelectField label={t("security.apiKeys.calendar")} value={calendar} onChange={(e) => setCalendar(e.target.value)}>
              <option value="">{t("security.apiKeys.calendarScopes.none")}</option>
              <option value="calendar:read">{t("security.apiKeys.calendarScopes.read")}</option>
              <option value="calendar">{t("security.apiKeys.calendarScopes.calendar")}</option>
            </SelectField>
          </div>
        </div>
        {scope && accounts.length > 1 && (
          <div className="flex flex-col gap-2">
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={limit} onCheckedChange={(v) => setLimit(!!v)} />
              {t("security.apiKeys.limit")}
            </label>
            {limit && (
              <div className="flex flex-wrap gap-x-5 gap-y-2 pl-6">
                {accounts.map((a) => (
                  <label key={a.id} className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={mailboxes.includes(a.id)}
                      onCheckedChange={(v) => setMailboxes((list) => (v ? [...list, a.id] : list.filter((id) => id !== a.id)))}
                    />
                    {a.name}
                  </label>
                ))}
              </div>
            )}
          </div>
        )}
        <div className="flex justify-end">
          <Button type="submit" busy={create.isPending} disabled={(!scope && !calendar) || (!!scope && limit && mailboxes.length === 0)}>
            {t("security.apiKeys.add")}
          </Button>
        </div>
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
