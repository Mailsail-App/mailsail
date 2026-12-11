-- +goose Up
-- Mail handed over by HTTP (POST /hooks/inbound, e.g. from a Cloudflare
-- Email Worker) where port 25 cannot be reached.
ALTER TABLE inbound_deliveries DROP CONSTRAINT inbound_deliveries_source_check;
ALTER TABLE inbound_deliveries ADD CONSTRAINT inbound_deliveries_source_check
  CHECK (source IN ('smtp', 'ses', 'resend', 'http'));

-- +goose Down
DELETE FROM inbound_deliveries WHERE source = 'http';
ALTER TABLE inbound_deliveries DROP CONSTRAINT inbound_deliveries_source_check;
ALTER TABLE inbound_deliveries ADD CONSTRAINT inbound_deliveries_source_check
  CHECK (source IN ('smtp', 'ses', 'resend'));
