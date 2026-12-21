import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { rolesOf, useAccounts, useMailboxes, usePreferences, type Preferences } from "../../mail/hooks";
import { call, checkSet, type Vacation } from "../../mail/jmap";
import { type Label, useLabels } from "../../mail/labels";
import { useWebPush } from "../../mail/webpush";
import { folderName } from "../../mail/Sidebar";
import { Alert, Button, Card, Chip, cx, inputClass, LanguageSwitch, Modal, PageHeader, Select, SelectField, SettingRow, TextField, textareaClass } from "../../ui";
import { Delegation } from "./Delegation";
import { Imports } from "./Import";
import { Signature } from "./Signature";
import { Templates } from "./Templates";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

function Section({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{title}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{description}</p>
      {children}
    </Card>
  );
}

export function Settings() {
  const { t } = useTranslation();
  return (
    <main className="mx-auto flex max-w-[760px] flex-col gap-4 px-6 pb-10">
      <PageHeader title={t("settings.title")} description={t("settings.description")} />
      <General />
      <Signature />
      <AutoReply />
      <Delegation />
      <Rules />
      <Subscriptions />
      <Templates />
      <Blocked />
      <Imports />
    </main>
  );
}

const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];

export function General() {
  const prefs = usePreferences();
  return prefs.data ? <GeneralForm initial={prefs.data} /> : null;
}

function GeneralForm({ initial }: { initial: Preferences }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [p, setP] = useState<Preferences>(initial);
  const save = useMutation({
    mutationFn: (next: Preferences) => api<Preferences>("PUT", "/account/preferences", next),
    onSuccess: (saved) => client.setQueryData(["preferences"], saved),
  });
  const change = (patch: Partial<Preferences>) => {
    const next = { ...p, ...patch };
    setP(next);
    save.mutate(next);
  };
  return (
    <Section title={t("settings.general.title")} description={t("settings.general.description")}>
      <div className="divide-y divide-line-subtle">
        <SettingRow label={t("settings.general.theme")}>
          <div role="group" aria-label={t("settings.general.theme")} className="inline-flex rounded-full bg-surface-muted p-0.5">
            {(["system", "light", "dark"] as const).map((v) => (
              <button
                key={v}
                type="button"
                aria-pressed={p.theme === v}
                onClick={() => change({ theme: v })}
                className={cx(
                  "rounded-full px-3 py-1 text-xs font-semibold transition-all",
                  p.theme === v ? "bg-surface text-ink shadow-2xs" : "text-text2 hover:text-ink",
                )}
              >
                {t(`settings.general.themes.${v}`)}
              </button>
            ))}
          </div>
        </SettingRow>
        <SettingRow label={t("language.label")}>
          <LanguageSwitch className="h-9" />
        </SettingRow>
        <SettingRow label={t("settings.general.timeZone")}>
          <Select aria-label={t("settings.general.timeZone")} value={p.time_zone} onChange={(e) => change({ time_zone: e.target.value })} className="h-9 max-w-[260px]">
            <option value="">{t("settings.general.browserZone", { zone: Intl.DateTimeFormat().resolvedOptions().timeZone })}</option>
            {zones.map((z) => (
              <option key={z} value={z}>
                {z}
              </option>
            ))}
          </Select>
        </SettingRow>
        <SettingRow label={t("settings.general.undoSend")} hint={t("settings.general.undoSendHint")}>
          <Select aria-label={t("settings.general.undoSend")} value={p.undo_send_seconds} onChange={(e) => change({ undo_send_seconds: Number(e.target.value) })} className="h-9">
            {[0, 5, 10, 20, 30].map((s) => (
              <option key={s} value={s}>
                {s === 0 ? t("settings.general.undoOff") : t("settings.general.seconds", { count: s })}
              </option>
            ))}
          </Select>
        </SettingRow>
        <SettingRow label={t("settings.general.conversationView")}>
          <Switch checked={p.conversation_view} onCheckedChange={(v) => change({ conversation_view: v })} aria-label={t("settings.general.conversationView")} />
        </SettingRow>
        <SettingRow label={t("settings.general.shortcuts")} hint={t("settings.general.shortcutsHint")}>
          <Switch checked={p.keyboard_shortcuts} onCheckedChange={(v) => change({ keyboard_shortcuts: v })} aria-label={t("settings.general.shortcuts")} />
        </SettingRow>
        <BrowserNotifications />
      </div>
      {save.isError && (
        <div className="mt-3">
          <Alert>{errorText(t, save.error)}</Alert>
        </div>
      )}
    </Section>
  );
}

