import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Globe, Plus } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

import { api, errorText, type Domain } from "../../api";
import { Alert, Button, Card, Chip, Empty, Loading, Modal, PageHeader, TextField, useDateFormat, type ChipTone } from "../../ui";

export const domainTone: Record<Domain["status"], ChipTone> = { active: "pass", pending: "mismatch", failing: "missing" };

/** How many records still need the admin's attention (DMARC is optional but worth fixing). */
export const attention = (d: Domain) => d.records.filter((r) => r.status !== "pass").length;

/** Default/primary domain: first active custom domain, else earliest custom domain, else first domain. */
export function primaryDomainId(domains: Domain[] | undefined): string | null {
  if (!domains || domains.length === 0) return null;
  const custom = domains.filter((d) => !d.hosted);
  const pool = custom.length > 0 ? custom : domains;
  return (pool.find((d) => d.status === "active") ?? pool[0])?.id ?? null;
}

export function Domains() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const navigate = useNavigate();
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains"), select: (list) => list.filter((d) => !d.hosted) });
  const primaryId = primaryDomainId(domains.data);
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const add = useMutation({
    mutationFn: () => api<Domain>("POST", "/admin/domains", { name }),
    onSuccess: (d) => {
      void client.invalidateQueries({ queryKey: ["domains"] });
      void navigate(`/admin/domains/${d.id}`);
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    add.mutate();
  };

  return (
    <>
      <PageHeader
        title={t("domains.title")}
        description={t("domains.description")}
        action={
          <Button onClick={() => setAdding(true)}>
            <Plus className="size-4" aria-hidden="true" />
            {t("domains.add")}
          </Button>
        }
      />
      <Card className="overflow-hidden rounded-3xl">
        {domains.isPending ? (
          <Loading />
        ) : domains.isError ? (
          <Empty>{errorText(t, domains.error)}</Empty>
        ) : domains.data.length === 0 ? (
          <Empty>{t("domains.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {domains.data.map((d) => (
              <li key={d.id}>
                <Link to={d.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-4 transition-colors hover:bg-surface-subtle focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sail">
                  <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-surface-muted text-text2">
                    <Globe className="size-5" aria-hidden="true" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-2">
                      <span className="truncate text-[15px] font-semibold text-ink">{d.name}</span>
                      {d.id === primaryId && (
                        <span className="shrink-0 rounded-full bg-sail-tint px-2 py-0.5 text-[11px] font-medium text-sail-deep">
                          {t("domains.primary")}
                        </span>
                      )}
                    </span>
                    {attention(d) > 0 && <span className="mt-0.5 block text-xs text-text2">{t("domains.attention", { count: attention(d) })}</span>}
                  </span>
                  <Chip tone={domainTone[d.status]}>{d.verifying ? t("domains.verifying.status") : t(`domains.statuses.${d.status}`)}</Chip>
                  <span className="w-full whitespace-nowrap text-xs text-text2 sm:w-auto sm:text-right">{t("domains.checkedAt", { when: date(d.last_checked_at) })}</span>
                  <ChevronRight className="hidden size-4 shrink-0 text-text2/60 sm:block" aria-hidden="true" />
                </Link>
              </li>
            ))}
          </ul>
        )}
      </Card>

      {adding && (
        <Modal title={t("domains.add")} onClose={() => setAdding(false)}>
          <form onSubmit={submit} className="flex flex-col gap-4">
            <TextField label={t("domains.name")} hint={t("domains.nameHint")} value={name} onChange={(e) => setName(e.target.value)} placeholder="example.com" required autoFocus autoCapitalize="none" spellCheck={false} className="font-mono" />
            {add.isError && <Alert>{errorText(t, add.error)}</Alert>}
            <div className="mt-2 flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setAdding(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" busy={add.isPending}>
                {t("domains.add")}
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
