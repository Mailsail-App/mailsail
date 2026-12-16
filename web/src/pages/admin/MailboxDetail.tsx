import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AtSign, Calendar, Check, Copy, Globe, Trash2, Users } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";

import { api, errorText, type Alias, type Domain, type Mailbox, type Member, type Permission } from "../../api";
import { refreshAccounts } from "../../mail/hooks";
import { Avatar } from "../../mail/MessageList";
import { Alert, Button, Card, cx, Empty, IconButton, Loading, Modal, Select, TextField, useDateFormat } from "../../ui";
import { primaryDomainId } from "./Domains";
import { MailboxTypeBadge, primaryMailboxIds } from "./Mailboxes";

const permissions: Permission[] = ["owner", "write", "read"];

export function MailboxDetail() {
  const { t } = useTranslation();
  const date = useDateFormat();
  const { id } = useParams();
  const navigate = useNavigate();
  const client = useQueryClient();

  const mailboxes = useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains") });
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });

  const mb = mailboxes.data?.find((x) => x.id === id);
  const [nameInput, setNameInput] = useState<string | null>(null);
  const [savedName, setSavedName] = useState(false);
  const [alias, setAlias] = useState("");
  const [aliasDomain, setAliasDomain] = useState("");
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [userID, setUserID] = useState("");
  const [permission, setPermission] = useState<Permission>("read");
  const [deleting, setDeleting] = useState(false);

  // The user's own access may be what changed: the account menu follows.
  const refresh = () => {
    void refreshAccounts(client);
    return client.invalidateQueries({ queryKey: ["mailboxes"] });
  };

  const saveProfile = useMutation({
    mutationFn: (display_name: string) => api<Mailbox>("PATCH", `/admin/mailboxes/${id}`, { display_name }),
    onSuccess: () => {
      setNameInput(null);
      setSavedName(true);
      setTimeout(() => setSavedName(false), 1800);
      void refresh();
    },
  });

  const change = useMutation({
    mutationFn: ({ method, path, body }: { method: string; path: string; body?: unknown }) => api(method, path, body),
    onSettled: refresh,
  });

  const removeMailbox = useMutation({
    mutationFn: () => api("DELETE", `/admin/mailboxes/${id}`),
    onSuccess: () => {
      void refresh();
      void navigate("/admin/mailboxes");
    },
  });

  if (mailboxes.isPending) return <Loading />;
  if (mailboxes.isError) return <Empty>{errorText(t, mailboxes.error)}</Empty>;
  if (!mb) {
    return (
      <>
        <Link to="/admin/mailboxes" className="text-[13px] font-semibold text-sail-deep hover:underline">
          ← {t("mailboxes.title")}
        </Link>
        <div className="mt-4">
          <Card className="rounded-3xl">
            <Empty>{t("mailboxes.notFound")}</Empty>
          </Card>
        </div>
      </>
    );
  }

  const domain = domains.data?.find((d) => d.id === mb.domain_id);
  const domainName = domain?.name ?? mb.address.split("@")[1] ?? "";
  const isPrimaryMailbox = primaryMailboxIds(mailboxes.data).has(mb.id);
  const isPrimaryDomain = domain ? domain.id === primaryDomainId(domains.data) : false;
  const users = members.data ?? [];
  const candidates = users.filter((u) => !mb.members.some((m) => m.user_id === u.id));
  const hasCatchAll = mb.aliases.some((a) => a.is_catch_all);
  // Aliases may be on any of the workspace's verified domains, besides the
  // mailbox's own.
  const aliasDomains = [domainName, ...(domains.data ?? []).filter((d) => d.verified_at && d.name !== domainName).map((d) => d.name)];
  const chosenDomain = aliasDomains.includes(aliasDomain) ? aliasDomain : domainName;
  const displayName = nameInput ?? mb.display_name;
  const nameDirty = displayName.trim() !== mb.display_name.trim();
  const base = `/admin/mailboxes/${mb.id}`;

  const copyAddress = (key: string, value: string) => {
    void navigator.clipboard.writeText(value).then(() => {
      setCopiedId(key);
      setTimeout(() => setCopiedId((cur) => (cur === key ? null : cur)), 1500);
    });
  };

  const onSaveName = (e: FormEvent) => {
    e.preventDefault();
    if (!nameDirty) return;
    saveProfile.mutate(displayName.trim());
  };

  const onAddAlias = (e: FormEvent) => {
    e.preventDefault();
    if (!alias.trim()) return;
    change.mutate({ method: "POST", path: "/admin/aliases", body: { mailbox_id: mb.id, address: `${alias.trim()}@${chosenDomain}` } });
    setAlias("");
  };

  const onAddMember = (e: FormEvent) => {
    e.preventDefault();
    if (!userID) return;
    change.mutate({ method: "PUT", path: `${base}/members/${userID}`, body: { permission } });
    setUserID("");
  };

  const aliasLabel = (a: Alias) => (a.is_catch_all ? t("mailboxes.catchAllOf", { domain: a.address.split("@")[1] ?? domainName }) : a.address);

  return (
    <>
      <Link to="/admin/mailboxes" className="text-[13px] font-semibold text-sail-deep hover:underline">
        ← {t("mailboxes.title")}
      </Link>

      <header className="mb-6 mt-3 flex flex-wrap items-center gap-4">
        <Avatar name={mb.display_name || mb.address} email={mb.address} size={52} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="min-w-0 truncate text-2xl font-bold leading-tight tracking-tight text-ink sm:text-[28px]">
              {mb.display_name || mb.address}
            </h1>
            <MailboxTypeBadge type={mb.type} />
            {isPrimaryMailbox && (
              <span className="rounded-full bg-sail-tint px-2.5 py-0.5 text-xs font-medium text-sail-deep">
                {t("mailboxes.primary")}
              </span>
            )}
            {hasCatchAll && (
              <span className="rounded-full bg-surface-muted px-2.5 py-0.5 text-xs font-medium text-text2">
                {t("mailboxes.catchAll")}
              </span>
            )}
          </div>
          <div className="mt-1 flex items-center gap-1.5">
            <span className="truncate font-mono text-sm text-text2">{mb.address}</span>
            <IconButton aria-label={t("common.copy")} className="size-7" onClick={() => copyAddress("self", mb.address)}>
              {copiedId === "self" ? <Check className="size-3.5 text-success" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
            </IconButton>
          </div>
        </div>
      </header>

      <div className="mb-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Card className="p-4">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-text2">
            <Globe className="size-3.5" aria-hidden="true" />
            {t("mailboxes.domain")}
          </div>
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            {domain && !domain.hosted ? (
              <Link to={`/admin/domains/${domain.id}`} className="truncate font-mono text-sm font-semibold text-sail-deep hover:underline">
                {domainName}
              </Link>
            ) : (
              <span className="truncate font-mono text-sm font-semibold text-ink">{domainName}</span>
            )}
            {isPrimaryDomain && (
              <span className="rounded-full bg-sail-tint px-2 py-px text-[10px] font-medium text-sail-deep">
                {t("domains.primary")}
              </span>
            )}
          </div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-text2">
            <Users className="size-3.5" aria-hidden="true" />
            {t("mailboxes.access")}
          </div>
          <p className="mt-1.5 text-base font-bold text-ink">{t("mailboxes.memberCount", { count: mb.members.length })}</p>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-text2">
            <AtSign className="size-3.5" aria-hidden="true" />
            {t("mailboxes.aliases")}
          </div>
          <p className="mt-1.5 text-base font-bold text-ink">{t("mailboxes.aliasCount", { count: mb.aliases.length })}</p>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-text2">
            <Calendar className="size-3.5" aria-hidden="true" />
            {t("mailboxes.created")}
          </div>
          <p className="mt-1.5 text-sm font-semibold leading-snug text-ink">{date(mb.created_at)}</p>
        </Card>
      </div>

      {change.isError && (
        <div className="mb-4">
          <Alert>{errorText(t, change.error)}</Alert>
        </div>
      )}

      <div className="flex flex-col gap-5">
        {/* Profile / Display name */}
        <Card className="rounded-3xl p-5 sm:p-6">
          <h2 className="text-base font-semibold text-ink">{t("mailboxes.profile")}</h2>
          <p className="mt-0.5 text-xs text-text2">{t("mailboxes.profileHint")}</p>
          <form onSubmit={onSaveName} className="mt-4 flex flex-col gap-3 sm:flex-row sm:items-end">
            <div className="min-w-0 flex-1">
              <TextField
                label={t("mailboxes.displayName")}
                value={displayName}
                onChange={(e) => setNameInput(e.target.value)}
                placeholder={mb.address.split("@")[0]}
              />
            </div>
            <div className="flex items-center gap-2.5">
              {savedName && (
                <span className="inline-flex items-center gap-1 text-xs font-medium text-success">
                  <Check className="size-3.5" aria-hidden="true" />
                  {t("mailboxes.saved")}
                </span>
              )}
              <Button type="submit" disabled={!nameDirty} busy={saveProfile.isPending} className="h-10">
                {t("common.save")}
              </Button>
            </div>
          </form>
          {saveProfile.isError && (
            <div className="mt-3">
              <Alert>{errorText(t, saveProfile.error)}</Alert>
            </div>
          )}
        </Card>

        {/* Aliases */}
        <Card className="rounded-3xl p-5 sm:p-6">
          <h2 className="text-base font-semibold text-ink">{t("mailboxes.aliases")}</h2>
          <p className="mt-0.5 text-xs text-text2">{t("mailboxes.aliasesHint")}</p>

          <div className="mt-4 flex flex-col gap-2">
            {mb.aliases.length === 0 && (
              <p className="rounded-2xl bg-surface-subtle px-4 py-3 text-xs text-text2">{t("mailboxes.noAliases")}</p>
            )}
            {mb.aliases.map((a) => (
              <div key={a.id} className="flex items-center gap-3 rounded-2xl bg-surface-subtle/80 px-4 py-2.5 ring-1 ring-line/60">
                <AtSign className="size-4 shrink-0 text-text2" aria-hidden="true" />
                <span className={cx("min-w-0 flex-1 break-all text-sm text-ink", !a.is_catch_all && "font-mono text-[13px]")}>
                  {aliasLabel(a)}
                </span>
                <div className="flex shrink-0 items-center gap-1">
                  {!a.is_catch_all && (
                    <IconButton aria-label={t("common.copy")} onClick={() => copyAddress(a.id, a.address)}>
                      {copiedId === a.id ? <Check className="size-4 text-success" aria-hidden="true" /> : <Copy className="size-4" aria-hidden="true" />}
                    </IconButton>
                  )}
                  <IconButton
                    aria-label={t("common.remove")}
                    className="hover:text-danger"
                    disabled={change.isPending}
                    onClick={() => change.mutate({ method: "DELETE", path: `/admin/aliases/${a.id}` })}
                  >
                    <Trash2 className="size-4" aria-hidden="true" />
                  </IconButton>
                </div>
              </div>
            ))}
          </div>

          <form onSubmit={onAddAlias} className="mt-4 flex flex-wrap items-center gap-2">
            <div className="flex h-10 min-w-0 flex-1 items-center overflow-hidden rounded-lg border border-line bg-surface focus-within:border-sail focus-within:ring-2 focus-within:ring-sail/20">
              <input
                aria-label={t("mailboxes.aliasName")}
                value={alias}
                onChange={(e) => setAlias(e.target.value)}
                placeholder={t("mailboxes.aliasPlaceholder")}
                required
                spellCheck={false}
                autoCapitalize="none"
                className="h-full min-w-0 flex-1 bg-transparent px-3 font-mono text-sm text-ink outline-none placeholder:text-text2/70"
              />
              {aliasDomains.length > 1 ? (
                <Select
                  aria-label={t("mailboxes.aliasDomain")}
                  value={chosenDomain}
                  onChange={(e) => setAliasDomain(e.target.value)}
                  className="h-full shrink-0 rounded-none border-0 border-l border-line-subtle bg-surface-subtle/70 font-mono text-xs text-text2"
                >
                  {aliasDomains.map((name) => (
                    <option key={name} value={name}>
                      @{name}
                    </option>
                  ))}
                </Select>
              ) : (
                <span className="flex h-full shrink-0 items-center border-l border-line-subtle bg-surface-subtle/70 px-3 font-mono text-xs text-text2">
                  @{domainName}
                </span>
              )}
            </div>
            <Button type="submit" variant="secondary" disabled={!alias.trim() || change.isPending} className="h-10">
              {t("common.add")}
            </Button>
          </form>

          {!hasCatchAll && (
            <Button
              variant="ghost"
              size="sm"
              className="-ml-2 mt-2"
              disabled={change.isPending}
              onClick={() => change.mutate({ method: "POST", path: "/admin/aliases", body: { mailbox_id: mb.id, address: `*@${domainName}`, is_catch_all: true } })}
            >
              {t("mailboxes.makeCatchAll", { domain: domainName })}
            </Button>
          )}
        </Card>

        {/* Access / Members */}
        <Card className="rounded-3xl p-5 sm:p-6">
          <h2 className="text-base font-semibold text-ink">{t("mailboxes.access")}</h2>
          <p className="mt-0.5 text-xs text-text2">{t("mailboxes.accessHint")}</p>

          <div className="mt-4 flex flex-col gap-2">
            {mb.members.length === 0 && (
              <p className="rounded-2xl bg-surface-subtle px-4 py-3 text-xs text-text2">{t("mailboxes.noAccess")}</p>
            )}
            {mb.members.map((m) => (
              <div key={m.user_id} className="flex flex-wrap items-center gap-3 rounded-2xl bg-surface-subtle/80 px-4 py-2.5 ring-1 ring-line/60">
                <Avatar name={m.display_name || m.email} email={m.email} size={34} />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm font-semibold text-ink">{m.display_name || m.email}</div>
                  {m.display_name && <div className="truncate text-xs text-text2">{m.email}</div>}
                </div>
                <Select
                  aria-label={t("mailboxes.permissionOf", { email: m.email })}
                  value={m.permission}
                  onChange={(e) => change.mutate({ method: "PUT", path: `${base}/members/${m.user_id}`, body: { permission: e.target.value } })}
                  className="h-9"
                >
                  {permissions.map((p) => (
                    <option key={p} value={p}>
                      {t(`mailboxes.permissions.${p}`)}
                    </option>
                  ))}
                </Select>
                <IconButton
                  aria-label={t("common.remove")}
                  className="hover:text-danger"
                  disabled={change.isPending}
                  onClick={() => change.mutate({ method: "DELETE", path: `${base}/members/${m.user_id}` })}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </div>
            ))}
          </div>

          {candidates.length > 0 && (
            <form onSubmit={onAddMember} className="mt-4 flex flex-wrap items-center gap-2">
              <Select
                aria-label={t("mailboxes.addPerson")}
                value={userID}
                onChange={(e) => setUserID(e.target.value)}
                className="h-10 min-w-0 flex-1 text-sm"
              >
                <option value="">{t("mailboxes.addPerson")}</option>
                {candidates.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.display_name ? `${u.display_name} (${u.email})` : u.email}
                  </option>
                ))}
              </Select>
              <Select
                aria-label={t("mailboxes.permission")}
                value={permission}
                onChange={(e) => setPermission(e.target.value as Permission)}
                className="h-10 text-sm"
              >
                {permissions.map((p) => (
                  <option key={p} value={p}>
                    {t(`mailboxes.permissions.${p}`)}
                  </option>
                ))}
              </Select>
              <Button type="submit" variant="secondary" disabled={!userID || change.isPending} className="h-10">
                {t("common.add")}
              </Button>
            </form>
          )}
        </Card>

        {/* Danger Zone */}
        <Card className="rounded-3xl ring-red-200 dark:ring-red-500/30">
          <div className="flex flex-wrap items-center gap-4 px-6 py-5">
            <div className="min-w-0 flex-1">
              <h2 className="text-base font-semibold text-danger">{t("mailboxes.dangerZone")}</h2>
              <p className="mt-0.5 text-xs text-text2">{t("mailboxes.dangerHint")}</p>
            </div>
            <Button variant="danger" onClick={() => setDeleting(true)}>
              {t("common.delete")}
            </Button>
          </div>
        </Card>
      </div>

      {deleting && (
        <Modal title={t("mailboxes.deleteTitle")} onClose={() => setDeleting(false)}>
          <p className="text-sm text-text2">{t("mailboxes.deleteBody", { address: mb.address })}</p>
          {removeMailbox.isError && (
            <div className="mt-4">
              <Alert>{errorText(t, removeMailbox.error)}</Alert>
            </div>
          )}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleting(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" busy={removeMailbox.isPending} onClick={() => removeMailbox.mutate()}>
              {t("common.delete")}
            </Button>
          </div>
        </Modal>
      )}
    </>
  );
}