/** New-mail notifications in this browser (Web Push), even with no Mailsail tab open. */
function BrowserNotifications() {
  const { t } = useTranslation();
  const push = useWebPush();
  if (push.state === "disabled") return null;
  const hint =
    push.state === "unsupported"
      ? t("settings.general.notificationsUnsupported")
      : push.state === "blocked"
        ? t("settings.general.notificationsBlocked")
        : t("settings.general.notificationsHint");
  return (
    <SettingRow label={t("settings.general.notifications")} hint={hint}>
      <div className="flex flex-col items-end gap-2">
        <Switch
          checked={push.state === "on"}
          disabled={push.busy || push.state === "loading" || push.state === "unsupported" || push.state === "blocked"}
          onCheckedChange={(v) => void push.set(v)}
          aria-label={t("settings.general.notifications")}
        />
        {push.error != null && <Alert>{errorText(t, push.error)}</Alert>}
      </div>
    </SettingRow>
  );
}

function Toggle({ checked, onChange, label, hint }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: string }) {
  return (
    <label className="flex items-start gap-3 text-sm">
      <Checkbox checked={checked} onCheckedChange={(v) => onChange(v)} className="mt-0.5" />
      <span>
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-[13px] text-text2">{hint}</span>}
      </span>
    </label>
  );
}

/** Mailboxes the user can change, for the per-mailbox settings. */
function useWritable() {
  const { accounts } = useAccounts();
  return accounts.filter((a) => !a.isReadOnly);
}

function AccountPicker({ value, onChange }: { value: string; onChange: (id: string) => void }) {
  const { t } = useTranslation();
  const writable = useWritable();
  if (writable.length < 2) return null;
  return (
    <div className="mb-4 max-w-sm">
      <SelectField label={t("settings.mailbox")} value={value} onChange={(e) => onChange(e.target.value)}>
        {writable.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name}
          </option>
        ))}
      </SelectField>
    </div>
  );
}

const toLocal = (iso: string | null) => (iso ? new Date(iso).toISOString().slice(0, 10) : "");
const fromLocal = (day: string) => (day ? `${day}T00:00:00Z` : null);

export function AutoReply() {
  const { t } = useTranslation();
  const writable = useWritable();
  const [account, setAccount] = useState("");
  const accountId = account || writable[0]?.id || "";
  const vacation = useQuery({
    queryKey: ["jmap", accountId, "vacation"],
    enabled: !!accountId,
    queryFn: async () => (await call<{ list: Vacation[] }>("VacationResponse/get", { accountId })).list[0]!,
  });
  if (!accountId) return null;
  return (
    <Section title={t("settings.autoReply.title")} description={t("settings.autoReply.description")}>
      <AccountPicker value={accountId} onChange={setAccount} />
      {vacation.data && <VacationForm key={accountId} accountId={accountId} initial={vacation.data} />}
    </Section>
  );
}

