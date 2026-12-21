import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { useConfirm } from "../../confirm";
import { Toggle } from "../../team/Toggle";
import { Alert, Button, Card, Chip, CopyButton, Empty, Loading, Modal, PageHeader, TextField } from "../../ui";
import type { SSOSettings } from "../../workspace";

const ssoKey = ["admin-sso"] as const;

/** Single sign-on with an OpenID Connect provider, and SCIM provisioning. */
export function SingleSignOn() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const settings = useQuery({ queryKey: ssoKey, queryFn: () => api<SSOSettings>("GET", "/admin/sso") });
  const [editing, setEditing] = useState(false);
  const [token, setToken] = useState<string | null>(null);
  const set = (s?: SSOSettings) => (s ? client.setQueryData(ssoKey, s) : void client.invalidateQueries({ queryKey: ssoKey }));
  const remove = useMutation({ mutationFn: () => api("DELETE", "/admin/sso"), onSuccess: () => set() });
  const rotate = useMutation({
    mutationFn: () => api<{ token: string; settings: SSOSettings }>("POST", "/admin/sso/scim-token"),
    onSuccess: (r) => (setToken(r.token), set(r.settings)),
  });
  const revoke = useMutation({ mutationFn: () => api("DELETE", "/admin/sso/scim-token"), onSuccess: () => set() });

  if (settings.isPending) return <Loading />;
  if (settings.isError) return <Empty>{errorText(t, settings.error)}</Empty>;
  const s = settings.data;
  const error = remove.error ?? rotate.error ?? revoke.error;

  return (
    <>
      <PageHeader title={t("sso.title")} description={t("sso.description")} />
      {error && <Alert>{errorText(t, error)}</Alert>}
      <Card className="mb-6 rounded-3xl">
        <div className="flex flex-wrap items-start gap-4 px-6 py-5">
          <div className="min-w-0 flex-1">
            <h2 className="flex items-center gap-2 text-[15px] font-semibold">
              {t("sso.provider")}
              {s.configured ? <Chip tone="pass">{t("sso.on")}</Chip> : <Chip tone="neutral">{t("sso.off")}</Chip>}
              {s.enforced && <Chip tone="info">{t("sso.required")}</Chip>}
            </h2>
            {s.configured ? (
              <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
                <dt className="text-text2">{t("sso.issuer")}</dt>
                <dd className="break-all font-mono text-xs leading-5">{s.issuer}</dd>
                <dt className="text-text2">{t("sso.clientId")}</dt>
                <dd className="break-all font-mono text-xs leading-5">{s.client_id}</dd>
                <dt className="text-text2">{t("sso.newPeople")}</dt>
                <dd>{s.auto_create ? t("sso.autoCreateOn") : t("sso.autoCreateOff")}</dd>
              </dl>
            ) : (
              <p className="mt-1 text-[13px] text-text2">{t("sso.none")}</p>
            )}
            <p className="mt-3 text-xs text-text2">{t("sso.redirectHint")}</p>
            <div className="mt-1 flex items-center gap-2">
              <code className="break-all rounded-lg bg-surface-subtle px-2 py-1 font-mono text-xs">{s.redirect_uri}</code>
              <CopyButton value={s.redirect_uri} />
            </div>
          </div>
          <div className="flex gap-2">
            {s.configured && (
              <Button
                variant="secondary"
                busy={remove.isPending}
                onClick={() => void confirm(t("sso.confirmRemove"), { action: t("common.remove") }).then((ok) => ok && remove.mutate())}
              >
                {t("common.remove")}
              </Button>
            )}
            <Button onClick={() => setEditing(true)}>{s.configured ? t("sso.change") : t("sso.setUp")}</Button>
          </div>
        </div>
      </Card>

      <Card className="rounded-3xl">
        <div className="flex flex-wrap items-start gap-4 px-6 py-5">
          <div className="min-w-0 flex-1">
            <h2 className="flex items-center gap-2 text-[15px] font-semibold">
              {t("sso.scimTitle")}
              {s.scim ? <Chip tone="pass">{t("sso.on")}</Chip> : <Chip tone="neutral">{t("sso.off")}</Chip>}
            </h2>
            <p className="mt-1 text-[13px] text-text2">{t("sso.scimDescription")}</p>
            <div className="mt-2 flex items-center gap-2">
              <code className="break-all rounded-lg bg-surface-subtle px-2 py-1 font-mono text-xs">{s.scim_url}</code>
              <CopyButton value={s.scim_url} />
            </div>
            {s.scim && <p className="mt-2 text-xs text-text2">{t("sso.tokenHint", { hint: s.scim_token_hint })}</p>}
          </div>
          <div className="flex gap-2">
            {s.scim && (
              <Button
                variant="secondary"
                busy={revoke.isPending}
                onClick={() => void confirm(t("sso.confirmRevoke"), { action: t("sso.revoke") }).then((ok) => ok && revoke.mutate())}
              >
                {t("sso.revoke")}
              </Button>
            )}
            <Button disabled={!s.configured} busy={rotate.isPending} onClick={() => rotate.mutate()}>
              {s.scim ? t("sso.newToken") : t("sso.makeToken")}
            </Button>
          </div>
        </div>
      </Card>

      {editing && <SSOForm current={s} onClose={() => setEditing(false)} onSaved={(n) => (set(n), setEditing(false))} />}
      {token && (
        <Modal title={t("sso.tokenTitle")} onClose={() => setToken(null)}>
          <div className="flex flex-col gap-4">
            <Alert tone="warning">{t("sso.tokenOnce")}</Alert>
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 break-all rounded-lg bg-surface-subtle px-2 py-1.5 font-mono text-xs">{token}</code>
              <CopyButton value={token} />
            </div>
            <div className="flex justify-end">
              <Button onClick={() => setToken(null)}>{t("common.done")}</Button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}

function SSOForm({ current, onClose, onSaved }: { current: SSOSettings; onClose: () => void; onSaved: (s: SSOSettings) => void }) {
  const { t } = useTranslation();
  const [issuer, setIssuer] = useState(current.issuer ?? "");
  const [clientId, setClientId] = useState(current.client_id ?? "");
  const [secret, setSecret] = useState("");
  const [enforced, setEnforced] = useState(current.enforced);
  const [autoCreate, setAutoCreate] = useState(current.auto_create);
  const save = useMutation({
    mutationFn: () =>
      api<SSOSettings>("PUT", "/admin/sso", { issuer: issuer.trim(), client_id: clientId.trim(), client_secret: secret.trim(), enforced, auto_create: autoCreate }),
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  return (
    <Modal title={t("sso.provider")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("sso.issuer")} hint={t("sso.issuerHint")} value={issuer} onChange={(e) => setIssuer(e.target.value)} required inputMode="url" placeholder="https://login.example.com" />
        <TextField label={t("sso.clientId")} value={clientId} onChange={(e) => setClientId(e.target.value)} required />
        <TextField
          label={t("sso.clientSecret")}
          hint={current.has_secret ? t("sso.secretKeep") : t("sso.secretHint")}
          type="password"
          autoComplete="off"
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <Toggle checked={autoCreate} onChange={setAutoCreate} label={t("sso.autoCreate")} hint={t("sso.autoCreateHint")} />
        <Toggle checked={enforced} onChange={setEnforced} label={t("sso.enforce")} hint={t("sso.enforceHint")} />
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
