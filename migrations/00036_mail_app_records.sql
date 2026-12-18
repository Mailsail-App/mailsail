-- +goose Up
-- The optional DNS records that let mail apps set themselves up: SRV
-- records for IMAP and SMTP submission, and the autoconfig and
-- autodiscover hosts.
ALTER TABLE domain_dns_checks DROP CONSTRAINT domain_dns_checks_record_type_check;
ALTER TABLE domain_dns_checks ADD CONSTRAINT domain_dns_checks_record_type_check
  CHECK (record_type IN ('mx', 'spf', 'dkim', 'dmarc', 'mta_sts', 'mta_sts_host', 'tls_rpt',
    'imap_srv', 'submissions_srv', 'submission_srv', 'autoconfig', 'autodiscover'));

-- +goose Down
DELETE FROM domain_dns_checks WHERE record_type IN ('imap_srv', 'submissions_srv', 'submission_srv', 'autoconfig', 'autodiscover');
ALTER TABLE domain_dns_checks DROP CONSTRAINT domain_dns_checks_record_type_check;
ALTER TABLE domain_dns_checks ADD CONSTRAINT domain_dns_checks_record_type_check
  CHECK (record_type IN ('mx', 'spf', 'dkim', 'dmarc', 'mta_sts', 'mta_sts_host', 'tls_rpt'));
