import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type ExportInfo, type WorkspaceInfo } from "../../api";
import { formatSize } from "../../drive/api";
import { Alert, Button, Card, Empty, Loading, Modal, PageHeader, TextField, useDateFormat } from "../../ui";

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
        {w.billing && <BillingButton status={w.billing_status} />}
      </Card>
      <Exports />
      {w.can_delete && <DeleteWorkspace name={w.name} />}
    </>
  );
}

const exportStatus = {
  queued: "workspace.export.queued",
  running: "workspace.export.running",
  done: "workspace.export.done",
  failed: "workspace.export.failed",
} as const;

function Exports() {
  const { t, i18n } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const list = useQuery({
    queryKey: ["exports"],
    queryFn: () => api<ExportInfo[]>("GET", "/admin/exports"),
    refetchInterval: (q) => (q.state.data?.some((x) => x.status === "queued" || x.status === "running") ? 2000 : false),
  });
  const start = useMutation({
    mutationFn: () => api<ExportInfo>("POST", "/admin/exports"),
    onSuccess: () => client.invalidateQueries({ queryKey: ["exports"] }),
  });
  const busy = list.data?.some((x) => x.status === "queued" || x.status === "running");

  return (
    <Card className="mb-6">
      <div className="flex flex-wrap items-start gap-4 px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold">{t("workspace.export.title")}</h2>
          <p className="mt-1 text-[13px] text-text2">{t("workspace.export.hint")}</p>
        </div>
        <Button variant="secondary" onClick={() => start.mutate()} busy={start.isPending} disabled={busy}>
          {t("workspace.export.start")}
        </Button>
      </div>
      {start.isError && (
        <div className="px-5 pb-4">
          <Alert>{errorText(t, start.error)}</Alert>
        </div>
      )}
      {list.data && list.data.length > 0 && (
        <ul className="border-t border-slate-200">
          {list.data.map((x) => (
            <li key={x.id} data-testid="export-row" className="flex flex-wrap items-center gap-3 border-b border-slate-100 px-5 py-3 text-sm last:border-b-0">
              <span className="min-w-0 flex-1">
                {date(x.created_at)} · {t(exportStatus[x.status])}
                {x.status === "done" && ` · ${formatSize(x.size, i18n.language)}`}
                {x.status === "done" && x.expires_at && ` · ${t("workspace.export.until", { date: date(x.expires_at) })}`}
              </span>
              {x.status === "done" && (
                <a className="font-semibold text-sail-deep hover:underline" href={`/api/v1/admin/exports/${x.id}/download`} download>
                  {t("workspace.export.download")}
                </a>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function DeleteWorkspace({ name }: { name: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [password, setPassword] = useState("");
  const del = useMutation({
    mutationFn: () => api("POST", "/admin/workspace/delete", { name: typed, password }),
    onSuccess: () => window.location.assign("/"),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    del.mutate();
  };

  return (
    <Card className="mb-6 border-red-200">
      <div className="flex flex-wrap items-start gap-4 px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold text-red-900">{t("workspace.delete.title")}</h2>
          <p className="mt-1 text-[13px] text-text2">{t("workspace.delete.hint")}</p>
        </div>
        <Button variant="danger" onClick={() => setOpen(true)}>
          {t("workspace.delete.button")}
        </Button>
      </div>
      {open && (
        <Modal title={t("workspace.delete.title")} onClose={() => setOpen(false)}>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <p className="text-sm">{t("workspace.delete.confirm")}</p>
            <TextField label={t("workspace.delete.typeName", { name })} value={typed} onChange={(e) => setTyped(e.target.value)} autoFocus />
            <TextField label={t("workspace.delete.password")} type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            {del.isError && <Alert>{errorText(t, del.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={() => setOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" variant="danger" busy={del.isPending} disabled={typed !== name || password === ""}>
                {t("workspace.delete.button")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </Card>
  );
}

/** Opens the hosted service's billing page: Stripe Checkout to subscribe, or its portal to manage a subscription. */
function BillingButton({ status }: { status: WorkspaceInfo["billing_status"] }) {
  const { t } = useTranslation();
  const subscribed = status === "active" || status === "past_due";
  const open = useMutation({
    mutationFn: () => api<{ url: string }>("POST", "/admin/workspace/billing"),
    onSuccess: (link) => window.location.assign(link.url),
  });
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-line px-5 py-4">
      <Button variant={subscribed ? "secondary" : "primary"} busy={open.isPending} onClick={() => open.mutate()}>
        {t(subscribed ? "workspace.manageSubscription" : "workspace.upgrade")}
      </Button>
      <p className="text-[13px] text-text2">{t(subscribed ? "workspace.manageHint" : "workspace.upgradeHint")}</p>
      {open.isError && (
        <div className="w-full">
          <Alert>{errorText(t, open.error)}</Alert>
        </div>
      )}
    </div>
  );
}
