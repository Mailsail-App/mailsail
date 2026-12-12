-- +goose Up
-- A domain alias also gives each address at the domain it stands for an
-- address to send from: the same local part at the alias domain. Such an
-- identity's id is derived from the address it mirrors (a mailbox or alias
-- id) and the alias domain, so it is stable and its settings persist.

-- +goose StatementBegin
CREATE FUNCTION domain_alias_identity_id(p_source uuid, p_domain uuid) RETURNS uuid
LANGUAGE sql IMMUTABLE AS $$ SELECT md5(p_source::text || ':' || p_domain::text)::uuid $$;

-- jmap_domain_alias_record records p_change for every identity the alias
-- domain p_domain gives the addresses at p_target.
CREATE FUNCTION jmap_domain_alias_record(p_tenant uuid, p_domain uuid, p_target uuid, p_change char) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
  r record;
BEGIN
  FOR r IN
    SELECT m.id AS source, m.id AS mailbox_id FROM mailboxes m WHERE m.domain_id = p_target
    UNION ALL
    SELECT a.id, a.mailbox_id FROM aliases a WHERE a.domain_id = p_target AND NOT a.is_catch_all
  LOOP
    PERFORM jmap_record(p_tenant, r.mailbox_id, 'Identity', domain_alias_identity_id(r.source, p_domain), p_change, false);
  END LOOP;
END
$$;

CREATE FUNCTION jmap_domains_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  was uuid;
  now_ uuid;
BEGIN
  IF OLD.verified_at IS NOT NULL THEN was := OLD.alias_of; END IF;
  IF TG_OP = 'UPDATE' AND NEW.verified_at IS NOT NULL THEN now_ := NEW.alias_of; END IF;
  IF was IS NOT DISTINCT FROM now_ THEN
    RETURN NULL;
  END IF;
  IF was IS NOT NULL THEN
    PERFORM jmap_domain_alias_record(OLD.tenant_id, OLD.id, was, 'd');
  END IF;
  IF now_ IS NOT NULL THEN
    PERFORM jmap_domain_alias_record(NEW.tenant_id, NEW.id, now_, 'c');
  END IF;
  RETURN NULL;
END
$$;

CREATE OR REPLACE FUNCTION jmap_aliases_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  d record;
BEGIN
  IF TG_OP = 'INSERT' AND NOT NEW.is_catch_all THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Identity', NEW.id, 'c', false);
    FOR d IN SELECT id FROM domains WHERE alias_of = NEW.domain_id AND verified_at IS NOT NULL LOOP
      PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Identity', domain_alias_identity_id(NEW.id, d.id), 'c', false);
    END LOOP;
  ELSIF TG_OP = 'DELETE' AND NOT OLD.is_catch_all THEN
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Identity', OLD.id, 'd', false);
    FOR d IN SELECT id FROM domains WHERE alias_of = OLD.domain_id AND verified_at IS NOT NULL LOOP
      PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Identity', domain_alias_identity_id(OLD.id, d.id), 'd', false);
    END LOOP;
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER jmap_domains AFTER UPDATE OF alias_of, verified_at OR DELETE ON domains
  FOR EACH ROW EXECUTE FUNCTION jmap_domains_changed();

-- +goose Down
DROP TRIGGER jmap_domains ON domains;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jmap_aliases_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' AND NOT NEW.is_catch_all THEN
    PERFORM jmap_record(NEW.tenant_id, NEW.mailbox_id, 'Identity', NEW.id, 'c', false);
  ELSIF TG_OP = 'DELETE' AND NOT OLD.is_catch_all THEN
    PERFORM jmap_record(OLD.tenant_id, OLD.mailbox_id, 'Identity', OLD.id, 'd', false);
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd
DROP FUNCTION jmap_domains_changed();
DROP FUNCTION jmap_domain_alias_record(uuid, uuid, uuid, char);
DROP FUNCTION domain_alias_identity_id(uuid, uuid);
