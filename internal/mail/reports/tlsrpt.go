package reports

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Limits on what is kept from one TLS report.
const (
	MaxTLSPolicies = 50
	MaxTLSFailures = 20 // failure details per policy
)

// TLSReport is an SMTP TLS report (RFC 8460 §4), reduced to what Mailsail
// shows.
type TLSReport struct {
	OrgName  string      `json:"-"`
	ReportID string      `json:"-"`
	Begin    time.Time   `json:"-"`
	End      time.Time   `json:"-"`
	Policies []TLSPolicy `json:"policies"`
}

// TLSPolicy is the outcome of sessions under one policy.
type TLSPolicy struct {
	Type     string       `json:"type"` // sts, tlsa, no-policy-found
	Domain   string       `json:"domain"`
	MXHosts  []string     `json:"mx_hosts,omitempty"`
	Success  int64        `json:"success"`
	Failure  int64        `json:"failure"`
	Failures []TLSFailure `json:"failures,omitempty"`
}

// TLSFailure is one kind of failed session.
type TLSFailure struct {
	ResultType    string `json:"result_type"`
	SendingIP     string `json:"sending_ip,omitempty"`
	ReceivingMX   string `json:"receiving_mx,omitempty"`
	ReceivingIP   string `json:"receiving_ip,omitempty"`
	Count         int64  `json:"count"`
	FailureReason string `json:"failure_reason,omitempty"`
}

// Totals sums the sessions of every policy.
func (r *TLSReport) Totals() (success, failure int64) {
	for _, p := range r.Policies {
		success += p.Success
		failure += p.Failure
	}
	return
}

type jsonTLSReport struct {
	OrgName   string `json:"organization-name"`
	DateRange struct {
		Start string `json:"start-datetime"`
		End   string `json:"end-datetime"`
	} `json:"date-range"`
	ReportID string `json:"report-id"`
	Policies []struct {
		Policy struct {
			Type   string   `json:"policy-type"`
			Domain string   `json:"policy-domain"`
			MXHost []string `json:"mx-host"`
		} `json:"policy"`
		Summary struct {
			Success int64 `json:"total-successful-session-count"`
			Failure int64 `json:"total-failure-session-count"`
		} `json:"summary"`
		Failures []struct {
			ResultType    string `json:"result-type"`
			SendingIP     string `json:"sending-mta-ip"`
			ReceivingMX   string `json:"receiving-mx-hostname"`
			ReceivingIP   string `json:"receiving-ip"`
			Count         int64  `json:"failed-session-count"`
			FailureReason string `json:"failure-reason-code"`
		} `json:"failure-details"`
	} `json:"policies"`
}

// ParseTLS reads a TLS report.
func ParseTLS(doc []byte) (*TLSReport, error) {
	var j jsonTLSReport
	if err := json.Unmarshal(doc, &j); err != nil {
		return nil, fmt.Errorf("tls report: %w", err)
	}
	r := &TLSReport{OrgName: clean(j.OrgName, 200), ReportID: clean(j.ReportID, 200)}
	var err error
	if r.Begin, err = time.Parse(time.RFC3339, strings.TrimSpace(j.DateRange.Start)); err != nil {
		return nil, fmt.Errorf("tls report: start: %w", err)
	}
	if r.End, err = time.Parse(time.RFC3339, strings.TrimSpace(j.DateRange.End)); err != nil {
		return nil, fmt.Errorf("tls report: end: %w", err)
	}
	r.Begin, r.End = r.Begin.UTC(), r.End.UTC()
	if r.OrgName == "" || r.ReportID == "" || r.End.Before(r.Begin) || r.Begin.Year() < 2000 || r.End.Year() > 2100 {
		return nil, errors.New("tls report: missing organization-name, report-id or date range")
	}
	for _, p := range j.Policies {
		if len(r.Policies) >= MaxTLSPolicies {
			break
		}
		tp := TLSPolicy{
			Type:    lowerWord(p.Policy.Type),
			Domain:  strings.TrimSuffix(strings.ToLower(clean(p.Policy.Domain, 253)), "."),
			Success: max(p.Summary.Success, 0), Failure: max(p.Summary.Failure, 0),
		}
		for i, h := range p.Policy.MXHost {
			if i >= 10 {
				break
			}
			tp.MXHosts = append(tp.MXHosts, strings.ToLower(clean(h, 253)))
		}
		for _, f := range p.Failures {
			if len(tp.Failures) >= MaxTLSFailures {
				break
			}
			tp.Failures = append(tp.Failures, TLSFailure{
				ResultType: clean(f.ResultType, 64), SendingIP: clean(f.SendingIP, 64),
				ReceivingMX: strings.ToLower(clean(f.ReceivingMX, 253)), ReceivingIP: clean(f.ReceivingIP, 64),
				Count: max(f.Count, 0), FailureReason: clean(f.FailureReason, 200),
			})
		}
		r.Policies = append(r.Policies, tp)
	}
	return r, nil
}

// About reports whether the report is about domain or one of its
// subdomains: a report about another domain is not this domain's to show.
func (r *TLSReport) About(domain string) bool {
	for _, p := range r.Policies {
		if !sameOrSub(p.Domain, domain) {
			return false
		}
	}
	return len(r.Policies) > 0
}

// About reports whether the report's policy domain is domain or one of its
// subdomains.
func (r *DMARCReport) About(domain string) bool { return sameOrSub(r.Domain, domain) }

func sameOrSub(name, domain string) bool {
	name, domain = strings.ToLower(name), strings.ToLower(domain)
	return name == domain || strings.HasSuffix(name, "."+domain)
}
