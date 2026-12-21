import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { UsersRound, X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../api";
import { Alert, Button, IconButton, SelectField } from "../ui";
import { groupsKey, peopleKey, personLabel, type Grant, type Group, type Person } from "../workspace";
import { driveKey, type DriveItem } from "./api";

/** Who in the workspace an item is shared with, and sharing it with more people or groups. */
export function PeopleAccess({ item, changed }: { item: DriveItem; changed: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = [...driveKey, "access", item.id];
  const grants = useQuery({ queryKey: key, queryFn: () => api<Grant[]>("GET", `/drive/items/${item.id}/access`) });
  const people = useQuery({ queryKey: peopleKey, queryFn: () => api<Person[]>("GET", "/people") });
  const groups = useQuery({ queryKey: groupsKey, queryFn: () => api<Group[]>("GET", "/groups") });
  const [who, setWho] = useState("");
  const [role, setRole] = useState<"viewer" | "editor">("viewer");
  const reload = () => {
    void client.invalidateQueries({ queryKey: key });
    changed();
  };
  const add = useMutation({
    mutationFn: () => {
      const [kind, id] = who.split(":");
      return api("POST", `/drive/items/${item.id}/access`, kind === "g" ? { group_id: id, role } : { user_id: id, role });
    },
    onSuccess: () => (setWho(""), reload()),
  });
  const change = useMutation({
    mutationFn: (g: Grant) => api("POST", `/drive/items/${item.id}/access`, g.group ? { group_id: g.group.id, role: g.role === "viewer" ? "editor" : "viewer" } : { user_id: g.user?.id, role: g.role === "viewer" ? "editor" : "viewer" }),
    onSuccess: reload,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/drive/items/${item.id}/access/${id}`), onSuccess: reload });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (who) add.mutate();
  };
  const taken = new Set((grants.data ?? []).map((g) => (g.group ? `g:${g.group.id}` : `u:${g.user?.id}`)));
  const error = add.error ?? change.error ?? remove.error ?? grants.error;

  return (
    <div className="flex flex-col gap-3">
      <h3 className="text-sm font-semibold">{t("drive.people")}</h3>
      {item.owner && <p className="text-xs text-text2">{t("drive.ownedBy", { name: item.owner.display_name || item.owner.email })}</p>}
      {!!grants.data?.length && (
        <ul className="divide-y divide-line-subtle rounded-xl border border-line">
          {grants.data.map((g) => (
            <li key={g.id} className="flex items-center gap-2 px-3 py-2 text-[13px]">
              {g.group && <UsersRound className="size-4 shrink-0 text-text2" aria-hidden="true" />}
              <span className="min-w-0 flex-1 truncate">{g.group ? g.group.name : g.user ? personLabel(g.user) : ""}</span>
              <Button variant="ghost" size="sm" disabled={change.isPending} onClick={() => change.mutate(g)} title={t("drive.changeRole")}>
                {t(`drive.roles.${g.role}`)}
              </Button>
              <IconButton aria-label={t("drive.stopSharing")} title={t("drive.stopSharing")} onClick={() => remove.mutate(g.id)}>
                <X className="size-4" aria-hidden="true" />
              </IconButton>
            </li>
          ))}
        </ul>
      )}
      <form onSubmit={submit} className="grid gap-3 sm:grid-cols-[1fr_auto_auto] sm:items-end">
        <SelectField label={t("drive.shareWith")} value={who} onChange={(e) => setWho(e.target.value)}>
          <option value="">{t("team.choosePerson")}</option>
          {(groups.data ?? [])
            .filter((g) => !taken.has(`g:${g.id}`))
            .map((g) => (
              <option key={g.id} value={`g:${g.id}`}>
                {t("drive.groupOption", { name: g.name })}
              </option>
            ))}
          {(people.data ?? [])
            .filter((p) => !taken.has(`u:${p.id}`) && p.id !== item.owner?.id)
            .map((p) => (
              <option key={p.id} value={`u:${p.id}`}>
                {personLabel(p)}
              </option>
            ))}
        </SelectField>
        <SelectField label={t("drive.role")} value={role} onChange={(e) => setRole(e.target.value as "viewer" | "editor")}>
          <option value="viewer">{t("drive.roles.viewer")}</option>
          <option value="editor">{t("drive.roles.editor")}</option>
        </SelectField>
        <Button type="submit" disabled={!who} busy={add.isPending}>
          {t("drive.shareButton")}
        </Button>
      </form>
      {error && <Alert>{errorText(t, error)}</Alert>}
    </div>
  );
}
