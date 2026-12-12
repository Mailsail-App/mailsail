-- +goose Up
-- The AI assistant: which model provider a workspace uses, with its own
-- key (sealed with the master key, never shown again), and how many
-- tokens each user spent per day.
CREATE TABLE ai_settings (
  tenant_id      uuid PRIMARY KEY REFERENCES tenants (id) ON DELETE CASCADE,
  provider       text NOT NULL CHECK (provider IN ('anthropic', 'openai')),
  model          text NOT NULL CHECK (length(model) BETWEEN 1 AND 200),
  -- Empty for the provider's own address.
  base_url       text NOT NULL DEFAULT '' CHECK (length(base_url) <= 500),
  api_key_sealed bytea NOT NULL,
  -- The key's last four characters, to tell keys apart.
  key_hint       text NOT NULL DEFAULT '',
  updated_by     uuid REFERENCES users (id) ON DELETE SET NULL,
  updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_usage (
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  day           date NOT NULL,
  -- Questions asked, and calls made to the model to answer them.
  requests      integer NOT NULL DEFAULT 0,
  model_calls   integer NOT NULL DEFAULT 0,
  input_tokens  bigint NOT NULL DEFAULT 0,
  output_tokens bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (tenant_id, user_id, day)
);
CREATE INDEX ai_usage_day_idx ON ai_usage (tenant_id, day);

ALTER TABLE ai_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON ai_settings USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON ai_settings TO mailsail_app;

ALTER TABLE ai_usage ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON ai_usage USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON ai_usage TO mailsail_app;

-- +goose Down
DROP TABLE ai_usage;
DROP TABLE ai_settings;
