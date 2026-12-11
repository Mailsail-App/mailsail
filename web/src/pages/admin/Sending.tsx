import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type SendingSettings, type Suppression } from "../../api";
import { Alert, Button, Card, Chip, cx, Empty, inputClass, Loading, Modal, PageHeader, TextField, useDateFormat } from "../../ui";
import { Input } from "@/components/ui/input";

export function Sending() {
  const { t } = useTranslation();
  return (
    <>
        <PageHeader title={t("sending.title")} description={t("sending.description")} />
        <Limit />
        <Suppressions />
    </>
  );
}

const pausedText = {
  bounce_rate: "sending.paused_bounce_rate",
  complaint_rate: "sending.paused_complaint_rate",
  operator: "sending.paused_operator",
} as const;

function Limit() {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const settings = useQuery({ queryKey: ["sending"], queryFn: () => api<SendingSettings>("GET", "/admin/sending") });
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState("");
  const save = useMutation({
    mutationFn: (limit: number | null) => api<SendingSettings>("PUT", "/admin/sending", { daily_limit: limit }),
    onSuccess: (s) => {
      client.setQueryData(["sending"], s);
      setEditing(false);
    },
  });
  const num = (n: number) => n.toLocaleString(i18n.language);
  const date = useDateFormat();
  const resume = useMutation({
    mutationFn: (s: SendingSettings) => api<SendingSettings>("PUT", "/admin/sending", { daily_limit: s.daily_limit, resume: true }),
    onSuccess: (s) => client.setQueryData(["sending"], s),
  });

  if (settings.isPending) return <Loading />;
  if (settings.isError) return <Empty>{errorText(t, settings.error)}</Empty>;
  const s = settings.data;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(value.trim() === "" ? null : Number(value));
  };

  return (
    <>
    {s.paused_at && (
      <Card className="mb-6 border-red-200 dark:border-red-500/30">
        <div className="flex flex-wrap items-start gap-4 px-5 py-4">
          <div className="min-w-0 flex-1">
            <h2 className="text-[15px] font-semibold text-red-900">{t("sending.pausedTitle")}</h2>
            <p className="mt-1 text-[13px] text-text2">
              {t(pausedText[s.paused_reason ?? "operator"], { date: date(s.paused_at) })}
            </p>
            {!s.editable && <p className="mt-1 text-[13px] text-text2">{t("sending.pausedContact")}</p>}
            {resume.isError && (
                <div className="mt-2">
                  <Alert>{errorText(t, resume.error)}</Alert>
                </div>
              )}
          </div>
          {s.editable && (
            <Button variant="secondary" onClick={() => resume.mutate(s)} busy={resume.isPending}>
              {t("sending.resume")}
            </Button>
          )}
        </div>
      </Card>
    )}
    <Card className="mb-6 rounded-3xl">
      <div className="flex flex-wrap items-start gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("sending.limitTitle")}</h2>
          <p className="mt-1 text-[17px] font-bold">
            {s.effective_limit === null ? t("sending.unlimited") : t("sending.perDay", { count: s.effective_limit, n: num(s.effective_limit) })}
          </p>
          <p className="mt-0.5 text-[13px] text-text2">
            {t("sending.usedToday", { n: num(s.used_today) })}
            {s.daily_limit === null && s.default_limit !== null && ` · ${t("sending.fromDefault")}`}
          </p>
          {!s.editable && <p className="mt-2 text-[13px] text-text2">{t("sending.setByPlan")}</p>}
          {s.new_user_limit !== null && s.new_until && (
            <p className="mt-2 text-[13px] text-text2">{t("sending.newLimit", { n: num(s.new_user_limit), date: date(s.new_until) })}</p>
          )}
        </div>
        {s.editable && (
          <Button
            variant="secondary"
            onClick={() => {
              setValue(s.daily_limit === null ? "" : String(s.daily_limit));
              setEditing(true);
            }}
          >
            {t("sending.change")}
          </Button>
        )}
      </div>
      {editing && (
        <Modal title={t("sending.limitTitle")} onClose={() => setEditing(false)}>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <TextField
              label={t("sending.limitLabel")}
              hint={s.default_limit === null ? t("sending.limitHintNone") : t("sending.limitHintDefault", { n: num(s.default_limit) })}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              inputMode="numeric"
              autoFocus
            />
            {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setEditing(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" busy={save.isPending}>
                {t("common.save")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </Card>
    </>
  );
}

const reasonTone = { hard_bounce: "mismatch", complaint: "missing", manual: "neutral" } as const;

function Suppressions() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const [query, setQuery] = useState("");
  const list = useQuery({
    queryKey: ["suppressions", query],
    queryFn: () => api<Suppression[]>("GET", `/admin/suppressions${query ? `?q=${encodeURIComponent(query)}` : ""}`),
  });
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Suppression | null>(null);
  const remove = useMutation({
    mutationFn: (s: Suppression) => api("DELETE", `/admin/suppressions/${encodeURIComponent(s.address)}`),
    onSuccess: () => setRemoving(null),
    onSettled: () => client.invalidateQueries({ queryKey: ["suppressions"] }),
  });

  return (
    <>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("sending.suppressionsTitle")}</h2>
          <p className="text-[13px] text-text2">{t("sending.suppressionsHint")}</p>
        </div>
        <Input
          type="search"
          aria-label={t("sending.search")}
          placeholder={t("sending.search")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          className={cx(inputClass, "h-10 w-56")}
        />
        <Button onClick={() => setAdding(true)}>{t("sending.addSuppression")}</Button>
      </div>
      <Card className="overflow-hidden rounded-3xl">
        {list.isPending ? (
          <Loading />
        ) : list.isError ? (
          <Empty>{errorText(t, list.error)}</Empty>
        ) : list.data.length === 0 ? (
          <Empty>{query ? t("sending.noMatches") : t("sending.empty")}</Empty>
        ) : (
          <table className="w-full text-left text-sm">
            <thead className="border-b border-line-subtle bg-surface-subtle/80 text-[11px] font-semibold uppercase tracking-wider text-text2">
              <tr>
                <th className="px-5 py-2.5">{t("sending.columns.address")}</th>
                <th className="px-3 py-2.5">{t("sending.columns.reason")}</th>
                <th className="hidden px-3 py-2.5 sm:table-cell">{t("sending.columns.since")}</th>
                <th className="px-5 py-2.5" />
              </tr>
            </thead>
            <tbody className="divide-y divide-line-subtle">
              {list.data.map((s) => (
                <tr key={s.address} className="align-top transition-colors hover:bg-surface-subtle/60">
                  <td className="break-all px-5 py-3 font-mono text-xs text-ink">{s.address}</td>
                  <td className="px-3 py-3">
                    <Chip tone={reasonTone[s.reason]}>{t(`sending.reasons.${s.reason}`)}</Chip>
                    {s.detail && <p className="mt-1 max-w-[320px] break-words text-xs text-text2">{s.detail}</p>}
                  </td>
                  <td className="hidden whitespace-nowrap px-3 py-3 text-xs text-text2 sm:table-cell">{date(s.created_at)}</td>
                  <td className="px-5 py-3 text-right">
                    <Button variant="secondary" size="sm" onClick={() => setRemoving(s)}>
                      {t("common.remove")}
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>

      {adding && <AddSuppression onClose={() => setAdding(false)} />}
      {removing && (
        <Modal title={t("sending.removeTitle")} onClose={() => setRemoving(null)}>
          <p className="text-[15px] text-text2">{t(removing.reason === "complaint" ? "sending.removeComplaint" : "sending.removeBody", { address: removing.address })}</p>
          {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRemoving(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(removing)}>
              {t("common.remove")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

function AddSuppression({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [address, setAddress] = useState("");
  const [note, setNote] = useState("");
  const add = useMutation({
    mutationFn: () => api<Suppression>("POST", "/admin/suppressions", { address, note }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["suppressions"] });
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    add.mutate();
  };
  return (
    <Modal title={t("sending.addSuppression")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("common.email")} type="email" value={address} onChange={(e) => setAddress(e.target.value)} required autoFocus />
        <TextField label={t("sending.note")} value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
        {add.isError && <Alert>{errorText(t, add.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={add.isPending}>
            {t("sending.addSuppression")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
