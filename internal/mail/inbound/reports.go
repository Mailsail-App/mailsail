package inbound

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/reports"
)

// parsedReports are the deliverability reports read from a delivery made
// to a domain's report address.
type parsedReports struct {
	dmarc []*reports.DMARCReport
	tls   []*reports.TLSReport
}

// reportRecipients splits the delivery's recipients into mailboxes and
// report addresses.
func reportRecipients(rcpts []Recipient) (mailboxes, reportAddrs []Recipient) {
	for _, r := range rcpts {
		if r.Report != "" {
			reportAddrs = append(reportAddrs, r)
		} else {
			mailboxes = append(mailboxes, r)
		}
	}
	return
}

// readReports parses the report documents attached to raw. A document
// that breaks a limit or does not parse is logged and dropped: a report
// is not worth a retry, and it is never filed as mail.
func (s *Service) readReports(ctx context.Context, deliveryID uuid.UUID, raw []byte) parsedReports {
	var out parsedReports
	docs, err := reports.Payloads(raw)
	if err != nil {
		s.logger.WarnContext(ctx, "inbound report: unreadable attachment", "delivery_id", deliveryID, "error", err)
	}
	for _, doc := range docs {
		switch reports.Sniff(doc.Data) {
		case reports.KindDMARC:
			r, err := reports.ParseDMARC(doc.Data)
			if err != nil {
				s.logger.WarnContext(ctx, "inbound report: bad DMARC report", "delivery_id", deliveryID, "name", doc.Name, "error", err)
				continue
			}
			out.dmarc = append(out.dmarc, r)
		case reports.KindTLS:
			r, err := reports.ParseTLS(doc.Data)
			if err != nil {
				s.logger.WarnContext(ctx, "inbound report: bad TLS report", "delivery_id", deliveryID, "name", doc.Name, "error", err)
				continue
			}
			out.tls = append(out.tls, r)
		}
	}
	return out
}

// fileReports stores the reports for each report address the delivery
// went to. Only reports about the address's own domain (or a subdomain)
// are kept, and only at the matching address: a DMARC report sent to the
// TLS address is dropped. It returns how many reports were new.
func fileReports(ctx context.Context, q *dbgen.Queries, tenantID uuid.UUID, addrs []Recipient, pr parsedReports) (int, error) {
	stored := 0
	done := map[string]bool{}
	for _, a := range addrs {
		_, domainName, _ := strings.Cut(a.Address, "@")
		key := a.DomainID.String() + a.Report
		if done[key] {
			continue
		}
		done[key] = true
		switch a.Report {
		case reports.AddressDMARC:
			for _, r := range pr.dmarc {
				if !r.About(domainName) {
					continue
				}
				n, err := storeDMARC(ctx, q, tenantID, a.DomainID, r)
				if err != nil {
					return stored, err
				}
				stored += n
			}
		case reports.AddressTLS:
			for _, r := range pr.tls {
				if !r.About(domainName) {
					continue
				}
				ok, bad := r.Totals()
				policies, err := json.Marshal(r.Policies)
				if err != nil {
					return stored, err
				}
				n, err := q.InsertTLSReport(ctx, dbgen.InsertTLSReportParams{
					ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, DomainID: a.DomainID,
					OrgName: r.OrgName, ExternalID: r.ReportID, DateBegin: r.Begin, DateEnd: r.End,
					Success: ok, Failure: bad, Policies: policies,
				})
				if err != nil {
					return stored, err
				}
				stored += int(n)
			}
		}
	}
	return stored, nil
}

func storeDMARC(ctx context.Context, q *dbgen.Queries, tenantID, domainID uuid.UUID, r *reports.DMARCReport) (int, error) {
	var messages, passed int64
	rows := dbgen.InsertDMARCRecordsParams{TenantID: tenantID}
	for i, rec := range r.Records {
		messages += int64(rec.Count)
		if rec.Pass() {
			passed += int64(rec.Count)
		}
		rows.Positions = append(rows.Positions, int32(i))
		rows.SourceIps = append(rows.SourceIps, rec.SourceIP)
		rows.Counts = append(rows.Counts, int64(rec.Count))
		rows.Dispositions = append(rows.Dispositions, rec.Disposition)
		rows.Dkims = append(rows.Dkims, rec.DKIM)
		rows.Spfs = append(rows.Spfs, rec.SPF)
		rows.HeaderFroms = append(rows.HeaderFroms, rec.HeaderFrom)
		rows.DkimDomains = append(rows.DkimDomains, rec.DKIMDomain)
		rows.DkimResults = append(rows.DkimResults, rec.DKIMResult)
		rows.SpfDomains = append(rows.SpfDomains, rec.SPFDomain)
		rows.SpfResults = append(rows.SpfResults, rec.SPFResult)
	}
	id := uuid.Must(uuid.NewV7())
	n, err := q.InsertDMARCReport(ctx, dbgen.InsertDMARCReportParams{
		ID: id, TenantID: tenantID, DomainID: domainID, OrgName: r.OrgName, OrgEmail: r.Email,
		ExternalID: r.ReportID, DateBegin: r.Begin, DateEnd: r.End, PolicyDomain: r.Domain, Policy: r.Policy,
		Messages: messages, Passed: passed, Truncated: r.Truncated,
	})
	if err != nil || n == 0 {
		return 0, err // n == 0: the same report was received before
	}
	if len(r.Records) > 0 {
		rows.ReportID = id
		if err := q.InsertDMARCRecords(ctx, rows); err != nil {
			return 0, err
		}
	}
	return 1, nil
}
