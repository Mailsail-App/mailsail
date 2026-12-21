import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { useAccounts } from "../../mail/hooks";
import { PersonPicker } from "../../team/PersonPicker";
import { Alert, Button, Card, IconButton, SelectField } from "../../ui";
import { personLabel, type Delegate } from "../../workspace";

/** The mailboxes of your own that you can share with delegates. */
export function useOwnMailboxes() {
  const { accounts } = useAccounts();
  return accounts.filter((a) => a.isPersonal && !a.isReadOnly);
}

/** People who may read, or read and send from, your own mailbox. */
export function Delegation() {
  const { t } = useTranslation();
  const own = useOwnMailboxes();
  const [chosen, setChosen] = useState("");
  const accountId = chosen || own[0]?.id || "";
  if (!accountId) return null;
  return (
    <Card className="rounded-3xl px-6 py-5">
      <h2 className="text-[15px] font-semibold">{t("delegation.title")}</h2>
      <p className="mb-4 text-[13px] text-text2">{t("delegation.description")}</p>
      {own.length > 1 && (
        <div className="mb-4 max-w-sm">
          <SelectField label={t("settings.mailbox")} value={accountId} onChange={(e) => setChosen(e.target.value)}>
            {own.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </SelectField>
        </div>
      )}
      <Delegates key={accountId} mailboxId={accountId} />
    </Card>
  );
}

function Delegates({ mailboxId }: { mailboxId: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = ["delegates", mailboxId];
  const list = useQuery({ queryKey: key, queryFn: () => api<Delegate[]>("GET", `/mail/mailboxes/${mailboxId}/delegates`) });
  const [person, setPerson] = useState("");
  const [permission, setPermission] = useState<"read" | "write">("read");
  const reload = () => void client.invalidateQueries({ queryKey: key });
  const add = useMutation({
    mutationFn: () => api("POST", `/mail/mailboxes/${mailboxId}/delegates`, { user_id: person, permission }),
    onSuccess: () => (setPerson(""), reload()),
  });
  const remove = useMutation({ mutationFn: (userId: string) => api("DELETE", `/mail/mailboxes/${mailboxId}/delegates/${userId}`), onSuccess: reload });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (person) add.mutate();
  };
  const error = add.error ?? remove.error ?? list.error;

  return (
    <div className="flex flex-col gap-3">
      {list.data?.length ? (
        <ul className="divide-y divide-line-subtle rounded-xl border border-line">
          {list.data.map((d) => (
            <li key={d.user_id} className="flex items-center gap-2 px-3 py-2 text-[13px]">
              <span className="min-w-0 flex-1 truncate">{personLabel(d)}</span>
              <span className="text-xs text-text2">{t(`delegation.permissions.${d.permission}`)}</span>
              <IconButton aria-label={`${t("common.remove")} ${d.email}`} title={t("common.remove")} onClick={() => remove.mutate(d.user_id)}>
                <X className="size-4" aria-hidden="true" />
              </IconButton>
            </li>
          ))}
        </ul>
      ) : (
        list.isSuccess && <p className="text-[13px] text-text2">{t("delegation.none")}</p>
      )}
      <form onSubmit={submit} className="grid gap-3 sm:grid-cols-[1fr_auto_auto] sm:items-end">
        <PersonPicker label={t("delegation.person")} value={person} onChange={setPerson} exclude={(list.data ?? []).map((d) => d.user_id)} />
        <SelectField label={t("delegation.permission")} value={permission} onChange={(e) => setPermission(e.target.value as "read" | "write")}>
          <option value="read">{t("delegation.permissions.read")}</option>
          <option value="write">{t("delegation.permissions.write")}</option>
        </SelectField>
        <Button type="submit" disabled={!person} busy={add.isPending}>
          {t("delegation.add")}
        </Button>
      </form>
      <p className="text-xs text-text2">{t("delegation.senderNote")}</p>
      {error && <Alert>{errorText(t, error)}</Alert>}
    </div>
  );
}
