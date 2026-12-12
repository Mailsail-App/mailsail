package reports

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
)

// MaxDMARCRecords bounds the rows kept from one aggregate report. Big
// receivers send one row per source IP and outcome; a few thousand is
// already a very busy domain.
const MaxDMARCRecords = 5000

// DMARCReport is an aggregate report (RFC 7489 appendix C), reduced to
// what Mailsail shows.
type DMARCReport struct {
	OrgName  string
	Email    string
	ReportID string
	Begin    time.Time
	End      time.Time
	// Domain is the policy domain the report is about.
	Domain  string
	Policy  string // p=
	Records []DMARCRecord
	// Truncated is set when rows past MaxDMARCRecords were dropped.
	Truncated bool
}

// DMARCRecord is one row: mail from one source IP with one outcome.
type DMARCRecord struct {
	SourceIP    netip.Addr
	Count       int
	Disposition string // none, quarantine, reject
	// DKIM and SPF are the policy-evaluated (aligned) results: pass or fail.
	DKIM       string
	SPF        string
	HeaderFrom string
	// The first raw authentication result of each kind, for display.
	DKIMDomain string
	DKIMResult string
	SPFDomain  string
	SPFResult  string
}

// Pass reports whether the row's mail passed DMARC: aligned DKIM or SPF.
func (r DMARCRecord) Pass() bool { return r.DKIM == "pass" || r.SPF == "pass" }

type xmlFeedback struct {
	XMLName  xml.Name `xml:"feedback"`
	Metadata struct {
		OrgName   string `xml:"org_name"`
		Email     string `xml:"email"`
		ReportID  string `xml:"report_id"`
		DateRange struct {
			Begin string `xml:"begin"`
			End   string `xml:"end"`
		} `xml:"date_range"`
	} `xml:"report_metadata"`
	Policy struct {
		Domain string `xml:"domain"`
		P      string `xml:"p"`
	} `xml:"policy_published"`
	Records []struct {
		Row struct {
			SourceIP  string `xml:"source_ip"`
			Count     string `xml:"count"`
			Evaluated struct {
				Disposition string `xml:"disposition"`
				DKIM        string `xml:"dkim"`
				SPF         string `xml:"spf"`
			} `xml:"policy_evaluated"`
		} `xml:"row"`
		Identifiers struct {
			HeaderFrom string `xml:"header_from"`
		} `xml:"identifiers"`
		Auth struct {
			DKIM []struct {
				Domain string `xml:"domain"`
				Result string `xml:"result"`
			} `xml:"dkim"`
			SPF []struct {
				Domain string `xml:"domain"`
				Result string `xml:"result"`
			} `xml:"spf"`
		} `xml:"auth_results"`
	} `xml:"record"`
}

// ParseDMARC reads an aggregate report. Element names are matched in any
// namespace, so drafts of the next version parse too.
func ParseDMARC(doc []byte) (*DMARCReport, error) {
	var f xmlFeedback
	dec := xml.NewDecoder(bytes.NewReader(doc))
	dec.CharsetReader = charset.NewReaderLabel // some reporters still send ISO-8859-1
	dec.Strict = true
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("dmarc report: %w", err)
	}
	r := &DMARCReport{
		OrgName:  clean(f.Metadata.OrgName, 200),
		Email:    clean(f.Metadata.Email, 254),
		ReportID: clean(f.Metadata.ReportID, 200),
		Domain:   strings.TrimSuffix(strings.ToLower(clean(f.Policy.Domain, 253)), "."),
		Policy:   lowerWord(f.Policy.P),
	}
	var err error
	if r.Begin, err = unixTime(f.Metadata.DateRange.Begin); err != nil {
		return nil, fmt.Errorf("dmarc report: begin: %w", err)
	}
	if r.End, err = unixTime(f.Metadata.DateRange.End); err != nil {
		return nil, fmt.Errorf("dmarc report: end: %w", err)
	}
	if r.OrgName == "" || r.ReportID == "" || r.Domain == "" || r.End.Before(r.Begin) {
		return nil, errors.New("dmarc report: missing org_name, report_id, domain or date range")
	}
	for _, x := range f.Records {
		if len(r.Records) >= MaxDMARCRecords {
			r.Truncated = true
			break
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(x.Row.SourceIP))
		if err != nil {
			continue
		}
		var n int
		if _, err := fmt.Sscan(strings.TrimSpace(x.Row.Count), &n); err != nil || n < 0 {
			continue
		}
		rec := DMARCRecord{
			SourceIP: ip.Unmap(), Count: min(n, 1<<30),
			Disposition: lowerWord(x.Row.Evaluated.Disposition),
			DKIM:        lowerWord(x.Row.Evaluated.DKIM),
			SPF:         lowerWord(x.Row.Evaluated.SPF),
			HeaderFrom:  strings.ToLower(clean(x.Identifiers.HeaderFrom, 253)),
		}
		if len(x.Auth.DKIM) > 0 {
			rec.DKIMDomain, rec.DKIMResult = strings.ToLower(clean(x.Auth.DKIM[0].Domain, 253)), lowerWord(x.Auth.DKIM[0].Result)
		}
		if len(x.Auth.SPF) > 0 {
			rec.SPFDomain, rec.SPFResult = strings.ToLower(clean(x.Auth.SPF[0].Domain, 253)), lowerWord(x.Auth.SPF[0].Result)
		}
		r.Records = append(r.Records, rec)
	}
	return r, nil
}

// unixTime parses a report's seconds since the epoch.
func unixTime(s string) (time.Time, error) {
	var n int64
	if _, err := fmt.Sscan(strings.TrimSpace(s), &n); err != nil {
		return time.Time{}, err
	}
	// Between 2000 and 2100: anything else is garbage.
	if n < 946684800 || n > 4102444800 {
		return time.Time{}, fmt.Errorf("out of range: %d", n)
	}
	return time.Unix(n, 0).UTC(), nil
}

// clean trims a free-text field and bounds its length.
func clean(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n]
	}
	return strings.ToValidUTF8(s, "")
}

// lowerWord keeps a short keyword such as "pass" or "quarantine".
func lowerWord(s string) string { return strings.ToLower(clean(s, 32)) }
