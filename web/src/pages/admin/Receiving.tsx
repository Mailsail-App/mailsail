import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Relay, type RelayKind } from "../../api";
import { Alert, Button, Card, Chip, CopyButton, Empty, Loading, Modal, PageHeader, SelectField, TextField, useDateFormat } from "../../ui";

const kinds: RelayKind[] = ["ses", "resend"];

export function Receiving() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const relays = useQuery({ queryKey: ["relays"], queryFn: () => api<Relay[]>("GET", "/admin/relays") });
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Relay | null>(null);
  const remove = useMutation({
    mutationFn: (r: Relay) => api("DELETE", `/admin/relays/${r.id}`),
    onSuccess: () => setDeleting(null),
    onSettled: () => client.invalidateQueries({ queryKey: ["relays"] }),
  });

  return (
    <>
      <PageHeader title={t("receiving.title")} description={t("receiving.description")} action={<Button onClick={() => setAdding(true)}>{t("receiving.add")}</Button>} />

      <Card className="mb-6">
        <div className="flex flex-col gap-2 px-5 py-4">
          <h2 className="text-[15px] font-semibold">{t("receiving.smtpTitle")}</h2>
          <p className="text-[14px] text-text2">{t("receiving.smtpBody")}</p>
        </div>
      </Card>

      <h2 className="mb-3 text-[15px] font-semibold">{t("receiving.relaysTitle")}</h2>
      <Card>
        {relays.isPending ? (
          <Loading />
        ) : relays.isError ? (
          <Empty>{errorText(t, relays.error)}</Empty>
        ) : relays.data.length === 0 ? (
          <Empty>{t("receiving.empty")}</Empty>
        ) : (
          <ul>
            {relays.data.map((r) => (
              <li key={r.id} className="flex flex-col gap-3 border-b border-line px-5 py-4 last:border-0">
                <div className="flex flex-wrap items-center gap-3">
                  <span className="min-w-0 flex-1 truncate text-[15px] font-semibold">{r.name}</span>
                  <Chip tone={r.status === "active" ? "pass" : "missing"}>{t(`receiving.kinds.${r.kind}`)}</Chip>
                  <span className="text-[13px] text-text2">{t("receiving.addedAt", { when: date(r.created_at) })}</span>
                  <Button variant="secondary" onClick={() => setDeleting(r)}>
                    {t("common.delete")}
                  </Button>
                </div>
                <div className="flex flex-col gap-1">
                  <span className="text-[13px] font-medium text-text2">{t("receiving.webhookUrl")}</span>
                  <div className="flex items-center gap-2">
                    <code className="min-w-0 flex-1 truncate rounded-field bg-sail-tint px-3 py-2 font-mono text-[13px]">{r.webhook_url}</code>
                    <CopyButton value={r.webhook_url} label={t("receiving.copyWebhook")} />
                  </div>
                  <span className="text-[13px] text-text2">{t(`receiving.webhookHint.${r.kind}`)}</span>
                </div>
                {r.topic_arn && <span className="font-mono text-[13px] text-text2">{r.topic_arn}</span>}
                {r.api_key_hint && <span className="text-[13px] text-text2">{t("receiving.apiKeyHint", { hint: r.api_key_hint })}</span>}
              </li>
            ))}
          </ul>
        )}
      </Card>

      {adding && <AddRelay onClose={() => setAdding(false)} />}
      {deleting && (
        <Modal title={t("receiving.deleteTitle")} onClose={() => setDeleting(null)}>
          <p className="text-[15px] text-text2">{t("receiving.deleteBody", { name: deleting.name })}</p>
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

function AddRelay({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [kind, setKind] = useState<RelayKind>("ses");
  const [name, setName] = useState("");
  const [topicArn, setTopicArn] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [secret, setSecret] = useState("");
  const create = useMutation({
    mutationFn: () =>
      api<Relay>("POST", "/admin/relays", kind === "ses" ? { kind, name, topic_arn: topicArn } : { kind, name, api_key: apiKey, webhook_secret: secret }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["relays"] });
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate();
  };
  return (
    <Modal title={t("receiving.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <SelectField label={t("receiving.kind")} value={kind} onChange={(e) => setKind(e.target.value as RelayKind)}>
          {kinds.map((k) => (
            <option key={k} value={k}>
              {t(`receiving.kinds.${k}`)}
            </option>
          ))}
        </SelectField>
        <TextField label={t("common.name")} value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        {kind === "ses" ? (
          <TextField label={t("receiving.topicArn")} hint={t("receiving.topicArnHint")} value={topicArn} onChange={(e) => setTopicArn(e.target.value)} required autoCapitalize="none" spellCheck={false} className="font-mono" placeholder="arn:aws:sns:us-east-1:123456789012:mailsail-inbound" />
        ) : (
          <>
            <TextField label={t("receiving.apiKey")} hint={t("receiving.apiKeyHelp")} type="password" value={apiKey} onChange={(e) => setApiKey(e.target.value)} required autoComplete="off" className="font-mono" />
            <TextField label={t("receiving.webhookSecret")} hint={t("receiving.webhookSecretHint")} type="password" value={secret} onChange={(e) => setSecret(e.target.value)} required autoComplete="off" className="font-mono" />
          </>
        )}
        {create.isError && <Alert>{errorText(t, create.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={create.isPending}>
            {t("receiving.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
