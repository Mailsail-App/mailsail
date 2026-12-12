import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { aiStatusKey, type AISettings, type AIUsageRow } from "../../ai/api";
import { api, errorText } from "../../api";
import { useConfirm } from "../../confirm";
import { Alert, Button, Card, Chip, Empty, Loading, Modal, PageHeader, Select, SelectField, TextField, useDateFormat } from "../../ui";

const settingsKey = ["admin-ai"] as const;
const defaultModels = { anthropic: "claude-sonnet-5-5", openai: "" } as const;

/** The workspace's model key for the assistant, and how much members use it. */
export function AI() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader title={t("aiAdmin.title")} description={t("aiAdmin.description")} />
      <Provider />
      <Usage />
    </>
  );
}

function Provider() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const date = useDateFormat();
  const settings = useQuery({ queryKey: settingsKey, queryFn: () => api<AISettings>("GET", "/admin/ai") });
  const [editing, setEditing] = useState(false);
  const refresh = (s?: AISettings) => {
    if (s) client.setQueryData(settingsKey, s);
    else void client.invalidateQueries({ queryKey: settingsKey });
    void client.invalidateQueries({ queryKey: aiStatusKey });
  };
  const remove = useMutation({ mutationFn: () => api("DELETE", "/admin/ai"), onSuccess: () => refresh() });

  if (settings.isPending) return <Loading />;
  if (settings.isError) return <Empty>{errorText(t, settings.error)}</Empty>;
  const s = settings.data;

  return (
    <Card className="mb-8 rounded-3xl">
      <div className="flex flex-wrap items-start gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="flex items-center gap-2 text-[15px] font-semibold">
            {t("aiAdmin.modelTitle")}
            {s.configured ? <Chip tone="pass">{t("aiAdmin.on")}</Chip> : <Chip tone="neutral">{t("aiAdmin.off")}</Chip>}
          </h2>
          {s.configured ? (
            <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
              <dt className="text-text2">{t("aiAdmin.provider")}</dt>
              <dd>{t(`aiAdmin.providers.${s.provider ?? "anthropic"}`)}</dd>
              <dt className="text-text2">{t("aiAdmin.model")}</dt>
              <dd className="font-mono text-xs leading-5">{s.model}</dd>
              {s.base_url && (
                <>
                  <dt className="text-text2">{t("aiAdmin.baseUrl")}</dt>
                  <dd className="break-all font-mono text-xs leading-5">{s.base_url}</dd>
                </>
              )}
              <dt className="text-text2">{t("aiAdmin.key")}</dt>
              <dd className="font-mono text-xs leading-5">{t("aiAdmin.keyHint", { hint: s.key_hint })}</dd>
              <dt className="text-text2">{t("aiAdmin.updated")}</dt>
              <dd>{date(s.updated_at)}</dd>
            </dl>
          ) : (
            <p className="mt-1 text-[13px] text-text2">{s.hosted ? t("aiAdmin.hosted") : t("aiAdmin.none")}</p>
          )}
          {remove.isError && (
            <div className="mt-2">
              <Alert>{errorText(t, remove.error)}</Alert>
            </div>
          )}
        </div>
        <div className="flex gap-2">
          {s.configured && (
            <Button
              variant="secondary"
              busy={remove.isPending}
              onClick={() => void confirm(t("aiAdmin.confirmRemove"), { action: t("common.remove") }).then((ok) => ok && remove.mutate())}
            >
              {t("common.remove")}
            </Button>
          )}
          <Button onClick={() => setEditing(true)}>{s.configured ? t("aiAdmin.change") : t("aiAdmin.setUp")}</Button>
        </div>
      </div>
      {editing && <ProviderForm current={s} onClose={() => setEditing(false)} onSaved={(n) => (refresh(n), setEditing(false))} />}
    </Card>
  );
}

