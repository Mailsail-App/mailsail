import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, XCircle } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";

import { api, errorText, type DnsRecord, type Domain, type RecordStatus } from "../../api";
import { Alert, Button, Card, Chip, CopyButton, cx, Empty, Loading, Modal, Select, useDateFormat, type ChipTone } from "../../ui";
import { attention, domainTone, primaryDomainId } from "./Domains";
import { DomainReportsCard } from "./DomainReports";

const recordTone: Record<RecordStatus, ChipTone> = { pass: "pass", mismatch: "mismatch", missing: "missing", error: "neutral" };

const recordRowBg: Record<RecordStatus, string> = {
  pass: "border border-emerald-200/70 bg-emerald-50/45 dark:border-emerald-500/20 dark:bg-emerald-500/[0.07]",
  mismatch: "border border-amber-200/70 bg-amber-50/50 dark:border-amber-500/25 dark:bg-amber-500/[0.08]",
  missing: "border border-red-200/70 bg-red-50/45 dark:border-red-500/25 dark:bg-red-500/[0.08]",
  error: "border border-line bg-surface-subtle",
};

function StatusIcon({ status }: { status: RecordStatus }) {
  if (status === "pass") return <CheckCircle2 className="size-5 shrink-0 text-success" aria-hidden="true" />;
  if (status === "mismatch") return <AlertTriangle className="size-5 shrink-0 text-warning" aria-hidden="true" />;
  return <XCircle className="size-5 shrink-0 text-danger" aria-hidden="true" />;
}

function Stat({ label, value, note }: { label: string; value: ReactNode; note?: string }) {
  return (
    <Card className="p-4">
      <p className="text-[11px] font-semibold uppercase tracking-wider text-text2">{label}</p>
      <p className="mt-1.5 text-base font-bold leading-snug text-ink">{value}</p>
      {note && <p className="mt-0.5 text-xs text-text2">{note}</p>}
    </Card>
  );
}

function RecordNote({ record }: { record: DnsRecord }) {
  const { t } = useTranslation();
  if (record.status === "pass") return null;
  const text =
    record.status === "missing"
      ? t(record.required ? "domains.notes.missing" : "domains.notes.missingOptional")
      : record.status === "mismatch"
        ? t("domains.notes.mismatch", { observed: record.observed, type: record.dns_type })
        : t("domains.notes.error");
  return <p className="mt-1.5 break-words text-[13px] text-text2">{text}</p>;
}

function RecordRow({ record: r }: { record: DnsRecord }) {
  const { t } = useTranslation();
  return (
    <div className={cx("flex flex-col gap-3 rounded-2xl px-4 py-3.5 sm:flex-row sm:items-start", recordRowBg[r.status])}>
      <div className="flex items-start gap-3 sm:w-44 sm:shrink-0">
        <StatusIcon status={r.status} />
        <div className="min-w-0">
          <div className="text-sm font-semibold text-ink">{t(`domains.recordTypes.${r.type}`)}</div>
          <div className="text-xs text-text2">
            {r.dns_type}
            {!r.required && ` · ${t("domains.optional")}`}
          </div>
        </div>
      </div>
      <div className="min-w-0 flex-1 space-y-1.5">
        <div className="flex flex-wrap items-center gap-x-2 text-xs">
          <span className="font-medium text-text2">{t("domains.columns.host")}:</span>
          <code className="break-all font-mono text-ink">{r.host}</code>
        </div>
        <code className="block break-all rounded-lg bg-surface/90 px-3 py-2 font-mono text-xs text-ink ring-1 ring-line/70 dark:bg-black/25 dark:ring-white/10">{r.expected}</code>
        <RecordNote record={r} />
      </div>
      <div className="flex shrink-0 items-center justify-between gap-2 sm:flex-col sm:items-end">
        <Chip tone={recordTone[r.status]}>{t(`domains.recordStatuses.${r.status}`)}</Chip>
        <CopyButton value={r.expected} label={t("domains.copyValue", { type: t(`domains.recordTypes.${r.type}`) })} />
      </div>
    </div>
  );
}

