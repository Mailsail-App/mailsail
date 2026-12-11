import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api, errorText, type WorkspaceInfo } from "../../api";
import { formatSize } from "../../drive/api";
import { Alert, Card, Empty, Loading, PageHeader, useDateFormat } from "../../ui";

const billingText = {
  none: "workspace.billing.none",
  trialing: "workspace.billing.trialing",
  active: "workspace.billing.active",
  past_due: "workspace.billing.past_due",
  canceled: "workspace.billing.canceled",
} as const;

export function Workspace() {
  const { t, i18n } = useTranslation();
  const date = useDateFormat();
  const info = useQuery({ queryKey: ["workspace"], queryFn: () => api<WorkspaceInfo>("GET", "/admin/workspace") });

  if (info.isPending) return <Loading />;
  if (info.isError) return <Empty>{errorText(t, info.error)}</Empty>;
  const w = info.data;
  const num = (n: number) => n.toLocaleString(i18n.language);
  const users = w.quota_users === null ? num(w.users) : t("workspace.ofLimit", { used: num(w.users), limit: num(w.quota_users) });
  const storage =
    w.quota_storage_bytes === null
      ? formatSize(w.storage_bytes, i18n.language)
      : t("workspace.ofLimit", { used: formatSize(w.storage_bytes, i18n.language), limit: formatSize(w.quota_storage_bytes, i18n.language) });

  return (
    <>
      <PageHeader title={t("workspace.title")} description={t("workspace.description")} />
      {w.status === "read_only" && (
        <div className="mb-4">
          <Alert>{t(w.status_reason === "unpaid" ? "workspace.readOnlyUnpaid" : "workspace.readOnly")}</Alert>
        </div>
      )}
      {w.read_only_at && (
        <div className="mb-4">
          <Alert>{t("workspace.readOnlyOn", { date: date(w.read_only_at) })}</Alert>
        </div>
      )}
      <Card className="mb-6">
        <dl className="grid gap-x-8 gap-y-4 px-5 py-4 sm:grid-cols-2">
          <div>
            <dt className="text-[13px] text-text2">{t("workspace.name")}</dt>
            <dd className="text-[15px] font-semibold">{w.name}</dd>
          </div>
          {w.hosted && (
            <>
              <div>
                <dt className="text-[13px] text-text2">{t("workspace.plan")}</dt>
                <dd className="text-[15px] font-semibold">{w.plan}</dd>
              </div>
              <div>
                <dt className="text-[13px] text-text2">{t("workspace.billingTitle")}</dt>
                <dd className="text-[15px] font-semibold">
                  {t(billingText[w.billing_status])}
                  {w.billing_status === "trialing" && w.trial_ends_at && ` · ${t("workspace.trialEnds", { date: date(w.trial_ends_at) })}`}
                </dd>
              </div>
            </>
          )}
          <div>
            <dt className="text-[13px] text-text2">{t("workspace.users")}</dt>
            <dd className="text-[15px] font-semibold">{users}</dd>
          </div>
          <div>
            <dt className="text-[13px] text-text2">{t("workspace.storage")}</dt>
            <dd className="text-[15px] font-semibold">{storage}</dd>
          </div>
          <div>
            <dt className="text-[13px] text-text2">{t("workspace.created")}</dt>
            <dd className="text-[15px] font-semibold">{date(w.created_at)}</dd>
          </div>
        </dl>
      </Card>
    </>
  );
}
