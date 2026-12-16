-- +goose Up
-- A hosted workspace can change its free subdomain. The one before stays
-- its own, and keeps working, until the next change.
ALTER TABLE tenants ADD COLUMN previous_subdomain text UNIQUE;

-- A mailbox's address is part of its JMAP identity.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jmap_mailboxes_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.display_name IS DISTINCT FROM OLD.display_name OR NEW.address IS DISTINCT FROM OLD.address THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.id, 'Identity', NEW.id, 'u', false);
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jmap_mailboxes_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.display_name IS DISTINCT FROM OLD.display_name THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.id, 'Identity', NEW.id, 'u', false);
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd
ALTER TABLE tenants DROP COLUMN previous_subdomain;
