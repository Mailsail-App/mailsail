import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText, type Member, type Role, type User } from "../../api";
import { Alert, Button, Card, Chip, Empty, Loading, Modal, PageHeader, Select, SelectField, TextField, useDateFormat } from "../../ui";

const roles: Role[] = ["owner", "admin", "member"];

export function Members({ me, minLength }: { me: User; minLength: number }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Member | null>(null);
  const refresh = () => client.invalidateQueries({ queryKey: ["members"] });

  const update = useMutation({
    mutationFn: ({ id, ...patch }: { id: string; role?: Role; status?: Member["status"] }) => api<Member>("PATCH", `/admin/members/${id}`, patch),
    onSettled: refresh,
  });
  const remove = useMutation({
    mutationFn: (id: string) => api("DELETE", `/admin/members/${id}`),
    onSuccess: () => setRemoving(null),
    onSettled: refresh,
  });
  // Only owners may touch owners; nobody edits their own role or status here.
  const canEdit = (m: Member) => m.id !== me.id && (me.role === "owner" || m.role !== "owner");

  return (
    <>
      <PageHeader title={t("members.title")} description={t("members.description")} action={<Button onClick={() => setAdding(true)}>{t("members.add")}</Button>} />
      {update.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, update.error)}</Alert>
        </div>
      )}
      <Card className="overflow-x-auto">
        {members.isPending ? (
          <Loading />
        ) : members.isError ? (
          <Empty>{errorText(t, members.error)}</Empty>
        ) : (
          <table className="w-full min-w-[720px] text-left text-sm">
            <thead className="border-b border-line text-xs uppercase tracking-wider text-text2">
              <tr>
                <th className="px-5 py-3 font-semibold">{t("members.member")}</th>
                <th className="px-3 py-3 font-semibold">{t("members.role")}</th>
                <th className="px-3 py-3 font-semibold">{t("members.status")}</th>
                <th className="px-3 py-3 font-semibold">{t("members.twoStep")}</th>
                <th className="px-3 py-3 font-semibold">{t("members.added")}</th>
                <th className="px-5 py-3" />
              </tr>
            </thead>
            <tbody>
              {members.data.map((m) => (
                <tr key={m.id} className="border-b border-line last:border-0">
                  <td className="px-5 py-3.5">
                    <div className="font-semibold">
                      {m.display_name || m.email}
                      {m.id === me.id && <span className="ml-2 text-xs font-medium text-text2">{t("members.you")}</span>}
                    </div>
                    {m.display_name && <div className="text-[13px] text-text2">{m.email}</div>}
                  </td>
                  <td className="px-3 py-3.5">
                    {canEdit(m) ? (
                      <Select aria-label={t("members.roleOf", { email: m.email })} value={m.role} onChange={(e) => update.mutate({ id: m.id, role: e.target.value as Role })}>
                        {roles.filter((r) => r !== "owner" || me.role === "owner").map((r) => (
                          <option key={r} value={r}>
                            {t(`roles.${r}`)}
                          </option>
                        ))}
                      </Select>
                    ) : (
                      t(`roles.${m.role}`)
                    )}
                  </td>
                  <td className="px-3 py-3.5">
                    <Chip tone={m.status === "active" ? "pass" : "neutral"}>{t(`members.statuses.${m.status}`)}</Chip>
                  </td>
                  <td className="px-3 py-3.5 text-text2">{m.totp_enabled ? t("common.on") : t("common.off")}</td>
                  <td className="whitespace-nowrap px-3 py-3.5 text-text2">{date(m.created_at)}</td>
                  <td className="px-5 py-3.5">
                    {canEdit(m) && (
                      <div className="flex justify-end gap-2">
                        <Button variant="secondary" size="sm" onClick={() => update.mutate({ id: m.id, status: m.status === "active" ? "suspended" : "active" })}>
                          {m.status === "active" ? t("members.suspend") : t("members.activate")}
                        </Button>
                        <Button variant="danger" size="sm" onClick={() => setRemoving(m)}>
                          {t("common.delete")}
                        </Button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>

      {adding && <AddMember me={me} minLength={minLength} onClose={() => setAdding(false)} onDone={() => void refresh()} />}
      {removing && (
        <Modal title={t("members.deleteTitle")} onClose={() => setRemoving(null)}>
          <p className="text-[15px] text-text2">{t("members.deleteBody", { email: removing.email })}</p>
          {remove.isError && (
            <div className="mt-4">
              <Alert>{errorText(t, remove.error)}</Alert>
            </div>
          )}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRemoving(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(removing.id)}>
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}

function AddMember({ me, minLength, onClose, onDone }: { me: User; minLength: number; onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation();
  const [form, setForm] = useState({ email: "", display_name: "", role: "member" as Role, password: "" });
  const create = useMutation({
    mutationFn: () => api<Member>("POST", "/admin/members", form),
    onSuccess: () => {
      onDone();
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate();
  };
  return (
    <Modal title={t("members.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("common.email")} hint={t("members.emailHint")} type="email" value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} required autoFocus autoComplete="off" />
        <TextField label={t("common.name")} value={form.display_name} onChange={(e) => setForm({ ...form, display_name: e.target.value })} autoComplete="off" />
        <SelectField label={t("members.role")} hint={t(`roles.hint.${form.role}`)} value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value as Role })}>
          {roles.filter((r) => r !== "owner" || me.role === "owner").map((r) => (
            <option key={r} value={r}>
              {t(`roles.${r}`)}
            </option>
          ))}
        </SelectField>
        <TextField label={t("members.initialPassword")} hint={t("members.initialPasswordHint", { count: minLength })} type="text" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} required minLength={minLength} autoComplete="off" className="font-mono" />
        {create.isError && <Alert>{errorText(t, create.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={create.isPending}>
            {t("members.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