function VacationForm({ accountId, initial }: { accountId: string; initial: Vacation }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [v, setV] = useState<Vacation>(initial);
  const save = useMutation({
    mutationFn: async (next: Vacation) => {
      checkSet(await call("VacationResponse/set", { accountId, update: { singleton: { isEnabled: next.isEnabled, fromDate: next.fromDate, toDate: next.toDate, subject: next.subject || null, textBody: next.textBody } } }));
    },
    onSettled: () => client.invalidateQueries({ queryKey: ["jmap", accountId, "vacation"] }),
  });
  return (
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate(v);
          }}
        >
          <Toggle checked={v.isEnabled} onChange={(on) => setV({ ...v, isEnabled: on })} label={t("settings.autoReply.enabled")} />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField type="date" label={t("settings.autoReply.from")} value={toLocal(v.fromDate)} onChange={(e) => setV({ ...v, fromDate: fromLocal(e.target.value) })} />
            <TextField type="date" label={t("settings.autoReply.to")} value={toLocal(v.toDate)} onChange={(e) => setV({ ...v, toDate: fromLocal(e.target.value) })} />
          </div>
          <TextField label={t("settings.autoReply.subject")} placeholder={t("settings.autoReply.subjectPlaceholder")} value={v.subject ?? ""} onChange={(e) => setV({ ...v, subject: e.target.value })} maxLength={200} />
          <label className="flex flex-col gap-1.5 text-sm font-semibold">
            {t("settings.autoReply.message")}
            <Textarea rows={5} required={v.isEnabled} value={v.textBody ?? ""} onChange={(e) => setV({ ...v, textBody: e.target.value })} className={textareaClass} />
          </label>
          <p className="text-[13px] text-text2">{t("settings.autoReply.note")}</p>
          {save.isError && <Alert>{t("settings.autoReply.failed")}</Alert>}
          {save.isSuccess && !save.isPending && <Alert tone="success">{t("settings.saved")}</Alert>}
          <div>
            <Button type="submit" busy={save.isPending}>
              {t("common.save")}
            </Button>
          </div>
        </form>
  );
}

interface Condition {
  field: string;
  op: string;
  value: string;
}
interface Action {
  type: string;
  folder_id?: string;
  keyword?: string;
  to?: string;
  reason?: string;
}
interface Rule {
  id: string;
  name: string;
  enabled: boolean;
  match_all: boolean;
  conditions: Condition[];
  actions: Action[];
  stop: boolean;
}
type RuleInput = Omit<Rule, "id">;

const fields = ["from", "to", "subject", "body", "list_id", "has_attachment"];
const ops = ["contains", "not_contains", "equals", "starts_with", "ends_with"];
const actionTypes = ["move", "mark_read", "star", "keyword", "forward", "reject"];

interface RuleEvent {
  id: string;
  kind: "forward" | "reject";
  status: "forwarded" | "skipped" | "rejected";
  rule: string;
  target: string;
  sender: string;
  subject: string;
  reason: string;
  created_at: string;
}

interface BlockedEntry {
  id: string;
  address: string;
  created_at: string;
}

