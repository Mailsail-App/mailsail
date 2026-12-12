/** A weekly stretch of availability: day 0 is Sunday; times are "HH:MM", the end may be "24:00". */
export interface Rule {
  day: number;
  start: string;
  end: string;
}

export interface Question {
  id: string;
  label: string;
  required: boolean;
  multiline: boolean;
}

/** A kind of meeting people can book, as its owner edits it. */
export interface TypeInput {
  calendar_id?: string;
  slug: string;
  name: string;
  description: string;
  location: string;
  /** Minutes. */
  duration: number;
  /** Minutes between start times; 0 for the duration. */
  interval: number;
  time_zone: string;
  availability: Rule[];
  buffer_before: number;
  buffer_after: number;
  /** Minutes. */
  min_notice: number;
  max_days_ahead: number;
  /** 0 for no limit. */
  daily_limit: number;
  questions: Question[];
  enabled: boolean;
}

export interface BookingType extends TypeInput {
  id: string;
  calendar_id: string;
  url: string;
  created_at: string;
}

export interface BookingPage {
  slug: string;
  /** Where every link starts, such as https://acme.example/book/. */
  base: string;
  types: BookingType[];
}

export interface Booking {
  id: string;
  type_id: string;
  type_name: string;
  start: string;
  end: string;
  guest_name: string;
  guest_email: string;
  answers: Record<string, string>;
  status: "confirmed" | "cancelled";
}

/** What the public page shows. */
export interface PublicType {
  page: string;
  slug: string;
  name: string;
  description: string;
  location: string;
  duration: number;
  owner_name: string;
  time_zone: string;
  max_days_ahead: number;
  questions: Question[];
  form_token: string;
}

export interface Booked {
  id: string;
  start: string;
  end: string;
  token: string;
  manage_url: string;
}

export interface ManagedBooking {
  start: string;
  end: string;
  status: "confirmed" | "cancelled";
  guest_name: string;
  time_zone: string;
  can_change: boolean;
  type: PublicType;
}
