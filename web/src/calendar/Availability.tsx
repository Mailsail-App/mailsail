import { useQuery } from "@tanstack/react-query";
import { CalendarSearch, DoorOpen } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { errorText } from "../api";
import { Button, Chip, SelectField } from "../ui";
import { freeBusy, useRooms, type Availability } from "./api";
import { addDays, findSlot, fromLocalInput, overlaps, type Busy } from "./model";

/** The hours the timeline shows, in the event's zone. */
const VIEW = { from: 7, to: 21 };
/** How far ahead "find a time" looks. */
const SEARCH_DAYS = 14;

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

/**
 * The scheduling assistant under an event's guests: a room picker, when
 * each guest and room is busy on the event's day, and the next time that
 * suits everyone. It shows times only; nobody sees what others' events are.
 */
export function AvailabilityPanel({
  organizer,
  guests,
  start,
  end,
  timeZone,
  skipUid,
  onAddGuest,
  onMove,
}: {
  organizer: string;
  guests: string[];
  start: Date;
  end: Date;
  timeZone: string;
  skipUid?: string;
  onAddGuest: (email: string) => void;
  onMove: (start: Date, end: Date) => void;
}) {
  const { t, i18n } = useTranslation();
  const rooms = useRooms();
  const [searching, setSearching] = useState(false);
  // The question "find a time" found nothing for, so a new one clears it.
  const [notFoundFor, setNotFoundFor] = useState("");
  const [searchError, setSearchError] = useState<string | null>(null);

  const valid = !Number.isNaN(start.getTime()) && !Number.isNaN(end.getTime()) && end > start;
  const people = [...new Set([organizer, ...guests].map((e) => e.toLowerCase()).filter(Boolean))];
  const day = valid ? new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(start) : "";
  const asked = useDebounced(people.join(","), 400);
  const list = asked ? asked.split(",") : [];

  const viewFrom = day ? fromLocalInput(`${day}T${String(VIEW.from).padStart(2, "0")}:00`, timeZone) : new Date(0);
  const viewTo = day ? fromLocalInput(`${day}T${VIEW.to}:00`, timeZone) : new Date(0);
  const fb = useQuery({
    queryKey: ["calendar", "free-busy", asked, day, timeZone, skipUid ?? ""],
    queryFn: () => freeBusy(list, fromLocalInput(`${day}T00:00`, timeZone), fromLocalInput(`${addDays(day, 1)}T00:00`, timeZone), skipUid),
    enabled: valid && list.length > 0 && guests.length + (rooms.data?.length ?? 0) > 0,
    staleTime: 30_000,
  });

  const question = `${asked}|${day}|${end.getTime() - start.getTime()}`;
  const notFound = notFoundFor === question;

  const roomChoices = (rooms.data ?? []).filter((r) => !people.includes(r.address));
  const rows = fb.data ?? [];
  const known = rows.filter((a) => a.kind !== "unknown");
  const clashing = valid ? known.filter((a) => overlaps(a.busy, start, end)) : [];

  if (guests.length === 0 && (rooms.data?.length ?? 0) === 0) return null;

  const findTime = async () => {
    setSearching(true);
    setNotFoundFor("");
    setSearchError(null);
    try {
      const minutes = Math.round((end.getTime() - start.getTime()) / 60_000);
      const from = new Date(Math.max(start.getTime(), Date.now()));
      const until = new Date(from.getTime() + SEARCH_DAYS * 86_400_000);
      const answer = await freeBusy(list, from, until, skipUid);
      const busy: Busy[] = answer.filter((a) => a.kind !== "unknown").flatMap((a) => a.busy);
      // Not the slot it is already in: the next one that suits everyone.
      const slot = findSlot(busy, clashing.length > 0 ? from : new Date(from.getTime() + 30 * 60_000), until, minutes, timeZone);
      if (slot) onMove(slot, new Date(slot.getTime() + minutes * 60_000));
      else setNotFoundFor(question);
    } catch (err) {
      setSearchError(errorText(t, err));
    } finally {
      setSearching(false);
    }
  };

  const span = viewTo.getTime() - viewFrom.getTime();
  const pos = (d: Date) => Math.min(100, Math.max(0, ((d.getTime() - viewFrom.getTime()) / span) * 100));
  const hourFmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { hour: "numeric", timeZone });
  const ticks = [VIEW.from, 10, 13, 16, 19].map((h) => fromLocalInput(`${day}T${String(h).padStart(2, "0")}:00`, timeZone));

  return (
    <section className="flex flex-col gap-3 rounded-2xl border border-line-subtle p-3" aria-label={t("calendar.availability.title")}>
      {roomChoices.length > 0 && (
        <SelectField
          label={t("calendar.availability.addRoom")}
          value=""
          onChange={(e) => {
            if (e.target.value) onAddGuest(e.target.value);
          }}
        >
          <option value="">{t("calendar.availability.chooseRoom")}</option>
          {roomChoices.map((r) => (
            <option key={r.id} value={r.address}>
              {[r.name, r.capacity > 0 ? t("rooms.seats", { count: r.capacity }) : "", r.location].filter(Boolean).join(" · ")}
            </option>
          ))}
        </SelectField>
      )}
      {valid && guests.length > 0 && (
        <>
          <div className="flex items-center justify-between gap-2">
            <p className="text-[13px] font-semibold">{t("calendar.availability.title")}</p>
            {fb.isSuccess && known.length > 0 && (
              <Chip tone={clashing.length > 0 ? "missing" : "pass"}>
                {clashing.length > 0 ? t("calendar.availability.clashes", { count: clashing.length }) : t("calendar.availability.allFree")}
              </Chip>
            )}
          </div>
          {fb.isError ? (
            <p className="text-xs text-danger">{errorText(t, fb.error)}</p>
          ) : (
            <div className="flex flex-col gap-1.5" aria-busy={fb.isFetching}>
              <div className="relative ml-[38%] h-3 text-[10px] text-text2" aria-hidden="true">
                {ticks.map((d) => (
                  <span key={d.getTime()} className="absolute -translate-x-1/2" style={{ left: `${pos(d)}%` }}>
                    {hourFmt.format(d)}
                  </span>
                ))}
              </div>
              {rows.map((a) => (
                <Row key={a.email} a={a} pos={pos} start={start} end={end} />
              ))}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="sm" busy={searching} disabled={known.length === 0} onClick={() => void findTime()}>
              <CalendarSearch className="size-4" aria-hidden="true" />
              {t("calendar.availability.findTime")}
            </Button>
            {notFound && <span className="text-xs text-text2">{t("calendar.availability.noTime", { count: SEARCH_DAYS })}</span>}
            {searchError && <span className="text-xs text-danger">{searchError}</span>}
          </div>
          <p className="text-xs text-text2">{t("calendar.availability.hint")}</p>
        </>
      )}
    </section>
  );
}

function Row({ a, pos, start, end }: { a: Availability; pos: (d: Date) => number; start: Date; end: Date }) {
  const { t } = useTranslation();
  const busyNow = a.kind !== "unknown" && overlaps(a.busy, start, end);
  const label = a.name || a.email;
  return (
    <div className="flex items-center gap-2 text-xs">
      <span className="flex w-[38%] min-w-0 items-center gap-1.5" title={a.email}>
        {a.kind === "room" && <DoorOpen className="size-3.5 shrink-0 text-text2" aria-hidden="true" />}
        <span className={busyNow ? "truncate text-danger" : "truncate"}>{label}</span>
      </span>
      {a.kind === "unknown" ? (
        <span className="flex-1 text-text2">{t("calendar.availability.unknown")}</span>
      ) : (
        <span
          className="relative h-4 flex-1 overflow-hidden rounded bg-surface-muted"
          role="img"
          aria-label={busyNow ? t("calendar.availability.busyLabel", { name: label }) : t("calendar.availability.freeLabel", { name: label })}
        >
          {a.busy.map((b) => {
            const l = pos(new Date(b.start));
            const r = pos(new Date(b.end));
            return r > l ? <span key={b.start} className="absolute inset-y-0 bg-text2/40" style={{ left: `${l}%`, width: `${r - l}%` }} /> : null;
          })}
          <span
            className={busyNow ? "absolute inset-y-0 border-2 border-danger" : "absolute inset-y-0 border-2 border-accent"}
            style={{ left: `${pos(start)}%`, width: `${Math.max(0.5, pos(end) - pos(start))}%` }}
          />
        </span>
      )}
    </div>
  );
}
