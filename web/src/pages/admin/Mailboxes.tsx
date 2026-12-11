import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronUp, Plus, Search, Trash2, UserRound, UsersRound, X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { Input } from "@/components/ui/input";
import { api, errorText, type Alias, type Domain, type Mailbox, type Member, type Permission } from "../../api";
import { Avatar } from "../../mail/MessageList";
import { Alert, Button, Card, cx, Empty, IconButton, inputClass, Loading, Modal, PageHeader, Select, SelectField, TextField } from "../../ui";

const permissions: Permission[] = ["owner", "write", "read"];

export function Mailboxes() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const mailboxes = useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains") });
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });
  const [creating, setCreating] = useState(false);
  const [query, setQuery] = useState("");
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const refresh = () => client.invalidateQueries({ queryKey: ["mailboxes"] });

  const change = useMutation({
    mutationFn: ({ method, path, body }: { method: string; path: string; body?: unknown }) => api(method, path, body),
    onSettled: refresh,
  });
  const noDomains = domains.data?.length === 0;
  const q = query.trim().toLowerCase();
  const filtered = (mailboxes.data ?? []).filter(
    (mb) =>
      !q ||
      mb.address.toLowerCase().includes(q) ||
      mb.display_name.toLowerCase().includes(q) ||
      mb.aliases.some((a) => a.address.toLowerCase().includes(q)),
  );

  return (
    <>
      <PageHeader
        title={t("mailboxes.title")}
        description={t("mailboxes.description")}
        action={
          <Button disabled={!domains.data || noDomains} onClick={() => setCreating(true)}>
            <Plus className="size-4" aria-hidden="true" />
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
      <Card className="rounded-3xl p-4 sm:p-5">
        {mailboxes.isPending ? (
          <Loading />
        ) : mailboxes.isError ? (
          <Empty>{errorText(t, mailboxes.error)}</Empty>
        ) : mailboxes.data.length === 0 ? (
          <Empty>{t("mailboxes.empty")}</Empty>
        ) : (
          <>
            <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
              <div className="relative w-full sm:w-72">
                <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-text2" aria-hidden="true" />
                <Input
                  type="search"
                  aria-label={t("mailboxes.search")}
                  placeholder={t("mailboxes.search")}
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
              <span className="text-xs font-medium text-text2">{t("mailboxes.count", { count: filtered.length })}</span>
            </div>

            <div className="overflow-hidden rounded-2xl border border-line-subtle">
              <div className="hidden grid-cols-[minmax(0,2fr)_120px_130px_110px_84px] items-center gap-3 border-b border-line-subtle bg-surface-subtle/80 px-4 py-2.5 text-[11px] font-semibold uppercase tracking-wider text-text2 md:grid">
                <span>{t("mailboxes.address")}</span>
                <span>{t("mailboxes.type")}</span>
                <span>{t("mailboxes.access")}</span>
                <span>{t("mailboxes.aliases")}</span>
                <span />
              </div>
              <ul className="divide-y divide-line-subtle">
                {filtered.map((mb) => (
                  <MailboxRow
                    key={mb.id}
                    mailbox={mb}
                    users={members.data ?? []}
                    domain={domains.data?.find((d) => d.id === mb.domain_id)?.name ?? ""}
                    expanded={expandedId === mb.id}
                    onToggle={() => setExpandedId((cur) => (cur === mb.id ? null : mb.id))}
                    busy={change.isPending}
                    run={change.mutate}
                  />
                ))}
              </ul>
            </div>
          </>
        )}
      </Card>
      {creating && <CreateMailbox domains={domains.data ?? []} users={members.data ?? []} onClose={() => setCreating(false)} onDone={() => void refresh()} />}
    </>
  );
}

type Run = (op: { method: string; path: string; body?: unknown }) => void;

