import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { api, errorText, type Alias, type Domain, type Mailbox, type Member, type Permission } from "../../api";
import { Alert, Button, Card, Chip, cx, Empty, inputClass, Loading, Modal, PageHeader, Select, SelectField, TextField } from "../../ui";
import { Input } from "@/components/ui/input";

const permissions: Permission[] = ["owner", "write", "read"];

export function Mailboxes() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const mailboxes = useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains") });
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });
  const [creating, setCreating] = useState(false);
  const refresh = () => client.invalidateQueries({ queryKey: ["mailboxes"] });

  const change = useMutation({
    mutationFn: ({ method, path, body }: { method: string; path: string; body?: unknown }) => api(method, path, body),
    onSettled: refresh,
  });
  const noDomains = domains.data?.length === 0;

  return (
    <>
      <PageHeader
        title={t("mailboxes.title")}
        description={t("mailboxes.description")}
        action={
          <Button disabled={!domains.data || noDomains} onClick={() => setCreating(true)}>
            {t("mailboxes.add")}
          </Button>
        }
      />
      {noDomains && (
        <div className="mb-4">
          <Alert tone="info">
            {t("mailboxes.needDomain")}{" "}
            <Link to="/admin/domains" className="font-semibold underline">
              {t("domains.add")}
            </Link>
          </Alert>
        </div>
      )}
      {change.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, change.error)}</Alert>
        </div>
      )}
      {mailboxes.isPending ? (
        <Loading />
      ) : mailboxes.isError ? (
        <Empty>{errorText(t, mailboxes.error)}</Empty>
      ) : mailboxes.data.length === 0 ? (
        <Card>
          <Empty>{t("mailboxes.empty")}</Empty>
        </Card>
      ) : (
        <div className="flex flex-col gap-4">
          {mailboxes.data.map((mb) => (
            <MailboxCard key={mb.id} mailbox={mb} users={members.data ?? []} domain={domains.data?.find((d) => d.id === mb.domain_id)?.name ?? ""} busy={change.isPending} run={change.mutate} />
          ))}
        </div>
      )}
      {creating && <CreateMailbox domains={domains.data ?? []} users={members.data ?? []} onClose={() => setCreating(false)} onDone={() => void refresh()} />}
    </>
  );
}

type Run = (op: { method: string; path: string; body?: unknown }) => void;

