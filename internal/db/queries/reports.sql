-- name: ResolveReportDomain :one
-- System scope: a verified domain that receives deliverability reports.
SELECT d.id, d.tenant_id, d.name FROM domains d JOIN tenants t ON t.id = d.tenant_id
WHERE d.name = $1 AND d.verified_at IS NOT NULL AND t.status <> 'deleted';

-- name: InsertDMARCReport :execrows
INSERT INTO dmarc_reports (id, tenant_id, domain_id, org_name, org_email, external_id, date_begin, date_end,
                           policy_domain, policy, messages, passed, truncated)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (domain_id, org_name, external_id) DO NOTHING;

-- name: InsertDMARCRecords :exec
-- One statement for all of a report's rows (COPY does not work under
-- row-level security).
INSERT INTO dmarc_report_records (report_id, tenant_id, position, source_ip, count, disposition, dkim, spf,
                                  header_from, dkim_domain, dkim_result, spf_domain, spf_result)
SELECT sqlc.arg(report_id)::uuid, sqlc.arg(tenant_id)::uuid,
       unnest(sqlc.arg(positions)::integer[]), unnest(sqlc.arg(source_ips)::inet[]), unnest(sqlc.arg(counts)::bigint[]),
       unnest(sqlc.arg(dispositions)::text[]), unnest(sqlc.arg(dkims)::text[]), unnest(sqlc.arg(spfs)::text[]),
       unnest(sqlc.arg(header_froms)::text[]), unnest(sqlc.arg(dkim_domains)::text[]), unnest(sqlc.arg(dkim_results)::text[]),
       unnest(sqlc.arg(spf_domains)::text[]), unnest(sqlc.arg(spf_results)::text[]);

-- name: InsertTLSReport :execrows
INSERT INTO tls_reports (id, tenant_id, domain_id, org_name, external_id, date_begin, date_end, success, failure, policies)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (domain_id, org_name, external_id) DO NOTHING;

-- name: DMARCDaily :many
-- Messages per day of the reports' start, passed and failed.
SELECT to_char(date_begin AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
       sum(messages)::bigint AS messages, sum(passed)::bigint AS passed
FROM dmarc_reports
WHERE domain_id = $1 AND date_end >= sqlc.arg(since)
GROUP BY 1 ORDER BY 1;

-- name: DMARCFailingSources :many
-- The sources whose mail failed DMARC most often.
SELECT r.source_ip, sum(r.count)::bigint AS messages,
       (array_agg(DISTINCT rep.org_name))[1:5]::text[] AS reporters,
       max(r.header_from)::text AS header_from,
       max(r.spf_domain)::text AS spf_domain,
       max(r.dkim_domain)::text AS dkim_domain,
       max(r.disposition)::text AS disposition
FROM dmarc_report_records r JOIN dmarc_reports rep ON rep.id = r.report_id
WHERE rep.domain_id = $1 AND rep.date_end >= sqlc.arg(since) AND r.dkim <> 'pass' AND r.spf <> 'pass'
GROUP BY r.source_ip
ORDER BY messages DESC, r.source_ip
LIMIT $2;

-- name: ListDMARCReports :many
SELECT id, org_name, org_email, external_id, date_begin, date_end, policy, messages, passed, received_at
FROM dmarc_reports
WHERE domain_id = $1 AND date_end >= sqlc.arg(since)
ORDER BY date_end DESC, org_name
LIMIT $2;

-- name: TLSDaily :many
SELECT to_char(date_begin AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
       sum(success)::bigint AS success, sum(failure)::bigint AS failure
FROM tls_reports
WHERE domain_id = $1 AND date_end >= sqlc.arg(since)
GROUP BY 1 ORDER BY 1;

-- name: ListTLSReports :many
SELECT id, org_name, external_id, date_begin, date_end, success, failure, policies, received_at
FROM tls_reports
WHERE domain_id = $1 AND date_end >= sqlc.arg(since)
ORDER BY date_end DESC, org_name
LIMIT $2;

-- name: SetDomainMTASTSMode :exec
UPDATE domains SET mta_sts_mode = $2 WHERE id = $1;

-- name: MTASTSPolicyDomain :one
-- System scope: the verified domain an mta-sts.<domain> host serves.
SELECT d.id, d.name, d.mta_sts_mode FROM domains d JOIN tenants t ON t.id = d.tenant_id
WHERE d.name = $1 AND d.verified_at IS NOT NULL AND t.status <> 'deleted';
