import { useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Plus } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Checkbox } from "@/components/ui/checkbox";
import { api, errorText } from "../api";
import { weekStartOf } from "../i18n";
import { useShell } from "../layout";
import { usePreferences } from "../mail/hooks";
import { Alert, Button, cx, IconButton, Modal, Select, SelectField, TextField } from "../ui";
import { colorOf, refreshCalendar, useCalendars, useEvents, type CalEvent, type Calendar, type ImportResult, type Share } from "./api";
import { EventDialog, type DialogState } from "./EventDialog";
import { browserZone, dayOf, daysCovered, fromZoned, inAllDayRow, layoutDay, parseDay, rangeOf, step, viewDays, zoned, type View } from "./model";

const hourHeight = 48;

function useStored<T extends string>(key: string, initial: T): [T, (v: T) => void] {
  const [value, setValue] = useState<T>(() => (localStorage.getItem(key) as T | null) ?? initial);
  return [value, (v: T) => {
    localStorage.setItem(key, v);
    setValue(v);
  }];
}

export function CalendarPage() {
  const { t, i18n } = useTranslation();
  const prefs = usePreferences();
  const tz = prefs.data?.time_zone || browserZone();
  const weekStart = weekStartOf(i18n.resolvedLanguage);
  const [view, setView] = useStored<View>("mailsail.calendar.view", "week");
  const [anchor, setAnchor] = useState(() => dayOf(new Date(), tz));
  const [hiddenRaw, setHiddenRaw] = useStored<string>("mailsail.calendar.hidden", "");
  const hidden = new Set(hiddenRaw.split(",").filter(Boolean));
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const calendars = useCalendars();
  const days = viewDays(view, anchor, weekStart);
  const range = rangeOf(days, tz);
  const events = useEvents(range.from, range.to);
  const today = dayOf(new Date(), tz);
  const byId = new Map((calendars.data ?? []).map((c) => [c.id, c]));
  const visible = (events.data ?? []).filter((e) => !hidden.has(e.calendar_id));

  const title = (() => {
    const mid = parseDay(view === "month" ? days[15]! : days[0]!);
    const d = new Date(Date.UTC(mid.year, mid.month - 1, mid.day, 12));
    if (view === "day") return new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "full", timeZone: "UTC" }).format(d);
    return new Intl.DateTimeFormat(i18n.resolvedLanguage, { year: "numeric", month: "long", timeZone: "UTC" }).format(d);
  })();

  const newAt = (key: string, minute?: number) => {
    const { year, month, day } = parseDay(key);
    if (minute === undefined) {
      const s = new Date(`${key}T00:00:00Z`);
      setDialog({ mode: "new", start: s, end: new Date(s.getTime() + 86_400_000), allDay: true });
      return;
    }
    const start = fromZoned({ year, month, day, hour: Math.floor(minute / 60), minute: minute % 60 }, tz);
    setDialog({ mode: "new", start, end: new Date(start.getTime() + 3_600_000), allDay: false });
  };

  const toggle = (id: string) => {
    const next = new Set(hidden);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setHiddenRaw([...next].join(","));
  };

  return (
    <div className="flex h-full min-h-0">
      <Sidebar calendars={calendars.data ?? []} hidden={hidden} onToggle={toggle} onNew={() => {
        const now = zoned(new Date(), tz);
        newAt(view === "month" || anchor !== today ? anchor : today, view === "month" && anchor !== today ? 9 * 60 : Math.min(23, now.hour + 1) * 60);
      }} />
      <main className="mx-2 mb-2 flex min-w-0 flex-1 flex-col overflow-hidden rounded-2xl bg-surface shadow-[0_1px_3px_rgba(15,23,42,0.05)] ring-1 ring-line/70 sm:mb-3 sm:ml-0 sm:mr-3 sm:rounded-3xl" aria-label={t("calendar.title")}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line-subtle px-5 py-3">
          <Button variant="secondary" size="sm" className="rounded-full px-3.5" onClick={() => setAnchor(today)}>
            {t("calendar.today")}
          </Button>
          <div className="flex items-center gap-0.5">
            <IconButton aria-label={t("calendar.previous")} onClick={() => setAnchor(step(view, anchor, -1))}>
              <ChevronLeft className="size-4" aria-hidden="true" />
            </IconButton>
            <IconButton aria-label={t("calendar.next")} onClick={() => setAnchor(step(view, anchor, 1))}>
              <ChevronRight className="size-4" aria-hidden="true" />
            </IconButton>
          </div>
          <h1 className="ml-1 flex-1 text-lg font-semibold tracking-tight text-ink">{title}</h1>
          <div role="group" aria-label={t("calendar.viewLabel")} className="flex rounded-full bg-surface-muted p-0.5">
            {(["day", "week", "month"] as const).map((v) => (
              <button
                key={v}
                type="button"
                aria-pressed={view === v}
                onClick={() => setView(v)}
                className={cx(
                  "rounded-full px-3.5 py-1 text-xs font-semibold transition-all",
                  view === v ? "bg-sail text-white shadow-2xs" : "text-text2 hover:text-ink",
                )}
              >
                {t(`calendar.view.${v}`)}
              </button>
            ))}
          </div>
        </div>
        {events.isError && (
          <div className="p-4">
            <Alert>{errorText(t, events.error)}</Alert>
          </div>
        )}
        {view === "month" ? (
          <MonthView days={days} month={parseDay(anchor).month} today={today} events={visible} tz={tz} byId={byId}
            onOpen={(e) => setDialog({ mode: "edit", event: e })}
            onNew={(k) => newAt(k)}
            onDay={(k) => {
              setAnchor(k);
              setView("day");
            }} />
        ) : (
          <TimeGrid days={days} today={today} events={visible} tz={tz} byId={byId} onOpen={(e) => setDialog({ mode: "edit", event: e })} onNew={newAt} />
        )}
      </main>
      {dialog && <EventDialog state={dialog} calendars={calendars.data ?? []} tz={tz} onClose={() => setDialog(null)} />}
    </div>
  );
}

