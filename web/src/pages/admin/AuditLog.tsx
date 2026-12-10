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
      <Card className="overflow-x-auto">
        {log.isPending ? (
          <Loading />
        ) : log.isError ? (
          <Empty>{errorText(t, log.error)}</Empty>
        ) : entries.length === 0 ? (
          <Empty>{t("audit.empty")}</Empty>
        ) : (
          <table className="w-full min-w-[720px] text-left text-sm">
            <thead className="border-b border-line text-xs uppercase tracking-wider text-text2">
              <tr>
                <th className="px-5 py-3 font-semibold">{t("audit.when")}</th>
                <th className="px-3 py-3 font-semibold">{t("audit.who")}</th>
                <th className="px-3 py-3 font-semibold">{t("audit.action")}</th>
                <th className="px-3 py-3 font-semibold">{t("audit.target")}</th>
                <th className="px-5 py-3 font-semibold">{t("audit.ip")}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={e.id} className="border-b border-line last:border-0">
                  <td className="whitespace-nowrap px-5 py-3 text-text2">{date(e.created_at)}</td>
                  <td className="break-all px-3 py-3">{e.actor_email || "—"}</td>
                  <td className="px-3 py-3 font-semibold">{t(`audit.actions.${e.action.replace(/\./g, "_")}`, { defaultValue: e.action })}</td>
                  <td className="break-all px-3 py-3">{e.target || "—"}</td>
                  <td className="px-5 py-3 font-mono text-[13px] text-text2">{e.ip || "—"}</td>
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