function MailboxRow({
  mailbox: mb,
  users,
  domain,
  expanded,
  onToggle,
  busy,
  run,
}: {
  mailbox: Mailbox;
  users: Member[];
  domain: string;
  expanded: boolean;
  onToggle: () => void;
  busy: boolean;
  run: Run;
}) {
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
    <li className="transition-colors">
      <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-3.5 hover:bg-surface-subtle/60 md:grid-cols-[minmax(0,2fr)_120px_130px_110px_84px]">
        <button type="button" onClick={onToggle} className="flex min-w-0 items-center gap-3 text-left">
          <Avatar name={mb.display_name || mb.address} email={mb.address} size={36} />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-sm font-semibold text-ink">{mb.display_name || mb.address}</span>
            <span className="block truncate font-mono text-xs text-text2">{mb.address}</span>
          </span>
        </button>

        <div className="hidden md:block">
          {mb.type === "shared" ? (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-violet-100/80 px-2.5 py-0.5 text-xs font-medium text-violet-800 dark:bg-violet-950/60 dark:text-violet-200">
              <UsersRound className="size-3.5" aria-hidden="true" />
              {t("mailboxes.types.shared")}
            </span>
          ) : (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-blue-100/80 px-2.5 py-0.5 text-xs font-medium text-blue-800 dark:bg-blue-950/60 dark:text-blue-200">
              <UserRound className="size-3.5" aria-hidden="true" />
              {t("mailboxes.types.personal")}
            </span>
          )}
        </div>

        <span className="hidden text-xs text-text2 md:block">{t("mailboxes.memberCount", { count: mb.members.length })}</span>
        <span className="hidden text-xs text-text2 md:block">{t("mailboxes.aliasCount", { count: mb.aliases.length })}</span>

        <div className="flex items-center justify-end gap-1">
          <IconButton aria-label={t("mailboxes.manage")} aria-expanded={expanded} onClick={onToggle}>
            {expanded ? <ChevronUp className="size-4" aria-hidden="true" /> : <ChevronDown className="size-4" aria-hidden="true" />}
          </IconButton>
          <IconButton aria-label={t("common.delete")} className="hover:text-danger" onClick={() => setConfirming(true)}>
            <Trash2 className="size-4" aria-hidden="true" />
          </IconButton>
        </div>
      </div>

      {expanded && (
        <div className="grid gap-6 border-t border-line-subtle bg-surface-subtle/50 px-5 py-4 lg:grid-cols-2">
          <div>
            <h3 className="mb-2.5 text-xs font-semibold uppercase tracking-wider text-text2">{t("mailboxes.access")}</h3>
            <ul className="flex flex-col gap-2">
              {mb.members.length === 0 && <li className="text-xs text-text2">{t("mailboxes.noAccess")}</li>}
              {mb.members.map((m) => (
                <li key={m.user_id} className="flex items-center gap-2 rounded-xl bg-surface px-3 py-2 text-sm ring-1 ring-line/70">
                  <span className="min-w-0 flex-1 truncate font-medium text-ink">{m.display_name || m.email}</span>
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
                <Select aria-label={t("mailboxes.addPerson")} value={userID} onChange={(e) => setUserID(e.target.value)} className="h-9 min-w-0 flex-1">
                  <option value="">{t("mailboxes.addPerson")}</option>
                  {candidates.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.display_name ? `${u.display_name} (${u.email})` : u.email}
                    </option>
                  ))}
                </Select>
                <Select aria-label={t("mailboxes.permission")} value={permission} onChange={(e) => setPermission(e.target.value as Permission)} className="h-9">
                  {permissions.map((p) => (
                    <option key={p} value={p}>
                      {t(`mailboxes.permissions.${p}`)}
                    </option>
                  ))}
                </Select>
                <Button type="submit" variant="secondary" size="sm" disabled={!userID || busy} className="h-9">
                  {t("common.add")}
                </Button>
              </form>
            )}
          </div>

          <div>
            <h3 className="mb-2.5 text-xs font-semibold uppercase tracking-wider text-text2">{t("mailboxes.aliases")}</h3>
            <ul className="flex flex-col gap-2">
              {mb.aliases.length === 0 && <li className="text-xs text-text2">{t("mailboxes.noAliases")}</li>}
              {mb.aliases.map((a) => (
                <li key={a.id} className="flex items-center gap-2 rounded-xl bg-surface px-3 py-2 text-sm ring-1 ring-line/70">
                  <span className={a.is_catch_all ? "min-w-0 flex-1 text-xs" : "min-w-0 flex-1 break-all font-mono text-xs"}>{aliasLabel(a)}</span>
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
                className={cx(inputClass, "h-9 w-auto flex-1 px-2.5 font-mono text-xs md:text-xs")}
              />
              <span className="font-mono text-xs text-text2">@{domain}</span>
              <Button type="submit" variant="secondary" size="sm" disabled={busy} className="h-9">
                {t("common.add")}
              </Button>
            </form>
            {!hasCatchAll && (
              <Button variant="ghost" size="sm" className="-ml-2 mt-2" disabled={busy} onClick={() => run({ method: "POST", path: "/admin/aliases", body: { mailbox_id: mb.id, address: `*@${domain}`, is_catch_all: true } })}>
                {t("mailboxes.makeCatchAll", { domain })}
              </Button>
            )}
          </div>
        </div>
      )}

      {confirming && (
        <Modal title={t("mailboxes.deleteTitle")} onClose={() => setConfirming(false)}>
          <p className="text-sm text-text2">{t("mailboxes.deleteBody", { address: mb.address })}</p>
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
    </li>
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
