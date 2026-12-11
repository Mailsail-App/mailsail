import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Search, Upload, X } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api, errorText } from "../api";
import { useConfirm } from "../confirm";
import { TopSearch } from "../layout";
import { useCompose } from "../mail/Compose";
import { emptyDraft } from "../mail/compose-model";
import { useAccounts, useIdentities } from "../mail/hooks";
import { Avatar } from "../mail/MessageList";
import { Alert, Button, cx, Empty, inputClass, Loading, Select, textareaClass, TextField } from "../ui";

interface AddressBook {
  id: string;
  name: string;
  is_default: boolean;
}

interface Typed {
  value: string;
  type?: string;
}

export interface Contact {
  name: string;
  addressbook_id: string;
  uid: string;
  etag: string;
  full_name: string;
  given_name: string;
  family_name: string;
  emails: Typed[];
  phones: Typed[];
  org: string;
  title: string;
  birthday: string;
  note: string;
}

type Draft = Omit<Contact, "name" | "addressbook_id" | "uid" | "etag">;

const blank: Draft = { full_name: "", given_name: "", family_name: "", emails: [], phones: [], org: "", title: "", birthday: "", note: "" };

export function ContactsPage() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const books = useQuery({ queryKey: ["addressbooks"], queryFn: () => api<AddressBook[]>("GET", "/addressbooks") });
  const [bookId, setBookId] = useState<string | null>(null);
  const book = books.data?.find((b) => b.id === bookId) ?? books.data?.find((b) => b.is_default) ?? books.data?.[0];
  const contacts = useQuery({
    queryKey: ["contacts", book?.id],
    enabled: !!book,
    queryFn: () => api<Contact[]>("GET", `/addressbooks/${book!.id}/contacts`),
  });
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<string | "new" | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  const q = query.trim().toLowerCase();
  const list = (contacts.data ?? []).filter(
    (c) => !q || c.full_name.toLowerCase().includes(q) || c.org.toLowerCase().includes(q) || c.emails.some((e) => e.value.toLowerCase().includes(q)),
  );
  const current = selected && selected !== "new" ? contacts.data?.find((c) => c.name === selected) : undefined;
  const reload = () => void client.invalidateQueries({ queryKey: ["contacts", book?.id] });

  const importFile = async (file: File) => {
    if (!book) return;
    setNotice(null);
    setError(null);
    try {
      const res = await api<{ created: number; updated: number; skipped: number }>("POST", `/addressbooks/${book.id}/import`, file);
      setNotice(t("contacts.imported", { created: res.created, updated: res.updated, skipped: res.skipped }));
      reload();
    } catch (err) {
      setError(errorText(t, err));
    }
  };

  return (
    <div className="flex h-full min-h-0 px-2 pb-2 sm:px-3 sm:pb-3">
      <TopSearch>
        <div className="flex h-11 items-center gap-2.5 rounded-full bg-accent-surface px-4 text-text2 transition-all focus-within:bg-surface focus-within:shadow-sm focus-within:ring-2 focus-within:ring-sail/25">
          <Search className="size-[18px] shrink-0 text-text2" aria-hidden="true" />
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("contacts.search")}
            aria-label={t("contacts.search")}
            className="min-w-0 flex-1 border-0 bg-transparent text-sm text-ink outline-none placeholder:text-text2/80"
          />
          {query && (
            <button type="button" aria-label={t("common.close")} onClick={() => setQuery("")} className="flex size-6 items-center justify-center rounded-full text-text2 hover:bg-surface-muted hover:text-ink">
              <X className="size-3.5" aria-hidden="true" />
            </button>
          )}
        </div>
      </TopSearch>
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden rounded-2xl bg-surface shadow-[0_1px_3px_rgba(15,23,42,0.05)] ring-1 ring-line/70 sm:rounded-3xl">
      <aside className="flex w-80 shrink-0 flex-col border-r border-line-subtle" aria-label={t("contacts.title")}>
        <div className="flex flex-col gap-3 border-b border-line-subtle p-4">
          <div className="flex items-center gap-2">
            <h1 className="flex-1 text-base font-semibold tracking-tight text-ink">{t("contacts.title")}</h1>
            <Button size="sm" className="rounded-full" onClick={() => setSelected("new")}>
              <Plus className="size-3.5" aria-hidden="true" />
              {t("contacts.new")}
            </Button>
          </div>
          {(books.data?.length ?? 0) > 1 && (
            <Select className="h-9 w-full" aria-label={t("contacts.addressBook")} value={book?.id} onChange={(e) => setBookId(e.target.value)}>
              {books.data!.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name}
                </option>
              ))}
            </Select>
          )}
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs text-text2">{t("contacts.count", { count: contacts.data?.length ?? 0 })}</span>
            <Button variant="ghost" size="sm" onClick={() => fileInput.current?.click()}>
              <Upload className="size-3.5" aria-hidden="true" />
              {t("contacts.import")}
            </Button>
          </div>
          <input
            ref={fileInput}
            id="contacts-import-file"
            type="file"
            accept=".vcf,text/vcard,text/x-vcard"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              e.target.value = "";
              if (f) void importFile(f);
            }}
          />
          <Alert tone="success">{notice}</Alert>
          <Alert>{error}</Alert>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
          {contacts.isPending && book ? (
            <Loading />
          ) : list.length === 0 ? (
            <Empty>{q ? t("contacts.noMatches") : t("contacts.empty")}</Empty>
          ) : (
            <ul aria-label={t("contacts.list")} className="flex flex-col gap-0.5">
              {list.map((c) => (
                <li key={c.name}>
                  <button
                    type="button"
                    onClick={() => setSelected(c.name)}
                    className={cx("flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left transition-colors hover:bg-surface-subtle", selected === c.name && "bg-sail-tint")}
                  >
                    <Avatar name={c.full_name} email={c.emails[0]?.value ?? c.full_name} size={34} />
                    <span className="min-w-0">
                      <span className="block truncate text-sm font-medium text-ink">{c.full_name || c.org}</span>
                      <span className="block truncate text-xs text-text2">{c.emails[0]?.value ?? c.org}</span>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </aside>
      <main className="min-w-0 flex-1 overflow-y-auto overscroll-contain bg-surface">
        {book && selected === "new" && (
          <ContactForm key="new" bookId={book.id} onSaved={(c) => {
            reload();
            setSelected(c.name);
          }} onClose={() => setSelected(null)} />
        )}
        {book && current && <ContactForm key={current.name + current.etag} bookId={book.id} contact={current} onSaved={reload} onClose={() => setSelected(null)} onDeleted={() => {
          reload();
          setSelected(null);
        }} />}
        {!selected && <Empty>{t("contacts.pick")}</Empty>}
      </main>
      </div>
    </div>
  );
}

function ListEditor({ label, items, onChange, type, kinds }: { label: string; items: Typed[]; onChange: (v: Typed[]) => void; type: string; kinds: string[] }) {
  const { t } = useTranslation();
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-1 text-[13px] font-semibold">{label}</legend>
      {items.map((it, i) => (
        <div key={i} className="flex gap-2">
          <Input
            type={type}
            value={it.value}
            aria-label={label}
            onChange={(e) => onChange(items.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))}
            className={cx(inputClass, "h-10 flex-1")}
          />
          <Select
            value={it.type ?? ""}
            aria-label={t("contacts.kind")}
            onChange={(e) => onChange(items.map((x, j) => (j === i ? { ...x, type: e.target.value } : x)))}
            className="h-10 shrink-0 px-3 text-sm"
          >
            <option value="">{t("contacts.kinds.other")}</option>
            {kinds.map((k) => (
              <option key={k} value={k}>
                {t(`contacts.kinds.${k}`)}
              </option>
            ))}
            {it.type && !kinds.includes(it.type) && <option value={it.type}>{it.type}</option>}
          </Select>
          <Button variant="ghost" size="sm" aria-label={t("common.remove")} onClick={() => onChange(items.filter((_, j) => j !== i))}>
            ×
          </Button>
        </div>
      ))}
      <Button variant="ghost" size="sm" className="self-start" onClick={() => onChange([...items, { value: "", type: "" }])}>
        {t("common.add")}
      </Button>
    </fieldset>
  );
}

function ContactForm({ bookId, contact, onSaved, onClose, onDeleted }: { bookId: string; contact?: Contact; onSaved: (c: Contact) => void; onClose: () => void; onDeleted?: () => void }) {
  const { t } = useTranslation();
  const confirm = useConfirm();
  const compose = useCompose();
  const { accounts } = useAccounts();
  const account = accounts.find((a) => !a.isReadOnly) ?? accounts[0];
  const identities = useIdentities(account?.id ?? "");
  const [d, setD] = useState<Draft>(contact ? { ...blank, ...contact } : { ...blank, emails: [{ value: "", type: "" }] });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<Draft>) => setD({ ...d, ...patch });

  const save = async () => {
    setBusy(true);
    setError(null);
    const body = { ...d, emails: d.emails.filter((e) => e.value.trim()), phones: d.phones.filter((p) => p.value.trim()) };
    try {
      const saved = contact
        ? await api<Contact>("PATCH", `/addressbooks/${bookId}/contacts/${encodeURIComponent(contact.name)}`, body)
        : await api<Contact>("POST", `/addressbooks/${bookId}/contacts`, body);
      onSaved(saved);
    } catch (err) {
      setError(errorText(t, err));
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    if (!contact || !(await confirm(t("contacts.confirmDelete", { name: contact.full_name })))) return;
    try {
      await api("DELETE", `/addressbooks/${bookId}/contacts/${encodeURIComponent(contact.name)}`);
      onDeleted?.();
    } catch (err) {
      setError(errorText(t, err));
    }
  };

  return (
    <form
      className="flex max-w-xl flex-col gap-4 px-8 py-7"
      aria-label={contact ? contact.full_name : t("contacts.new")}
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <div className="flex items-center gap-4">
        <Avatar name={d.full_name} email={d.emails[0]?.value || d.full_name || "?"} size={56} />
        <h2 className="flex-1 text-2xl font-bold">{d.full_name || `${d.given_name} ${d.family_name}`.trim() || t("contacts.new")}</h2>
        {contact && contact.emails[0] && account && (
          <Button
            variant="secondary"
            size="sm"
            onClick={() => compose.open({ ...emptyDraft(account.id, identities.data?.[0]), to: contact.full_name ? `${contact.full_name} <${contact.emails[0]!.value}>` : contact.emails[0]!.value })}
          >
            {t("contacts.write")}
          </Button>
        )}
      </div>
      <Alert>{error}</Alert>
      <div className="grid grid-cols-2 gap-3">
        <TextField label={t("contacts.field.given")} value={d.given_name} onChange={(e) => set({ given_name: e.target.value })} />
        <TextField label={t("contacts.field.family")} value={d.family_name} onChange={(e) => set({ family_name: e.target.value })} />
      </div>
      <TextField label={t("contacts.field.fullName")} value={d.full_name} onChange={(e) => set({ full_name: e.target.value })} />
      <ListEditor label={t("contacts.field.emails")} type="email" items={d.emails} kinds={["work", "home"]} onChange={(emails) => set({ emails })} />
      <ListEditor label={t("contacts.field.phones")} type="tel" items={d.phones} kinds={["cell", "work", "home"]} onChange={(phones) => set({ phones })} />
      <div className="grid grid-cols-2 gap-3">
        <TextField label={t("contacts.field.org")} value={d.org} onChange={(e) => set({ org: e.target.value })} />
        <TextField label={t("contacts.field.title")} value={d.title} onChange={(e) => set({ title: e.target.value })} />
      </div>
      <TextField label={t("contacts.field.birthday")} type="date" value={/^\d{4}-\d{2}-\d{2}$/.test(d.birthday) ? d.birthday : ""} onChange={(e) => set({ birthday: e.target.value })} />
      <label className="flex flex-col gap-1.5 text-[13px] font-semibold">
        {t("contacts.field.note")}
        <Textarea value={d.note} rows={3} onChange={(e) => set({ note: e.target.value })} className={textareaClass} />
      </label>
      <div className="flex flex-wrap items-center gap-2">
        {contact && (
          <Button variant="danger" onClick={() => void remove()}>
            {t("common.delete")}
          </Button>
        )}
        <span className="flex-1" />
        <Button variant="secondary" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" busy={busy}>
          {t("common.save")}
        </Button>
      </div>
    </form>
  );
}
