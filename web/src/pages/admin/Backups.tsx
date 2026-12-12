import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { DatabaseBackup, Download, RotateCcw, Trash2, Upload } from "lucide-react";
import { useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, ApiError, errorText, type BackupInfo, type BackupSettings, type RestoreRun, type User } from "../../api";
import { formatSize } from "../../drive/api";
import { Alert, Button, Card, Chip, Empty, IconButton, Loading, Modal, PageHeader, SelectField, TextField, useDateFormat } from "../../ui";
import { Exports } from "./Workspace";

/**
 * Backups of the whole install, for the owner of a self-hosted one. A
 * hosted workspace, and admins who are not the owner, get the workspace
 * export instead.
 */
export function Backups({ hosted, me, workspace }: { hosted: boolean; me: User; workspace: string }) {
  const { t } = useTranslation();
  if (hosted || me.role !== "owner") {
    return (
      <>
        <PageHeader title={t("backups.title")} description={t(hosted ? "backups.hostedDescription" : "backups.description")} />
        <div className="mb-6">
          <Alert tone="info">{t(hosted ? "backups.hostedNote" : "backups.ownerOnly")}</Alert>
        </div>
        <Exports />
      </>
    );
  }
  return (
    <>
      <PageHeader title={t("backups.title")} description={t("backups.description")} />
      <BackupList workspace={workspace} />
      <Schedule />
    </>
  );
}

const statusText = {
  queued: "backups.status.queued",
  running: "backups.status.running",
  done: "backups.status.done",
  failed: "backups.status.failed",
} as const;

const originText = {
  manual: "backups.origin.manual",
  scheduled: "backups.origin.scheduled",
  uploaded: "backups.origin.uploaded",
} as const;

