-- +goose Up
-- Backups made (or uploaded) from the admin pages of a self-hosted install.
-- They describe the install, not a workspace, so they have no tenant_id;
-- a backup leaves these tables out and a restore keeps them, so the list
-- of backups survives restoring one of them. The archive's object key is
-- deliberately not called storage_key: a backup copies every object a
-- storage_key column names, and must not copy older backups.
CREATE TABLE backups (
  id                uuid PRIMARY KEY,
  status            text NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed')),
  origin            text NOT NULL CHECK (origin IN ('manual', 'scheduled', 'uploaded')),
  object_key        text,
  size              bigint NOT NULL DEFAULT 0,
  error             text NOT NULL DEFAULT '',
  -- From the archive's header, once there is one.
  mailsail_version  text NOT NULL DEFAULT '',
  schema_version    bigint NOT NULL DEFAULT 0,
  key_check         text NOT NULL DEFAULT '',
  taken_at          timestamptz,
  -- Who asked, as an address: users are replaced by a restore.
  requested_by      text NOT NULL DEFAULT '',
  created_at        timestamptz NOT NULL DEFAULT now(),
  finished_at       timestamptz
);
CREATE INDEX backups_created_idx ON backups (created_at);
-- One backup at a time.
CREATE UNIQUE INDEX backups_active_key ON backups ((true)) WHERE status IN ('queued', 'running');

-- The schedule: one row.
CREATE TABLE backup_settings (
  id          boolean PRIMARY KEY DEFAULT true CHECK (id),
  schedule    text NOT NULL DEFAULT 'off' CHECK (schedule IN ('off', 'daily', 'weekly')),
  keep        int NOT NULL DEFAULT 7 CHECK (keep BETWEEN 1 AND 100),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO backup_settings DEFAULT VALUES;

-- Restores started from the admin pages, newest last.
CREATE TABLE backup_restores (
  id            uuid PRIMARY KEY,
  backup_id     uuid NOT NULL,
  status        text NOT NULL CHECK (status IN ('running', 'done', 'failed')),
  error         text NOT NULL DEFAULT '',
  requested_by  text NOT NULL DEFAULT '',
  started_at    timestamptz NOT NULL DEFAULT now(),
  finished_at   timestamptz
);
CREATE UNIQUE INDEX backup_restores_active_key ON backup_restores ((true)) WHERE status = 'running';

-- +goose Down
DROP TABLE backup_restores;
DROP TABLE backup_settings;
DROP TABLE backups;
