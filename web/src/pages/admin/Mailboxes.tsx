import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Plus, Search, UserRound, UsersRound, X } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

import { Input } from "@/components/ui/input";
import { api, errorText, type Domain, type Mailbox, type Member } from "../../api";
import { refreshAccounts } from "../../mail/hooks";
import { Avatar } from "../../mail/MessageList";
import { Alert, Button, Card, cx, Empty, inputClass, Loading, Modal, PageHeader, Select, SelectField, TextField } from "../../ui";
import { primaryDomainId } from "./Domains";

/**
 * Mirrors backend jmap.primary(): for each user who owns personal mailboxes,
 * their primary mailbox is the one matching their sign-in email, else the
 * alphabetically first personal mailbox they own.
 */
export function primaryMailboxIds(mailboxes: Mailbox[] | undefined): Set<string> {
  const byOwner = new Map<string, { email: string; boxes: Mailbox[] }>();
  for (const mb of mailboxes ?? []) {
    if (mb.type !== "personal") continue;
    for (const m of mb.members) {
      if (m.permission !== "owner") continue;
      const entry = byOwner.get(m.user_id) ?? { email: m.email.toLowerCase(), boxes: [] };
      entry.boxes.push(mb);
      byOwner.set(m.user_id, entry);
    }
  }
  const primary = new Set<string>();
  for (const { email, boxes } of byOwner.values()) {
    boxes.sort((a, b) => a.address.localeCompare(b.address));
    const pick = boxes.find((b) => b.address.toLowerCase() === email) ?? boxes[0];
    if (pick) primary.add(pick.id);
  }
  return primary;
}

export function MailboxTypeBadge({ type }: { type: Mailbox["type"] }) {
  const { t } = useTranslation();
  if (type === "shared") {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full bg-violet-100/80 px-2.5 py-0.5 text-xs font-medium text-violet-800 dark:bg-violet-500/15 dark:text-violet-300">
        <UsersRound className="size-3.5" aria-hidden="true" />
        {t("mailboxes.types.shared")}
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 rounded-full bg-blue-100/80 px-2.5 py-0.5 text-xs font-medium text-blue-800 dark:bg-blue-500/15 dark:text-blue-300">
      <UserRound className="size-3.5" aria-hidden="true" />
      {t("mailboxes.types.personal")}
    </span>
  );
}

type TypeFilter = "all" | "personal" | "shared";

