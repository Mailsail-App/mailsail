import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, XCircle } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Domain, type DomainReports, type MtaStsMode } from "../../api";
import { Alert, Button, Card, Empty, Loading, Modal, Select, cx, useDateFormat } from "../../ui";

/** The UTC days of the period, oldest first, as the API names them. */
function periodDays(days: number): string[] {
  const out: string[] = [];
  const today = new Date();
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(Date.UTC(today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate() - i));
    out.push(d.toISOString().slice(0, 10));
  }
  return out;
}

interface Bar {
  day: string;
  good: number;
  bad: number;
}

/** Daily stacked bars: good at the base, bad on top, with a hover tooltip. */
function DailyBars({ bars, days, goodLabel, badLabel, title }: { bars: Bar[]; days: number; goodLabel: string; badLabel: string; title: string }) {
  const { i18n } = useTranslation();
  const [hover, setHover] = useState<string | null>(null);
  const byDay = new Map(bars.map((b) => [b.day, b]));
  const all = periodDays(days).map((day) => byDay.get(day) ?? { day, good: 0, bad: 0 });
  const peak = Math.max(1, ...all.map((b) => b.good + b.bad));
  const fmtDay = new Intl.DateTimeFormat(i18n.resolvedLanguage, { month: "short", day: "numeric", timeZone: "UTC" });
  const num = new Intl.NumberFormat(i18n.resolvedLanguage);
  const label = (day: string) => fmtDay.format(new Date(day + "T00:00:00Z"));
  const shown = hover ? byDay.get(hover) ?? { day: hover, good: 0, bad: 0 } : null;
  return (
    <figure>
      <figcaption className="mb-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-text2">
        <span className="font-semibold text-ink">{title}</span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-sm bg-success" aria-hidden="true" />
          {goodLabel}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-sm bg-danger" aria-hidden="true" />
          {badLabel}
        </span>
        <span className="ml-auto tabular-nums" aria-live="polite">
          {shown ? `${label(shown.day)} · ${goodLabel} ${num.format(shown.good)} · ${badLabel} ${num.format(shown.bad)}` : " "}
        </span>
      </figcaption>
      <div className="flex h-32 items-end gap-[2px] border-b border-line" role="img" aria-label={title}>
        {all.map((b) => {
          const total = b.good + b.bad;
          return (
            <div
              key={b.day}
              className="group flex h-full min-w-0 flex-1 cursor-default flex-col justify-end"
              onMouseEnter={() => setHover(b.day)}
              onMouseLeave={() => setHover(null)}
              title={`${label(b.day)}: ${goodLabel} ${num.format(b.good)}, ${badLabel} ${num.format(b.bad)}`}
            >
              {total > 0 && (
                <div className={cx("flex flex-col gap-[2px] overflow-hidden rounded-t-[4px]", hover === b.day && "opacity-80")} style={{ height: `${(total / peak) * 100}%` }}>
                  {b.bad > 0 && <div className="min-h-[2px] bg-danger" style={{ flexGrow: b.bad }} />}
                  {b.good > 0 && <div className="min-h-[2px] bg-success" style={{ flexGrow: b.good }} />}
                </div>
              )}
            </div>
          );
        })}
      </div>
      <div className="mt-1 flex justify-between text-[11px] text-text2">
        <span>{label(all[0]?.day ?? "")}</span>
        <span>{label(all[all.length - 1]?.day ?? "")}</span>
      </div>
    </figure>
  );
}

function Figure({ label, value, tone }: { label: string; value: string; tone?: "good" | "bad" }) {
  return (
    <div className="rounded-2xl bg-surface-subtle px-4 py-3">
      <p className="text-[11px] font-semibold uppercase tracking-wider text-text2">{label}</p>
      <p className="mt-1 inline-flex items-center gap-1.5 text-lg font-bold tabular-nums text-ink">
        {tone === "good" && <CheckCircle2 className="size-4 text-success" aria-hidden="true" />}
        {tone === "bad" && <XCircle className="size-4 text-danger" aria-hidden="true" />}
        {value}
      </p>
    </div>
  );
}

