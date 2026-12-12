-- +goose Up
-- Deliverability reporting: DMARC aggregate reports (RFC 7489), SMTP TLS
-- reports (RFC 8460) and the domain's MTA-STS policy (RFC 8461).

-- The MTA-STS mode served at https://mta-sts.<domain>/.well-known/mta-sts.txt.
-- New domains start in testing: failures are reported, nothing is refused.
ALTER TABLE domains
  ADD COLUMN mta_sts_mode text NOT NULL DEFAULT 'testing' CHECK (mta_sts_mode IN ('testing', 'enforce', 'none'));

-- The optional records are checked like the others.
ALTER TABLE domain_dns_checks DROP CONSTRAINT domain_dns_checks_record_type_check;
ALTER TABLE domain_dns_checks ADD CONSTRAINT domain_dns_checks_record_type_check
  CHECK (record_type IN ('mx', 'spf', 'dkim', 'dmarc', 'mta_sts', 'mta_sts_host', 'tls_rpt'));

-- One aggregate report: what one receiver saw of the domain's mail over
-- its date range. A receiver sending the same report twice keeps one.
CREATE TABLE dmarc_reports (
  id            uuid PRIMARY KEY,
  tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  domain_id     uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
  org_name      text NOT NULL,
  org_email     text NOT NULL DEFAULT '',
  external_id   text NOT NULL,
  date_begin    timestamptz NOT NULL,
  date_end      timestamptz NOT NULL,
  policy_domain text NOT NULL,
  policy        text NOT NULL DEFAULT '',
  messages      bigint NOT NULL DEFAULT 0,
  passed        bigint NOT NULL DEFAULT 0,
  truncated     boolean NOT NULL DEFAULT false,
  received_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (domain_id, org_name, external_id)
);
CREATE INDEX dmarc_reports_domain_idx ON dmarc_reports (domain_id, date_end);

-- One row of a report: mail from one source with one outcome.
CREATE TABLE dmarc_report_records (
  report_id    uuid NOT NULL REFERENCES dmarc_reports (id) ON DELETE CASCADE,
  tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  position     integer NOT NULL,
  source_ip    inet NOT NULL,
  count        bigint NOT NULL,
  disposition  text NOT NULL DEFAULT '',
  dkim         text NOT NULL DEFAULT '',
  spf          text NOT NULL DEFAULT '',
  header_from  text NOT NULL DEFAULT '',
  dkim_domain  text NOT NULL DEFAULT '',
  dkim_result  text NOT NULL DEFAULT '',
  spf_domain   text NOT NULL DEFAULT '',
  spf_result   text NOT NULL DEFAULT '',
  PRIMARY KEY (report_id, position)
);

-- One TLS report; policies holds its per-policy counts and failures.
CREATE TABLE tls_reports (
  id          uuid PRIMARY KEY,
  tenant_id   uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
  domain_id   uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
  org_name    text NOT NULL,
  external_id text NOT NULL,
  date_begin  timestamptz NOT NULL,
  date_end    timestamptz NOT NULL,
  success     bigint NOT NULL DEFAULT 0,
  failure     bigint NOT NULL DEFAULT 0,
  policies    jsonb NOT NULL DEFAULT '[]',
  received_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (domain_id, org_name, external_id)
);
CREATE INDEX tls_reports_domain_idx ON tls_reports (domain_id, date_end);

ALTER TABLE dmarc_reports ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON dmarc_reports USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON dmarc_reports TO mailsail_app;

ALTER TABLE dmarc_report_records ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON dmarc_report_records USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON dmarc_report_records TO mailsail_app;

ALTER TABLE tls_reports ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tls_reports USING (tenant_id = app_tenant_id()) WITH CHECK (tenant_id = app_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON tls_reports TO mailsail_app;

-- +goose Down
DROP TABLE tls_reports, dmarc_report_records, dmarc_reports;
DELETE FROM domain_dns_checks WHERE record_type IN ('mta_sts', 'mta_sts_host', 'tls_rpt');
ALTER TABLE domain_dns_checks DROP CONSTRAINT domain_dns_checks_record_type_check;
ALTER TABLE domain_dns_checks ADD CONSTRAINT domain_dns_checks_record_type_check
  CHECK (record_type IN ('mx', 'spf', 'dkim', 'dmarc'));
ALTER TABLE domains DROP COLUMN mta_sts_mode;