/** Resend and Postmark sign with their own key: the domain is verified there. */
function relaySigns(d: Domain) {
  return d.sending_relay === "resend" || d.sending_relay === "postmark";
}

function RelayRecords({ domain: d }: { domain: Domain }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  const relay = t(`relays.kinds.${d.sending_relay}`);
  if (!d.relay) {
    return (
      <div className="mt-4">
        <Alert tone="info">{t("domains.relay.unknown", { relay, name: d.name })}</Alert>
      </div>
    );
  }
  return (
    <Card className="mt-4 rounded-3xl p-5 sm:p-6">
      <div className="mb-4">
        <div className="flex flex-wrap items-center gap-2.5">
          <h2 className="text-base font-semibold text-ink">{t("domains.relay.title", { relay })}</h2>
          <Chip tone={d.relay.verified ? "pass" : "missing"}>{d.relay.verified ? t("domains.relay.verified") : t("domains.relay.notVerified")}</Chip>
        </div>
        <p className="mt-1 text-xs text-text2">{t("domains.relay.hint", { relay, when: date(d.relay.checked_at) })}</p>
      </div>
      <div className="flex flex-col gap-2.5">
        {d.relay.records.map((r) => (
          <div
            key={`${r.type}:${r.host}`}
            className={cx(
              "flex flex-col gap-3 rounded-2xl px-4 py-3.5 sm:flex-row sm:items-start",
              r.verified ? recordRowBg.pass : recordRowBg.missing,
            )}
          >
            <div className="flex items-start gap-3 sm:w-36 sm:shrink-0">
              <StatusIcon status={r.verified ? "pass" : "missing"} />
              <div className="text-sm font-semibold text-ink">{r.type}</div>
            </div>
            <div className="min-w-0 flex-1 space-y-1.5">
              <div className="flex flex-wrap items-center gap-x-2 text-xs">
                <span className="font-medium text-text2">{t("domains.columns.host")}:</span>
                <code className="break-all font-mono text-ink">{r.host}</code>
              </div>
              <code className="block break-all rounded-lg bg-surface/90 px-3 py-2 font-mono text-xs text-ink ring-1 ring-line/70 dark:bg-black/25 dark:ring-white/10">
                {r.priority ? `${r.priority} ` : ""}
                {r.value}
              </code>
            </div>
            <div className="flex shrink-0 items-center justify-between gap-2 sm:flex-col sm:items-end">
              <Chip tone={r.verified ? "pass" : "missing"}>{r.verified ? t("domains.recordStatuses.pass") : t("domains.relay.pending")}</Chip>
              <CopyButton value={r.value} label={t("domains.copyValue", { type: r.type })} />
            </div>
          </div>
        ))}
      </div>
    </Card>
  );
}

/** An SPF record whose every term is in the expected one, such as Mailsail's earlier one: the server updates it without asking. */
function outdatedSPF(r: DnsRecord) {
  if (r.type !== "spf" || !r.observed || r.observed.includes(" | ")) return false;
  const want = r.expected.toLowerCase().split(/\s+/);
  return r.observed
    .toLowerCase()
    .trim()
    .split(/\s+/)
    .every((term) => want.includes(term.replace(/^\+/, "")));
}