function ProviderForm({ current, onClose, onSaved }: { current: AISettings; onClose: () => void; onSaved: (s: AISettings) => void }) {
  const { t } = useTranslation();
  const [provider, setProvider] = useState<"anthropic" | "openai">(current.provider ?? "anthropic");
  const [model, setModel] = useState(current.model ?? defaultModels.anthropic);
  const [baseUrl, setBaseUrl] = useState(current.base_url ?? "");
  const [key, setKey] = useState("");
  const keepsKey = current.configured && current.provider === provider;
  const save = useMutation({
    mutationFn: () => api<AISettings>("PUT", "/admin/ai", { provider, model: model.trim(), base_url: baseUrl.trim(), api_key: key.trim() }),
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  return (
    <Modal title={t("aiAdmin.modelTitle")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <SelectField
          label={t("aiAdmin.provider")}
          value={provider}
          onChange={(e) => {
            const p = e.target.value as "anthropic" | "openai";
            setProvider(p);
            if (!model || model === defaultModels[provider]) setModel(defaultModels[p]);
          }}
        >
          <option value="anthropic">{t("aiAdmin.providers.anthropic")}</option>
          <option value="openai">{t("aiAdmin.providers.openai")}</option>
        </SelectField>
        <TextField label={t("aiAdmin.model")} hint={provider === "anthropic" ? t("aiAdmin.modelHintAnthropic") : t("aiAdmin.modelHintOpenAI")} value={model} onChange={(e) => setModel(e.target.value)} required />
        <TextField
          label={t("aiAdmin.baseUrl")}
          hint={provider === "anthropic" ? t("aiAdmin.baseUrlHintAnthropic") : t("aiAdmin.baseUrlHintOpenAI")}
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          placeholder={provider === "anthropic" ? "https://api.anthropic.com" : "https://api.openai.com/v1"}
          inputMode="url"
        />
        <TextField
          label={t("aiAdmin.key")}
          hint={keepsKey ? t("aiAdmin.keyKeep") : t("aiAdmin.keyNew")}
          type="password"
          autoComplete="off"
          value={key}
          onChange={(e) => setKey(e.target.value)}
          required={!keepsKey}
        />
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

const periods = [7, 30, 90] as const;

function Usage() {
  const { t, i18n } = useTranslation();
  const [days, setDays] = useState<number>(30);
  const usage = useQuery({ queryKey: ["admin-ai-usage", days], queryFn: () => api<AIUsageRow[]>("GET", `/admin/ai/usage?days=${days}`) });
  const num = (n: number) => n.toLocaleString(i18n.language);
  const totals = (usage.data ?? []).reduce((a, r) => ({ requests: a.requests + r.requests, input: a.input + r.input_tokens, output: a.output + r.output_tokens }), { requests: 0, input: 0, output: 0 });

  return (
    <>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("aiAdmin.usageTitle")}</h2>
          <p className="text-[13px] text-text2">
            {usage.data && usage.data.length > 0
              ? t("aiAdmin.usageTotals", { requests: num(totals.requests), input: num(totals.input), output: num(totals.output) })
              : t("aiAdmin.usageHint")}
          </p>
        </div>
        <Select aria-label={t("aiAdmin.period")} value={String(days)} onChange={(e) => setDays(Number(e.target.value))} className="h-10">
          {periods.map((d) => (
            <option key={d} value={String(d)}>
              {t("aiAdmin.lastDays", { count: d })}
            </option>
          ))}
        </Select>
      </div>
      <Card className="overflow-hidden rounded-3xl">
        {usage.isPending ? (
          <Loading />
        ) : usage.isError ? (
          <Empty>{errorText(t, usage.error)}</Empty>
        ) : usage.data.length === 0 ? (
          <Empty>{t("aiAdmin.usageEmpty")}</Empty>
        ) : (
          <table className="w-full text-left text-sm">
            <thead className="border-b border-line-subtle bg-surface-subtle/80 text-[11px] font-semibold uppercase tracking-wider text-text2">
              <tr>
                <th className="px-5 py-2.5">{t("aiAdmin.columns.day")}</th>
                <th className="px-3 py-2.5">{t("aiAdmin.columns.member")}</th>
                <th className="px-3 py-2.5 text-right">{t("aiAdmin.columns.requests")}</th>
                <th className="hidden px-3 py-2.5 text-right sm:table-cell">{t("aiAdmin.columns.input")}</th>
                <th className="hidden px-5 py-2.5 text-right sm:table-cell">{t("aiAdmin.columns.output")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line-subtle">
              {usage.data.map((r) => (
                <tr key={`${r.day}-${r.user_id}`}>
                  <td className="whitespace-nowrap px-5 py-2.5 text-xs text-text2">{r.day}</td>
                  <td className="px-3 py-2.5">
                    <p className="text-[13px]">{r.display_name || r.email}</p>
                    {r.display_name && <p className="text-xs text-text2">{r.email}</p>}
                  </td>
                  <td className="px-3 py-2.5 text-right tabular-nums">{num(r.requests)}</td>
                  <td className="hidden px-3 py-2.5 text-right tabular-nums sm:table-cell">{num(r.input_tokens)}</td>
                  <td className="hidden px-5 py-2.5 text-right tabular-nums sm:table-cell">{num(r.output_tokens)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
    </>
  );
}