export function Mailboxes() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const navigate = useNavigate();
  const mailboxes = useQuery({ queryKey: ["mailboxes"], queryFn: () => api<Mailbox[]>("GET", "/admin/mailboxes") });
  const domains = useQuery({ queryKey: ["domains"], queryFn: () => api<Domain[]>("GET", "/admin/domains") });
  const members = useQuery({ queryKey: ["members"], queryFn: () => api<Member[]>("GET", "/admin/members") });
  const [creating, setCreating] = useState(false);
  const [query, setQuery] = useState("");
  const [typeFilter, setTypeFilter] = useState<TypeFilter>("all");
  const refresh = () => {
    void refreshAccounts(client);
    return client.invalidateQueries({ queryKey: ["mailboxes"] });
  };

  const noDomains = domains.data?.length === 0;
  const primaryBoxes = primaryMailboxIds(mailboxes.data);
  const primaryDomId = primaryDomainId(domains.data);
  const q = query.trim().toLowerCase();
  const filtered = (mailboxes.data ?? []).filter((mb) => {
    if (typeFilter !== "all" && mb.type !== typeFilter) return false;
    if (!q) return true;
    return (
      mb.address.toLowerCase().includes(q) ||
      mb.display_name.toLowerCase().includes(q) ||
      mb.aliases.some((a) => a.address.toLowerCase().includes(q)) ||
      mb.members.some((m) => m.email.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
    );
  });

  const filters: { value: TypeFilter; label: string }[] = [
    { value: "all", label: t("mailboxes.allTypes") },
    { value: "personal", label: t("mailboxes.types.personal") },
    { value: "shared", label: t("mailboxes.types.shared") },
  ];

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
      <Card className="rounded-3xl p-4 sm:p-5">
        {mailboxes.isPending ? (
          <Loading />
        ) : mailboxes.isError ? (
          <Empty>{errorText(t, mailboxes.error)}</Empty>
        ) : mailboxes.data.length === 0 ? (
          <Empty>{t("mailboxes.empty")}</Empty>
        ) : (
          <>
            <div className="mb-4 flex flex-wrap items-center gap-3">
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
              <div role="group" aria-label={t("mailboxes.type")} className="inline-flex rounded-full bg-surface-muted p-0.5">
                {filters.map((f) => (
                  <button
                    key={f.value}
                    type="button"
                    aria-pressed={typeFilter === f.value}
                    onClick={() => setTypeFilter(f.value)}
                    className={cx(
                      "rounded-full px-3 py-1 text-xs font-medium transition-all",
                      typeFilter === f.value ? "bg-surface text-ink shadow-2xs" : "text-text2 hover:text-ink",
                    )}
                  >
                    {f.label}
                  </button>
                ))}
              </div>
              <span className="ml-auto text-xs font-medium text-text2">{t("mailboxes.count", { count: filtered.length })}</span>
            </div>

            {filtered.length === 0 ? (
              <Empty>{t("mailboxes.noMatches")}</Empty>
            ) : (
              <div className="overflow-hidden rounded-2xl border border-line-subtle">
                <div className="hidden grid-cols-[minmax(0,2.2fr)_116px_116px_116px_24px] items-center gap-3 border-b border-line-subtle bg-surface-subtle/80 px-4 py-2.5 text-[11px] font-semibold uppercase tracking-wider text-text2 md:grid">
                  <span>{t("mailboxes.address")}</span>
                  <span>{t("mailboxes.type")}</span>
                  <span>{t("mailboxes.access")}</span>
                  <span>{t("mailboxes.aliases")}</span>
                  <span />
                </div>
                <ul className="divide-y divide-line-subtle">
                  {filtered.map((mb) => {
                    const isPrimary = primaryBoxes.has(mb.id);
                    const hasCatchAll = mb.aliases.some((a) => a.is_catch_all);
                    return (
                      <li key={mb.id}>
                        <Link
                          to={mb.id}
                          className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-3.5 transition-colors hover:bg-surface-subtle/70 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sail md:grid-cols-[minmax(0,2.2fr)_116px_116px_116px_24px]"
                        >
                          <div className="flex min-w-0 items-center gap-3">
                            <Avatar name={mb.display_name || mb.address} email={mb.address} size={38} />
                            <div className="min-w-0 flex-1">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="truncate text-sm font-semibold text-ink">{mb.display_name || mb.address}</span>
                                {isPrimary && (
                                  <span className="shrink-0 rounded-full bg-sail-tint px-2 py-px text-[11px] font-medium text-sail-deep">
                                    {t("mailboxes.primary")}
                                  </span>
                                )}
                                {hasCatchAll && (
                                  <span className="shrink-0 rounded-full bg-surface-muted px-2 py-px text-[11px] font-medium text-text2">
                                    {t("mailboxes.catchAll")}
                                  </span>
                                )}
                              </div>
                              <div className="mt-0.5 truncate font-mono text-xs text-text2">{mb.address}</div>
                            </div>
                          </div>

                          <div className="hidden md:block">
                            <MailboxTypeBadge type={mb.type} />
                          </div>

                          <span className="hidden text-xs text-text2 md:block">{t("mailboxes.memberCount", { count: mb.members.length })}</span>
                          <span className="hidden text-xs text-text2 md:block">{t("mailboxes.aliasCount", { count: mb.aliases.length })}</span>

                          <ChevronRight className="size-4 shrink-0 text-text2/60" aria-hidden="true" />
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              </div>
            )}
          </>
        )}
      </Card>
      {creating && (
        <CreateMailbox
          domains={domains.data ?? []}
          primaryDomain={domains.data?.find((d) => d.id === primaryDomId)?.name ?? domains.data?.[0]?.name ?? ""}
          users={members.data ?? []}
          onClose={() => setCreating(false)}
          onCreated={(created) => {
            void refresh();
            if (created.type === "shared") void navigate(`/admin/mailboxes/${created.id}`);
          }}
        />
      )}
    </>
  );
}

function CreateMailbox({
  domains,
  primaryDomain,
  users,
  onClose,
  onCreated,
}: {
  domains: Domain[];
  primaryDomain: string;
  users: Member[];
  onClose: () => void;
  onCreated: (mb: Mailbox) => void;
}) {
  const { t } = useTranslation();
  const [local, setLocal] = useState("");
  const [domain, setDomain] = useState(primaryDomain);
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
    onSuccess: (created) => {
      onCreated(created);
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
        <div className="flex flex-col gap-1.5">
          <span className="text-[13px] font-medium text-ink">{t("mailboxes.address")}</span>
          <div className="flex h-10 items-center overflow-hidden rounded-lg border border-line bg-surface focus-within:border-sail focus-within:ring-2 focus-within:ring-sail/20">
            <input
              aria-label={t("mailboxes.address")}
              value={local}
              onChange={(e) => setLocal(e.target.value)}
              required
              autoFocus
              spellCheck={false}
              autoCapitalize="none"
              className="h-full min-w-0 flex-1 bg-transparent px-3 font-mono text-sm text-ink outline-none placeholder:text-text2/70"
            />
            <span className="shrink-0 font-mono text-sm text-text2">@</span>
            <Select
              aria-label={t("mailboxes.domain")}
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
              className="h-full max-w-[55%] rounded-none border-0 bg-transparent px-2.5 font-mono text-sm shadow-none hover:border-transparent focus-visible:ring-0"
            >
              {domains.map((d) => (
                <option key={d.id} value={d.name}>
                  {d.name}
                </option>
              ))}
            </Select>
          </div>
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
