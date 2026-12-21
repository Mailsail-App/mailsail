import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../api";
import { Alert, Button, Chip, Modal, SelectField, TextField, textareaClass, type ChipTone } from "../ui";
import { AvailabilityPanel } from "./Availability";
import { colorOf, eventPath, refreshCalendar, type CalEvent, type Calendar, type EventInput } from "./api";
import { addDays, fromLocalInput, localInput, repeatOf, ruleOf, type Repeat } from "./model";
import { Checkbox } from "@/components/ui/checkbox";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Textarea } from "@/components/ui/textarea";

/** What the dialog opens on: a new event's suggested time, or an occurrence. */
export type DialogState =
  | { mode: "new"; start: Date; end: Date; allDay: boolean; calendarId?: string }
  | { mode: "edit"; event: CalEvent };

const reminderChoices = [-1, 0, 5, 10, 30, 60, 1440];
const statusTone: Record<string, ChipTone> = { ACCEPTED: "pass", DECLINED: "missing", TENTATIVE: "mismatch" };

const zoneList: string[] = (() => {
  try {
    return Intl.supportedValuesOf("timeZone");
  } catch {
    return [];
  }
})();

export function EventDialog({ state, calendars, tz, onClose }: { state: DialogState; calendars: Calendar[]; tz: string; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const client = useQueryClient();
  const event = state.mode === "edit" ? state.event : null;
  const writable = calendars.filter((c) => c.access !== "read" && !c.source_url);
  const calendar = calendars.find((c) => c.id === event?.calendar_id);
  const readOnly = !!event && (event.read_only || !writable.some((c) => c.id === event.calendar_id));

  const zone = event?.time_zone && zoneList.includes(event.time_zone) ? event.time_zone : tz;
  const initialStart = event ? new Date(event.start) : (state as { start: Date }).start;
  const initialEnd = event ? new Date(event.end) : (state as { end: Date }).end;
  const allDayInit = event ? event.all_day : (state as { allDay: boolean }).allDay;

  const [summary, setSummary] = useState(event?.summary ?? "");
  const [calendarId, setCalendarId] = useState<string>(
    event?.calendar_id ?? (state.mode === "new" ? state.calendarId : undefined) ?? writable.find((c) => c.is_default)?.id ?? writable[0]?.id ?? "",
  );
  const [allDay, setAllDay] = useState(allDayInit);
  const [timeZone, setTimeZone] = useState(zone);
  const [start, setStart] = useState(allDayInit ? (event?.start ?? initialStart.toISOString()).slice(0, 10) : localInput(initialStart, zone));
  const [end, setEnd] = useState(allDayInit ? addDays((event?.end ?? initialEnd.toISOString()).slice(0, 10), -1) : localInput(initialEnd, zone));
  const [repeat, setRepeat] = useState<Repeat>(repeatOf(event?.rrule ?? ""));
  const [location, setLocation] = useState(event?.location ?? "");
  const [description, setDescription] = useState(event?.description ?? "");
  const organizer = event?.organizer?.email;
  const [guests, setGuests] = useState((event?.attendees ?? []).filter((a) => a.email !== organizer).map((a) => a.email).join(", "));
  const [reminder, setReminder] = useState(event ? (event.alarms[0] ?? -1) : 10);
  const [scope, setScope] = useState<"this" | "all">("this");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const occurrence = !!event?.recurring && !!event.recurrence_id;

  const switchAllDay = (on: boolean) => {
    setAllDay(on);
    if (on) {
      setStart(start.slice(0, 10));
      setEnd(end.slice(0, 10) < start.slice(0, 10) ? start.slice(0, 10) : end.slice(0, 10));
    } else {
      setStart(`${start.slice(0, 10)}T09:00`);
      setEnd(`${start.slice(0, 10)}T10:00`);
    }
  };

  const guestList = guests
    .split(/[,;\s]+/)
    .map((g) => g.trim())
    .filter(Boolean);
  const me = organizer ?? calendars.find((c) => c.id === calendarId)?.owner_email ?? "";
  // The zone field is typed in: until it names a zone, the panel waits.
  const zoneOK = validZone(timeZone);
  const startAt = allDay || !zoneOK ? new Date(NaN) : fromLocalInput(start, timeZone);
  const endAt = allDay || !zoneOK ? new Date(NaN) : fromLocalInput(end, timeZone);

  const input = (): EventInput => {
    let s: Date;
    let e: Date;
    if (allDay) {
      s = new Date(`${start}T00:00:00Z`);
      e = new Date(`${addDays(end < start ? start : end, 1)}T00:00:00Z`);
    } else {
      s = fromLocalInput(start, timeZone);
      e = fromLocalInput(end, timeZone);
    }
    if (event && occurrence && scope === "all" && event.series_start) {
      // Shift the whole series by how much this occurrence moved.
      const delta = s.getTime() - new Date(event.start).getTime();
      const length = e.getTime() - s.getTime();
      s = new Date(new Date(event.series_start).getTime() + delta);
      e = new Date(s.getTime() + length);
    }
    return {
      summary: summary.trim(),
      location,
      description,
      start: s.toISOString(),
      end: e.toISOString(),
      all_day: allDay,
      time_zone: allDay ? "" : timeZone,
      rrule: ruleOf(repeat, event?.rrule ?? ""),
      attendees: guestList.map((email) => ({ email })),
      alarms: reminder < 0 ? [] : [reminder],
    };
  };

  const save = async () => {
    setError(null);
    setBusy(true);
    try {
      if (!event) {
        await api("POST", `/calendars/${calendarId}/events`, input());
      } else {
        await api("PATCH", eventPath(event, occurrence && scope === "this" ? event.recurrence_id : undefined), input());
      }
      refreshCalendar(client);
      onClose();
    } catch (err) {
      setError(errorText(t, err));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!event) return;
    setError(null);
    setBusy(true);
    try {
      await api("DELETE", eventPath(event, occurrence && scope === "this" ? event.recurrence_id : undefined));
      refreshCalendar(client);
      onClose();
    } catch (err) {
      setError(errorText(t, err));
    } finally {
      setBusy(false);
    }
  };

  const when = (() => {
    if (!event) return "";
    const s = new Date(event.start);
    const e = new Date(event.end);
    if (event.all_day) {
      const f = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "full", timeZone: "UTC" });
      const last = new Date(e.getTime() - 86_400_000);
      return last > s ? `${f.format(s)} – ${f.format(last)}` : f.format(s);
    }
    const f = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "full", timeStyle: "short", timeZone: tz || undefined });
    const g = new Intl.DateTimeFormat(i18n.resolvedLanguage, { timeStyle: "short", timeZone: tz || undefined });
    return `${f.format(s)} – ${g.format(e)}`;
  })();

  if (readOnly && event) {
    return (
      <Modal title={event.summary || t("calendar.untitled")} onClose={onClose}>
        <div className="flex flex-col gap-3 text-sm">
          <p className="flex items-center gap-2">
            <span className="size-2.5 rounded-full" style={{ background: colorOf(calendar) }} aria-hidden="true" />
            {calendar?.name}
          </p>
          <p>{when}</p>
          {event.location && <p>{event.location}</p>}
          {event.description && <p className="whitespace-pre-wrap text-text2">{event.description}</p>}
          <Attendees event={event} />
          <div className="mt-2 flex justify-end">
            <Button variant="secondary" onClick={onClose}>
              {t("common.close")}
            </Button>
          </div>
        </div>
      </Modal>
    );
  }

  return (
    <Modal title={event ? t("calendar.editEvent") : t("calendar.newEvent")} onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Alert>{error}</Alert>
        <TextField label={t("calendar.field.title")} value={summary} onChange={(e) => setSummary(e.target.value)} autoFocus />
        {!event && writable.length > 1 && (
          <SelectField label={t("calendar.field.calendar")} value={calendarId} onChange={(e) => setCalendarId(e.target.value)}>
            {writable.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
        )}
        <label className="flex items-center gap-2 text-sm">
          <Checkbox checked={allDay} onCheckedChange={(v) => switchAllDay(v)} />
          {t("calendar.field.allDay")}
        </label>
        <div className="grid grid-cols-2 gap-3">
          <TextField label={t("calendar.field.start")} type={allDay ? "date" : "datetime-local"} value={start} required onChange={(e) => setStart(e.target.value)} />
          <TextField label={t("calendar.field.end")} type={allDay ? "date" : "datetime-local"} value={end} required onChange={(e) => setEnd(e.target.value)} />
        </div>
        {!allDay && (
          <TextField label={t("calendar.field.timeZone")} list="mailsail-zones" value={timeZone} onChange={(e) => setTimeZone(e.target.value)} />
        )}
        <datalist id="mailsail-zones">
          {zoneList.map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
        {!(occurrence && scope === "this") && (
          <SelectField label={t("calendar.field.repeat")} value={repeat} onChange={(e) => setRepeat(e.target.value as Repeat)}>
            <option value="">{t("calendar.repeat.none")}</option>
            <option value="DAILY">{t("calendar.repeat.daily")}</option>
            <option value="WEEKDAYS">{t("calendar.repeat.weekdays")}</option>
            <option value="WEEKLY">{t("calendar.repeat.weekly")}</option>
            <option value="MONTHLY">{t("calendar.repeat.monthly")}</option>
            <option value="YEARLY">{t("calendar.repeat.yearly")}</option>
            {repeatOf(event?.rrule ?? "") === "custom" && <option value="custom">{t("calendar.repeat.custom")}</option>}
          </SelectField>
        )}
        <TextField label={t("calendar.field.location")} value={location} onChange={(e) => setLocation(e.target.value)} />
        <TextField
          label={t("calendar.field.guests")}
          hint={t("calendar.field.guestsHint")}
          value={guests}
          onChange={(e) => setGuests(e.target.value)}
          placeholder="name@example.com"
        />
        {event && <Attendees event={event} />}
        {!allDay && zoneOK && (
          <AvailabilityPanel
            organizer={me}
            guests={guestList}
            start={startAt}
            end={endAt}
            timeZone={timeZone}
            skipUid={event?.uid}
            onAddGuest={(email) => setGuests((g) => (g.trim() ? `${g.trim().replace(/,$/, "")}, ${email}` : email))}
            onMove={(s, e) => {
              setStart(localInput(s, timeZone));
              setEnd(localInput(e, timeZone));
            }}
          />
        )}
        <SelectField label={t("calendar.field.reminder")} value={reminder} onChange={(e) => setReminder(Number(e.target.value))}>
          {reminderChoices.map((m) => (
            <option key={m} value={m}>
              {m < 0 ? t("calendar.reminder.none") : m === 0 ? t("calendar.reminder.atStart") : m < 60 ? t("calendar.reminder.minutes", { count: m }) : m < 1440 ? t("calendar.reminder.hours", { count: m / 60 }) : t("calendar.reminder.days", { count: m / 1440 })}
            </option>
          ))}
          {event && event.alarms[0] !== undefined && !reminderChoices.includes(event.alarms[0]) && (
            <option value={event.alarms[0]}>{t("calendar.reminder.minutes", { count: event.alarms[0] })}</option>
          )}
        </SelectField>
        <label className="flex flex-col gap-1.5 text-[13px] font-semibold">
          {t("calendar.field.description")}
          <Textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={3} className={textareaClass} />
        </label>
        {occurrence && (
          <fieldset className="flex flex-col gap-1.5 text-sm">
            <legend className="mb-1 text-[13px] font-semibold">{t("calendar.scope.label")}</legend>
            <RadioGroup value={scope} onValueChange={(v) => setScope(v as typeof scope)} className="gap-1.5">
              <label className="flex items-center gap-2">
                <RadioGroupItem value="this" />
                {t("calendar.scope.this")}
              </label>
              <label className="flex items-center gap-2">
                <RadioGroupItem value="all" />
                {t("calendar.scope.all")}
              </label>
            </RadioGroup>
          </fieldset>
        )}
        <div className="mt-1 flex flex-wrap items-center gap-2">
          {event && (
            <Button variant="danger" onClick={() => void remove()} disabled={busy}>
              {t("common.delete")}
            </Button>
          )}
          <span className="flex-1" />
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={busy} disabled={!calendarId}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function validZone(tz: string): boolean {
  try {
    new Intl.DateTimeFormat("en", { timeZone: tz });
    return true;
  } catch {
    return false;
  }
}

function Attendees({ event }: { event: CalEvent }) {
  const { t } = useTranslation();
  if (event.attendees.length === 0) return null;
  return (
    <ul className="flex flex-col gap-1.5 text-sm" aria-label={t("calendar.attendees")}>
      {event.attendees.map((a) => (
        <li key={a.email} className="flex items-center justify-between gap-2">
          <span className="truncate">
            {a.name || a.email}
            {a.email === event.organizer?.email && <span className="ml-1.5 text-xs text-text2">{t("calendar.organizer")}</span>}
          </span>
          <Chip tone={statusTone[a.status ?? ""] ?? "neutral"}>{t(`calendar.partstat.${(a.status || "NEEDS-ACTION").replace("-", "_")}`, { defaultValue: a.status })}</Chip>
        </li>
      ))}
    </ul>
  );
}