export function Blocked() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const writable = useWritable();
  const [account, setAccount] = useState("");
  const accountId = account || writable[0]?.id || "";
  const key = ["blocked", accountId];
  const list = useQuery({ queryKey: key, enabled: !!accountId, queryFn: () => api<BlockedEntry[]>("GET", `/mail/mailboxes/${accountId}/blocked`) });
  const [address, setAddress] = useState("");
  const refresh = () => client.invalidateQueries({ queryKey: key });
  const add = useMutation({
    mutationFn: () => api("POST", `/mail/mailboxes/${accountId}/blocked`, { address }),
    onSuccess: () => setAddress(""),
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/mail/mailboxes/${accountId}/blocked/${id}`), onSettled: refresh });
  if (!accountId) return null;
  return (
    <Section title={t("settings.blocked.title")} description={t("settings.blocked.description")}>
      <AccountPicker value={accountId} onChange={setAccount} />
      <form
        className="mb-4 flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add.mutate();
        }}
      >
        <div className="flex-1">
          <TextField label={t("settings.blocked.address")} value={address} required placeholder="name@example.com" onChange={(e) => setAddress(e.target.value)} />
        </div>
        <Button type="submit" busy={add.isPending}>
          {t("settings.blocked.block")}
        </Button>
      </form>
      {add.isError && <Alert>{errorText(t, add.error)}</Alert>}
      {(list.data ?? []).length === 0 ? (
        <p className="text-sm text-text2">{t("settings.blocked.empty")}</p>
      ) : (
        <ul className="divide-y divide-line rounded-field border border-line" aria-label={t("settings.blocked.title")}>
          {list.data!.map((b) => (
            <li key={b.id} className="flex items-center gap-3 px-4 py-2.5 text-sm">
              <span className="min-w-0 flex-1 truncate">{b.address.startsWith("@") ? t("settings.blocked.domain", { domain: b.address.slice(1) }) : b.address}</span>
              <Button variant="ghost" size="sm" onClick={() => remove.mutate(b.id)}>
                {t("settings.blocked.unblock")}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

export function Rules() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const writable = useWritable();
  const [account, setAccount] = useState("");
  const accountId = account || writable[0]?.id || "";
  const key = ["rules", accountId];
  const rules = useQuery({ queryKey: key, enabled: !!accountId, queryFn: () => api<Rule[]>("GET", `/mail/mailboxes/${accountId}/rules`) });
  const mailboxes = useMailboxes(accountId);
  const labels = useLabels(accountId);
  const [editing, setEditing] = useState<Rule | "new" | null>(null);
  const refresh = () => client.invalidateQueries({ queryKey: key });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/mail/mailboxes/${accountId}/rules/${id}`), onSettled: refresh });
  const reorder = useMutation({ mutationFn: (ids: string[]) => api("PUT", `/mail/mailboxes/${accountId}/rules-order`, { ids }), onSettled: refresh });
  if (!accountId) return null;
  const list = rules.data ?? [];
  const folders = mailboxes.data ?? [];
  const moveTo = (id: string) => {
    const f = folders.find((m) => m.id === id);
    return f ? folderName(t, f) : "?";
  };
  const actionSummary = (a: Action) => {
    switch (a.type) {
      case "move":
        return t("settings.rules.moveTo", { folder: moveTo(a.folder_id ?? "") });
      case "keyword":
        return t("settings.rules.label", { keyword: labels.data?.find((l) => l.keyword === a.keyword)?.name ?? a.keyword });
      case "forward":
        return t("settings.rules.forwardTo", { to: a.to });
      case "reject":
        return a.reason ? t("settings.rules.rejectBecause", { reason: a.reason }) : t("settings.rules.actions.reject");
      default:
        return t(`settings.rules.actions.${a.type}`);
    }
  };
  const swap = (i: number, j: number) => {
    const ids = list.map((r) => r.id);
    [ids[i], ids[j]] = [ids[j]!, ids[i]!];
    reorder.mutate(ids);
  };
  return (
    <Section title={t("settings.rules.title")} description={t("settings.rules.description")}>
      <AccountPicker value={accountId} onChange={setAccount} />
      {list.length === 0 ? (
        <p className="text-sm text-text2">{t("settings.rules.empty")}</p>
      ) : (
        <ol className="divide-y divide-line rounded-field border border-line">
          {list.map((r, i) => (
            <li key={r.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 text-sm font-semibold">
                  {r.name}
                  {!r.enabled && <Chip tone="neutral">{t("settings.rules.off")}</Chip>}
                </p>
                <p className="text-[13px] text-text2">
                  {r.conditions.map((c) => t("settings.rules.summary", { field: t(`settings.rules.fields.${c.field}`), op: t(`settings.rules.ops.${c.op}`), value: c.value })).join(r.match_all ? ` ${t("settings.rules.and")} ` : ` ${t("settings.rules.or")} `)}
                  {" → "}
                  {r.actions.map((a) => actionSummary(a)).join(", ")}
                </p>
              </div>
              <Button variant="ghost" size="sm" disabled={i === 0 || reorder.isPending} aria-label={t("settings.rules.up", { name: r.name })} onClick={() => swap(i, i - 1)}>
                ↑
              </Button>
              <Button variant="ghost" size="sm" disabled={i === list.length - 1 || reorder.isPending} aria-label={t("settings.rules.down", { name: r.name })} onClick={() => swap(i, i + 1)}>
                ↓
              </Button>
              <Button variant="secondary" size="sm" onClick={() => setEditing(r)}>
                {t("common.edit")}
              </Button>
              <Button variant="danger" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(r.id)}>
                {t("common.remove")}
              </Button>
            </li>
          ))}
        </ol>
      )}
      <div className="mt-4">
        <Button variant="secondary" onClick={() => setEditing("new")}>
          {t("settings.rules.add")}
        </Button>
      </div>
      <RuleActivity accountId={accountId} />
      {editing && (
        <RuleDialog
          accountId={accountId}
          rule={editing === "new" ? null : editing}
          folders={folders.map((m) => ({ id: m.id, name: folderName(t, m) }))}
          defaultFolder={rolesOf(folders).archive ?? folders[0]?.id ?? ""}
          labels={labels.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void refresh();
          }}
        />
      )}
    </Section>
  );
}

