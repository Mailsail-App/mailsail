import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Building2, Calendar, Download, HardDrive, Users } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type ExportInfo, type WorkspaceInfo } from "../../api";
import { formatSize } from "../../drive/api";
import { sessionKey } from "../../session";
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
      <div className="mb-6 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Card className="p-4">
          <div className="flex items-center gap-2 text-xs font-medium text-text2">
            <Building2 className="size-3.5" aria-hidden="true" />
            {t("workspace.name")}
          </div>
          <div className="mt-2 flex items-baseline gap-2">
            <p className="min-w-0 truncate text-base font-semibold text-ink" title={w.name}>
              {w.name}
            </p>
            {w.status === "active" && <RenameWorkspace name={w.name} />}
          </div>
          {w.hosted && <p className="mt-0.5 text-xs text-text2">{w.plan}</p>}
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-xs font-medium text-text2">
            <Users className="size-3.5" aria-hidden="true" />
            {t("workspace.users")}
          </div>
          <p className="mt-2 text-base font-semibold text-ink">{users}</p>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-xs font-medium text-text2">
            <HardDrive className="size-3.5" aria-hidden="true" />
            {t("workspace.storage")}
          </div>
          <p className="mt-2 text-base font-semibold text-ink">{storage}</p>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-xs font-medium text-text2">
            <Calendar className="size-3.5" aria-hidden="true" />
            {w.hosted ? t("workspace.billingTitle") : t("workspace.created")}
          </div>
          <p className="mt-2 text-base font-semibold text-ink">
            {w.hosted ? (
              <>
                {t(billingText[w.billing_status])}
                {w.billing_status === "trialing" && w.trial_ends_at && ` · ${t("workspace.trialEnds", { date: date(w.trial_ends_at) })}`}
              </>
            ) : (
              date(w.created_at)
            )}
          </p>
        </Card>
      </div>
      {w.address && <WorkspaceAddress address={w.address} canChange={w.can_change_address && w.status === "active"} />}
      {w.billing && (
        <Card className="mb-6 rounded-3xl">
          <BillingButton status={w.billing_status} />
        </Card>
      )}
      <Exports />
      {w.can_delete && <DeleteWorkspace name={w.name} />}
    </>
  );
}

function RenameWorkspace({ name }: { name: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState(name);
  const rename = useMutation({
    mutationFn: () => api<WorkspaceInfo>("PUT", "/admin/workspace/name", { name: typed }),
    onSuccess: (w) => {
      client.setQueryData(["workspace"], w);
      void client.invalidateQueries({ queryKey: sessionKey });
      setOpen(false);
    },
  });
  const start = () => {
    rename.reset();
    setTyped(name);
    setOpen(true);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    rename.mutate();
  };

  return (
    <>
      <button type="button" className="shrink-0 text-xs font-semibold text-sail-deep hover:underline" onClick={start}>
        {t("workspace.rename.button")}
      </button>
      {open && (
        <Modal title={t("workspace.rename.title")} onClose={() => setOpen(false)}>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <TextField label={t("workspace.name")} hint={t("workspace.rename.hint")} value={typed} maxLength={100} onChange={(e) => setTyped(e.target.value)} autoFocus />
            {rename.isError && <Alert>{errorText(t, rename.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={() => setOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" busy={rename.isPending} disabled={typed.trim() === "" || typed.trim() === name}>
                {t("common.save")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}

/** The free subdomain the workspace is at, which its owners can change. */
function WorkspaceAddress({ address, canChange }: { address: string; canChange: boolean }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [open, setOpen] = useState(false);
  const current = address.slice(0, address.indexOf("."));
  const suffix = address.slice(address.indexOf("."));
  const [typed, setTyped] = useState(current);
  const change = useMutation({
    mutationFn: () => api<{ host: string }>("PUT", "/admin/workspace/address", { subdomain: typed }),
    onSuccess: (r) => {
      if (window.location.hostname === address) {
        window.location.assign(`${window.location.protocol}//${r.host}/admin/workspace`);
        return;
      }
      setOpen(false);
      void client.invalidateQueries();
    },
  });
  const start = () => {
    change.reset();
    setTyped(current);
    setOpen(true);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    change.mutate();
  };

  return (
    <Card className="mb-6 rounded-3xl">
      <div className="flex flex-wrap items-center gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-ink">{t("workspace.address.label")}</h2>
          <p className="mt-1 break-all text-sm text-text2">{address}</p>
        </div>
        {canChange && (
          <Button variant="secondary" onClick={start}>
            {t("workspace.address.button")}
          </Button>
        )}
      </div>
      {open && (
        <Modal title={t("workspace.address.title")} onClose={() => setOpen(false)}>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <div className="flex items-end gap-2">
              <div className="min-w-0 flex-1">
                <TextField
                  label={t("workspace.address.label")}
                  value={typed}
                  maxLength={32}
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  onChange={(e) => setTyped(e.target.value.toLowerCase())}
                  autoFocus
                />
              </div>
              <span className="shrink-0 pb-2.5 text-sm text-text2">{suffix}</span>
            </div>
            <p className="text-sm text-text2">{t("workspace.address.hint", { host: address })}</p>
            <p className="text-sm text-text2">{t("workspace.address.keeps", { host: address })}</p>
            {change.isError && <Alert>{errorText(t, change.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={() => setOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" busy={change.isPending} disabled={typed.trim() === "" || typed.trim() === current}>
                {t("common.save")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </Card>
  );
}

const exportStatus = {
  queued: "workspace.export.queued",
  running: "workspace.export.running",
  done: "workspace.export.done",
  failed: "workspace.export.failed",
} as const;

export function Exports() {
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
    <Card className="mb-6 overflow-hidden rounded-3xl">
      <div className="flex flex-wrap items-start gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-ink">{t("workspace.export.title")}</h2>
          <p className="mt-1 text-xs text-text2">{t("workspace.export.hint")}</p>
        </div>
        <Button variant="secondary" onClick={() => start.mutate()} busy={start.isPending} disabled={busy}>
          <Download className="size-4" aria-hidden="true" />
          {t("workspace.export.start")}
        </Button>
      </div>
      {start.isError && (
        <div className="px-6 pb-4">
          <Alert>{errorText(t, start.error)}</Alert>
        </div>
      )}
      {list.data && list.data.length > 0 && (
        <ul className="divide-y divide-line-subtle border-t border-line-subtle">
          {list.data.map((x) => (
            <li key={x.id} data-testid="export-row" className="flex flex-wrap items-center gap-3 px-6 py-3 text-sm">
              <span className="min-w-0 flex-1 text-xs text-ink">
                {date(x.created_at)} · {t(exportStatus[x.status])}
                {x.status === "done" && ` · ${formatSize(x.size, i18n.language)}`}
                {x.status === "done" && x.expires_at && ` · ${t("workspace.export.until", { date: date(x.expires_at) })}`}
              </span>
              {x.status === "done" && (
                <a className="text-xs font-semibold text-sail-deep hover:underline" href={`/api/v1/admin/exports/${x.id}/download`} download>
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
    <Card className="mb-6 rounded-3xl ring-red-200 dark:ring-red-500/30">
      <div className="flex flex-wrap items-start gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-danger">{t("workspace.delete.title")}</h2>
          <p className="mt-1 text-xs text-text2">{t("workspace.delete.hint")}</p>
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
    <div className="flex flex-wrap items-center gap-3 px-6 py-4">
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
