-- +goose Up

-- A room (or other bookable resource) has an address on one of the
-- workspace's domains. Inviting that address to an event books the room
-- when it is free and declines when it is not; nothing is mailed to it.
CREATE TABLE rooms (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  domain_id   uuid NOT NULL REFERENCES domains (id) ON DELETE RESTRICT,
  address     text NOT NULL,
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  capacity    integer NOT NULL DEFAULT 0 CHECK (capacity BETWEEN 0 AND 100000),
  location    text NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '',
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (domain_id, address)
);
CREATE INDEX rooms_tenant_idx ON rooms (tenant_id);

-- The events a room is booked for: a copy of the organizer's event, so
-- its free/busy time follows recurrences and cancelled occurrences.
CREATE TABLE room_bookings (
  id           uuid PRIMARY KEY,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  room_id      uuid NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
  uid          text NOT NULL,
  organizer_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  summary      text NOT NULL DEFAULT '',
  ics          text NOT NULL,
  -- The span the event covers; last_end is NULL for endless recurrences.
  first_start  timestamptz NOT NULL,
  last_end     timestamptz,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (room_id, uid)
);
CREATE INDEX room_bookings_span_idx ON room_bookings (room_id, first_start);
CREATE INDEX room_bookings_tenant_idx ON room_bookings (tenant_id);

-- +goose StatementBegin
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['rooms', 'room_bookings']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id())', t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO mailsail_app', t);
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE room_bookings;
DROP TABLE rooms;
