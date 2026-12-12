package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/reports"
)

// MTA-STS modes (RFC 8461 §3.2).
const (
	MTASTSTesting = "testing" // senders report failures but deliver anyway
	MTASTSEnforce = "enforce" // senders refuse to deliver without valid TLS
	MTASTSNone    = "none"    // the policy is withdrawn
)

// MTASTSWellKnown is the path the policy is served at.
const MTASTSWellKnown = "/.well-known/mta-sts.txt"

// auditMTASTS records a change of a domain's MTA-STS mode.
const auditMTASTS = "domain.mta_sts"

// SetWebHost names the host this server's web address answers on: the
// mta-sts.<domain> records point there, and the policy is served from it.
// Empty leaves MTA-STS out of the suggested records.
func (s *Service) SetWebHost(host string) { s.webHost = strings.ToLower(host) }

// MTASTSPolicy is the policy text for a mode, naming mailHost as the only
// MX. A policy under test is cached for a day; an enforced one for two
// weeks, as RFC 8461 suggests a long max_age.
func MTASTSPolicy(mode, mailHost string) string {
	maxAge := 86400
	if mode == MTASTSEnforce {
		maxAge = 14 * 86400
	}
	return fmt.Sprintf("version: STSv1\r\nmode: %s\r\nmx: %s\r\nmax_age: %d\r\n", mode, mailHost, maxAge)
}

// MTASTSPolicyID identifies a policy's content: it changes whenever the
// policy does, which tells senders to fetch it again.
func MTASTSPolicyID(policy string) string {
	sum := sha256.Sum256([]byte(policy))
	return hex.EncodeToString(sum[:])[:20]
}

func (s *Service) reportingRecords(d dbgen.Domain) []Record {
	if s.isHosted(d.Name) {
		return nil // the operator's records cover hosted subdomains
	}
	return ReportingRecords(d.Name, s.webHost, MTASTSPolicyID(MTASTSPolicy(d.MtaStsMode, s.mailHost)))
}

// isReporting reports whether a record type is one of the reporting ones.
func isReporting(t string) bool { return t == TypeMTASTS || t == TypeMTASTSHost || t == TypeTLSRPT }

// policyDomain returns the domain an mta-sts.<domain> host stands for.
func policyDomain(host string) (string, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	name, ok := strings.CutPrefix(host, "mta-sts.")
	return name, ok && strings.Contains(name, ".")
}

// PolicyForHost returns the MTA-STS policy to serve on host, which must be
// mta-sts.<domain> for a verified domain; otherwise apperr.ErrNotFound.
func (s *Service) PolicyForHost(ctx context.Context, host string) (string, error) {
	name, ok := policyDomain(host)
	if !ok {
		return "", apperr.ErrNotFound
	}
	var row dbgen.MTASTSPolicyDomainRow
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		row, err = q.MTASTSPolicyDomain(ctx, name)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", apperr.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return MTASTSPolicy(row.MtaStsMode, s.mailHost), nil
}

