-- +goose Up
-- Public booking pages: people outside the workspace pick a free time
-- from a user's availability and book it onto their calendar.

-- A user's booking page: the handle in /book/<slug>/<type>, unique in the
-- workspace.
CREATE TABLE booking_pages (
  user_id     uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  slug        text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, slug)
);
-- Looking a page up by slug from any workspace (the public address).
CREATE INDEX booking_pages_slug_idx ON booking_pages (slug);

-- One kind of meeting people can book.
CREATE TABLE booking_types (
  id               uuid PRIMARY KEY,
  tenant_id        uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id          uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- The calendar that is checked for busy times and gets the bookings.
  calendar_id      uuid NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
  slug             text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  name             text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  description      text NOT NULL DEFAULT '' CHECK (length(description) <= 4000),
  location         text NOT NULL DEFAULT '' CHECK (length(location) <= 1000),
  duration_minutes int NOT NULL CHECK (duration_minutes BETWEEN 5 AND 720),
  -- Minutes between possible start times; 0 means the duration.
  interval_minutes int NOT NULL DEFAULT 0 CHECK (interval_minutes BETWEEN 0 AND 720),
  -- The zone the weekly rules are written in.
  time_zone        text NOT NULL,
  -- [{"day": 1, "start": "09:00", "end": "17:00"}, …]; day 0 is Sunday.
  availability     jsonb NOT NULL DEFAULT '[]',
  buffer_before    int NOT NULL DEFAULT 0 CHECK (buffer_before BETWEEN 0 AND 720),
  buffer_after     int NOT NULL DEFAULT 0 CHECK (buffer_after BETWEEN 0 AND 720),
  min_notice       int NOT NULL DEFAULT 0 CHECK (min_notice BETWEEN 0 AND 525600),   -- minutes
  max_days_ahead   int NOT NULL DEFAULT 60 CHECK (max_days_ahead BETWEEN 1 AND 365),
  -- Most bookings of this type on one day; 0 for no limit.
  daily_limit      int NOT NULL DEFAULT 0 CHECK (daily_limit BETWEEN 0 AND 100),
  -- [{"id": "q1", "label": "…", "required": true, "multiline": false}, …]
  questions        jsonb NOT NULL DEFAULT '[]',
  enabled          boolean NOT NULL DEFAULT true,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, slug)
);
CREATE INDEX booking_types_tenant_idx ON booking_types (tenant_id);

-- A booking someone made. The event itself lives in the calendar; this
-- row keeps who booked it and the hash of their cancel/reschedule link.
CREATE TABLE bookings (
  id              uuid PRIMARY KEY,
  tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  type_id         uuid NOT NULL REFERENCES booking_types (id) ON DELETE CASCADE,
  user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  calendar_id     uuid NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
  object_name     text NOT NULL,
  uid             text NOT NULL,
  starts_at       timestamptz NOT NULL,
  ends_at         timestamptz NOT NULL CHECK (ends_at > starts_at),
  guest_name      text NOT NULL CHECK (length(guest_name) BETWEEN 1 AND 200),
  guest_email     text NOT NULL CHECK (length(guest_email) <= 254),
  guest_time_zone text NOT NULL DEFAULT '',
  answers         jsonb NOT NULL DEFAULT '{}',
  token_hash      bytea NOT NULL UNIQUE,
  status          text NOT NULL DEFAULT 'confirmed' CHECK (status IN ('confirmed', 'cancelled')),
  created_at      timestamptz NOT NULL DEFAULT now(),
  cancelled_at    timestamptz
);
CREATE INDEX bookings_type_time_idx ON bookings (type_id, starts_at) WHERE status = 'confirmed';
CREATE INDEX bookings_tenant_idx ON bookings (tenant_id);

ALTER TABLE booking_pages ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON booking_pages USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON booking_pages TO mailsail_app;

ALTER TABLE booking_types ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON booking_types USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON booking_types TO mailsail_app;

ALTER TABLE bookings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON bookings USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON bookings TO mailsail_app;

-- +goose Down
DROP TABLE bookings;
DROP TABLE booking_types;
DROP TABLE booking_pages;