function BackupList({ workspace }: { workspace: string }) {
  const { t, i18n } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const fileInput = useRef<HTMLInputElement>(null);
  const [restoring, setRestoring] = useState<BackupInfo | null>(null);
  const [started, setStarted] = useState(false);
  const list = useQuery({
    queryKey: ["backups"],
    queryFn: () => api<BackupInfo[]>("GET", "/admin/backups"),
    refetchInterval: (q) => (q.state.data?.some((x) => x.status === "queued" || x.status === "running") ? 2000 : false),
  });
  const refresh = () => client.invalidateQueries({ queryKey: ["backups"] });
  const start = useMutation({ mutationFn: () => api<BackupInfo>("POST", "/admin/backups"), onSuccess: refresh });
  const upload = useMutation({ mutationFn: (f: File) => api<BackupInfo>("PUT", "/admin/backups/upload", f), onSuccess: refresh });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/admin/backups/${id}`), onSuccess: refresh });
  const busy = list.data?.some((x) => x.status === "queued" || x.status === "running");

  const pick = (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (f) upload.mutate(f);
  };
  const error = start.error ?? upload.error ?? remove.error;

  if (started) return <RestoreProgress />;

  return (
    <Card className="mb-6 overflow-hidden rounded-3xl">
      <div className="flex flex-wrap items-start gap-4 px-6 py-5">
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-ink">{t("backups.listTitle")}</h2>
          <p className="mt-1 text-xs text-text2">{t("backups.listHint")}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <input ref={fileInput} type="file" accept=".gz,.tgz,application/gzip" className="hidden" onChange={pick} />
          <Button variant="secondary" onClick={() => fileInput.current?.click()} busy={upload.isPending}>
            <Upload className="size-4" aria-hidden="true" />
            {t("backups.upload")}
          </Button>
          <Button onClick={() => start.mutate()} busy={start.isPending} disabled={busy}>
            <DatabaseBackup className="size-4" aria-hidden="true" />
            {t("backups.create")}
          </Button>
        </div>
      </div>
      {error && (
        <div className="px-6 pb-4">
          <Alert>{errorText(t, error)}</Alert>
        </div>
      )}
      {list.isPending && <Loading />}
      {list.isError && <Empty>{errorText(t, list.error)}</Empty>}
      {list.data && list.data.length === 0 && <p className="border-t border-line-subtle px-6 py-4 text-xs text-text2">{t("backups.none")}</p>}
      {list.data && list.data.length > 0 && (
        <ul className="divide-y divide-line-subtle border-t border-line-subtle">
          {list.data.map((b) => (
            <li key={b.id} data-testid="backup-row" className="flex flex-wrap items-center gap-3 px-6 py-3 text-sm">
              <div className="min-w-0 flex-1">
                <p className="text-[13px] font-medium text-ink">
                  {date(b.taken_at ?? b.created_at)}
                  {b.status === "done" && <span className="font-normal text-text2"> · {formatSize(b.size, i18n.language)}</span>}
                </p>
                <p className="mt-0.5 text-xs text-text2">
                  {t(originText[b.origin])}
                  {b.requested_by && ` · ${b.requested_by}`}
                  {b.mailsail_version && ` · ${t("backups.version", { version: b.mailsail_version })}`}
                  {b.problem && ` · ${t(b.problem === "schema" ? "backups.problemSchema" : "backups.problemKey")}`}
                  {b.status === "failed" && b.error && ` · ${b.error}`}
                </p>
              </div>
              {b.status !== "done" && <Chip tone={b.status === "failed" ? "missing" : "info"}>{t(statusText[b.status])}</Chip>}
              {b.status === "done" && (
                <>
                  <a
                    className="inline-flex items-center gap-1 text-xs font-semibold text-sail-deep hover:underline"
                    href={`/api/v1/admin/backups/${b.id}/download`}
                    download
                  >
                    <Download className="size-3.5" aria-hidden="true" />
                    {t("backups.download")}
                  </a>
                  <Button variant="secondary" disabled={!b.restorable || busy} onClick={() => setRestoring(b)}>
                    <RotateCcw className="size-4" aria-hidden="true" />
                    {t("backups.restore")}
                  </Button>
                </>
              )}
              {(b.status === "done" || b.status === "failed") && (
                <IconButton
                  aria-label={t("backups.delete")}
                  title={t("backups.delete")}
                  onClick={() => {
                    if (window.confirm(t("backups.deleteConfirm"))) remove.mutate(b.id);
                  }}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              )}
            </li>
          ))}
        </ul>
      )}
      {restoring && <RestoreDialog backup={restoring} workspace={workspace} onClose={() => setRestoring(null)} onStarted={() => setStarted(true)} />}
    </Card>
  );
}

function RestoreDialog({ backup, workspace, onClose, onStarted }: { backup: BackupInfo; workspace: string; onClose: () => void; onStarted: () => void }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  const [typed, setTyped] = useState("");
  const run = useMutation({
    mutationFn: () => api<RestoreRun>("POST", `/admin/backups/${backup.id}/restore`, { confirm: typed }),
    onSuccess: onStarted,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    run.mutate();
  };
  return (
    <Modal title={t("backups.restoreTitle")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Alert tone="warning">{t("backups.restoreWarning", { date: date(backup.taken_at ?? backup.created_at) })}</Alert>
        <p className="text-sm">{t("backups.restoreSignOut")}</p>
        <TextField label={t("backups.typeName", { name: workspace })} value={typed} onChange={(e) => setTyped(e.target.value)} autoFocus autoComplete="off" />
        {run.isError && <Alert>{errorText(t, run.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="danger" busy={run.isPending} disabled={typed.trim() !== workspace}>
            {t("backups.restoreButton")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** Follows a restore. The server answers nothing else while it runs; once it is done, sessions may have changed with the data. */
function RestoreProgress() {
  const { t } = useTranslation();
  const state = useQuery({
    queryKey: ["backup-restore"],
    queryFn: () => api<{ last: RestoreRun | null }>("GET", "/admin/backups/restore"),
    refetchInterval: (q) => (q.state.data?.last?.status === "running" || q.state.error ? 2000 : false),
    retry: false,
  });
  const signedOut = state.error instanceof ApiError && state.error.status === 401;
  const last = state.data?.last;
  const done = signedOut || last?.status === "done";
  return (
    <Card className="mb-6 rounded-3xl">
      <div className="flex flex-col gap-4 px-6 py-5">
        <h2 className="text-base font-semibold text-ink">{t("backups.restoreTitle")}</h2>
        {!done && last?.status !== "failed" && <Alert tone="info">{t("backups.restoreRunning")}</Alert>}
        {last?.status === "failed" && <Alert>{last.error || t("backups.restoreFailed")}</Alert>}
        {done && <Alert tone="success">{t("backups.restoreDone")}</Alert>}
        {(done || last?.status === "failed") && (
          <div>
            <Button onClick={() => window.location.assign("/")}>{t("backups.reload")}</Button>
          </div>
        )}
      </div>
    </Card>
  );
}

function Schedule() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const settings = useQuery({ queryKey: ["backup-settings"], queryFn: () => api<BackupSettings>("GET", "/admin/backups/settings") });
  const [draft, setDraft] = useState<{ schedule: BackupSettings["schedule"]; keep: string } | null>(null);
  const save = useMutation({
    mutationFn: (d: { schedule: string; keep: number }) => api<BackupSettings>("PUT", "/admin/backups/settings", d),
    onSuccess: (s) => {
      client.setQueryData(["backup-settings"], s);
      client.invalidateQueries({ queryKey: ["backups"] });
      setDraft(null);
    },
  });
  if (settings.isPending) return <Loading />;
  if (settings.isError) return <Empty>{errorText(t, settings.error)}</Empty>;
  const s = settings.data;
  const cur = draft ?? { schedule: s.schedule, keep: String(s.keep) };
  const changed = cur.schedule !== s.schedule || cur.keep !== String(s.keep);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ schedule: cur.schedule, keep: Number(cur.keep) });
  };
  return (
    <Card className="mb-6 rounded-3xl">
      <form onSubmit={submit} className="flex flex-col gap-4 px-6 py-5">
        <div>
          <h2 className="text-base font-semibold text-ink">{t("backups.scheduleTitle")}</h2>
          <p className="mt-1 text-xs text-text2">{t("backups.scheduleHint")}</p>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <SelectField
            label={t("backups.schedule")}
            value={cur.schedule}
            onChange={(e) => setDraft({ ...cur, schedule: e.target.value as BackupSettings["schedule"] })}
          >
            <option value="off">{t("backups.scheduleOff")}</option>
            <option value="daily">{t("backups.scheduleDaily")}</option>
            <option value="weekly">{t("backups.scheduleWeekly")}</option>
          </SelectField>
          <TextField
            label={t("backups.keep")}
            hint={t("backups.keepHint")}
            type="number"
            min={1}
            max={100}
            value={cur.keep}
            onChange={(e) => setDraft({ ...cur, keep: e.target.value })}
          />
        </div>
        {s.next_run && <p className="text-xs text-text2">{t("backups.nextRun", { date: date(s.next_run) })}</p>}
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div>
          <Button type="submit" busy={save.isPending} disabled={!changed}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Card>
  );
}
