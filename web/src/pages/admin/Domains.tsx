import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

import { api, errorText, type Domain } from "../../api";
import { Alert, Button, Card, Chip, Empty, Loading, Modal, PageHeader, TextField, useDateFormat, type ChipTone } from "../../ui";

export const domainTone: Record<Domain["status"], ChipTone> = { active: "pass", pending: "mismatch", failing: "missing" };

/** How many records still need the admin's attention (DMARC is optional but worth fixing). */
export const attention = (d: Domain) => d.records.filter((r) => r.status !== "pass").length;

export function Domains() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const navigate = useNavigate();
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains"), select: (list) => list.filter((d) => !d.hosted) });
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
      <PageHeader title={t("domains.title")} description={t("domains.description")} action={<Button onClick={() => setAdding(true)}>{t("domains.add")}</Button>} />
      <Card>
        {domains.isPending ? (
          <Loading />
        ) : domains.isError ? (
          <Empty>{errorText(t, domains.error)}</Empty>
        ) : domains.data.length === 0 ? (
          <Empty>{t("domains.empty")}</Empty>
        ) : (
          <ul>
            {domains.data.map((d) => (
              <li key={d.id} className="border-b border-line last:border-0">
                <Link to={d.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-4 hover:bg-sail-tint focus-visible:outline-3 focus-visible:-outline-offset-2 focus-visible:outline-blue-300">
                  <span className="min-w-0 flex-1 truncate text-[15px] font-semibold">{d.name}</span>
                  {attention(d) > 0 && <span className="text-[13px] text-text2">{t("domains.attention", { count: attention(d) })}</span>}
                  <Chip tone={domainTone[d.status]}>{t(`domains.statuses.${d.status}`)}</Chip>
                  <span className="w-full text-[13px] text-text2 sm:w-44 sm:text-right">{t("domains.checkedAt", { when: date(d.last_checked_at) })}</span>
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