function MailboxCard({ mailbox: mb, users, domain, busy, run }: { mailbox: Mailbox; users: Member[]; domain: string; busy: boolean; run: Run }) {
  const { t } = useTranslation();
  const [alias, setAlias] = useState("");
  const [userID, setUserID] = useState("");
  const [permission, setPermission] = useState<Permission>("read");
  const [confirming, setConfirming] = useState(false);
  const base = `/admin/mailboxes/${mb.id}`;
  const candidates = users.filter((u) => !mb.members.some((m) => m.user_id === u.id));
  const hasCatchAll = mb.aliases.some((a) => a.is_catch_all);

  const addAlias = (e: FormEvent) => {
    e.preventDefault();
    run({ method: "POST", path: "/admin/aliases", body: { mailbox_id: mb.id, address: `${alias.trim()}@${domain}` } });
    setAlias("");
  };
  const addMember = (e: FormEvent) => {
    e.preventDefault();
    if (!userID) return;
    run({ method: "PUT", path: `${base}/members/${userID}`, body: { permission } });
    setUserID("");
  };
  const aliasLabel = (a: Alias) => (a.is_catch_all ? t("mailboxes.catchAllOf", { domain }) : a.address);

  return (
    <Card className="p-5">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="break-all font-mono text-[15px] font-semibold">{mb.address}</h2>
          {mb.display_name && <p className="text-[13px] text-text2">{mb.display_name}</p>}
        </div>
        <Chip tone={mb.type === "shared" ? "info" : "neutral"}>{t(`mailboxes.types.${mb.type}`)}</Chip>
        <Button variant="danger" size="sm" onClick={() => setConfirming(true)}>
          {t("common.delete")}
        </Button>
      </div>

      <div className="mt-5 grid gap-6 lg:grid-cols-2">
        <div>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wider text-text2">{t("mailboxes.access")}</h3>
          <ul className="flex flex-col gap-2">
            {mb.members.length === 0 && <li className="text-[13px] text-text2">{t("mailboxes.noAccess")}</li>}
            {mb.members.map((m) => (
              <li key={m.user_id} className="flex items-center gap-2 text-sm">
                <span className="min-w-0 flex-1 truncate">{m.display_name || m.email}</span>
                <Select aria-label={t("mailboxes.permissionOf", { email: m.email })} value={m.permission} onChange={(e) => run({ method: "PUT", path: `${base}/members/${m.user_id}`, body: { permission: e.target.value } })}>
                  {permissions.map((p) => (
                    <option key={p} value={p}>
                      {t(`mailboxes.permissions.${p}`)}
                    </option>
                  ))}
                </Select>
                <Button variant="ghost" size="sm" disabled={busy} onClick={() => run({ method: "DELETE", path: `${base}/members/${m.user_id}` })}>
                  {t("common.remove")}
                </Button>
              </li>
            ))}
          </ul>
          {candidates.length > 0 && (
            <form onSubmit={addMember} className="mt-3 flex flex-wrap gap-2">
              <Select aria-label={t("mailboxes.addPerson")} value={userID} onChange={(e) => setUserID(e.target.value)} className="min-w-0 flex-1">
                <option value="">{t("mailboxes.addPerson")}</option>
                {candidates.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.display_name ? `${u.display_name} (${u.email})` : u.email}
                  </option>
                ))}
              </Select>
              <Select aria-label={t("mailboxes.permission")} value={permission} onChange={(e) => setPermission(e.target.value as Permission)}>
                {permissions.map((p) => (
                  <option key={p} value={p}>
                    {t(`mailboxes.permissions.${p}`)}
                  </option>
                ))}
              </Select>
              <Button type="submit" variant="secondary" size="sm" disabled={!userID || busy}>
                {t("common.add")}
              </Button>
            </form>
          )}
        </div>

        <div>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wider text-text2">{t("mailboxes.aliases")}</h3>
          <ul className="flex flex-col gap-2">
            {mb.aliases.length === 0 && <li className="text-[13px] text-text2">{t("mailboxes.noAliases")}</li>}
            {mb.aliases.map((a) => (
              <li key={a.id} className="flex items-center gap-2 text-sm">
                <span className={a.is_catch_all ? "min-w-0 flex-1" : "min-w-0 flex-1 break-all font-mono text-[13px]"}>{aliasLabel(a)}</span>
                <Button variant="ghost" size="sm" disabled={busy} onClick={() => run({ method: "DELETE", path: `/admin/aliases/${a.id}` })}>
                  {t("common.remove")}
                </Button>
              </li>
            ))}
          </ul>
          <form onSubmit={addAlias} className="mt-3 flex flex-wrap items-center gap-2">
            <Input
              aria-label={t("mailboxes.aliasName")}
              value={alias}
              onChange={(e) => setAlias(e.target.value)}
              placeholder={t("mailboxes.aliasPlaceholder")}
              required
              spellCheck={false}
              autoCapitalize="none"
              className={cx(inputClass, "h-9 w-auto flex-1 px-2 font-mono text-[13px] md:text-[13px]")}
            />
            <span className="font-mono text-[13px] text-text2">@{domain}</span>
            <Button type="submit" variant="secondary" size="sm" disabled={busy}>
              {t("common.add")}
            </Button>
          </form>
          {!hasCatchAll && (
            <Button variant="ghost" size="sm" className="mt-2 -ml-3" disabled={busy} onClick={() => run({ method: "POST", path: "/admin/aliases", body: { mailbox_id: mb.id, address: `*@${domain}`, is_catch_all: true } })}>
              {t("mailboxes.makeCatchAll", { domain })}
            </Button>
          )}
        </div>
      </div>

      {confirming && (
        <Modal title={t("mailboxes.deleteTitle")} onClose={() => setConfirming(false)}>
          <p className="text-[15px] text-text2">{t("mailboxes.deleteBody", { address: mb.address })}</p>
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                run({ method: "DELETE", path: base });
                setConfirming(false);
              }}
            >
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </Card>
  );
}

function CreateMailbox({ domains, users, onClose, onDone }: { domains: Domain[]; users: Member[]; onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation();
  const [local, setLocal] = useState("");
  const [domain, setDomain] = useState(domains[0]?.name ?? "");
  const [type, setType] = useState<Mailbox["type"]>("personal");
  const [userID, setUserID] = useState(users[0]?.id ?? "");
  const [displayName, setDisplayName] = useState("");
  const create = useMutation({
    mutationFn: () =>
      api<Mailbox>("POST", "/admin/mailboxes", {
        address: `${local.trim()}@${domain}`,
        type,
        display_name: displayName,
        user_id: type === "personal" ? userID : undefined,
      }),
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
    <Modal title={t("mailboxes.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-3">
          <TextField label={t("mailboxes.address")} value={local} onChange={(e) => setLocal(e.target.value)} required autoFocus spellCheck={false} autoCapitalize="none" className="font-mono" />
          <SelectField label={t("mailboxes.domain")} value={domain} onChange={(e) => setDomain(e.target.value)}>
            {domains.map((d) => (
              <option key={d.id} value={d.name}>
                @{d.name}
              </option>
            ))}
          </SelectField>
        </div>
        <SelectField label={t("mailboxes.type")} hint={t(`mailboxes.typeHints.${type}`)} value={type} onChange={(e) => setType(e.target.value as Mailbox["type"])}>
          <option value="personal">{t("mailboxes.types.personal")}</option>
          <option value="shared">{t("mailboxes.types.shared")}</option>
        </SelectField>
        {type === "personal" && (
          <SelectField label={t("mailboxes.owner")} value={userID} onChange={(e) => setUserID(e.target.value)} required>
            {users.map((u) => (
              <option key={u.id} value={u.id}>
                {u.display_name ? `${u.display_name} (${u.email})` : u.email}
              </option>
            ))}
          </SelectField>
        )}
        <TextField label={t("mailboxes.displayName")} hint={t("mailboxes.displayNameHint")} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
        {create.isError && <Alert>{errorText(t, create.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={create.isPending}>
            {t("mailboxes.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
