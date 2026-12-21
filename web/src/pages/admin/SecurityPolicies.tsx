import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { Toggle } from "../../team/Toggle";
import { Alert, Button, Card, Empty, IconButton, Loading, PageHeader, SelectField, TextField } from "../../ui";
import type { ContentRule, Detector, SecurityPolicies as Policies } from "../../workspace";

const policiesKey = ["admin-security"] as const;
const detectors: Detector[] = ["credit_card", "cn_id", "us_ssn", "keyword", "regex"];

/** The workspace's security policies. */
export function SecurityPolicies() {
  const { t } = useTranslation();
  const policies = useQuery({ queryKey: policiesKey, queryFn: () => api<Policies>("GET", "/admin/security") });
  if (policies.isPending) return <Loading />;
  if (policies.isError) return <Empty>{errorText(t, policies.error)}</Empty>;
  return <PoliciesForm initial={policies.data} />;
}

function PoliciesForm({ initial }: { initial: Policies }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [p, setP] = useState<Policies>(initial);
  const set = (patch: Partial<Policies>) => setP((x) => ({ ...x, ...patch }));
  const setRule = (i: number, patch: Partial<ContentRule>) => set({ dlp_rules: p.dlp_rules.map((r, j) => (j === i ? { ...r, ...patch } : r)) });
  const save = useMutation({
    mutationFn: () => api<Policies>("PUT", "/admin/security", p),
    onSuccess: (n) => (client.setQueryData(policiesKey, n), setP(n)),
  });

  return (
    <>
      <PageHeader title={t("policies.title")} description={t("policies.description")} />
      <Card className="mb-6 rounded-3xl">
        <div className="flex flex-col gap-4 px-6 py-5">
          <h2 className="text-[15px] font-semibold">{t("policies.signInTitle")}</h2>
          <Toggle checked={p.require_2fa} onChange={(v) => set({ require_2fa: v })} label={t("policies.require2fa")} hint={t("policies.require2faHint")} />
          <h2 className="mt-2 text-[15px] font-semibold">{t("policies.sharingTitle")}</h2>
          <Toggle checked={p.external_links} onChange={(v) => set({ external_links: v })} label={t("policies.externalLinks")} hint={t("policies.externalLinksHint")} />
          <Toggle checked={p.delegation} onChange={(v) => set({ delegation: v })} label={t("policies.delegation")} hint={t("policies.delegationHint")} />
        </div>
      </Card>

      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("policies.dlpTitle")}</h2>
          <p className="text-[13px] text-text2">{t("policies.dlpDescription")}</p>
        </div>
        <Button variant="secondary" onClick={() => set({ dlp_rules: [...p.dlp_rules, { name: "", detector: "credit_card", scope: "external" }] })}>
          <Plus className="size-4" aria-hidden="true" />
          {t("policies.addRule")}
        </Button>
      </div>
      <Card className="mb-6 overflow-hidden rounded-3xl">
        {p.dlp_rules.length === 0 ? (
          <Empty>{t("policies.noRules")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {p.dlp_rules.map((r, i) => (
              <li key={i} className="grid gap-3 px-5 py-4 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end">
                <TextField label={t("policies.ruleName")} value={r.name} onChange={(e) => setRule(i, { name: e.target.value })} required maxLength={100} />
                <SelectField label={t("policies.detector")} value={r.detector} onChange={(e) => setRule(i, { detector: e.target.value as Detector })}>
                  {detectors.map((d) => (
                    <option key={d} value={d}>
                      {t(`policies.detectors.${d}`)}
                    </option>
                  ))}
                </SelectField>
                <SelectField label={t("policies.scope")} value={r.scope} onChange={(e) => setRule(i, { scope: e.target.value as "external" | "all" })}>
                  <option value="external">{t("policies.scopes.external")}</option>
                  <option value="all">{t("policies.scopes.all")}</option>
                </SelectField>
                <IconButton aria-label={t("common.remove")} title={t("common.remove")} onClick={() => set({ dlp_rules: p.dlp_rules.filter((_, j) => j !== i) })}>
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
                {(r.detector === "keyword" || r.detector === "regex") && (
                  <div className="sm:col-span-4">
                    <TextField
                      label={r.detector === "keyword" ? t("policies.keywords") : t("policies.regex")}
                      hint={r.detector === "keyword" ? t("policies.keywordsHint") : t("policies.regexHint")}
                      value={r.pattern ?? ""}
                      onChange={(e) => setRule(i, { pattern: e.target.value })}
                      required
                      className={r.detector === "regex" ? "font-mono" : undefined}
                    />
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
      </Card>
      {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
      {save.isSuccess && <Alert tone="success">{t("policies.saved")}</Alert>}
      <div className="mt-3 flex justify-end">
        <Button busy={save.isPending} onClick={() => save.mutate()}>
          {t("common.save")}
        </Button>
      </div>
    </>
  );
}
