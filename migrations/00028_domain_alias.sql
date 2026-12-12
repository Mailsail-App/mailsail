-- +goose Up
-- A domain alias: mail to any address at this domain that has no mailbox
-- or alias of its own here goes to the same address at alias_of, so every
-- mailbox there also gets an address here. Each domain is still added and
-- verified on its own.
ALTER TABLE domains
  ADD COLUMN alias_of uuid REFERENCES domains (id) ON DELETE SET NULL CHECK (alias_of <> id);

-- +goose Down
ALTER TABLE domains DROP COLUMN alias_of;