// IsPolicyHost reports whether host is mta-sts.<domain> for a verified
// domain, so the TLS proxy may get a certificate for it.
func (s *Service) IsPolicyHost(ctx context.Context, host string) (bool, error) {
	_, err := s.PolicyForHost(ctx, host)
	if errors.Is(err, apperr.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// SetMTASTSMode changes the mode of the domain's MTA-STS policy. The
// policy's id changes with it, so the _mta-sts record must be updated.
func (s *Service) SetMTASTSMode(ctx context.Context, id *auth.Identity, domainID uuid.UUID, mode string, m auth.Meta) (View, error) {
	if mode != MTASTSTesting && mode != MTASTSEnforce && mode != MTASTSNone {
		return View{}, apperr.Invalid("invalid_mta_sts_mode", "The mode must be testing, enforce or none.")
	}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err := q.GetDomainForUpdate(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		if d.MtaStsMode == mode {
			return nil
		}
		if err := q.SetDomainMTASTSMode(ctx, dbgen.SetDomainMTASTSModeParams{ID: d.ID, MtaStsMode: mode}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: auditMTASTS, Target: d.Name + " " + mode, IP: m.IP,
		})
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, id, domainID)
}

// ReportsView is what the domain's deliverability reports say over a
// period.
type ReportsView struct {
	Days int `json:"days"`
	// Addresses are where the records send reports.
	DMARCAddress string `json:"dmarc_address"`
	TLSAddress   string `json:"tls_address"`
	DMARC        struct {
		Messages int64          `json:"messages"`
		Passed   int64          `json:"passed"`
		Daily    []DMARCDay     `json:"daily"`
		Failing  []FailingSrc   `json:"failing"`
		Reports  []DMARCSummary `json:"reports"`
	} `json:"dmarc"`
	TLS struct {
		Success int64        `json:"success"`
		Failure int64        `json:"failure"`
		Daily   []TLSDay     `json:"daily"`
		Reports []TLSSummary `json:"reports"`
	} `json:"tls"`
}

// DMARCDay is one day's messages in the aggregate reports.
type DMARCDay struct {
	Day    string `json:"day"` // YYYY-MM-DD, UTC
	Passed int64  `json:"passed"`
	Failed int64  `json:"failed"`
}

// FailingSrc is a source whose mail failed DMARC.
type FailingSrc struct {
	SourceIP    string   `json:"source_ip"`
	Messages    int64    `json:"messages"`
	Reporters   []string `json:"reporters"`
	HeaderFrom  string   `json:"header_from"`
	SPFDomain   string   `json:"spf_domain"`
	DKIMDomain  string   `json:"dkim_domain"`
	Disposition string   `json:"disposition"`
}

// DMARCSummary is one received aggregate report.
type DMARCSummary struct {
	ID         uuid.UUID `json:"id"`
	OrgName    string    `json:"org_name"`
	OrgEmail   string    `json:"org_email"`
	ReportID   string    `json:"report_id"`
	Begin      time.Time `json:"begin"`
	End        time.Time `json:"end"`
	Policy     string    `json:"policy"`
	Messages   int64     `json:"messages"`
	Passed     int64     `json:"passed"`
	ReceivedAt time.Time `json:"received_at"`
}

// TLSDay is one day's sessions in the TLS reports.
type TLSDay struct {
	Day     string `json:"day"`
	Success int64  `json:"success"`
	Failure int64  `json:"failure"`
}

// TLSSummary is one received TLS report.
type TLSSummary struct {
	ID         uuid.UUID           `json:"id"`
	OrgName    string              `json:"org_name"`
	ReportID   string              `json:"report_id"`
	Begin      time.Time           `json:"begin"`
	End        time.Time           `json:"end"`
	Success    int64               `json:"success"`
	Failure    int64               `json:"failure"`
	Policies   []reports.TLSPolicy `json:"policies"`
	ReceivedAt time.Time           `json:"received_at"`
}

// Reports summarizes the domain's DMARC and TLS reports of the last days.
func (s *Service) Reports(ctx context.Context, id *auth.Identity, domainID uuid.UUID, days int) (ReportsView, error) {
	if days <= 0 {
		days = 30
	}
	days = min(days, 366)
	since := time.Now().UTC().AddDate(0, 0, -days)
	v := ReportsView{Days: days}
	v.DMARC.Daily, v.DMARC.Failing, v.DMARC.Reports = []DMARCDay{}, []FailingSrc{}, []DMARCSummary{}
	v.TLS.Daily, v.TLS.Reports = []TLSDay{}, []TLSSummary{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, err := q.GetDomain(ctx, domainID)
		if err != nil {
			return apperr.From(err)
		}
		v.DMARCAddress, v.TLSAddress = DMARCReportAddress(d.Name), TLSReportAddress(d.Name)
		daily, err := q.DMARCDaily(ctx, dbgen.DMARCDailyParams{DomainID: d.ID, Since: since})
		if err != nil {
			return err
		}
		for _, x := range daily {
			v.DMARC.Daily = append(v.DMARC.Daily, DMARCDay{Day: x.Day, Passed: x.Passed, Failed: x.Messages - x.Passed})
			v.DMARC.Messages += x.Messages
			v.DMARC.Passed += x.Passed
		}
		failing, err := q.DMARCFailingSources(ctx, dbgen.DMARCFailingSourcesParams{DomainID: d.ID, Since: since, Limit: 10})
		if err != nil {
			return err
		}
		for _, x := range failing {
			v.DMARC.Failing = append(v.DMARC.Failing, FailingSrc{
				SourceIP: x.SourceIp.String(), Messages: x.Messages, Reporters: x.Reporters, HeaderFrom: x.HeaderFrom,
				SPFDomain: x.SpfDomain, DKIMDomain: x.DkimDomain, Disposition: x.Disposition,
			})
		}
		list, err := q.ListDMARCReports(ctx, dbgen.ListDMARCReportsParams{DomainID: d.ID, Since: since, Limit: 50})
		if err != nil {
			return err
		}
		for _, x := range list {
			v.DMARC.Reports = append(v.DMARC.Reports, DMARCSummary{
				ID: x.ID, OrgName: x.OrgName, OrgEmail: x.OrgEmail, ReportID: x.ExternalID, Begin: x.DateBegin, End: x.DateEnd,
				Policy: x.Policy, Messages: x.Messages, Passed: x.Passed, ReceivedAt: x.ReceivedAt,
			})
		}
		tdaily, err := q.TLSDaily(ctx, dbgen.TLSDailyParams{DomainID: d.ID, Since: since})
		if err != nil {
			return err
		}
		for _, x := range tdaily {
			v.TLS.Daily = append(v.TLS.Daily, TLSDay{Day: x.Day, Success: x.Success, Failure: x.Failure})
			v.TLS.Success += x.Success
			v.TLS.Failure += x.Failure
		}
		tlist, err := q.ListTLSReports(ctx, dbgen.ListTLSReportsParams{DomainID: d.ID, Since: since, Limit: 50})
		if err != nil {
			return err
		}
		for _, x := range tlist {
			sum := TLSSummary{ID: x.ID, OrgName: x.OrgName, ReportID: x.ExternalID, Begin: x.DateBegin, End: x.DateEnd,
				Success: x.Success, Failure: x.Failure, ReceivedAt: x.ReceivedAt, Policies: []reports.TLSPolicy{}}
			_ = json.Unmarshal(x.Policies, &sum.Policies)
			v.TLS.Reports = append(v.TLS.Reports, sum)
		}
		return nil
	})
	return v, err
}
