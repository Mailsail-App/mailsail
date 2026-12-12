import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api, errorText } from "../api";
import { useCalendars } from "../calendar/api";
import { useConfirm } from "../confirm";
import { Alert, Button, Card, Chip, CopyButton, Empty, IconButton, inputClass, Loading, SelectField, TextField, textareaClass } from "../ui";
import type { Booking, BookingPage, BookingType, Rule, TypeInput } from "./api";
import { browserZone, newType, rulesOf, setDay, slugify, validRules, weekdayName, weekdays, whenIn } from "./model";

const pageKey = ["booking"] as const;
const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];

/** The booking settings: the page's link, the meeting types and the bookings to come. */
export function BookingSettings() {
  const { t } = useTranslation();
  const page = useQuery({ queryKey: pageKey, queryFn: () => api<BookingPage>("GET", "/booking") });
  const [editing, setEditing] = useState<BookingType | "new" | null>(null);

  if (page.isPending) return <Loading />;
  if (page.isError) return <Alert>{errorText(t, page.error)}</Alert>;
  const p = page.data;
  return (
    <>
      <PageLink page={p} />
      {editing ? (
        <TypeEditor key={editing === "new" ? "new" : editing.id} initial={editing === "new" ? null : editing} onDone={() => setEditing(null)} />
      ) : (
        <Types page={p} onEdit={setEditing} />
      )}
      <Upcoming />
    </>
  );
}

