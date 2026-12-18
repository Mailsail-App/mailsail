-- +goose Up
-- Deciding what is a promotion with more than headers.
--
-- sent_recipients are the addresses a mailbox has sent mail to: mail from
-- them is never filed in Promotions. A trigger keeps it as messages land
-- in, or move to, the mailbox's Sent folder.
CREATE TABLE sent_recipients (
  mailbox_id   uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  address      text NOT NULL CHECK (address = lower(address)),
  last_sent_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (mailbox_id, address)
);
CREATE INDEX sent_recipients_tenant_idx ON sent_recipients (tenant_id);
ALTER TABLE sent_recipients ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sent_recipients USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON sent_recipients TO mailsail_app;

-- sender_sorting is what people taught the mailbox: moving a sender's
-- message from Promotions to Inbox (promotions false), or into
-- Promotions (true). It overrides the headers for that sender's new mail.
CREATE TABLE sender_sorting (
  mailbox_id uuid NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
  tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  address    text NOT NULL CHECK (address = lower(address)),
  promotions boolean NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (mailbox_id, address)
);
CREATE INDEX sender_sorting_tenant_idx ON sender_sorting (tenant_id);
ALTER TABLE sender_sorting ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sender_sorting USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON sender_sorting TO mailsail_app;

-- +goose StatementBegin
CREATE FUNCTION promotions_sent_recipients() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM folders WHERE id = NEW.folder_id AND role = 'sent') THEN
    INSERT INTO sent_recipients (mailbox_id, tenant_id, address)
    SELECT DISTINCT NEW.mailbox_id, NEW.tenant_id, lower(a->>'email')
    FROM jsonb_array_elements(NEW.to_addrs || NEW.cc_addrs || NEW.bcc_addrs) a
    WHERE coalesce(a->>'email', '') LIKE '%@%'
    ON CONFLICT (mailbox_id, address) DO UPDATE SET last_sent_at = now();
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER promotions_sent_recipients AFTER INSERT ON messages
  FOR EACH ROW EXECUTE FUNCTION promotions_sent_recipients();
CREATE TRIGGER promotions_sent_recipients_moved AFTER UPDATE OF folder_id ON messages
  FOR EACH ROW WHEN (OLD.folder_id IS DISTINCT FROM NEW.folder_id) EXECUTE FUNCTION promotions_sent_recipients();

-- Moving a message from Promotions to Inbox teaches that its sender's
-- mail belongs in the inbox, and drops its promotion label; moving one
-- into Promotions teaches the opposite, and adds the label. Other moves
-- (to Archive, Trash, Snoozed and back) teach nothing.
-- +goose StatementBegin
CREATE FUNCTION promotions_learn() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  promo uuid;
  learn boolean;
BEGIN
  IF NEW.from_addr = '' THEN
    RETURN NEW;
  END IF;
  SELECT promotions_folder_id INTO promo FROM mailbox_sorting WHERE mailbox_id = NEW.mailbox_id;
  IF promo IS NULL THEN
    RETURN NEW;
  END IF;
  IF OLD.folder_id = promo AND EXISTS (SELECT 1 FROM folders WHERE id = NEW.folder_id AND role = 'inbox') THEN
    learn := false;
    NEW.keywords := array_remove(NEW.keywords, '$promotion');
  ELSIF NEW.folder_id = promo THEN
    learn := true;
    IF NOT '$promotion' = ANY (NEW.keywords) THEN
      NEW.keywords := (SELECT array_agg(k ORDER BY k) FROM unnest(array_append(NEW.keywords, '$promotion')) k);
    END IF;
  ELSE
    RETURN NEW;
  END IF;
  INSERT INTO sender_sorting (mailbox_id, tenant_id, address, promotions)
  VALUES (NEW.mailbox_id, NEW.tenant_id, lower(NEW.from_addr), learn)
  ON CONFLICT (mailbox_id, address) DO UPDATE SET promotions = EXCLUDED.promotions, updated_at = now();
  RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER promotions_learn BEFORE UPDATE OF folder_id ON messages
  FOR EACH ROW WHEN (OLD.folder_id IS DISTINCT FROM NEW.folder_id) EXECUTE FUNCTION promotions_learn();

-- What people have already sent counts from the start.
INSERT INTO sent_recipients (mailbox_id, tenant_id, address, last_sent_at)
SELECT m.mailbox_id, m.tenant_id, lower(a->>'email'), max(m.received_at)
FROM messages m
JOIN folders f ON f.id = m.folder_id AND f.role = 'sent',
LATERAL jsonb_array_elements(m.to_addrs || m.cc_addrs || m.bcc_addrs) a
WHERE coalesce(a->>'email', '') LIKE '%@%'
GROUP BY 1, 2, 3
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TRIGGER promotions_learn ON messages;
DROP FUNCTION promotions_learn();
DROP TRIGGER promotions_sent_recipients_moved ON messages;
DROP TRIGGER promotions_sent_recipients ON messages;
DROP FUNCTION promotions_sent_recipients();
DROP TABLE sender_sorting;
DROP TABLE sent_recipients;