function EventChip({ e, color, label, onOpen }: { e: CalEvent; color: string; label: string; onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={(ev) => {
        ev.stopPropagation();
        onOpen();
      }}
      title={e.summary}
      className={cx("flex w-full items-center gap-1.5 truncate rounded px-1.5 py-0.5 text-left text-xs text-ink hover:brightness-95", e.status === "CANCELLED" && "line-through opacity-60")}
      style={{ background: `${color}22` }}
    >
      <span className="size-1.5 shrink-0 rounded-full" style={{ background: color }} aria-hidden="true" />
      <span className="truncate">{label}</span>
    </button>
  );
}

function useTimeLabel() {
  const { i18n } = useTranslation();
  return (d: Date, tz: string) => new Intl.DateTimeFormat(i18n.resolvedLanguage, { timeStyle: "short", timeZone: tz || undefined }).format(d);
}

function MonthView(props: {
  days: string[];
  month: number;
  today: string;
  events: CalEvent[];
  tz: string;
  byId: Map<string, Calendar>;
  onOpen: (e: CalEvent) => void;
  onNew: (key: string) => void;
  onDay: (key: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const time = useTimeLabel();
  const { days, tz } = props;
  const perDay = useMemo(() => {
    const m = new Map<string, CalEvent[]>();
    for (const e of props.events) for (const k of daysCovered(e, tz)) m.set(k, [...(m.get(k) ?? []), e]);
    for (const list of m.values()) list.sort((a, b) => Number(b.all_day) - Number(a.all_day) || a.start.localeCompare(b.start));
    return m;
  }, [props.events, tz]);
  const weekdayName = new Intl.DateTimeFormat(i18n.resolvedLanguage, { weekday: "short", timeZone: "UTC" });
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="grid grid-cols-7 border-b border-line text-center text-xs font-semibold uppercase text-text2">
        {days.slice(0, 7).map((k) => (
          <div key={k} className="py-2">
            {weekdayName.format(new Date(`${k}T12:00:00Z`))}
          </div>
        ))}
      </div>
      <div className="grid min-h-0 flex-1 grid-cols-7 grid-rows-6" role="grid" aria-label={t("calendar.view.month")}>
        {days.map((k) => {
          const list = perDay.get(k) ?? [];
          const { month, day } = parseDay(k);
          return (
            <div
              key={k}
              role="gridcell"
              aria-label={k}
              onDoubleClick={() => props.onNew(k)}
              className={cx("flex min-h-0 flex-col gap-0.5 overflow-hidden border-b border-r border-line p-1", month !== props.month && "bg-ground/60")}
            >
              <button
                type="button"
                onClick={() => props.onDay(k)}
                className={cx("self-start rounded-full px-1.5 text-xs font-semibold", k === props.today ? "bg-sail text-white" : month !== props.month ? "text-slate-400" : "text-ink")}
              >
                {day}
              </button>
              {list.slice(0, 3).map((e) => (
                <EventChip
                  key={`${e.calendar_id}/${e.name}/${e.recurrence_id ?? ""}`}
                  e={e}
                  color={colorOf(props.byId.get(e.calendar_id))}
                  label={inAllDayRow(e, tz) ? e.summary || t("calendar.untitled") : `${time(new Date(e.start), tz)} ${e.summary || t("calendar.untitled")}`}
                  onOpen={() => props.onOpen(e)}
                />
              ))}
              {list.length > 3 && (
                <button type="button" className="self-start px-1.5 text-xs font-semibold text-sail-deep" onClick={() => props.onDay(k)}>
                  {t("calendar.more", { count: list.length - 3 })}
                </button>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

function TimeGrid(props: {
  days: string[];
  today: string;
  events: CalEvent[];
  tz: string;
  byId: Map<string, Calendar>;
  onOpen: (e: CalEvent) => void;
  onNew: (key: string, minute?: number) => void;
}) {
  const { t, i18n } = useTranslation();
  const time = useTimeLabel();
  const { days, tz } = props;
  const scroller = useRef<HTMLDivElement>(null);
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(id);
  }, []);
  useEffect(() => {
    scroller.current?.scrollTo({ top: 7.5 * hourHeight });
  }, []);
  const allDay = props.events.filter((e) => inAllDayRow(e, tz));
  const timed = props.events.filter((e) => !inAllDayRow(e, tz));
  const head = new Intl.DateTimeFormat(i18n.resolvedLanguage, { weekday: "short", timeZone: "UTC" });
  const hourFmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { hour: "numeric", timeZone: "UTC" });
  const nowParts = zoned(now, tz);
  const cols = { gridTemplateColumns: `56px repeat(${days.length}, minmax(0, 1fr))` };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="grid border-b border-line" style={cols}>
        <div />
        {days.map((k) => (
          <div key={k} className="flex flex-col items-center py-2 text-xs text-text2">
            <span className="font-semibold uppercase">{head.format(new Date(`${k}T12:00:00Z`))}</span>
            <span className={cx("mt-0.5 flex size-8 items-center justify-center rounded-full text-lg", k === props.today ? "bg-sail font-bold text-white" : "text-ink")}>
              {parseDay(k).day}
            </span>
          </div>
        ))}
      </div>
      <div className="grid border-b border-line" style={cols}>
        <div className="px-1 py-1 text-right text-[11px] text-text2">{t("calendar.allDay")}</div>
        {days.map((k) => (
          <div key={k} className="flex min-h-7 flex-col gap-0.5 border-l border-line p-0.5" onDoubleClick={() => props.onNew(k)}>
            {allDay
              .filter((e) => daysCovered(e, tz).includes(k))
              .map((e) => (
                <EventChip key={`${e.calendar_id}/${e.name}/${e.recurrence_id ?? ""}`} e={e} color={colorOf(props.byId.get(e.calendar_id))} label={e.summary || t("calendar.untitled")} onOpen={() => props.onOpen(e)} />
              ))}
          </div>
        ))}
      </div>
      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div className="relative grid" style={{ ...cols, height: 24 * hourHeight }}>
          <div className="relative">
            {Array.from({ length: 23 }, (_, h) => (
              <span key={h} className="absolute right-2 -translate-y-1/2 text-[11px] text-text2" style={{ top: (h + 1) * hourHeight }}>
                {hourFmt.format(new Date(Date.UTC(2000, 0, 1, h + 1)))}
              </span>
            ))}
          </div>
          {days.map((k) => (
            <div
              key={k}
              className="relative border-l border-line"
              aria-label={k}
              onClick={(e) => {
                const rect = e.currentTarget.getBoundingClientRect();
                const minute = Math.floor(((e.clientY - rect.top) / hourHeight) * 2) * 30;
                props.onNew(k, Math.max(0, Math.min(23 * 60 + 30, minute)));
              }}
            >
              {Array.from({ length: 24 }, (_, h) => (
                <div key={h} className="border-b border-line/70" style={{ height: hourHeight }} />
              ))}
              {k === props.today && (
                <div className="pointer-events-none absolute inset-x-0 z-10 flex items-center" style={{ top: ((nowParts.hour * 60 + nowParts.minute) / 60) * hourHeight }}>
                  <span className="-ml-1.5 size-2.5 shrink-0 rounded-full bg-sail" />
                  <span className="h-0.5 flex-1 bg-sail" />
                </div>
              )}
              {layoutDay(timed.filter((e) => daysCovered(e, tz).includes(k)), k, tz).map((p) => {
                const color = colorOf(props.byId.get(p.item.calendar_id));
                return (
                  <button
                    type="button"
                    key={`${p.item.calendar_id}/${p.item.name}/${p.item.recurrence_id ?? ""}`}
                    onClick={(ev) => {
                      ev.stopPropagation();
                      props.onOpen(p.item);
                    }}
                    className={cx("absolute overflow-hidden rounded-lg border-l-[3px] px-2 py-1 text-left text-xs leading-tight shadow-2xs transition-[filter] hover:brightness-95", p.item.status === "CANCELLED" && "line-through opacity-60")}
                    style={{
                      top: (p.top / 60) * hourHeight,
                      height: Math.max(20, (p.height / 60) * hourHeight - 2),
                      left: `calc(${(p.column / p.columns) * 100}% + 2px)`,
                      width: `calc(${100 / p.columns}% - 4px)`,
                      background: `${color}20`,
                      borderColor: color,
                    }}
                  >
                    <span className="block truncate font-semibold">{p.item.summary || t("calendar.untitled")}</span>
                    <span className="block truncate text-text2">
                      {time(new Date(p.item.start), tz)}
                      {p.item.location ? ` · ${p.item.location}` : ""}
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

function Sidebar({ calendars, hidden, onToggle, onNew }: { calendars: Calendar[]; hidden: Set<string>; onToggle: (id: string) => void; onNew: () => void }) {
  const { t } = useTranslation();
  const { navOpen } = useShell();
  const client = useQueryClient();
  const [dialog, setDialog] = useState<null | "create" | "subscribe" | { share: Calendar } | { edit: Calendar }>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [importTo, setImportTo] = useState("");
  const writable = calendars.filter((c) => c.access !== "read" && !c.source_url);
  const permission = typeof Notification === "undefined" ? "unsupported" : Notification.permission;
  const [, rerender] = useState(0);

  const importFile = async (file: File) => {
    setNotice(null);
    setError(null);
    const target = importTo || writable.find((c) => c.is_default)?.id;
    if (!target) return;
    try {
      const res = await api<ImportResult>("POST", `/calendars/${target}/import`, file);
      setNotice(t("calendar.imported", { created: res.created, updated: res.updated, skipped: res.skipped }));
      refreshCalendar(client);
    } catch (err) {
      setError(errorText(t, err));
    }
  };

  const groups: [string, Calendar[]][] = [
    [t("calendar.mine"), calendars.filter((c) => c.access === "owner" && !c.source_url)],
    [t("calendar.shared"), calendars.filter((c) => c.access !== "owner")],
    [t("calendar.subscribed"), calendars.filter((c) => c.access === "owner" && !!c.source_url)],
  ];
  if (!navOpen) {
    return (
      <aside className="flex w-16 shrink-0 flex-col items-center gap-2 pb-3 pt-1" aria-label={t("calendar.calendars")}>
        <button
          type="button"
          onClick={onNew}
          aria-label={t("calendar.newEvent")}
          title={t("calendar.newEvent")}
          className="flex size-11 items-center justify-center rounded-2xl bg-sail-soft text-blue-950 shadow-xs transition-colors hover:bg-blue-200"
        >
          <Plus className="size-5" aria-hidden="true" />
        </button>
      </aside>
    );
  }

  return (
    <aside className="flex w-[240px] shrink-0 flex-col gap-5 overflow-y-auto overscroll-contain px-3 pb-4 pt-1" aria-label={t("calendar.calendars")}>
      <button
        type="button"
        onClick={onNew}
        className="flex h-11 w-fit items-center gap-2.5 rounded-2xl bg-sail-soft px-4 text-sm font-semibold text-blue-950 shadow-xs transition-all hover:bg-blue-200 hover:shadow-sm"
      >
        <Plus className="size-4" aria-hidden="true" />
        {t("calendar.newEvent")}
      </button>
      {groups.map(([label, list]) =>
        list.length === 0 ? null : (
          <section key={label} className="flex flex-col gap-1">
            <h2 className="px-1 text-xs font-semibold uppercase tracking-wide text-text2">{label}</h2>
            {list.map((c) => (
              <div key={c.id} className="group flex items-center gap-2 rounded-button px-1 py-1 hover:bg-card">
                <Checkbox
                  checked={!hidden.has(c.id)}
                  onCheckedChange={() => onToggle(c.id)}
                  aria-label={c.name}
                  style={{ borderColor: colorOf(c), backgroundColor: hidden.has(c.id) ? undefined : colorOf(c) }}
                />
                <button type="button" className="min-w-0 flex-1 truncate text-left text-sm" onClick={() => setDialog(c.access === "owner" ? { edit: c } : null)} title={c.fetch_error || c.name}>
                  {c.name}
                  {c.access !== "owner" && <span className="ml-1 text-xs text-text2">({c.owner_name || c.owner_email})</span>}
                  {c.fetch_error && <span className="ml-1 text-xs text-danger">!</span>}
                </button>
                {c.access === "owner" && !c.source_url && (
                  <button type="button" className="hidden text-xs font-semibold text-sail-deep group-hover:block" onClick={() => setDialog({ share: c })}>
                    {t("calendar.share")}
                  </button>
                )}
              </div>
            ))}
          </section>
        ),
      )}
      <div className="flex flex-col gap-1.5">
        <Button variant="secondary" size="sm" onClick={() => setDialog("create")}>
          {t("calendar.create")}
        </Button>
        <Button variant="secondary" size="sm" onClick={() => setDialog("subscribe")}>
          {t("calendar.subscribe")}
        </Button>
        {writable.length > 1 && (
          <Select className="h-9 w-full" aria-label={t("calendar.importInto")} value={importTo} onChange={(e) => setImportTo(e.target.value)}>
            {writable.map((c) => (
              <option key={c.id} value={c.is_default && !importTo ? "" : c.id}>
                {c.name}
              </option>
            ))}
          </Select>
        )}
        <Button variant="secondary" size="sm" onClick={() => fileInput.current?.click()}>
          {t("calendar.import")}
        </Button>
        <input
          ref={fileInput}
          id="calendar-import-file"
          type="file"
          accept=".ics,text/calendar"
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
      <div className="mt-auto text-[13px] text-text2">
        {permission === "default" && (
          <Button variant="ghost" size="sm" onClick={() => void Notification.requestPermission().then(() => rerender((n) => n + 1))}>
            {t("calendar.notifications.enable")}
          </Button>
        )}
        {permission === "granted" && <p>{t("calendar.notifications.on")}</p>}
        {permission === "denied" && <p>{t("calendar.notifications.blocked")}</p>}
      </div>
      {dialog === "create" && <CalendarForm onClose={() => setDialog(null)} />}
      {dialog === "subscribe" && <SubscribeForm onClose={() => setDialog(null)} />}
      {dialog && typeof dialog === "object" && "edit" in dialog && <CalendarForm calendar={dialog.edit} onClose={() => setDialog(null)} />}
      {dialog && typeof dialog === "object" && "share" in dialog && <ShareForm calendar={dialog.share} onClose={() => setDialog(null)} />}
    </aside>
  );
}

const palette = ["#2563eb", "#16a34a", "#dc2626", "#d97706", "#7c3aed", "#db2777", "#0891b2", "#475569"];

function CalendarForm({ calendar, onClose }: { calendar?: Calendar; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState(calendar?.name ?? "");
  const [color, setColor] = useState(colorOf(calendar));
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      refreshCalendar(client);
      onClose();
    } catch (err) {
      setError(errorText(t, err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title={calendar ? t("calendar.settings") : t("calendar.create")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void run(() => (calendar ? api("PATCH", `/calendars/${calendar.id}`, { name, color }) : api("POST", "/calendars", { name, color })));
        }}
      >
        <Alert>{error}</Alert>
        <TextField label={t("common.name")} value={name} required onChange={(e) => setName(e.target.value)} autoFocus />
        <fieldset className="flex flex-wrap gap-2">
          <legend className="mb-1.5 text-[13px] font-semibold">{t("calendar.color")}</legend>
          {palette.map((c) => (
            <button
              key={c}
              type="button"
              aria-label={c}
              aria-pressed={color === c}
              onClick={() => setColor(c)}
              className={cx("size-7 rounded-full", color === c && "ring-2 ring-ink ring-offset-2")}
              style={{ background: c }}
            />
          ))}
        </fieldset>
        {calendar?.source_url && (
          <p className="break-all text-[13px] text-text2">
            {calendar.source_url}
            {calendar.fetch_error && <span className="mt-1 block text-danger">{calendar.fetch_error}</span>}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-2">
          {calendar && !calendar.is_default && (
            <Button variant="danger" onClick={() => void run(() => api("DELETE", `/calendars/${calendar.id}`))} disabled={busy}>
              {t("common.delete")}
            </Button>
          )}
          {calendar?.source_url && (
            <Button variant="secondary" onClick={() => void run(() => api("POST", `/calendars/${calendar.id}/refresh`))} disabled={busy}>
              {t("calendar.refresh")}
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
    </Modal>
  );
}

function SubscribeForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [url, setUrl] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <Modal title={t("calendar.subscribe")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          setError(null);
          api<Calendar>("POST", "/calendars/subscriptions", { url, name })
            .then((c) => {
              refreshCalendar(client);
              if (c.fetch_error) setError(t("calendar.subscribeFailed", { reason: c.fetch_error }));
              else onClose();
            })
            .catch((err: unknown) => setError(errorText(t, err)))
            .finally(() => setBusy(false));
        }}
      >
        <p className="text-sm text-text2">{t("calendar.subscribeHint")}</p>
        <Alert>{error}</Alert>
        <TextField label={t("calendar.subscribeUrl")} value={url} required onChange={(e) => setUrl(e.target.value)} placeholder="webcal://…" autoFocus />
        <TextField label={t("common.name")} value={name} onChange={(e) => setName(e.target.value)} />
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={busy}>
            {t("calendar.subscribe")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function ShareForm({ calendar, onClose }: { calendar: Calendar; onClose: () => void }) {
  const { t } = useTranslation();
  const [shares, setShares] = useState<Share[] | null>(null);
  const [email, setEmail] = useState("");
  const [access, setAccess] = useState<"read" | "write">("read");
  const [error, setError] = useState<string | null>(null);
  const load = () =>
    api<Share[]>("GET", `/calendars/${calendar.id}/shares`)
      .then(setShares)
      .catch((err: unknown) => setError(errorText(t, err)));
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [calendar.id]);
  const act = (fn: () => Promise<unknown>) => {
    setError(null);
    fn()
      .then(load)
      .catch((err: unknown) => setError(errorText(t, err)));
  };
  return (
    <Modal title={t("calendar.shareTitle", { name: calendar.name })} onClose={onClose}>
      <div className="flex flex-col gap-4">
        <Alert>{error}</Alert>
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            act(() => api("POST", `/calendars/${calendar.id}/shares`, { email, access }).then(() => setEmail("")));
          }}
        >
          <TextField label={t("calendar.shareWith")} type="email" value={email} required onChange={(e) => setEmail(e.target.value)} />
          <SelectField label={t("calendar.access")} value={access} onChange={(e) => setAccess(e.target.value as "read" | "write")}>
            <option value="read">{t("calendar.accessRead")}</option>
            <option value="write">{t("calendar.accessWrite")}</option>
          </SelectField>
          <Button type="submit">{t("calendar.share")}</Button>
        </form>
        <ul className="flex flex-col gap-2 text-sm" aria-label={t("calendar.sharedWith")}>
          {(shares ?? []).map((s) => (
            <li key={s.user_id} className="flex items-center gap-2">
              <span className="min-w-0 flex-1 truncate">{s.display_name || s.email}</span>
              <span className="text-xs text-text2">{s.access === "write" ? t("calendar.accessWrite") : t("calendar.accessRead")}</span>
              <Button variant="ghost" size="sm" onClick={() => act(() => api("DELETE", `/calendars/${calendar.id}/shares/${s.user_id}`))}>
                {t("common.remove")}
              </Button>
            </li>
          ))}
        </ul>
      </div>
    </Modal>
  );
}
