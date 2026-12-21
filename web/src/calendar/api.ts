import { useQuery, type QueryClient } from "@tanstack/react-query";

import { api } from "../api";

export interface Calendar {
  id: string;
  owner_id: string;
  owner_email: string;
  owner_name: string;
  slug: string;
  name: string;
  description: string;
  color: string;
  time_zone: string;
  is_default: boolean;
  source_url?: string;
  fetched_at?: string;
  fetch_error?: string;
  access: "owner" | "write" | "read";
}

export interface Person {
  email: string;
  name?: string;
  status?: string;
}

export interface CalEvent {
  calendar_id: string;
  name: string;
  uid: string;
  etag: string;
  recurrence_id?: string;
  start: string;
  end: string;
  all_day: boolean;
  time_zone: string;
  summary: string;
  location: string;
  description: string;
  status: string;
  recurring: boolean;
  rrule?: string;
  series_start?: string;
  organizer?: Person;
  attendees: Person[];
  alarms: number[];
  read_only: boolean;
}

export interface EventInput {
  summary: string;
  location: string;
  description: string;
  start: string;
  end: string;
  all_day: boolean;
  time_zone: string;
  rrule: string;
  attendees: Person[];
  alarms: number[];
}

export interface Invitation {
  method: "REQUEST" | "REPLY" | "CANCEL";
  uid: string;
  summary: string;
  location: string;
  description: string;
  start: string | null;
  end: string | null;
  all_day: boolean;
  time_zone: string;
  recurring: boolean;
  organizer: Person;
  attendees: Person[];
  me: string;
  status: string;
  in_calendar: boolean;
  calendar_id: string | null;
  cancelled: boolean;
  outdated: boolean;
  reply?: Person;
}

export interface Share {
  user_id: string;
  email: string;
  display_name: string;
  access: "read" | "write";
}

export interface ImportResult {
  created: number;
  updated: number;
  skipped: number;
}

export const calendarsKey = ["calendars"] as const;
export const eventsKey = ["calendar-events"] as const;

export function useCalendars() {
  return useQuery({ queryKey: calendarsKey, queryFn: () => api<Calendar[]>("GET", "/calendars") });
}

export function useEvents(from: Date, to: Date) {
  return useQuery({
    queryKey: [...eventsKey, from.toISOString(), to.toISOString()],
    queryFn: () => api<CalEvent[]>("GET", `/calendars/events?from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}`),
    placeholderData: (prev) => prev,
  });
}

export function refreshCalendar(client: QueryClient) {
  void client.invalidateQueries({ queryKey: eventsKey });
  void client.invalidateQueries({ queryKey: calendarsKey });
}

export function eventPath(e: { calendar_id: string; name: string }, recurrenceId?: string) {
  const q = recurrenceId ? `?recurrence_id=${encodeURIComponent(recurrenceId)}` : "";
  return `/calendars/${e.calendar_id}/events/${encodeURIComponent(e.name)}${q}`;
}

/** The calendar's colour without the alpha some clients add. */
export function colorOf(c: Calendar | undefined): string {
  return (c?.color || "#2563eb").slice(0, 7);
}

/** A meeting room: inviting its address books it. */
export interface Room {
  id: string;
  address: string;
  name: string;
  capacity: number;
  location: string;
  description: string;
  created_at: string;
}

export type RoomInput = Pick<Room, "address" | "name" | "capacity" | "location" | "description">;

export const roomsKey = ["calendar", "rooms"] as const;

export function useRooms() {
  return useQuery({ queryKey: roomsKey, queryFn: () => api<Room[]>("GET", "/calendar/rooms"), staleTime: 60_000 });
}

/** When one person or room is busy; an address outside the workspace is "unknown". */
export interface Availability {
  email: string;
  kind: "person" | "room" | "unknown";
  name?: string;
  busy: { start: string; end: string }[];
}

/** Asks when people and rooms are busy, leaving out the event being edited. */
export function freeBusy(emails: string[], from: Date, to: Date, skipUid?: string) {
  return api<Availability[]>("POST", "/calendar/free-busy", { emails, from: from.toISOString(), to: to.toISOString(), skip_uid: skipUid ?? "" });
}