/** Adds the missing records on Cloudflare after the admin approves it there. */
function CloudflareSetup({ domain: d }: { domain: Domain }) {
  const { t } = useTranslation();
  const [confirming, setConfirming] = useState(false);
  const start = useMutation({
    mutationFn: (replace: boolean) => api<{ url: string }>("POST", `/admin/domains/${d.id}/cloudflare`, replace ? { replace } : undefined),
    onSuccess: (r) => window.location.assign(r.url),
  });
  // Records another provider holds, such as its MX or SPF.
  const taken = d.records.filter((r) => r.status === "mismatch" && !outdatedSPF(r));
  return (
    <Card className="mb-6 flex flex-col gap-4 rounded-3xl p-5 sm:flex-row sm:items-center sm:p-6">
      <div className="min-w-0 flex-1">
        <h2 className="text-base font-semibold text-ink">{t("domains.cloudflare.title")}</h2>
        <p className="mt-1 text-sm text-text2">{t("domains.cloudflare.body", { name: d.name })}</p>
        {start.isError && (
          <div className="mt-3">
            <Alert>{errorText(t, start.error)}</Alert>
          </div>
        )}
      </div>
      <div className="flex shrink-0 flex-col gap-2 sm:items-end">
        <Button busy={start.isPending && !start.variables} onClick={() => start.mutate(false)}>
          {t("domains.cloudflare.button")}
        </Button>
        {taken.length > 0 && (
          <Button variant="secondary" onClick={() => setConfirming(true)}>
            {t("domains.cloudflare.replaceButton")}
          </Button>
        )}
      </div>
      {confirming && (
        <Modal title={t("domains.cloudflare.replaceTitle")} onClose={() => setConfirming(false)}>
          <p className="text-[15px] text-text2">{t("domains.cloudflare.replaceBody", { name: d.name })}</p>
          <ul className="mt-3 flex flex-col gap-1.5">
            {taken.map((r) => (
              <li key={r.type} className="rounded-lg bg-surface-muted px-3 py-2 font-mono text-xs break-all text-ink">
                <span className="font-sans font-semibold">{r.type.toUpperCase()}</span> · {r.observed}
              </li>
            ))}
          </ul>
          <p className="mt-3 text-[15px] text-text2">{t("domains.cloudflare.replaceWarning", { name: d.name })}</p>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={start.isPending && !!start.variables} onClick={() => start.mutate(true)}>
              {t("domains.cloudflare.replaceConfirm")}
            </Button>
          </div>
        </Modal>
      )}
    </Card>
  );
}

/** What came back from Cloudflare, read from the address once. */
function CloudflareResult() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const error = params.get("cloudflare_error");
  if (!error && params.get("cloudflare") !== "done") return null;
  const n = (k: string) => Number(params.get(k) ?? 0);
  const dismiss = () => setParams({}, { replace: true });
  return (
    <div className="mb-6">
      {error ? (
        <Alert>
          {t(`domains.cloudflare.errors.${error}`, { defaultValue: t("domains.cloudflare.errors.cloudflare_error") })}{" "}
          <button type="button" className="underline" onClick={dismiss}>
            {t("common.dismiss")}
          </button>
        </Alert>
      ) : (
        <Alert tone={n("kept") || n("failed") ? "warning" : "success"}>
          <p>{t("domains.cloudflare.done", { added: n("added"), present: n("present") })}</p>
          {n("replaced") > 0 && <p className="mt-1">{t("domains.cloudflare.replaced", { count: n("replaced") })}</p>}
          {n("kept") > 0 && <p className="mt-1">{t("domains.cloudflare.kept", { count: n("kept") })}</p>}
          {n("failed") > 0 && <p className="mt-1">{t("domains.cloudflare.failed", { count: n("failed") })}</p>}
        </Alert>
      )}
    </div>
  );
}

