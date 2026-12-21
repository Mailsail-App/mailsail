import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Plus, Trash2 } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Mailbox } from "../../api";
import { useConfirm } from "../../confirm";
import { Alert, Button, Card, Chip, Empty, IconButton, Loading, Modal, PageHeader, SelectField, TextField, useDateFormat } from "../../ui";
import type { LegalHold, RetentionRule } from "../../workspace";

const rulesKey = ["admin-retention"] as const;
const holdsKey = ["admin-legal-holds"] as const;

/** Retention rules and legal holds. */
export function Compliance() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader title={t("compliance.title")} description={t("compliance.description")} />
      <Retention />
      <Holds />
    </>
  );
}

function useMailboxes() {
  return useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
}

function Retention() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const rules = useQuery({ queryKey: rulesKey, queryFn: () => api<RetentionRule[]>("GET", "/admin/retention") });
  const [adding, setAdding] = useState(false);
  const refresh = () => void client.invalidateQueries({ queryKey: rulesKey });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/admin/retention/${id}`), onSuccess: refresh });

  return (
    <section className="mb-8">
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("compliance.retentionTitle")}</h2>
          <p className="text-[13px] text-text2">{t("compliance.retentionDescription")}</p>
        </div>
        <Button variant="secondary" onClick={() => setAdding(true)}>
          <Plus className="size-4" aria-hidden="true" />
          {t("compliance.addRule")}
        </Button>
      </div>
      {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
      <Card className="overflow-hidden rounded-3xl">
        {rules.isPending ? (
          <Loading />
        ) : rules.isError ? (
          <Empty>{errorText(t, rules.error)}</Empty>
        ) : rules.data.length === 0 ? (
          <Empty>{t("compliance.noRules")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {rules.data.map((r) => (
              <li key={r.id} className="flex items-center gap-3 px-5 py-3">
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-semibold">{r.mailbox_id ? r.mailbox_address : t("compliance.everyMailbox")}</p>
                  <p className="text-xs text-text2">{t("compliance.keepFor", { count: r.days })}</p>
                </div>
                <IconButton
                  aria-label={t("common.remove")}
                  title={t("common.remove")}
                  className="hover:text-danger"
                  onClick={() => void confirm(t("compliance.confirmRemoveRule"), { action: t("common.remove") }).then((ok) => ok && remove.mutate(r.id))}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {adding && <RuleForm onClose={() => setAdding(false)} onSaved={() => (refresh(), setAdding(false))} />}
    </section>
  );
}

function RuleForm({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const mailboxes = useMailboxes();
  const [mailbox, setMailbox] = useState("");
  const [days, setDays] = useState("365");
  const save = useMutation({
    mutationFn: () => api("PUT", "/admin/retention", { mailbox_id: mailbox || null, days: Number(days) }),
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <Modal title={t("compliance.addRule")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <SelectField label={t("compliance.appliesTo")} value={mailbox} onChange={(e) => setMailbox(e.target.value)}>
          <option value="">{t("compliance.everyMailbox")}</option>
          {(mailboxes.data ?? []).map((m) => (
            <option key={m.id} value={m.id}>
              {m.address}
            </option>
          ))}
        </SelectField>
        <TextField label={t("compliance.days")} hint={t("compliance.daysHint")} type="number" min={1} max={36500} value={days} onChange={(e) => setDays(e.target.value)} required />
        <Alert tone="warning">{t("compliance.ruleWarning")}</Alert>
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

function Holds() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const date = useDateFormat();
  const holds = useQuery({ queryKey: holdsKey, queryFn: () => api<LegalHold[]>("GET", "/admin/legal-holds") });
  const [adding, setAdding] = useState(false);
  const refresh = () => void client.invalidateQueries({ queryKey: holdsKey });
  const release = useMutation({ mutationFn: (id: string) => api("POST", `/admin/legal-holds/${id}/release`), onSuccess: refresh });

  return (
    <section>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("compliance.holdsTitle")}</h2>
          <p className="text-[13px] text-text2">{t("compliance.holdsDescription")}</p>
        </div>
        <Button variant="secondary" onClick={() => setAdding(true)}>
          <Plus className="size-4" aria-hidden="true" />
          {t("compliance.addHold")}
        </Button>
      </div>
      {release.isError && <Alert>{errorText(t, release.error)}</Alert>}
      <Card className="overflow-hidden rounded-3xl">
        {holds.isPending ? (
          <Loading />
        ) : holds.isError ? (
          <Empty>{errorText(t, holds.error)}</Empty>
        ) : holds.data.length === 0 ? (
          <Empty>{t("compliance.noHolds")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {holds.data.map((h) => (
              <li key={h.id} className="flex flex-wrap items-center gap-3 px-5 py-3">
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                    {h.name}
                    {h.released_at ? <Chip tone="neutral">{t("compliance.released")}</Chip> : <Chip tone="mismatch">{t("compliance.active")}</Chip>}
                  </p>
                  <p className="text-xs text-text2">
                    {h.mailbox_id ? h.mailbox_address : t("compliance.everyMailbox")} · {t("compliance.since", { date: date(h.created_at) })}
                    {!h.released_at && ` · ${t("compliance.preserved", { count: h.preserved })}`}
                  </p>
                </div>
                {!h.released_at && (
                  <>
                    <a
                      href={`/api/v1/admin/legal-holds/${h.id}/export`}
                      className="inline-flex h-8 items-center gap-1.5 rounded-full border border-line px-3 text-[13px] font-medium hover:bg-canvas-hover"
                    >
                      <Download className="size-4" aria-hidden="true" />
                      {t("compliance.export")}
                    </a>
                    <Button
                      variant="secondary"
                      size="sm"
                      busy={release.isPending}
                      onClick={() => void confirm(t("compliance.confirmRelease", { name: h.name }), { action: t("compliance.release") }).then((ok) => ok && release.mutate(h.id))}
                    >
                      {t("compliance.release")}
                    </Button>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}
      </Card>
      {adding && <HoldForm onClose={() => setAdding(false)} onSaved={() => (refresh(), setAdding(false))} />}
    </section>
  );
}

function HoldForm({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const mailboxes = useMailboxes();
  const [name, setName] = useState("");
  const [mailbox, setMailbox] = useState("");
  const save = useMutation({ mutationFn: () => api("POST", "/admin/legal-holds", { name, mailbox_id: mailbox || null }), onSuccess: onSaved });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <Modal title={t("compliance.addHold")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("compliance.holdName")} hint={t("compliance.holdNameHint")} value={name} onChange={(e) => setName(e.target.value)} required maxLength={200} autoFocus />
        <SelectField label={t("compliance.holdScope")} value={mailbox} onChange={(e) => setMailbox(e.target.value)}>
          <option value="">{t("compliance.everyMailbox")}</option>
          {(mailboxes.data ?? []).map((m) => (
            <option key={m.id} value={m.id}>
              {m.address}
            </option>
          ))}
        </SelectField>
        <p className="text-[13px] text-text2">{t("compliance.holdExplain")}</p>
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending}>
            {t("compliance.startHold")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