function RuleDialog({
  accountId,
  rule,
  folders,
  defaultFolder,
  labels,
  onClose,
  onSaved,
}: {
  accountId: string;
  rule: Rule | null;
  folders: { id: string; name: string }[];
  defaultFolder: string;
  labels: Label[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const [r, setR] = useState<RuleInput>(
    rule ?? { name: "", enabled: true, match_all: true, conditions: [{ field: "from", op: "contains", value: "" }], actions: [{ type: "move", folder_id: defaultFolder }], stop: false },
  );
  const save = useMutation({
    mutationFn: () => {
      const body: RuleInput = { name: r.name, enabled: r.enabled, match_all: r.match_all, conditions: r.conditions, actions: r.actions, stop: r.stop };
      return rule ? api("PUT", `/mail/mailboxes/${accountId}/rules/${rule.id}`, body) : api("POST", `/mail/mailboxes/${accountId}/rules`, body);
    },
    onSuccess: onSaved,
  });
  const setCond = (i: number, patch: Partial<Condition>) => setR({ ...r, conditions: r.conditions.map((c, j) => (j === i ? { ...c, ...patch } : c)) });
  const setAct = (i: number, patch: Partial<Action>) => setR({ ...r, actions: r.actions.map((a, j) => (j === i ? { ...a, ...patch } : a)) });
  return (
    <Modal title={rule ? t("settings.rules.editTitle") : t("settings.rules.newTitle")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <TextField label={t("settings.rules.name")} value={r.name} onChange={(e) => setR({ ...r, name: e.target.value })} required maxLength={100} />
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-sm font-semibold">
            <Select className="h-9" value={r.match_all ? "all" : "any"} onChange={(e) => setR({ ...r, match_all: e.target.value === "all" })} aria-label={t("settings.rules.matchLabel")}>
              <option value="all">{t("settings.rules.matchAll")}</option>
              <option value="any">{t("settings.rules.matchAny")}</option>
            </Select>
          </legend>
          {r.conditions.map((c, i) => (
            <div key={i} className="flex flex-wrap items-center gap-2">
              <Select className="h-9" value={c.field} onChange={(e) => setCond(i, { field: e.target.value })} aria-label={t("settings.rules.field")}>
                {fields.map((f) => (
                  <option key={f} value={f}>
                    {t(`settings.rules.fields.${f}`)}
                  </option>
                ))}
              </Select>
              {c.field !== "has_attachment" && (
                <>
                  <Select className="h-9" value={c.op} onChange={(e) => setCond(i, { op: e.target.value })} aria-label={t("settings.rules.op")}>
                    {ops.map((o) => (
                      <option key={o} value={o}>
                        {t(`settings.rules.ops.${o}`)}
                      </option>
                    ))}
                  </Select>
                  <Input className={cx(inputClass, "h-9 min-w-0 flex-1")} value={c.value} required onChange={(e) => setCond(i, { value: e.target.value })} aria-label={t("settings.rules.value")} />
                </>
              )}
              {r.conditions.length > 1 && (
                <Button variant="ghost" size="sm" aria-label={t("common.remove")} onClick={() => setR({ ...r, conditions: r.conditions.filter((_, j) => j !== i) })}>
                  ×
                </Button>
              )}
            </div>
          ))}
          <Button variant="ghost" size="sm" className="self-start" onClick={() => setR({ ...r, conditions: [...r.conditions, { field: "subject", op: "contains", value: "" }] })}>
            {t("settings.rules.addCondition")}
          </Button>
        </fieldset>
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-sm font-semibold">{t("settings.rules.then")}</legend>
          {r.actions.map((a, i) => (
            <div key={i} className="flex flex-wrap items-center gap-2">
              <Select className="h-9" value={a.type} onChange={(e) => setAct(i, { type: e.target.value, folder_id: e.target.value === "move" ? defaultFolder : undefined, keyword: e.target.value === "keyword" ? labels[0]?.keyword : undefined, to: undefined, reason: undefined })} aria-label={t("settings.rules.action")}>
                {actionTypes.map((x) => (
                  <option key={x} value={x}>
                    {t(`settings.rules.actions.${x}`)}
                  </option>
                ))}
              </Select>
              {a.type === "move" && (
                <Select className="h-9" value={a.folder_id} onChange={(e) => setAct(i, { folder_id: e.target.value })} aria-label={t("settings.rules.folder")}>
                  {folders.map((f) => (
                    <option key={f.id} value={f.id}>
                      {f.name}
                    </option>
                  ))}
                </Select>
              )}
              {a.type === "keyword" && labels.length > 0 && (
                <Select className="h-9" value={a.keyword ?? ""} onChange={(e) => setAct(i, { keyword: e.target.value })} aria-label={t("settings.rules.keyword")}>
                  {a.keyword && !labels.some((l) => l.keyword === a.keyword) && <option value={a.keyword}>{a.keyword}</option>}
                  {labels.map((l) => (
                    <option key={l.id} value={l.keyword}>
                      {l.name}
                    </option>
                  ))}
                </Select>
              )}
              {a.type === "keyword" && labels.length === 0 && <Input className={cx(inputClass, "h-9 min-w-0 flex-1")} required value={a.keyword ?? ""} onChange={(e) => setAct(i, { keyword: e.target.value })} aria-label={t("settings.rules.keyword")} />}
              {a.type === "forward" && (
                <Input className={cx(inputClass, "h-9 min-w-0 flex-1")} type="email" required placeholder="name@example.com" value={a.to ?? ""} onChange={(e) => setAct(i, { to: e.target.value })} aria-label={t("settings.rules.forwardAddress")} />
              )}
              {a.type === "reject" && (
                <Input className={cx(inputClass, "h-9 min-w-0 flex-1")} maxLength={200} placeholder={t("settings.rules.reasonPlaceholder")} value={a.reason ?? ""} onChange={(e) => setAct(i, { reason: e.target.value })} aria-label={t("settings.rules.reason")} />
              )}
              {r.actions.length > 1 && (
                <Button variant="ghost" size="sm" aria-label={t("common.remove")} onClick={() => setR({ ...r, actions: r.actions.filter((_, j) => j !== i) })}>
                  ×
                </Button>
              )}
            </div>
          ))}
          <Button variant="ghost" size="sm" className="self-start" onClick={() => setR({ ...r, actions: [...r.actions, { type: "mark_read" }] })}>
            {t("settings.rules.addAction")}
          </Button>
          {r.actions.some((a) => a.type === "forward") && <p className="text-[13px] text-text2">{t("settings.rules.forwardNote")}</p>}
          {r.actions.some((a) => a.type === "reject") && <p className="text-[13px] text-text2">{t("settings.rules.rejectNote")}</p>}
        </fieldset>
        <Toggle checked={r.enabled} onChange={(v) => setR({ ...r, enabled: v })} label={t("settings.rules.enabled")} />
        <Toggle checked={r.stop} onChange={(v) => setR({ ...r, stop: v })} label={t("settings.rules.stop")} />
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="flex justify-end gap-2">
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

/** What rules recently forwarded or rejected. */
function RuleActivity({ accountId }: { accountId: string }) {
  const { t, i18n } = useTranslation();
  const events = useQuery({ queryKey: ["rule-events", accountId], queryFn: () => api<RuleEvent[]>("GET", `/mail/mailboxes/${accountId}/rule-events`) });
  const list = events.data ?? [];
  if (list.length === 0) return null;
  const when = new Intl.DateTimeFormat(i18n.language, { dateStyle: "medium", timeStyle: "short" });
  return (
    <div className="mt-6">
      <h3 className="mb-2 text-sm font-semibold">{t("settings.rules.activity")}</h3>
      <ul className="divide-y divide-line rounded-field border border-line" aria-label={t("settings.rules.activity")}>
        {list.slice(0, 20).map((e) => (
          <li key={e.id} className="flex flex-col gap-0.5 px-4 py-2.5 text-[13px]">
            <p className="flex flex-wrap items-center gap-2">
              <Chip tone={e.status === "forwarded" ? "pass" : e.status === "rejected" ? "info" : "neutral"}>{t(`settings.rules.events.${e.status}`)}</Chip>
              <span className="min-w-0 flex-1 truncate font-medium">{e.subject || t("settings.rules.noSubject")}</span>
              <span className="text-text2">{when.format(new Date(e.created_at))}</span>
            </p>
            <p className="truncate text-text2">
              {t("settings.rules.eventDetail", { sender: e.sender, rule: e.rule })}
              {e.kind === "forward" && ` → ${e.target}`}
              {e.reason && ` · ${e.kind === "forward" ? t(`settings.rules.skip.${e.reason}`, { defaultValue: e.reason }) : e.reason}`}
            </p>
          </li>
        ))}
      </ul>
    </div>
  );
}

interface Subscription {
  id: string;
  sender: string;
  sender_name: string;
  list_id: string;
  messages: number;
  last_subject: string;
  last_seen_at: string;
  methods: ("post" | "mail" | "browser")[];
  unsubscribed_at: string | null;
  unsubscribe_method?: string;
}

interface UnsubscribeResult {
  method: "post" | "mail" | "browser";
  url?: string;
  archived: number;
  blocked: boolean;
}

interface Sorting {
  promotions: boolean;
  folder_id: string | null;
}

/** Newsletters the mailbox gets, with one-click unsubscribe, and the Promotions setting. */
export function Subscriptions() {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const writable = useWritable();
  const [account, setAccount] = useState("");
  const accountId = account || writable[0]?.id || "";
  const key = ["subscriptions", accountId];
  const subs = useQuery({ queryKey: key, enabled: !!accountId, queryFn: () => api<Subscription[]>("GET", `/mail/mailboxes/${accountId}/subscriptions`) });
  const sorting = useQuery({ queryKey: ["sorting", accountId], enabled: !!accountId, queryFn: () => api<Sorting>("GET", `/mail/mailboxes/${accountId}/sorting`) });
  const setSorting = useMutation({
    mutationFn: (promotions: boolean) => api<Sorting>("PUT", `/mail/mailboxes/${accountId}/sorting`, { promotions }),
    onSuccess: (saved) => {
      client.setQueryData(["sorting", accountId], saved);
      void client.invalidateQueries({ queryKey: ["mailboxes", accountId] });
    },
  });
  const [leaving, setLeaving] = useState<Subscription | null>(null);
  if (!accountId) return null;
  const list = subs.data ?? [];
  const day = new Intl.DateTimeFormat(i18n.language, { dateStyle: "medium" });
  return (
    <Section title={t("settings.subscriptions.title")} description={t("settings.subscriptions.description")}>
      <AccountPicker value={accountId} onChange={setAccount} />
      {sorting.data && (
        <div className="mb-5">
          <Toggle checked={sorting.data.promotions} onChange={(v) => setSorting.mutate(v)} label={t("settings.subscriptions.promotions")} hint={t("settings.subscriptions.promotionsHint")} />
          {setSorting.isError && <Alert>{errorText(t, setSorting.error)}</Alert>}
        </div>
      )}
      {list.length === 0 ? (
        <p className="text-sm text-text2">{t("settings.subscriptions.empty")}</p>
      ) : (
        <ul className="divide-y divide-line rounded-field border border-line" aria-label={t("settings.subscriptions.title")}>
          {list.map((s) => (
            <li key={s.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-semibold">{s.sender_name || s.sender}</p>
                <p className="truncate text-[13px] text-text2">
                  {s.sender_name ? `${s.sender} · ` : ""}
                  {t("settings.subscriptions.seen", { count: s.messages, date: day.format(new Date(s.last_seen_at)) })}
                </p>
              </div>
              {s.unsubscribed_at ? (
                <Chip tone="neutral">{t("settings.subscriptions.left", { date: day.format(new Date(s.unsubscribed_at)) })}</Chip>
              ) : (
                <Button variant="secondary" size="sm" disabled={s.methods.length === 0} onClick={() => setLeaving(s)}>
                  {t("settings.subscriptions.unsubscribe")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {leaving && <UnsubscribeDialog accountId={accountId} sub={leaving} onClose={() => setLeaving(null)} onDone={() => void client.invalidateQueries({ queryKey: key })} />}
    </Section>
  );
}

function UnsubscribeDialog({ accountId, sub, onClose, onDone }: { accountId: string; sub: Subscription; onClose: () => void; onDone: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [archive, setArchive] = useState(true);
  const [block, setBlock] = useState(false);
  const run = useMutation({
    mutationFn: () => api<UnsubscribeResult>("POST", `/mail/mailboxes/${accountId}/subscriptions/${sub.id}/unsubscribe`, { archive, block }),
    onSuccess: (r) => {
      if (r.method === "browser" && r.url) window.open(r.url, "_blank", "noopener,noreferrer");
      if (r.archived > 0) void client.invalidateQueries({ queryKey: ["mailboxes", accountId] });
      if (r.blocked) void client.invalidateQueries({ queryKey: ["blocked", accountId] });
      onDone();
    },
  });
  const r = run.data;
  return (
    <Modal title={t("settings.subscriptions.confirmTitle", { sender: sub.sender_name || sub.sender })} onClose={onClose}>
      {r ? (
        <div className="flex flex-col gap-4 text-sm">
          <p>{t(`settings.subscriptions.done.${r.method}`)}</p>
          {r.method === "browser" && r.url && (
            <a className="break-all text-sail-deep underline" href={r.url} target="_blank" rel="noopener noreferrer">
              {r.url}
            </a>
          )}
          {r.archived > 0 && <p className="text-text2">{t("settings.subscriptions.archived", { count: r.archived })}</p>}
          {r.blocked && <p className="text-text2">{t("settings.subscriptions.blocked")}</p>}
          <div className="flex justify-end">
            <Button onClick={onClose}>{t("common.close")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            run.mutate();
          }}
        >
          <p className="text-sm text-text2">{t(`settings.subscriptions.how.${sub.methods[0] ?? "browser"}`)}</p>
          <Toggle checked={archive} onChange={setArchive} label={t("settings.subscriptions.archive")} />
          <Toggle checked={block} onChange={setBlock} label={t("settings.subscriptions.block")} />
          {run.isError && <Alert>{errorText(t, run.error)}</Alert>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" busy={run.isPending}>
              {t("settings.subscriptions.unsubscribe")}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  );
}
