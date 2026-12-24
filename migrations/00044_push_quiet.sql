-- +goose Up

-- When a device wants no pushes for this account, in its own time zone:
-- {"from": minutes, "to": minutes, "weekends": bool, "time_zone": IANA name}.
ALTER TABLE push_registrations ADD COLUMN quiet jsonb;

-- +goose Down
ALTER TABLE push_registrations DROP COLUMN quiet;