function PageLink({ page }: { page: BookingPage }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [slug, setSlug] = useState(page.slug);
  const save = useMutation({
    mutationFn: () => api<BookingPage>("PUT", "/booking/page", { slug }),
    onSuccess: (p) => client.setQueryData(pageKey, p),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{t("booking.settings.title")}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{t("booking.settings.description")}</p>
      <form className="flex flex-col gap-3" onSubmit={submit}>
        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-0 flex-1">
            <TextField
              label={t("booking.settings.handle")}
              hint={t("booking.settings.handleHint", { url: page.base + (slug || "…") + "/" })}
              value={slug}
              required
              pattern="[a-z0-9][a-z0-9\-]{0,62}"
              onChange={(e) => setSlug(e.target.value.toLowerCase())}
            />
          </div>
          <Button type="submit" busy={save.isPending} disabled={slug === page.slug} className="mb-[22px]">
            {t("common.save")}
          </Button>
        </div>
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
      </form>
    </Card>
  );
}

function Types({ page, onEdit }: { page: BookingPage; onEdit: (t: BookingType | "new") => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const remove = useMutation({
    mutationFn: (id: string) => api("DELETE", `/booking/types/${id}`),
    onSuccess: () => client.invalidateQueries({ queryKey: pageKey }),
  });
  const toggle = useMutation({
    mutationFn: (bt: BookingType) => api<BookingType>("PUT", `/booking/types/${bt.id}`, { ...toInput(bt), enabled: !bt.enabled }),
    onSuccess: () => client.invalidateQueries({ queryKey: pageKey }),
  });
  return (
    <Card className="p-6">
      <div className="mb-4 flex items-start justify-between gap-4">
        <div>
          <h2 className="text-[17px] font-bold">{t("booking.types.title")}</h2>
          <p className="mt-1 max-w-xl text-sm text-text2">{t("booking.types.description")}</p>
        </div>
        <Button onClick={() => onEdit("new")}>
          <Plus className="size-4" aria-hidden="true" />
          {t("booking.types.add")}
        </Button>
      </div>
      {!page.slug && <Alert tone="info">{t("booking.types.needHandle")}</Alert>}
      {page.types.length === 0 ? (
        <Empty>{t("booking.types.empty")}</Empty>
      ) : (
        <ul className="divide-y divide-line">
          {page.types.map((bt) => (
            <li key={bt.id} className="flex flex-wrap items-center gap-3 py-3">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="font-semibold">{bt.name}</span>
                  <Chip tone={bt.enabled ? "pass" : "neutral"}>{bt.enabled ? t("booking.types.on") : t("booking.types.off")}</Chip>
                </div>
                <p className="text-xs text-text2">
                  {t("booking.types.minutes", { count: bt.duration })} · {bt.time_zone}
                </p>
                {bt.url && (
                  <a href={bt.url} target="_blank" rel="noreferrer" className="block truncate text-xs text-sail hover:underline">
                    {bt.url}
                  </a>
                )}
              </div>
              {bt.url && <CopyButton value={bt.url} label={t("booking.types.copyLink")} />}
              <Switch checked={bt.enabled} onCheckedChange={() => toggle.mutate(bt)} aria-label={t("booking.types.enabled")} />
              <Button variant="secondary" size="sm" onClick={() => onEdit(bt)}>
                {t("common.edit")}
              </Button>
              <IconButton
                aria-label={t("common.delete")}
                onClick={() => {
                  void confirm(t("booking.types.confirmDelete", { name: bt.name })).then((ok) => ok && remove.mutate(bt.id));
                }}
              >
                <Trash2 className="size-4" aria-hidden="true" />
              </IconButton>
            </li>
          ))}
        </ul>
      )}
      {(remove.isError || toggle.isError) && <Alert>{errorText(t, remove.error ?? toggle.error)}</Alert>}
    </Card>
  );
}

function toInput(bt: BookingType): TypeInput {
  const input: TypeInput & Partial<Pick<BookingType, "id" | "url" | "created_at">> = { ...bt };
  delete input.id;
  delete input.url;
  delete input.created_at;
  return input;
}

function NumberField({ label, hint, value, min, max, onChange }: { label: string; hint?: string; value: number; min: number; max: number; onChange: (n: number) => void }) {
  return (
    <TextField
      label={label}
      hint={hint}
      type="number"
      min={min}
      max={max}
      value={String(value)}
      onChange={(e) => onChange(Math.max(min, Math.min(max, Number(e.target.value) || 0)))}
    />
  );
}

function TypeEditor({ initial, onDone }: { initial: BookingType | null; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const calendars = useCalendars();
  const [v, setV] = useState<TypeInput>(() => (initial ? toInput(initial) : newType(browserZone())));
  const [slugTouched, setSlugTouched] = useState(!!initial);
  const set = (patch: Partial<TypeInput>) => setV((cur) => ({ ...cur, ...patch }));
  const save = useMutation({
    mutationFn: () => (initial ? api<BookingType>("PUT", `/booking/types/${initial.id}`, v) : api<BookingType>("POST", "/booking/types", v)),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: pageKey });
      onDone();
    },
  });
  const own = (calendars.data ?? []).filter((c) => c.access === "owner" && !c.source_url);
  const lang = i18n.resolvedLanguage;
  const rulesOk = validRules(v.availability);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (rulesOk) save.mutate();
  };
  const setRule = (day: number, i: number, patch: Partial<Rule>) => {
    const list = rulesOf(v.availability, day).map((r, j) => (j === i ? { ...r, ...patch } : r));
    set({ availability: setDay(v.availability, day, list) });
  };

  return (
    <Card className="p-6">
      <h2 className="mb-4 text-[17px] font-bold">{initial ? t("booking.editor.editTitle") : t("booking.editor.newTitle")}</h2>
      <form className="flex flex-col gap-5" onSubmit={submit}>
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField
            label={t("booking.editor.name")}
            required
            maxLength={200}
            value={v.name}
            onChange={(e) => set(slugTouched ? { name: e.target.value } : { name: e.target.value, slug: slugify(e.target.value) })}
          />
          <TextField
            label={t("booking.editor.slug")}
            required
            pattern="[a-z0-9][a-z0-9\-]{0,62}"
            value={v.slug}
            onChange={(e) => {
              setSlugTouched(true);
              set({ slug: e.target.value.toLowerCase() });
            }}
          />
          <SelectField label={t("booking.editor.duration")} value={String(v.duration)} onChange={(e) => set({ duration: Number(e.target.value) })}>
            {[15, 20, 30, 45, 60, 90, 120].map((m) => (
              <option key={m} value={String(m)}>
                {t("booking.types.minutes", { count: m })}
              </option>
            ))}
          </SelectField>
          <SelectField label={t("booking.editor.interval")} value={String(v.interval)} onChange={(e) => set({ interval: Number(e.target.value) })}>
            <option value="0">{t("booking.editor.intervalSame")}</option>
            {[10, 15, 20, 30, 60].map((m) => (
              <option key={m} value={String(m)}>
                {t("booking.editor.every", { count: m })}
              </option>
            ))}
          </SelectField>
          <SelectField
            label={t("booking.editor.calendar")}
            hint={t("booking.editor.calendarHint")}
            value={v.calendar_id ?? own.find((c) => c.is_default)?.id ?? ""}
            onChange={(e) => set({ calendar_id: e.target.value })}
          >
            {own.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <SelectField label={t("booking.editor.timeZone")} value={v.time_zone} onChange={(e) => set({ time_zone: e.target.value })}>
            {(zones.includes(v.time_zone) ? zones : [v.time_zone, ...zones]).map((z) => (
              <option key={z} value={z}>
                {z}
              </option>
            ))}
          </SelectField>
          <TextField label={t("booking.editor.location")} hint={t("booking.editor.locationHint")} maxLength={1000} value={v.location} onChange={(e) => set({ location: e.target.value })} />
        </div>
        <label className="flex flex-col gap-1.5 text-[13px] font-medium">
          {t("booking.editor.about")}
          <Textarea className={textareaClass} rows={3} maxLength={4000} value={v.description} onChange={(e) => set({ description: e.target.value })} />
        </label>

        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-sm font-semibold">{t("booking.editor.availability")}</legend>
          {weekdays.map((day) => {
            const list = rulesOf(v.availability, day);
            return (
              <div key={day} className="flex flex-wrap items-start gap-3 border-b border-line-subtle pb-2 last:border-0">
                <label className="flex w-36 items-center gap-2 pt-1.5 text-sm">
                  <Checkbox
                    checked={list.length > 0}
                    onCheckedChange={(on) => set({ availability: setDay(v.availability, day, on ? [{ day, start: "09:00", end: "17:00" }] : []) })}
                  />
                  {weekdayName(day, lang)}
                </label>
                <div className="flex flex-1 flex-col gap-1.5">
                  {list.length === 0 && <span className="pt-1.5 text-sm text-text2">{t("booking.editor.unavailable")}</span>}
                  {list.map((r, i) => (
                    <div key={i} className="flex items-center gap-2">
                      <Input
                        type="time"
                        aria-label={t("booking.editor.from")}
                        className={`${inputClass} h-8 w-32`}
                        value={r.start}
                        onChange={(e) => setRule(day, i, { start: e.target.value })}
                      />
                      <span className="text-text2">–</span>
                      <Input
                        type="time"
                        aria-label={t("booking.editor.until")}
                        className={`${inputClass} h-8 w-32`}
                        value={r.end === "24:00" ? "23:59" : r.end}
                        onChange={(e) => setRule(day, i, { end: e.target.value === "23:59" ? "24:00" : e.target.value })}
                      />
                      <IconButton aria-label={t("common.remove")} onClick={() => set({ availability: setDay(v.availability, day, list.filter((_, j) => j !== i)) })}>
                        <Trash2 className="size-4" aria-hidden="true" />
                      </IconButton>
                      {i === list.length - 1 && (
                        <IconButton
                          aria-label={t("booking.editor.addHours")}
                          onClick={() => set({ availability: setDay(v.availability, day, [...list, { day, start: r.end < "23:00" ? r.end : "09:00", end: "24:00" }]) })}
                        >
                          <Plus className="size-4" aria-hidden="true" />
                        </IconButton>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            );
          })}
          {!rulesOk && <Alert>{t("booking.editor.badHours")}</Alert>}
        </fieldset>

        <div className="grid gap-4 sm:grid-cols-3">
          <NumberField label={t("booking.editor.bufferBefore")} hint={t("booking.editor.inMinutes")} value={v.buffer_before} min={0} max={720} onChange={(n) => set({ buffer_before: n })} />
          <NumberField label={t("booking.editor.bufferAfter")} hint={t("booking.editor.inMinutes")} value={v.buffer_after} min={0} max={720} onChange={(n) => set({ buffer_after: n })} />
          <NumberField
            label={t("booking.editor.minNotice")}
            hint={t("booking.editor.inHours")}
            value={Math.round(v.min_notice / 60)}
            min={0}
            max={8760}
            onChange={(n) => set({ min_notice: n * 60 })}
          />
          <NumberField label={t("booking.editor.maxDays")} hint={t("booking.editor.inDays")} value={v.max_days_ahead} min={1} max={365} onChange={(n) => set({ max_days_ahead: n })} />
          <NumberField label={t("booking.editor.dailyLimit")} hint={t("booking.editor.dailyLimitHint")} value={v.daily_limit} min={0} max={100} onChange={(n) => set({ daily_limit: n })} />
        </div>

        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-sm font-semibold">{t("booking.editor.questions")}</legend>
          <p className="text-xs text-text2">{t("booking.editor.questionsHint")}</p>
          {v.questions.map((q, i) => (
            <div key={q.id || i} className="flex flex-wrap items-center gap-3">
              <Input
                aria-label={t("booking.editor.question")}
                className={`${inputClass} h-9 min-w-0 flex-1`}
                maxLength={200}
                required
                value={q.label}
                onChange={(e) => set({ questions: v.questions.map((x, j) => (j === i ? { ...x, label: e.target.value } : x)) })}
              />
              <label className="flex items-center gap-1.5 text-sm">
                <Checkbox checked={q.required} onCheckedChange={(on) => set({ questions: v.questions.map((x, j) => (j === i ? { ...x, required: !!on } : x)) })} />
                {t("booking.editor.required")}
              </label>
              <label className="flex items-center gap-1.5 text-sm">
                <Checkbox checked={q.multiline} onCheckedChange={(on) => set({ questions: v.questions.map((x, j) => (j === i ? { ...x, multiline: !!on } : x)) })} />
                {t("booking.editor.long")}
              </label>
              <IconButton aria-label={t("common.remove")} onClick={() => set({ questions: v.questions.filter((_, j) => j !== i) })}>
                <Trash2 className="size-4" aria-hidden="true" />
              </IconButton>
            </div>
          ))}
          {v.questions.length < 10 && (
            <div>
              <Button variant="secondary" size="sm" onClick={() => set({ questions: [...v.questions, { id: "", label: "", required: false, multiline: false }] })}>
                <Plus className="size-4" aria-hidden="true" />
                {t("booking.editor.addQuestion")}
              </Button>
            </div>
          )}
        </fieldset>

        <label className="flex items-center gap-2 text-sm">
          <Switch checked={v.enabled} onCheckedChange={(on) => set({ enabled: on })} aria-label={t("booking.types.enabled")} />
          {t("booking.types.enabled")}
        </label>

        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onDone}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending} disabled={!rulesOk}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Card>
  );
}

function Upcoming() {
  const { t, i18n } = useTranslation();
  const list = useQuery({ queryKey: ["booking", "bookings"], queryFn: () => api<Booking[]>("GET", "/booking/bookings") });
  const zone = browserZone();
  return (
    <Card className="p-6">
      <h2 className="text-[17px] font-bold">{t("booking.upcoming.title")}</h2>
      <p className="mt-1 mb-4 max-w-xl text-sm text-text2">{t("booking.upcoming.description")}</p>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <Alert>{errorText(t, list.error)}</Alert>
      ) : list.data.length === 0 ? (
        <Empty>{t("booking.upcoming.empty")}</Empty>
      ) : (
        <ul className="divide-y divide-line">
          {list.data.map((b) => (
            <li key={b.id} className="flex flex-wrap items-center gap-3 py-3 text-sm">
              <div className="min-w-0 flex-1">
                <p className="font-medium">
                  {b.guest_name} · <span className="text-text2">{b.guest_email}</span>
                </p>
                <p className="text-xs text-text2">
                  {b.type_name} · {whenIn(b.start, zone, i18n.resolvedLanguage)}
                </p>
              </div>
              <Chip tone={b.status === "confirmed" ? "pass" : "neutral"}>{b.status === "confirmed" ? t("booking.upcoming.confirmed") : t("booking.upcoming.cancelled")}</Chip>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
