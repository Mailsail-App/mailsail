import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Mailbox } from "../../api";
import { useAccounts } from "../../mail/hooks";
import { useSession } from "../../session";
import { Alert, Button, Card, Chip, SelectField, TextField } from "../../ui";

export interface MailImport {
  id: string;
  mailbox_id: string;
  mailbox_address: string;
  kind: "imap" | "mbox";
  status: "uploading" | "queued" | "running" | "done" | "failed" | "canceled";
  filename?: string;
  upload_size?: number;
  part_size?: number;
  next_part: number;
  uploaded: number;
  imap_host?: string;
  imap_username?: string;
  total: number;
  imported: number;
  skipped: number;
  failed: number;
  bytes_done: number;
  /** An upload's files, when it has more than one. */
  files?: { name: string; size: number }[];
  /** What an upload brought besides mail. */
  counts?: Record<"events" | "contacts" | "files", Tally>;
  error?: string;
  created_at: string;
  finished_at: string | null;
}

interface Tally {
  imported: number;
  skipped: number;
  failed: number;
}

const active = (i: MailImport) => i.status === "uploading" || i.status === "queued" || i.status === "running";

/** Mailboxes the caller may import into: every one for admins, else the writable ones. */
function useTargets(): { id: string; name: string }[] {
  const session = useSession();
  const isAdmin = session.data?.user?.role !== "member";
  const { accounts } = useAccounts();
  const all = useQuery({ queryKey: ["mailboxes"], enabled: isAdmin, queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const own = accounts.filter((a) => !a.isReadOnly).map((a) => ({ id: a.id, name: a.name }));
  // The caller's own mailboxes first, then the rest for admins.
  const others = isAdmin ? (all.data ?? []).filter((m) => !own.some((o) => o.id === m.id)).map((m) => ({ id: m.id, name: m.address })) : [];
  return [...own, ...others];
}

export function Imports() {
  const { t } = useTranslation();
  const targets = useTargets();
  const [picked, setPicked] = useState("");
  const [mode, setMode] = useState<"takeout" | "imap">("takeout");
  const mailbox = picked || targets[0]?.id || "";
  const list = useQuery({
    queryKey: ["imports"],
    queryFn: () => api<MailImport[]>("GET", "/mail/imports"),
    refetchInterval: (q) => ((q.state.data ?? []).some((i) => active(i) && i.status !== "uploading") ? 2000 : false),
  });
  if (!mailbox) return null;
  const imports = list.data ?? [];
  const busy = imports.some((i) => i.mailbox_id === mailbox && active(i));
  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{t("settings.import.title")}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{t("settings.import.description")}</p>
      <div className="grid gap-4 sm:grid-cols-2">
        <SelectField label={t("settings.import.into")} value={mailbox} onChange={(e) => setPicked(e.target.value)}>
          {targets.map((m) => (
            <option key={m.id} value={m.id}>
              {m.name}
            </option>
          ))}
        </SelectField>
        <SelectField label={t("settings.import.source")} value={mode} onChange={(e) => setMode(e.target.value as "takeout" | "imap")}>
          <option value="takeout">{t("settings.import.takeout")}</option>
          <option value="imap">{t("settings.import.imap")}</option>
        </SelectField>
      </div>
      <div className="mt-5">
        {mode === "takeout" ? <TakeoutUpload key={mailbox} mailbox={mailbox} imports={imports} /> : <IMAPForm key={mailbox} mailbox={mailbox} disabled={busy} />}
      </div>
      {imports.length > 0 && <ImportList imports={imports} />}
    </Card>
  );
}

function IMAPForm({ mailbox, disabled }: { mailbox: string; disabled: boolean }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [f, setF] = useState({ host: "", port: "", security: "tls", username: "", password: "" });
  const start = useMutation({
    mutationFn: () => api<MailImport>("POST", "/mail/imports/imap", { mailbox_id: mailbox, host: f.host.trim(), port: Number(f.port) || 0, security: f.security, username: f.username, password: f.password }),
    onSuccess: () => {
      setF({ ...f, password: "" });
      void client.invalidateQueries({ queryKey: ["imports"] });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    start.mutate();
  };
  return (
    <form className="flex flex-col gap-4" onSubmit={submit}>
      <div className="grid gap-4 sm:grid-cols-[1fr_120px_160px]">
        <TextField label={t("settings.import.host")} placeholder="imap.gmail.com" required value={f.host} onChange={(e) => setF({ ...f, host: e.target.value })} />
        <TextField label={t("settings.import.port")} inputMode="numeric" placeholder={f.security === "tls" ? "993" : "143"} value={f.port} onChange={(e) => setF({ ...f, port: e.target.value })} />
        <SelectField label={t("settings.import.security")} value={f.security} onChange={(e) => setF({ ...f, security: e.target.value })}>
          <option value="tls">{t("settings.import.tls")}</option>
          <option value="starttls">{t("settings.import.starttls")}</option>
        </SelectField>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <TextField label={t("settings.import.username")} autoComplete="off" required value={f.username} onChange={(e) => setF({ ...f, username: e.target.value })} />
        <TextField label={t("settings.import.password")} type="password" autoComplete="new-password" required value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} />
      </div>
      <p className="text-[13px] text-text2">{t("settings.import.imapNote")}</p>
      {start.isError && <Alert>{errorText(t, start.error)}</Alert>}
      <div>
        <Button type="submit" busy={start.isPending} disabled={disabled}>
          {t("settings.import.startImap")}
        </Button>
      </div>
    </form>
  );
}

function TakeoutUpload({ mailbox, imports }: { mailbox: string; imports: MailImport[] }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const pending = imports.find((i) => i.mailbox_id === mailbox && i.status === "uploading");
  const blocked = imports.some((i) => i.mailbox_id === mailbox && (i.status === "queued" || i.status === "running"));

  const upload = async (picked: File[]) => {
    setError(null);
    try {
      // Several files go up as one stream, in the order picked; the server
      // splits them again by their sizes.
      const [first, ...rest] = picked;
      if (!first) return;
      const file = rest.length === 0 ? first : new Blob(picked);
      const filename = (rest.length === 0 ? first.name : t("settings.import.moreFiles", { name: first.name, count: rest.length })).slice(0, 200);
      const files = rest.length > 0 ? picked.map((f) => ({ name: f.name, size: f.size })) : undefined;
      // The same files picked again resume the unfinished upload.
      let imp = pending && pending.filename === filename && pending.upload_size === file.size ? pending : null;
      if (pending && !imp) await api("POST", `/mail/imports/${pending.id}/cancel`);
      imp ??= await api<MailImport>("POST", "/mail/imports/mbox", { mailbox_id: mailbox, filename, size: file.size, files });
      const size = imp.part_size!;
      const count = Math.ceil(file.size / size);
      setProgress({ done: imp.next_part * size, total: file.size });
      for (let n = imp.next_part; n < count; n++) {
        await api("PUT", `/mail/imports/${imp.id}/parts/${n}`, file.slice(n * size, Math.min((n + 1) * size, file.size)));
        setProgress({ done: Math.min((n + 1) * size, file.size), total: file.size });
      }
      await api("POST", `/mail/imports/${imp.id}/start`);
    } catch (err) {
      setError(err);
    } finally {
      setProgress(null);
      if (input.current) input.current.value = "";
      void client.invalidateQueries({ queryKey: ["imports"] });
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-text2">{t("settings.import.takeoutSteps")}</p>
      {pending && !progress && <Alert tone="info">{t("settings.import.resume", { name: pending.filename, percent: Math.floor((pending.uploaded / (pending.upload_size || 1)) * 100) })}</Alert>}
      {progress && (
        <div>
          <p className="mb-1 text-sm font-medium">{t("settings.import.uploading", { percent: Math.floor((progress.done / progress.total) * 100) })}</p>
          <progress className="h-2 w-full accent-sail" max={progress.total} value={progress.done} />
          <p className="mt-1 text-[13px] text-text2">{t("settings.import.keepOpen")}</p>
        </div>
      )}
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      <div>
        <input
          ref={input}
          type="file"
          multiple
          accept=".zip,.mbox,.eml,.ics,.vcf,application/zip,application/mbox,message/rfc822,text/calendar,text/vcard,text/plain"
          className="sr-only"
          id="takeout-file"
          disabled={!!progress || blocked}
          onChange={(e) => e.target.files?.length && void upload([...e.target.files])}
        />
        <Button type="button" disabled={!!progress || blocked} onClick={() => input.current?.click()}>
          {pending ? t("settings.import.chooseAgain") : t("settings.import.choose")}
        </Button>
      </div>
    </div>
  );
}

/** The kinds besides mail an import has brought anything of, in a fixed order. */
function kindCounts(i: MailImport): ["events" | "contacts" | "files", Tally][] {
  return (["events", "contacts", "files"] as const)
    .map((k) => [k, i.counts?.[k] ?? { imported: 0, skipped: 0, failed: 0 }] as ["events" | "contacts" | "files", Tally])
    .filter(([, c]) => c.imported + c.skipped + c.failed > 0);
}

const tones = { uploading: "neutral", queued: "neutral", running: "info", done: "pass", failed: "missing", canceled: "neutral" } as const;

function ImportList({ imports }: { imports: MailImport[] }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const refresh = () => client.invalidateQueries({ queryKey: ["imports"] });
  const cancel = useMutation({ mutationFn: (id: string) => api("POST", `/mail/imports/${id}/cancel`), onSettled: refresh });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/mail/imports/${id}`), onSettled: refresh });
  return (
    <div className="mt-6">
      <h3 className="mb-2 text-sm font-semibold">{t("settings.import.history")}</h3>
      <ul className="divide-y divide-line rounded-field border border-line">
        {imports.map((i) => (
          <li key={i.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
            <div className="min-w-0 flex-1">
              <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                <span className="truncate">{i.kind === "imap" ? `${i.imap_username} @ ${i.imap_host}` : i.filename}</span>
                <Chip tone={tones[i.status]}>{t(`settings.import.status.${i.status}`)}</Chip>
              </p>
              <p className="text-[13px] text-text2">
                {t("settings.import.into")} {i.mailbox_address} ·{" "}
                {i.status === "uploading"
                  ? t("settings.import.uploaded", { percent: Math.floor((i.uploaded / (i.upload_size || 1)) * 100) })
                  : kindCounts(i).length > 0
                    ? t("settings.import.kindCounts", { kind: t("settings.import.kinds.mail"), imported: i.imported, skipped: i.skipped, failed: i.failed })
                    : t("settings.import.counts", { imported: i.imported, skipped: i.skipped, failed: i.failed })}
                {i.kind === "mbox" && i.status === "running" && i.upload_size ? ` · ${t("settings.import.percentDone", { percent: Math.floor((i.bytes_done / i.upload_size) * 100) })}` : ""}
                {i.kind === "imap" && i.status === "running" && i.total ? ` · ${Math.floor(((i.imported + i.skipped + i.failed) / i.total) * 100)}%` : ""}
              </p>
              {i.status !== "uploading" &&
                kindCounts(i).map(([kind, c]) => (
                  <p key={kind} className="text-[13px] text-text2">
                    {t("settings.import.kindCounts", { kind: t(`settings.import.kinds.${kind}`), imported: c.imported, skipped: c.skipped, failed: c.failed })}
                  </p>
                ))}
              {i.error && <p className="text-[13px] text-danger">{i.error}</p>}
            </div>
            {active(i) ? (
              <Button variant="secondary" size="sm" disabled={cancel.isPending} onClick={() => cancel.mutate(i.id)}>
                {t("common.cancel")}
              </Button>
            ) : (
              <Button variant="ghost" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(i.id)}>
                {t("common.remove")}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
