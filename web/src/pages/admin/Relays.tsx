import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Server } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Relay, type RelayKind } from "../../api";
import { Alert, Button, Card, Chip, CopyButton, Empty, Loading, Modal, PageHeader, SelectField, TextField, useDateFormat } from "../../ui";
import { Checkbox } from "@/components/ui/checkbox";

const kinds: RelayKind[] = ["smtp", "ses", "resend", "postmark"];
// Relays that can forward incoming mail to Mailsail.
const receives: Record<RelayKind, boolean> = { smtp: false, ses: true, resend: true, postmark: false };

export function Relays() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const relays = useQuery({ queryKey: ["relays"], queryFn: () => api<Relay[]>("GET", "/admin/relays") });
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Relay | null>(null);
  const invalidate = () => client.invalidateQueries({ queryKey: ["relays"] });
  const remove = useMutation({
    mutationFn: (r: Relay) => api("DELETE", `/admin/relays/${r.id}`),
    onSuccess: () => setDeleting(null),
    onSettled: invalidate,
  });
  const makeDefault = useMutation({
    mutationFn: (r: Relay) => api<Relay>("POST", `/admin/relays/${r.id}/default`),
    onSettled: () => {
      void invalidate();
      // The records a domain needs depend on the sending relay.
      void client.invalidateQueries({ queryKey: ["domains"] });
    },
  });
  const sending = relays.data?.some((r) => r.is_default);

  return (
    <>
      <PageHeader
        title={t("relays.title")}
        description={t("relays.description")}
        action={
          <Button onClick={() => setAdding(true)}>
            <Plus className="size-4" aria-hidden="true" />
            {t("relays.add")}
          </Button>
        }
      />

      {relays.data && !sending && (
        <div className="mb-6">
          <Alert tone="info">{t("relays.noSender")}</Alert>
        </div>
      )}
      {makeDefault.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, makeDefault.error)}</Alert>
        </div>
      )}

      <Card className="mb-6 overflow-hidden rounded-3xl">
        {relays.isPending ? (
          <Loading />
        ) : relays.isError ? (
          <Empty>{errorText(t, relays.error)}</Empty>
        ) : relays.data.length === 0 ? (
          <Empty>{t("relays.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {relays.data.map((r) => (
              <li key={r.id} className="flex flex-col gap-3 px-6 py-5">
                <div className="flex flex-wrap items-center gap-3">
                  <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-surface-muted text-text2">
                    <Server className="size-5" aria-hidden="true" />
                  </span>
                  <span className="min-w-0 flex-1 truncate text-[15px] font-semibold text-ink">{r.name}</span>
                  {r.outbound && !r.is_default && (
                    <Button variant="secondary" size="sm" busy={makeDefault.isPending && makeDefault.variables.id === r.id} onClick={() => makeDefault.mutate(r)}>
                      {t("relays.useForSending")}
                    </Button>
                  )}
                  <Button variant="secondary" size="sm" onClick={() => setDeleting(r)}>
                    {t("common.delete")}
                  </Button>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Chip tone="neutral">{t(`relays.kinds.${r.kind}`)}</Chip>
                  {r.inbound && <Chip tone="pass">{t("relays.receives")}</Chip>}
                  {r.outbound && <Chip tone={r.is_default ? "pass" : "neutral"}>{r.is_default ? t("relays.defaultSender") : t("relays.sends")}</Chip>}
                  <span className="text-xs text-text2">{t("relays.addedAt", { when: date(r.created_at) })}</span>
                </div>
                {r.webhook_url && (
                  <div className="flex flex-col gap-1.5 rounded-xl bg-surface-subtle p-3.5">
                    <span className="text-xs font-medium text-text2">{t("relays.webhookUrl")}</span>
                    <div className="flex items-center gap-2">
                      <code className="min-w-0 flex-1 truncate rounded-lg bg-surface px-3 py-1.5 font-mono text-xs ring-1 ring-line/70">{r.webhook_url}</code>
                      <CopyButton value={r.webhook_url} label={t("relays.copyWebhook")} />
                    </div>
                    <span className="text-xs text-text2">{t(`relays.webhookHint.${r.kind}`)}</span>
                  </div>
                )}
                <Settings relay={r} />
              </li>
            ))}
          </ul>
        )}
      </Card>

      <Card className="rounded-3xl">
        <div className="flex flex-col gap-1.5 px-6 py-5">
          <h2 className="text-base font-semibold text-ink">{t("relays.smtpTitle")}</h2>
          <p className="text-sm text-text2">{t("relays.smtpBody")}</p>
        </div>
      </Card>

      {adding && <AddRelay onClose={() => setAdding(false)} />}
      {deleting && (
        <Modal title={t("relays.deleteTitle")} onClose={() => setDeleting(null)}>
          <p className="text-[15px] text-text2">{t(deleting.is_default ? "relays.deleteDefaultBody" : "relays.deleteBody", { name: deleting.name })}</p>
          {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(deleting)}>
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

/** The relay's non-secret settings, so admins can tell relays apart. */
function Settings({ relay: r }: { relay: Relay }) {
  const { t } = useTranslation();
  const rows: [string, string | undefined][] = [
    [t("relays.fields.server"), r.host && `${r.host}:${r.port} (${t(`relays.tlsModes.${r.tls ?? "starttls"}`)})`],
    [t("relays.fields.username"), r.username],
    [t("relays.fields.region"), r.region],
    [t("relays.fields.accessKeyId"), r.access_key_id],
    [t("relays.fields.configurationSet"), r.configuration_set],
    [t("relays.fields.topicArn"), r.topic_arn],
    [t("relays.fields.eventsTopicArn"), r.events_topic_arn],
    [t("relays.fields.messageStream"), r.message_stream],
    [t("relays.fields.keyEnding"), r.api_key_hint],
  ];
  const shown = rows.filter(([, v]) => v);
  if (shown.length === 0) return null;
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-[13px]">
      {shown.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-text2">{k}</dt>
          <dd className="min-w-0 break-all font-mono">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

function Check({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="flex items-center gap-2 text-[15px]">
      <Checkbox checked={checked} onCheckedChange={(v) => onChange(v)} />
      {label}
    </label>
  );
}

function AddRelay({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [kind, setKind] = useState<RelayKind>("smtp");
  const [send, setSend] = useState(true);
  const [receive, setReceive] = useState(false);
  const [f, setF] = useState<Record<string, string>>({ name: "", port: "587", tls: "starttls" });
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const canReceive = receives[kind];
  const doesReceive = canReceive && receive;
  const doesSend = send || !canReceive;

  const create = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = { kind, name: f.name, send: doesSend, receive: doesReceive };
      const fields: Record<RelayKind, string[]> = {
        smtp: ["host", "tls", "username", "password"],
        ses: ["region", "access_key_id", "secret_access_key", "configuration_set", "events_topic_arn", "topic_arn"],
        resend: ["api_key", "webhook_secret"],
        postmark: ["server_token", "account_token", "message_stream"],
      };
      for (const k of fields[kind]) if (f[k]) body[k] = f[k].trim();
      if (kind === "smtp") body.port = Number(f.port) || 0;
      return api<Relay>("POST", "/admin/relays", body);
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["relays"] });
      void client.invalidateQueries({ queryKey: ["domains"] });
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate();
  };
  const secret = { type: "password", autoComplete: "off", className: "font-mono" } as const;
  const code = { autoCapitalize: "none", spellCheck: false, className: "font-mono" } as const;

  return (
    <Modal title={t("relays.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <SelectField label={t("relays.kind")} value={kind} onChange={(e) => setKind(e.target.value as RelayKind)}>
          {kinds.map((k) => (
            <option key={k} value={k}>
              {t(`relays.kinds.${k}`)}
            </option>
          ))}
        </SelectField>
        <TextField label={t("common.name")} value={f.name} onChange={set("name")} required autoFocus />
        {canReceive ? (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-[13px] font-medium text-text2">{t("relays.use")}</legend>
            <Check label={t("relays.useSend")} checked={doesSend} onChange={setSend} />
            <Check label={t("relays.useReceive")} checked={doesReceive} onChange={setReceive} />
          </fieldset>
        ) : (
          <p className="text-[13px] text-text2">{t("relays.sendOnly")}</p>
        )}

        {kind === "smtp" && (
          <>
            <div className="grid grid-cols-[1fr_120px] gap-3">
              <TextField label={t("relays.fields.host")} value={f.host ?? ""} onChange={set("host")} required {...code} placeholder="smtp.example.net" />
              <TextField label={t("relays.fields.port")} value={f.port} onChange={set("port")} required inputMode="numeric" />
            </div>
            <SelectField label={t("relays.fields.tls")} value={f.tls} onChange={set("tls")}>
              {["starttls", "tls", "none"].map((m) => (
                <option key={m} value={m}>
                  {t(`relays.tlsModes.${m}`)}
                </option>
              ))}
            </SelectField>
            <TextField label={t("relays.fields.username")} hint={t("relays.hints.credentials")} value={f.username ?? ""} onChange={set("username")} autoComplete="off" {...code} />
            <TextField label={t("relays.fields.password")} value={f.password ?? ""} onChange={set("password")} {...secret} />
          </>
        )}

        {kind === "ses" && (
          <>
            {doesSend && (
              <>
                <TextField label={t("relays.fields.region")} value={f.region ?? ""} onChange={set("region")} required {...code} placeholder="us-east-1" />
                <TextField label={t("relays.fields.accessKeyId")} hint={t("relays.hints.sesKey")} value={f.access_key_id ?? ""} onChange={set("access_key_id")} required {...code} />
                <TextField label={t("relays.fields.secretAccessKey")} value={f.secret_access_key ?? ""} onChange={set("secret_access_key")} required {...secret} />
                <TextField label={t("relays.fields.configurationSet")} hint={t("relays.hints.configurationSet")} value={f.configuration_set ?? ""} onChange={set("configuration_set")} {...code} />
                <TextField label={t("relays.fields.eventsTopicArn")} hint={t("relays.hints.eventsTopicArn")} value={f.events_topic_arn ?? ""} onChange={set("events_topic_arn")} {...code} placeholder="arn:aws:sns:us-east-1:123456789012:mailsail-events" />
              </>
            )}
            {doesReceive && (
              <TextField label={t("relays.fields.topicArn")} hint={t("relays.hints.topicArn")} value={f.topic_arn ?? ""} onChange={set("topic_arn")} required {...code} placeholder="arn:aws:sns:us-east-1:123456789012:mailsail-inbound" />
            )}
          </>
        )}

        {kind === "resend" && (
          <>
            <TextField label={t("relays.fields.apiKey")} hint={t("relays.hints.resendKey")} value={f.api_key ?? ""} onChange={set("api_key")} required {...secret} />
            <TextField label={t("relays.fields.webhookSecret")} hint={t("relays.hints.webhookSecret")} value={f.webhook_secret ?? ""} onChange={set("webhook_secret")} required={doesReceive} {...secret} />
          </>
        )}

        {kind === "postmark" && (
          <>
            <TextField label={t("relays.fields.serverToken")} value={f.server_token ?? ""} onChange={set("server_token")} required {...secret} />
            <TextField label={t("relays.fields.accountToken")} hint={t("relays.hints.accountToken")} value={f.account_token ?? ""} onChange={set("account_token")} {...secret} />
            <TextField label={t("relays.fields.messageStream")} hint={t("relays.hints.messageStream")} value={f.message_stream ?? ""} onChange={set("message_stream")} {...code} placeholder="outbound" />
          </>
        )}

        <p className="text-[13px] text-text2">{t("relays.checkedFirst")}</p>
        {create.isError && <Alert>{errorText(t, create.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={create.isPending}>
            {create.isPending ? t("relays.checking") : t("relays.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
