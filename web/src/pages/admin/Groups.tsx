import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash2, UsersRound, X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { useConfirm } from "../../confirm";
import { PersonPicker } from "../../team/PersonPicker";
import { Toggle } from "../../team/Toggle";
import { Alert, Button, Card, Chip, Empty, IconButton, Loading, Modal, PageHeader, SelectField, TextField } from "../../ui";
import { groupsKey, personLabel, type Group, type GroupInput, type WhoCanPost } from "../../workspace";

/** Groups: mailing lists for their members, and names to share with. */
export function Groups() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const groups = useQuery({ queryKey: groupsKey, queryFn: () => api<Group[]>("GET", "/groups") });
  const [editing, setEditing] = useState<Group | "new" | null>(null);
  const [members, setMembers] = useState<string | null>(null);
  const refresh = () => void client.invalidateQueries({ queryKey: groupsKey });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/admin/groups/${id}`), onSuccess: refresh });
  const open = groups.data?.find((g) => g.id === members);

  return (
    <>
      <PageHeader
        title={t("groups.title")}
        description={t("groups.description")}
        action={
          <Button onClick={() => setEditing("new")}>
            <Plus className="size-4" aria-hidden="true" />
            {t("groups.add")}
          </Button>
        }
      />
      {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
      <Card className="overflow-hidden rounded-3xl">
        {groups.isPending ? (
          <Loading />
        ) : groups.isError ? (
          <Empty>{errorText(t, groups.error)}</Empty>
        ) : groups.data.length === 0 ? (
          <Empty>{t("groups.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {groups.data.map((g) => (
              <li key={g.id} className="flex flex-wrap items-center gap-3 px-5 py-3.5">
                <UsersRound className="size-5 shrink-0 text-text2" aria-hidden="true" />
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                    {g.name}
                    {g.address ? <Chip tone="info">{g.address}</Chip> : <Chip tone="neutral">{t("groups.noAddress")}</Chip>}
                  </p>
                  <p className="text-xs text-text2">
                    {t("groups.memberCount", { count: g.members.length })}
                    {g.address && ` · ${t(`groups.post.${g.who_can_post}`)}`}
                    {g.description && ` · ${g.description}`}
                  </p>
                </div>
                <Button variant="secondary" size="sm" onClick={() => setMembers(g.id)}>
                  {t("groups.members")}
                </Button>
                <IconButton aria-label={`${t("common.edit")} ${g.name}`} title={t("common.edit")} onClick={() => setEditing(g)}>
                  <Pencil className="size-4" aria-hidden="true" />
                </IconButton>
                <IconButton
                  aria-label={`${t("common.delete")} ${g.name}`}
                  title={t("common.delete")}
                  className="hover:text-danger"
                  onClick={() => void confirm(t("groups.confirmDelete", { name: g.name }), { action: t("common.delete") }).then((ok) => ok && remove.mutate(g.id))}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {editing && <GroupForm group={editing === "new" ? null : editing} onClose={() => setEditing(null)} onSaved={() => (refresh(), setEditing(null))} />}
      {open && <MembersDialog group={open} onClose={() => setMembers(null)} changed={refresh} />}
    </>
  );
}

function GroupForm({ group, onClose, onSaved }: { group: Group | null; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const [form, setForm] = useState<GroupInput>({
    name: group?.name ?? "",
    description: group?.description ?? "",
    address: group?.address ?? "",
    who_can_post: group?.who_can_post ?? "workspace",
    members_send: group?.members_send ?? false,
  });
  const set = (patch: Partial<GroupInput>) => setForm((f) => ({ ...f, ...patch }));
  const save = useMutation({
    mutationFn: () => (group ? api<Group>("PUT", `/admin/groups/${group.id}`, form) : api<Group>("POST", "/admin/groups", form)),
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  return (
    <Modal title={group ? t("groups.edit") : t("groups.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("groups.name")} value={form.name} onChange={(e) => set({ name: e.target.value })} required maxLength={100} autoFocus />
        <TextField label={t("groups.descriptionLabel")} value={form.description} onChange={(e) => set({ description: e.target.value })} maxLength={500} />
        <TextField label={t("groups.address")} hint={t("groups.addressHint")} type="email" value={form.address} onChange={(e) => set({ address: e.target.value })} />
        {form.address.trim() !== "" && (
          <>
            <SelectField label={t("groups.whoCanPost")} value={form.who_can_post} onChange={(e) => set({ who_can_post: e.target.value as WhoCanPost })}>
              {(["anyone", "workspace", "members"] as const).map((w) => (
                <option key={w} value={w}>
                  {t(`groups.post.${w}`)}
                </option>
              ))}
            </SelectField>
            <Toggle checked={form.members_send} onChange={(v) => set({ members_send: v })} label={t("groups.membersSend")} hint={t("groups.membersSendHint")} />
          </>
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

/** The group's members; managers and admins add and remove them. */
export function MembersDialog({ group, onClose, changed }: { group: Group; onClose: () => void; changed: () => void }) {
  const { t } = useTranslation();
  const [person, setPerson] = useState("");
  const [role, setRole] = useState<"member" | "manager">("member");
  const add = useMutation({
    mutationFn: () => api("PUT", `/groups/${group.id}/members/${person}`, { role }),
    onSuccess: () => (setPerson(""), changed()),
  });
  const remove = useMutation({ mutationFn: (userId: string) => api("DELETE", `/groups/${group.id}/members/${userId}`), onSuccess: changed });
  const setRoleOf = useMutation({
    mutationFn: ({ userId, role }: { userId: string; role: string }) => api("PUT", `/groups/${group.id}/members/${userId}`, { role }),
    onSuccess: changed,
  });
  const error = add.error ?? remove.error ?? setRoleOf.error;

  return (
    <Modal title={t("groups.membersOf", { name: group.name })} onClose={onClose}>
      <div className="flex flex-col gap-4">
        {group.members.length === 0 ? (
          <p className="text-sm text-text2">{t("groups.noMembers")}</p>
        ) : (
          <ul className="max-h-72 divide-y divide-line-subtle overflow-y-auto rounded-xl border border-line">
            {group.members.map((m) => (
              <li key={m.user_id} className="flex items-center gap-2 px-3 py-2">
                <span className="min-w-0 flex-1 truncate text-[13px]">{personLabel(m)}</span>
                {group.may_manage ? (
                  <>
                    <SelectField
                      label={t("groups.role")}
                      value={m.role}
                      onChange={(e) => setRoleOf.mutate({ userId: m.user_id, role: e.target.value })}
                    >
                      <option value="member">{t("groups.roles.member")}</option>
                      <option value="manager">{t("groups.roles.manager")}</option>
                    </SelectField>
                    <IconButton aria-label={`${t("common.remove")} ${m.email}`} title={t("common.remove")} onClick={() => remove.mutate(m.user_id)}>
                      <X className="size-4" aria-hidden="true" />
                    </IconButton>
                  </>
                ) : (
                  <Chip tone="neutral">{t(`groups.roles.${m.role}`)}</Chip>
                )}
              </li>
            ))}
          </ul>
        )}
        {group.may_manage && (
          <form
            className="flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              if (person) add.mutate();
            }}
          >
            <PersonPicker label={t("groups.addMember")} value={person} onChange={setPerson} exclude={group.members.map((m) => m.user_id)} />
            <SelectField label={t("groups.role")} value={role} onChange={(e) => setRole(e.target.value as "member" | "manager")}>
              <option value="member">{t("groups.roles.member")}</option>
              <option value="manager">{t("groups.roles.manager")}</option>
            </SelectField>
            <div className="flex justify-end">
              <Button type="submit" disabled={!person} busy={add.isPending}>
                {t("groups.addMember")}
              </Button>
            </div>
          </form>
        )}
        {error && <Alert>{errorText(t, error)}</Alert>}
      </div>
    </Modal>
  );
}
