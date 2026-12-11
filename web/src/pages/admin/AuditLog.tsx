import { useInfiniteQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api, errorText, type AuditEntry } from "../../api";
import { Button, Card, Empty, Loading, PageHeader, useDateFormat } from "../../ui";

const pageSize = 50;

export function AuditLog() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const log = useInfiniteQuery({
    queryKey: ["audit-logs"],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api<AuditEntry[]>("GET", `/admin/audit-logs?limit=${pageSize}${pageParam && `&before=${pageParam}`}`),
    getNextPageParam: (last) => (last.length === pageSize ? last.at(-1)?.id : undefined),
  });
  const entries = log.data?.pages.flat() ?? [];

  return (
    <>
      <PageHeader title={t("audit.title")} description={t("audit.description")} />
      <Card className="overflow-hidden rounded-3xl">
        {log.isPending ? (
          <Loading />
        ) : log.isError ? (
          <Empty>{errorText(t, log.error)}</Empty>
        ) : entries.length === 0 ? (
          <Empty>{t("audit.empty")}</Empty>
        ) : (
          <table className="w-full text-left text-sm">
            <thead className="border-b border-line-subtle bg-surface-subtle/80 text-[11px] font-semibold uppercase tracking-wider text-text2">
              <tr>
                <th className="px-5 py-2.5">{t("audit.when")}</th>
                <th className="px-3 py-2.5">{t("audit.who")}</th>
                <th className="px-3 py-2.5">{t("audit.action")}</th>
                <th className="hidden px-3 py-2.5 sm:table-cell">{t("audit.target")}</th>
                <th className="hidden px-5 py-2.5 md:table-cell">{t("audit.ip")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line-subtle">
              {entries.map((e) => (
                <tr key={e.id} className="transition-colors hover:bg-surface-subtle/60">
                  <td className="whitespace-nowrap px-5 py-3 text-xs tabular-nums text-text2">{date(e.created_at)}</td>
                  <td className="break-all px-3 py-3 text-xs text-ink">{e.actor_email || "—"}</td>
                  <td className="px-3 py-3 text-xs font-semibold text-ink">{t(`audit.actions.${e.action.replace(/\./g, "_")}`, { defaultValue: e.action })}</td>
                  <td className="hidden break-all px-3 py-3 text-xs text-text2 sm:table-cell">{e.target || "—"}</td>
                  <td className="hidden px-5 py-3 font-mono text-xs text-text2 md:table-cell">{e.ip || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
      {log.hasNextPage && (
        <div className="mt-4 flex justify-center">
          <Button variant="secondary" busy={log.isFetchingNextPage} onClick={() => void log.fetchNextPage()}>
            {t("audit.more")}
          </Button>
        </div>
      )}
    </>
  );
}