const th = "px-3 py-2 text-left text-[11px] font-semibold uppercase tracking-wider text-text2";
const td = "px-3 py-2 align-top";

/** Switches the domain's MTA-STS policy between testing, enforce and none. */
function MtaStsMode({ domain: d }: { domain: Domain }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [confirm, setConfirm] = useState<MtaStsMode | null>(null);
  const set = useMutation({
    mutationFn: (mode: MtaStsMode) => api<Domain>("PUT", `/admin/domains/${d.id}/mta-sts`, { mode }),
    onSuccess: (v) => {
      client.setQueryData(["domains", d.id], v);
      setConfirm(null);
    },
  });
  if (!d.reporting.some((r) => r.type === "mta_sts")) return null;
  return (
    <div className="mt-4 flex flex-col gap-2 rounded-2xl bg-surface-subtle px-4 py-3.5 sm:flex-row sm:items-center">
      <div className="min-w-0 flex-1">
        <p className="text-sm font-semibold text-ink">{t("domains.reports.mtaSts.title")}</p>
        <p className="mt-0.5 text-xs text-text2">{t(`domains.reports.mtaSts.modes.${d.mta_sts_mode}Hint`)}</p>
        {set.isError && (
          <div className="mt-2">
            <Alert>{errorText(t, set.error)}</Alert>
          </div>
        )}
      </div>
      <Select
        aria-label={t("domains.reports.mtaSts.title")}
        value={d.mta_sts_mode}
        disabled={set.isPending}
        onChange={(e) => {
          const mode = e.target.value as MtaStsMode;
          if (mode === "enforce") setConfirm(mode);
          else set.mutate(mode);
        }}
      >
        {(["testing", "enforce", "none"] as const).map((m) => (
          <option key={m} value={m}>
            {t(`domains.reports.mtaSts.modes.${m}`)}
          </option>
        ))}
      </Select>
      {confirm && (
        <Modal title={t("domains.reports.mtaSts.enforceTitle")} onClose={() => setConfirm(null)}>
          <p className="text-[15px] text-text2">{t("domains.reports.mtaSts.enforceBody", { name: d.name })}</p>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirm(null)}>
              {t("common.cancel")}
            </Button>
            <Button busy={set.isPending} onClick={() => set.mutate(confirm)}>
              {t("domains.reports.mtaSts.enforceConfirm")}
            </Button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** The domain's DMARC aggregate and SMTP TLS reports. */
export function DomainReportsCard({ domain: d }: { domain: Domain }) {
  const { t, i18n } = useTranslation();
  const date = useDateFormat();
  const [days, setDays] = useState(30);
  const reports = useQuery({
    queryKey: ["domains", d.id, "reports", days],
    queryFn: () => api<DomainReports>("GET", `/admin/domains/${d.id}/reports?days=${days}`),
  });
  const num = new Intl.NumberFormat(i18n.resolvedLanguage);
  const pct = new Intl.NumberFormat(i18n.resolvedLanguage, { style: "percent", maximumFractionDigits: 1 });

  return (
    <Card className="mt-4 rounded-3xl p-5 sm:p-6">
      <div className="mb-4 flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-ink">{t("domains.reports.title")}</h2>
          <p className="mt-0.5 text-xs text-text2">{t("domains.reports.hint")}</p>
        </div>
        <Select aria-label={t("domains.reports.period")} value={String(days)} onChange={(e) => setDays(Number(e.target.value))}>
          {[7, 30, 90, 365].map((n) => (
            <option key={n} value={String(n)}>
              {t("domains.reports.lastDays", { count: n })}
            </option>
          ))}
        </Select>
      </div>
      {reports.isPending ? (
        <Loading />
      ) : reports.isError ? (
        <Empty>{errorText(t, reports.error)}</Empty>
      ) : (
        <ReportsBody r={reports.data} num={num} pct={pct} date={date} />
      )}
      <MtaStsMode domain={d} />
    </Card>
  );
}

const SHORT_LIST = 8;

function ShowAll({ total, shown, onClick }: { total: number; shown: number; onClick: () => void }) {
  const { t } = useTranslation();
  if (total <= shown) return null;
  return (
    <button type="button" className="mt-2 text-[13px] font-semibold text-sail-deep hover:underline" onClick={onClick}>
      {t("domains.reports.showAll", { count: total })}
    </button>
  );
}

function ReportsBody({ r, num, pct, date }: { r: DomainReports; num: Intl.NumberFormat; pct: Intl.NumberFormat; date: (iso: string) => string }) {
  const { t } = useTranslation();
  const [allDmarc, setAllDmarc] = useState(false);
  const [allTls, setAllTls] = useState(false);
  const dmarcList = allDmarc ? r.dmarc.reports : r.dmarc.reports.slice(0, SHORT_LIST);
  const tlsList = allTls ? r.tls.reports : r.tls.reports.slice(0, SHORT_LIST);
  const failed = r.dmarc.messages - r.dmarc.passed;
  const sessions = r.tls.success + r.tls.failure;
  return (
    <div className="flex flex-col gap-8">
      <section>
        <h3 className="mb-1 text-sm font-semibold text-ink">{t("domains.reports.dmarc.title")}</h3>
        <p className="mb-3 text-xs text-text2">{t("domains.reports.dmarc.hint", { address: r.dmarc_address })}</p>
        {r.dmarc.reports.length === 0 ? (
          <Alert tone="info">{t("domains.reports.dmarc.empty", { address: r.dmarc_address })}</Alert>
        ) : (
          <>
            <div className="mb-4 grid grid-cols-3 gap-2.5">
              <Figure label={t("domains.reports.dmarc.messages")} value={num.format(r.dmarc.messages)} />
              <Figure label={t("domains.reports.dmarc.passed")} value={r.dmarc.messages ? pct.format(r.dmarc.passed / r.dmarc.messages) : "—"} tone="good" />
              <Figure label={t("domains.reports.dmarc.failed")} value={num.format(failed)} tone={failed > 0 ? "bad" : undefined} />
            </div>
            <DailyBars
              title={t("domains.reports.dmarc.chart")}
              days={r.days}
              goodLabel={t("domains.reports.dmarc.pass")}
              badLabel={t("domains.reports.dmarc.fail")}
              bars={r.dmarc.daily.map((x) => ({ day: x.day, good: x.passed, bad: x.failed }))}
            />
            <h4 className="mb-2 mt-6 text-xs font-semibold text-ink">{t("domains.reports.dmarc.failing")}</h4>
            {r.dmarc.failing.length === 0 ? (
              <p className="text-sm text-text2">{t("domains.reports.dmarc.noFailing")}</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-line">
                      <th className={th}>{t("domains.reports.dmarc.source")}</th>
                      <th className={cx(th, "text-right")}>{t("domains.reports.dmarc.messages")}</th>
                      <th className={th}>{t("domains.reports.dmarc.authenticatedAs")}</th>
                      <th className={th}>{t("domains.reports.dmarc.reporters")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {r.dmarc.failing.map((f) => (
                      <tr key={f.source_ip} className="border-b border-line/60 last:border-0">
                        <td className={cx(td, "font-mono text-xs text-ink")}>{f.source_ip}</td>
                        <td className={cx(td, "text-right tabular-nums text-ink")}>{num.format(f.messages)}</td>
                        <td className={cx(td, "text-xs text-text2")}>{[f.spf_domain && `SPF ${f.spf_domain}`, f.dkim_domain && `DKIM ${f.dkim_domain}`].filter(Boolean).join(" · ") || "—"}</td>
                        <td className={cx(td, "text-xs text-text2")}>{f.reporters.join(", ")}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                <p className="mt-2 text-xs text-text2">{t("domains.reports.dmarc.failingHint")}</p>
              </div>
            )}
            <h4 className="mb-2 mt-6 text-xs font-semibold text-ink">{t("domains.reports.received")}</h4>
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-line">
                    <th className={th}>{t("domains.reports.reporter")}</th>
                    <th className={th}>{t("domains.reports.covers")}</th>
                    <th className={cx(th, "text-right")}>{t("domains.reports.dmarc.messages")}</th>
                    <th className={cx(th, "text-right")}>{t("domains.reports.dmarc.fail")}</th>
                  </tr>
                </thead>
                <tbody>
                  {dmarcList.map((x) => (
                    <tr key={x.id} className="border-b border-line/60 last:border-0">
                      <td className={cx(td, "text-ink")}>{x.org_name}</td>
                      <td className={cx(td, "text-xs text-text2")}>
                        {date(x.begin)} – {date(x.end)}
                      </td>
                      <td className={cx(td, "text-right tabular-nums text-ink")}>{num.format(x.messages)}</td>
                      <td className={cx(td, "text-right tabular-nums text-ink")}>{num.format(x.messages - x.passed)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <ShowAll total={r.dmarc.reports.length} shown={dmarcList.length} onClick={() => setAllDmarc(true)} />
          </>
        )}
      </section>

      <section>
        <h3 className="mb-1 text-sm font-semibold text-ink">{t("domains.reports.tls.title")}</h3>
        <p className="mb-3 text-xs text-text2">{t("domains.reports.tls.hint", { address: r.tls_address })}</p>
        {r.tls.reports.length === 0 ? (
          <Alert tone="info">{t("domains.reports.tls.empty", { address: r.tls_address })}</Alert>
        ) : (
          <>
            <div className="mb-4 grid grid-cols-3 gap-2.5">
              <Figure label={t("domains.reports.tls.sessions")} value={num.format(sessions)} />
              <Figure label={t("domains.reports.tls.success")} value={sessions ? pct.format(r.tls.success / sessions) : "—"} tone="good" />
              <Figure label={t("domains.reports.tls.failure")} value={num.format(r.tls.failure)} tone={r.tls.failure > 0 ? "bad" : undefined} />
            </div>
            <DailyBars
              title={t("domains.reports.tls.chart")}
              days={r.days}
              goodLabel={t("domains.reports.tls.success")}
              badLabel={t("domains.reports.tls.failure")}
              bars={r.tls.daily.map((x) => ({ day: x.day, good: x.success, bad: x.failure }))}
            />
            <h4 className="mb-2 mt-6 text-xs font-semibold text-ink">{t("domains.reports.received")}</h4>
            <ul className="flex flex-col gap-2">
              {tlsList.map((x) => (
                <li key={x.id} className="rounded-2xl bg-surface-subtle px-4 py-3 text-sm">
                  <div className="flex flex-wrap items-baseline gap-x-3">
                    <span className="font-semibold text-ink">{x.org_name}</span>
                    <span className="text-xs text-text2">
                      {date(x.begin)} – {date(x.end)}
                    </span>
                    <span className="ml-auto text-xs tabular-nums text-text2">
                      {t("domains.reports.tls.counts", { success: num.format(x.success), failure: num.format(x.failure) })}
                    </span>
                  </div>
                  {x.policies.flatMap((p) =>
                    (p.failures ?? []).map((f, i) => (
                      <p key={`${p.domain}-${i}`} className="mt-1 text-xs text-text2">
                        <XCircle className="mr-1 inline size-3.5 text-danger" aria-hidden="true" />
                        {t("domains.reports.tls.failureLine", {
                          count: f.count,
                          type: f.result_type,
                          mx: f.receiving_mx || f.receiving_ip || "—",
                          policy: p.type,
                        })}
                      </p>
                    )),
                  )}
                </li>
              ))}
            </ul>
            <ShowAll total={r.tls.reports.length} shown={tlsList.length} onClick={() => setAllTls(true)} />
          </>
        )}
      </section>
    </div>
  );
}
