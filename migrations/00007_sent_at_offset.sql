-- +goose Up
-- The Date header's UTC offset in minutes: sent_at alone loses it, and
-- JMAP's sentAt keeps the sender's offset (RFC 8621 4.1.2.3).
ALTER TABLE messages ADD COLUMN sent_at_offset smallint;

-- +goose Down
ALTER TABLE messages DROP COLUMN sent_at_offset;
