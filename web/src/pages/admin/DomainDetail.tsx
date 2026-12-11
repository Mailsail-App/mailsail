import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";

import { api, errorText, type DnsRecord, type Domain, type RecordStatus } from "../../api";
import { Alert, Button, Card, Chip, CopyButton, Empty, Loading, Modal, useDateFormat, type ChipTone } from "../../ui";
import { attention, domainTone } from "./Domains";

const recordTone: Record<RecordStatus, ChipTone> = { pass: "pass", mismatch: "mismatch", missing: "missing", error: "neutral" };

function Stat({ label, value, note }: { label: string; value: ReactNode; note?: string }) {
  return (
    <Card className="p-4">
      <p className="text-xs font-semibold uppercase tracking-wider text-text2">{label}</p>
      <p className="mt-1.5 text-[17px] font-bold">{value}</p>
      {note && <p className="mt-0.5 text-[13px] text-text2">{note}</p>}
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
    <Card className="mt-4 overflow-x-auto">
      <table className="w-full min-w-[760px] text-left text-sm">
        <caption className="border-b border-line px-5 py-4 text-left">
          <span className="flex items-center gap-3 text-[17px] font-bold">
            {t("domains.relay.title", { relay })}
            <Chip tone={d.relay.verified ? "pass" : "missing"}>{d.relay.verified ? t("domains.relay.verified") : t("domains.relay.notVerified")}</Chip>
          </span>
          <span className="mt-1 block text-[13px] text-text2">{t("domains.relay.hint", { relay, when: date(d.relay.checked_at) })}</span>
        </caption>
        <tbody>
          {d.relay.records.map((r) => (
            <tr key={`${r.type}:${r.host}`} className="border-b border-line align-top last:border-0">
              <td className="px-5 py-4">
                <Chip tone={r.verified ? "pass" : "missing"}>{r.verified ? t("domains.recordStatuses.pass") : t("domains.relay.pending")}</Chip>
              </td>
              <td className="px-3 py-4 font-semibold">{r.type}</td>
              <td className="break-all px-3 py-4 font-mono text-[13px]">{r.host}</td>
              <td className="max-w-[360px] px-3 py-4">
                <code className="block max-h-24 overflow-y-auto break-all rounded-field bg-ground px-2.5 py-2 font-mono text-[13px]">
                  {r.priority ? `${r.priority} ` : ""}
                  {r.value}
                </code>
              </td>
              <td className="px-5 py-4 text-right">
                <CopyButton value={r.value} label={t("domains.copyValue", { type: r.type })} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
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
    // The server re-checks young domains every 5 minutes; pick the result up.
    refetchInterval: (q) => (q.state.data?.status === "active" ? false : 60_000),
  });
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
        <Chip tone={pending === 0 ? "pass" : domainTone[d.status]}>{pending === 0 ? t("domains.allGood") : t("domains.attention", { count: pending })}</Chip>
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

      {d.mail_elsewhere.length > 0 && (
        <div className="mb-6">
          <Alert tone="warning">
            <p className="font-semibold">{t("domains.elsewhere.title", { name: d.name, hosts: d.mail_elsewhere.join(", ") })}</p>
            <p className="mt-1">{t("domains.elsewhere.body", { name: d.name })}</p>
          </Alert>
        </div>
      )}

      <div className="mb-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label={t("domains.stats.status")} value={t(`domains.statuses.${d.status}`)} />
        <Stat label={t("domains.stats.receiving")} value={yesNo(d.receiving)} note={t("domains.stats.receivingNote")} />
        <Stat
          label={t("domains.stats.sending")}
          value={yesNo(d.sending)}
          note={relaySigns(d) ? t("domains.stats.sendingNoteRelay", { relay: t(`relays.kinds.${d.sending_relay}`) }) : t("domains.stats.sendingNote")}
        />
        <Stat label={t("domains.stats.lastChecked")} value={date(d.last_checked_at)} />
      </div>

      <Card className="overflow-x-auto">
        <table className="w-full min-w-[760px] text-left text-sm">
          <caption className="border-b border-line px-5 py-4 text-left">
            <span className="text-[17px] font-bold">{t("domains.records")}</span>
            <span className="mt-1 block text-[13px] text-text2">{t("domains.recordsHint")}</span>
          </caption>
          <thead className="border-b border-line text-xs uppercase tracking-wider text-text2">
            <tr>
              <th className="px-5 py-3 font-semibold">{t("domains.columns.status")}</th>
              <th className="px-3 py-3 font-semibold">{t("domains.columns.type")}</th>
              <th className="px-3 py-3 font-semibold">{t("domains.columns.host")}</th>
              <th className="px-3 py-3 font-semibold">{t("domains.columns.expected")}</th>
              <th className="px-5 py-3" />
            </tr>
          </thead>
          <tbody>
            {d.records.map((r) => (
              <tr key={r.type} className="border-b border-line align-top last:border-0">
                <td className="px-5 py-4">
                  <Chip tone={recordTone[r.status]}>{t(`domains.recordStatuses.${r.status}`)}</Chip>
                </td>
                <td className="px-3 py-4">
                  <div className="font-semibold">{t(`domains.recordTypes.${r.type}`)}</div>
                  <div className="text-[13px] text-text2">
                    {r.dns_type}
                    {!r.required && ` · ${t("domains.optional")}`}
                  </div>
                </td>
                <td className="break-all px-3 py-4 font-mono text-[13px]">{r.host}</td>
                <td className="max-w-[360px] px-3 py-4">
                  <code className="block max-h-24 overflow-y-auto break-all rounded-field bg-ground px-2.5 py-2 font-mono text-[13px]">{r.expected}</code>
                  <RecordNote record={r} />
                </td>
                <td className="px-5 py-4 text-right">
                  <CopyButton value={r.expected} label={t("domains.copyValue", { type: t(`domains.recordTypes.${r.type}`) })} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      {relaySigns(d) && <RelayRecords domain={d} />}
      <div className="mt-4">
        <Alert tone="info">{t("domains.propagation")}</Alert>
      </div>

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
