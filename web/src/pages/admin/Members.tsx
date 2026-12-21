import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { LogOut, Pencil, Plus, Search, ShieldCheck, Trash2, X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { Input } from "@/components/ui/input";
import { api, errorText, type Member, type Role, type User } from "../../api";
import { useConfirm } from "../../confirm";
import { sessionKey } from "../../session";
import { Avatar } from "../../mail/MessageList";
import { Alert, Button, Card, Chip, cx, Empty, IconButton, inputClass, Loading, Modal, PageHeader, Select, SelectField, TextField, useDateFormat } from "../../ui";

const roles: Role[] = ["owner", "admin", "member"];

export function Members({ me, minLength }: { me: User; minLength: number }) {
  const { t } = useTranslation();
  const date = useDateFormat();
  const client = useQueryClient();
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });
  const [query, setQuery] = useState("");
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Member | null>(null);
  const [editing, setEditing] = useState<Member | null>(null);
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
  const confirm = useConfirm();
  const signOut = useMutation({ mutationFn: (id: string) => api("POST", `/admin/members/${id}/sign-out`) });
  // Only owners may touch owners; nobody edits their own role or status here.
  const canEdit = (m: Member) => m.id !== me.id && (me.role === "owner" || m.role !== "owner");
  const canEditDetails = (m: Member) => me.role === "owner" || m.role !== "owner";

  const q = query.trim().toLowerCase();
  const filtered = (members.data ?? []).filter((m) => !q || m.email.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q));

  return (
    <>
      <PageHeader
        title={t("members.title")}
        description={t("members.description")}
        action={
          <Button onClick={() => setAdding(true)}>
            <Plus className="size-4" aria-hidden="true" />
            {t("members.add")}
          </Button>
        }
      />
      {signOut.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, signOut.error)}</Alert>
        </div>
      )}
      {signOut.isSuccess && (
        <div className="mb-4">
          <Alert tone="success">{t("members.signedOut")}</Alert>
        </div>
      )}
      {update.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, update.error)}</Alert>
        </div>
      )}
      <Card className="rounded-3xl p-4 sm:p-5">
        {members.isPending ? (
          <Loading />
        ) : members.isError ? (
          <Empty>{errorText(t, members.error)}</Empty>
        ) : (
          <>
            <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
              <div className="relative w-full sm:w-72">
                <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-text2" aria-hidden="true" />
                <Input
                  type="search"
                  aria-label={t("members.search")}
                  placeholder={t("members.search")}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  className={cx(inputClass, "h-9 pl-9 pr-8")}
                />
                {query && (
                  <button
                    type="button"
                    aria-label={t("common.close")}
                    onClick={() => setQuery("")}
                    className="absolute right-2 top-1/2 -translate-y-1/2 rounded-full p-1 text-text2 hover:bg-surface-muted hover:text-ink"
                  >
                    <X className="size-3.5" aria-hidden="true" />
                  </button>
                )}
              </div>
              <span className="text-xs font-medium text-text2">{t("members.count", { count: filtered.length })}</span>
            </div>

            <div className="overflow-hidden rounded-2xl border border-line-subtle">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-line-subtle bg-surface-subtle/80 text-[11px] font-semibold uppercase tracking-wider text-text2">
                  <tr>
                    <th className="px-4 py-2.5">{t("members.member")}</th>
                    <th className="px-3 py-2.5">{t("members.role")}</th>
                    <th className="px-3 py-2.5">{t("members.status")}</th>
                    <th className="hidden px-3 py-2.5 sm:table-cell">{t("members.twoStep")}</th>
                    <th className="hidden px-3 py-2.5 lg:table-cell">{t("members.added")}</th>
                    <th className="px-4 py-2.5" />
                  </tr>
                </thead>
                <tbody className="divide-y divide-line-subtle">
                  {filtered.map((m) => (
                    <tr key={m.id} className="transition-colors hover:bg-surface-subtle/60">
                      <td className="px-4 py-3">
                        <div className="flex items-center gap-3">
                          <Avatar name={m.display_name || m.email} email={m.email} size={36} />
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5 font-semibold text-ink">
                              <span className="truncate">{m.display_name || m.email}</span>
                              {m.id === me.id && (
                                <span className="rounded-full bg-sail-tint px-2 py-px text-[11px] font-medium text-sail-deep">{t("members.you")}</span>
                              )}
                            </div>
                            {m.display_name && <div className="truncate text-xs text-text2">{m.email}</div>}
                          </div>
                        </div>
                      </td>
                      <td className="px-3 py-3">
                        {canEdit(m) ? (
                          <Select aria-label={t("members.roleOf", { email: m.email })} value={m.role} onChange={(e) => update.mutate({ id: m.id, role: e.target.value as Role })}>
                            {roles.filter((r) => r !== "owner" || me.role === "owner").map((r) => (
                              <option key={r} value={r}>
                                {t(`roles.${r}`)}
                              </option>
                            ))}
                          </Select>
                        ) : (
                          <span className="inline-flex rounded-full bg-surface-muted px-2.5 py-0.5 text-xs font-medium text-ink">
                            {t(`roles.${m.role}`)}
                          </span>
                        )}
                      </td>
                      <td className="px-3 py-3">
                        <Chip tone={m.status === "active" ? "pass" : "neutral"}>{t(`members.statuses.${m.status}`)}</Chip>
                      </td>
                      <td className="hidden px-3 py-3 sm:table-cell">
                        {m.totp_enabled ? (
                          <span className="inline-flex items-center gap-1 text-xs font-medium text-success">
                            <ShieldCheck className="size-3.5" aria-hidden="true" />
                            {t("common.on")}
                          </span>
                        ) : (
                          <span className="text-xs text-text2">{t("common.off")}</span>
                        )}
                      </td>
                      <td className="hidden whitespace-nowrap px-3 py-3 text-xs text-text2 lg:table-cell">{date(m.created_at)}</td>
                      <td className="px-4 py-3">
                        <div className="flex items-center justify-end gap-1.5">
                          {canEdit(m) && (
                            <Button variant="secondary" size="sm" onClick={() => update.mutate({ id: m.id, status: m.status === "active" ? "suspended" : "active" })}>
                              {m.status === "active" ? t("members.suspend") : t("members.activate")}
                            </Button>
                          )}
                          {canEdit(m) && (
                            <IconButton
                              aria-label={`${t("members.signOut")} ${m.email}`}
                              title={t("members.signOut")}
                              onClick={() => void confirm(t("members.signOutConfirm", { email: m.email }), { action: t("members.signOut") }).then((ok) => ok && signOut.mutate(m.id))}
                            >
                              <LogOut className="size-4" aria-hidden="true" />
                            </IconButton>
                          )}
                          {canEditDetails(m) && (
                            <IconButton aria-label={`${t("common.edit")} ${m.email}`} title={t("common.edit")} onClick={() => setEditing(m)}>
                              <Pencil className="size-4" aria-hidden="true" />
                            </IconButton>
                          )}
                          {canEdit(m) && (
                            <IconButton aria-label={t("common.delete")} className="hover:text-danger" onClick={() => setRemoving(m)}>
                              <Trash2 className="size-4" aria-hidden="true" />
                            </IconButton>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </Card>

      {adding && <AddMember me={me} minLength={minLength} onClose={() => setAdding(false)} onDone={() => void refresh()} />}
      {editing && <EditMember member={editing} own={editing.id === me.id} onClose={() => setEditing(null)} />}
      {removing && (
        <Modal title={t("members.deleteTitle")} onClose={() => setRemoving(null)}>
          <p className="text-sm text-text2">{t("members.deleteBody", { email: removing.email })}</p>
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

/** Corrects a member's name and the address they sign in with. */
function EditMember({ member, own, onClose }: { member: Member; own: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [form, setForm] = useState({ email: member.email, display_name: member.display_name, password: "" });
  const moved = form.email.trim().toLowerCase() !== member.email;
  const save = useMutation({
    mutationFn: () =>
      api<Member>("PATCH", `/admin/members/${member.id}`, {
        email: form.email,
        display_name: form.display_name,
        ...(own && moved && { password: form.password }),
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["members"] });
      if (own) void client.invalidateQueries({ queryKey: sessionKey });
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <Modal title={t("members.editTitle")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("common.email")} hint={t("members.editEmailHint")} type="email" value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} required autoFocus autoComplete="off" />
        <TextField label={t("common.name")} value={form.display_name} onChange={(e) => setForm({ ...form, display_name: e.target.value })} autoComplete="off" />
        {own && moved && (
          <TextField label={t("members.yourPassword")} type="password" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} required autoComplete="current-password" />
        )}
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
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