export function DomainDetail() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const { id } = useParams();
  const client = useQueryClient();
  const navigate = useNavigate();
  const [deleting, setDeleting] = useState(false);
  const key = ["domains", id];

  const domain = useQuery({
    queryKey: key,
    queryFn: () => api<Domain>("GET", `/admin/domains/${id}`),
    // The server re-checks young domains every 5 minutes, and every minute
    // while only verification is missing; pick the result up.
    refetchInterval: (q) => (q.state.data?.status === "active" ? false : q.state.data?.verifying ? 15_000 : 60_000),
  });
  // Keep the list, and the notice about a domain to fix, in step.
  const state = domain.data && `${domain.data.status} ${domain.data.verifying}`;
  useEffect(() => {
    if (state) void client.invalidateQueries({ queryKey: ["domains"], exact: true });
  }, [client, state]);
  const allDomains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains") });
  const check = useMutation({
    mutationFn: () => api<Domain>("POST", `/admin/domains/${id}/check`),
    onSuccess: (d) => {
      client.setQueryData(key, d);
      void client.invalidateQueries({ queryKey: ["domains"], exact: true });
    },
  });
  const remove = useMutation({
    mutationFn: () => api("DELETE", `/admin/domains/${id}`),
    onSuccess: () => {
      client.removeQueries({ queryKey: key });
      void client.invalidateQueries({ queryKey: ["domains"], exact: true });
      void navigate("/admin/domains");
    },
  });

  if (domain.isPending) return <Loading />;
  if (domain.isError) return <Empty>{errorText(t, domain.error)}</Empty>;
  const d = domain.data;
  const pending = attention(d);
  const yesNo = (ok: boolean) => (ok ? t("domains.ready") : t("domains.notReady"));

  return (
    <>
      <Link to="/admin/domains" className="text-[13px] font-semibold text-sail-deep hover:underline">
        ← {t("domains.title")}
      </Link>
      <header className="mb-6 mt-2 flex flex-wrap items-center gap-x-4 gap-y-3">
        <h1 className="min-w-0 break-all text-[32px] font-bold leading-tight tracking-tight">{d.name}</h1>
        {d.id === primaryDomainId(allDomains.data) && (
          <span className="rounded-full bg-sail-tint px-2.5 py-0.5 text-xs font-medium text-sail-deep">{t("domains.primary")}</span>
        )}
        <Chip tone={pending === 0 && !d.verifying ? "pass" : domainTone[d.status]}>
          {d.verifying ? t("domains.verifying.status") : pending === 0 ? t("domains.allGood") : t("domains.attention", { count: pending })}
        </Chip>
        <div className="ml-auto flex gap-2">
          <Button variant="danger" onClick={() => setDeleting(true)}>
            {t("common.delete")}
          </Button>
          <Button busy={check.isPending} onClick={() => check.mutate()}>
            {t("domains.checkAgain")}
          </Button>
        </div>
      </header>
      {check.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, check.error)}</Alert>
        </div>
      )}

      <CloudflareResult />
      {d.verifying && (
        <div className="mb-6">
          <Alert tone="info">
            <p className="font-semibold">{t("domains.verifying.title")}</p>
            <p className="mt-1">{t("domains.verifying.body", { name: d.name })}</p>
          </Alert>
        </div>
      )}
      {d.dns_host === "cloudflare" && (pending > 0 || [...d.reporting, ...(d.mail_apps ?? [])].some((r) => r.status !== "pass")) && <CloudflareSetup domain={d} />}

      {d.mail_elsewhere.length > 0 && (
        <div className="mb-6">
          <Alert tone="warning">
            <p className="font-semibold">{t("domains.elsewhere.title", { name: d.name, hosts: d.mail_elsewhere.join(", ") })}</p>
            <p className="mt-1">{t("domains.elsewhere.body", { name: d.name })}</p>
          </Alert>
        </div>
      )}

      <div className="mb-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label={t("domains.stats.status")} value={d.verifying ? t("domains.verifying.status") : t(`domains.statuses.${d.status}`)} />
        <Stat label={t("domains.stats.receiving")} value={yesNo(d.receiving)} note={t("domains.stats.receivingNote")} />
        <Stat
          label={t("domains.stats.sending")}
          value={yesNo(d.sending)}
          note={relaySigns(d) ? t("domains.stats.sendingNoteRelay", { relay: t(`relays.kinds.${d.sending_relay}`) }) : t("domains.stats.sendingNote")}
        />
        <Stat label={t("domains.stats.lastChecked")} value={date(d.last_checked_at)} />
      </div>

      <Card className="rounded-3xl p-5 sm:p-6">
        <div className="mb-4">
          <h2 className="text-base font-semibold text-ink">{t("domains.records")}</h2>
          <p className="mt-0.5 text-xs text-text2">{t("domains.recordsHint")}</p>
        </div>
        <div className="flex flex-col gap-2.5">
          {d.records.map((r) => (
            <RecordRow key={r.type} record={r} />
          ))}
        </div>
      </Card>
      {relaySigns(d) && <RelayRecords domain={d} />}
      {d.reporting.length > 0 && (
        <Card className="mt-4 rounded-3xl p-5 sm:p-6">
          <div className="mb-4">
            <h2 className="text-base font-semibold text-ink">{t("domains.reportingRecords")}</h2>
            <p className="mt-0.5 text-xs text-text2">{t("domains.reportingRecordsHint")}</p>
          </div>
          <div className="flex flex-col gap-2.5">
            {d.reporting.map((r) => (
              <RecordRow key={r.type} record={r} />
            ))}
          </div>
        </Card>
      )}
      {(d.mail_apps ?? []).length > 0 && (
        <Card className="mt-4 rounded-3xl p-5 sm:p-6">
          <div className="mb-4">
            <h2 className="text-base font-semibold text-ink">{t("domains.mailAppRecords")}</h2>
            <p className="mt-0.5 text-xs text-text2">{t("domains.mailAppRecordsHint")}</p>
          </div>
          <div className="flex flex-col gap-2.5">
            {d.mail_apps.map((r) => (
              <RecordRow key={r.type} record={r} />
            ))}
          </div>
        </Card>
      )}
      {!d.hosted && <DomainAliasCard domain={d} all={allDomains.data ?? []} />}
      {d.verified_at && !d.hosted && <DomainReportsCard domain={d} />}
      {!d.verifying && (
        <div className="mt-4">
          <Alert tone="info">{t("domains.propagation")}</Alert>
        </div>
      )}

      {deleting && (
        <Modal title={t("domains.deleteTitle")} onClose={() => setDeleting(false)}>
          <p className="text-[15px] text-text2">{t("domains.deleteBody", { name: d.name })}</p>
          {remove.isError && (
            <div className="mt-4">
              <Alert>{errorText(t, remove.error)}</Alert>
            </div>
          )}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleting(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate()}>
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

/** Makes the domain an alias of another, so every address there works here too. */
function DomainAliasCard({ domain, all }: { domain: Domain; all: Domain[] }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const set = useMutation({
    mutationFn: (target: string) => api<Domain>("PUT", `/admin/domains/${domain.id}/alias-of`, { domain_id: target || null }),
    onSuccess: (d) => {
      client.setQueryData(["domains", domain.id], d);
      void client.invalidateQueries({ queryKey: ["domains"], exact: true });
    },
  });
  const aliasedBy = all.filter((o) => o.alias_of === domain.id);
  const targets = all.filter((o) => o.id !== domain.id && !o.alias_of);
  const target = all.find((o) => o.id === domain.alias_of);
  return (
    <Card className="mt-4 rounded-3xl p-5 sm:p-6">
      <h2 className="text-base font-semibold text-ink">{t("domains.alias.title")}</h2>
      <p className="mt-0.5 text-xs text-text2">{t("domains.alias.hint", { name: domain.name })}</p>
      {aliasedBy.length > 0 ? (
        <p className="mt-4 text-sm text-text2">{t("domains.alias.aliasedBy", { names: aliasedBy.map((o) => o.name).join(", ") })}</p>
      ) : (
        <div className="mt-4 flex flex-wrap items-center gap-3">
          <Select
            aria-label={t("domains.alias.title")}
            value={domain.alias_of ?? ""}
            disabled={set.isPending}
            onChange={(e) => set.mutate(e.target.value)}
            className="h-10 min-w-56 px-3 text-sm"
          >
            <option value="">{t("domains.alias.none")}</option>
            {targets.map((o) => (
              <option key={o.id} value={o.id}>
                {t("domains.alias.of", { name: o.name })}
              </option>
            ))}
          </Select>
          {target && <p className="text-xs text-text2">{t("domains.alias.active", { name: domain.name, target: target.name })}</p>}
        </div>
      )}
      {set.isError && (
        <div className="mt-4">
          <Alert>{errorText(t, set.error)}</Alert>
        </div>
      )}
    </Card>
  );
}
