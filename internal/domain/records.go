// Package domain handles custom domains: the DNS records a domain needs,
// checking them, and activating the domain once they are in place.
package domain

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/outbound/provider"
	"github.com/mailsail-app/mailsail/internal/mail/reports"
)

// Record types, in display order.
const (
	TypeMX    = "mx"
	TypeSPF   = "spf"
	TypeDKIM  = "dkim"
	TypeDMARC = "dmarc"
	// Deliverability reporting, all optional: the MTA-STS policy's id,
	// the host serving the policy, and where TLS reports go.
	TypeMTASTS     = "mta_sts"
	TypeMTASTSHost = "mta_sts_host"
	TypeTLSRPT     = "tls_rpt"
)

// Check statuses.
const (
	StatusPass     = "pass"
	StatusMissing  = "missing"
	StatusMismatch = "mismatch"
	// StatusError means the lookup itself failed (timeout, SERVFAIL); the
	// record may be fine, so the domain's state is left alone.
	StatusError = "error"
)

// Record is one DNS record the domain owner must publish.
type Record struct {
	Type     string `json:"type"`     // mx, spf, dkim, dmarc, mta_sts, mta_sts_host, tls_rpt, imap_srv, submissions_srv, submission_srv, autoconfig, autodiscover
	DNSType  string `json:"dns_type"` // MX, TXT, CNAME or SRV
	Host     string `json:"host"`
	Expected string `json:"expected"`
	// Required records gate activation: MX for receiving, SPF and DKIM for
	// sending. DMARC is recommended but does not block.
	Required bool `json:"required"`
}

// Sending is the workspace's default sending relay, as far as a domain's
// DNS is concerned. The zero value means no relay yet.
type Sending struct {
	ProviderID uuid.UUID
	Kind       string
	// Include is what the SPF record includes in place of the relay's
	// own name (the server's MAILSAIL_SEND_SPF_INCLUDE); empty for none.
	Include string
}

// spf is the SPF record for the relay. Amazon SES needs its include;
// Resend and Postmark send with their own bounce domain, so the domain's
// own SPF only covers mail from its MX. An SMTP relay's servers are added
// by hand: extra mechanisms are allowed.
func (s Sending) spf() string {
	switch {
	case s.Include != "":
		return "v=spf1 mx include:" + s.Include + " ~all"
	case s.Kind == provider.KindSES:
		return "v=spf1 mx include:amazonses.com ~all"
	}
	return "v=spf1 mx ~all"
}

// OwnDKIM reports whether mail is signed with the domain's Mailsail key.
// Resend and Postmark sign with their own key, which is set up at the
// relay instead.
// Registers reports whether the relay sends only for domains registered
// with it (SES): Mailsail registers each one with its DKIM key.
func (s Sending) Registers() bool { return s.Kind == provider.KindSES }

func (s Sending) OwnDKIM() bool {
	return s.Kind != provider.KindResend && s.Kind != provider.KindPostmark
}

// ExpectedRecords lists the records for a domain. SPF depends on the
// sending relay; the Mailsail DKIM key is required unless the relay signs
// with its own.
func ExpectedRecords(name, mailHost, dkimSelector, dkimPublicKey string, snd Sending) []Record {
	return []Record{
		{Type: TypeMX, DNSType: "MX", Host: name, Expected: "10 " + mailHost, Required: true},
		{Type: TypeSPF, DNSType: "TXT", Host: name, Expected: snd.spf(), Required: true},
		{Type: TypeDKIM, DNSType: "TXT", Host: dkimSelector + "._domainkey." + name, Expected: "v=DKIM1; k=rsa; p=" + dkimPublicKey, Required: snd.OwnDKIM()},
		{Type: TypeDMARC, DNSType: "TXT", Host: "_dmarc." + name, Expected: "v=DMARC1; p=none; rua=mailto:" + DMARCReportAddress(name), Required: false},
	}
}

// DMARCReportAddress is where a domain's DMARC aggregate reports go.
func DMARCReportAddress(name string) string { return reports.DMARCLocal + "@" + name }

// TLSReportAddress is where a domain's SMTP TLS reports go.
func TLSReportAddress(name string) string { return reports.TLSLocal + "@" + name }

// ReportingRecords lists the optional records for deliverability
// reporting: TLS-RPT always, and MTA-STS when this server has a web host
// to serve the policy from. policyID changes whenever the policy does.
func ReportingRecords(name, webHost, policyID string) []Record {
	var out []Record
	if webHost != "" {
		out = append(out,
			Record{Type: TypeMTASTS, DNSType: "TXT", Host: "_mta-sts." + name, Expected: "v=STSv1; id=" + policyID},
			Record{Type: TypeMTASTSHost, DNSType: "CNAME", Host: "mta-sts." + name, Expected: webHost})
	}
	return append(out, Record{Type: TypeTLSRPT, DNSType: "TXT", Host: "_smtp._tls." + name, Expected: "v=TLSRPTv1; rua=mailto:" + TLSReportAddress(name)})
}

// IPResolver and CNAMEResolver are lookups the MTA-STS host check uses
// when the resolver offers them; the system resolver does.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// CNAMEResolver resolves a name's canonical name.
type CNAMEResolver interface {
	LookupCNAME(ctx context.Context, host string) (string, error)
}

// Resolver is the part of the DNS client the checker uses; tests substitute
// a fake.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Result is the outcome of checking one record.
type Result struct {
	Status   string
	Observed string
}

// CheckRecord looks the record up and compares it with what is expected.
func CheckRecord(ctx context.Context, r Resolver, rec Record, mailHost string) Result {
	switch rec.Type {
	case TypeMX:
		mxs, err := r.LookupMX(ctx, rec.Host)
		if res, done := lookupFailed(err, len(mxs)); done {
			return res
		}
		hosts := make([]string, 0, len(mxs))
		ok := false
		for _, mx := range mxs {
			h := strings.TrimSuffix(strings.ToLower(mx.Host), ".")
			if h == "" {
				hosts = append(hosts, ".") // RFC 7505 null MX: "accepts no mail"
				continue
			}
			hosts = append(hosts, h)
			ok = ok || h == strings.ToLower(mailHost)
		}
		return verdict(ok, strings.Join(hosts, ", "))

	case TypeSPF:
		txts, err := r.LookupTXT(ctx, rec.Host)
		spf := withPrefix(txts, "v=spf1")
		if res, done := lookupFailed(err, len(spf)); done {
			return res
		}
		// More than one SPF record is itself an error (RFC 7208 §3.2).
		return verdict(len(spf) == 1 && spfCovers(spf[0], rec.Expected), strings.Join(spf, " | "))

	case TypeDKIM:
		txts, err := r.LookupTXT(ctx, rec.Host)
		if res, done := lookupFailed(err, len(txts)); done {
			return res
		}
		want := tags(rec.Expected)["p"]
		ok := false
		for _, t := range txts {
			ok = ok || (want != "" && tags(t)["p"] == want)
		}
		return verdict(ok, strings.Join(txts, " | "))

	case TypeDMARC:
		txts, err := r.LookupTXT(ctx, rec.Host)
		dmarc := withPrefix(txts, "v=dmarc1")
		if res, done := lookupFailed(err, len(dmarc)); done {
			return res
		}
		// Any valid policy passes: a stricter one than the suggested
		// p=none is the owner's choice.
		p := strings.ToLower(tags(dmarc[0])["p"])
		return verdict(len(dmarc) == 1 && (p == "none" || p == "quarantine" || p == "reject"), strings.Join(dmarc, " | "))

	case TypeMTASTS:
		txts, err := r.LookupTXT(ctx, rec.Host)
		sts := withPrefix(txts, "v=stsv1")
		if res, done := lookupFailed(err, len(sts)); done {
			return res
		}
		// The id must be the current policy's, or senders keep the old one.
		return verdict(len(sts) == 1 && tags(sts[0])["id"] == tags(rec.Expected)["id"], strings.Join(sts, " | "))

	case TypeTLSRPT:
		txts, err := r.LookupTXT(ctx, rec.Host)
		rpt := withPrefix(txts, "v=tlsrptv1")
		if res, done := lookupFailed(err, len(rpt)); done {
			return res
		}
		// Other report addresses may be listed too; ours must be one.
		want := strings.ToLower(tags(rec.Expected)["rua"])
		ok := len(rpt) == 1 && slices.Contains(strings.Split(strings.ToLower(tags(rpt[0])["rua"]), ","), want)
		return verdict(ok, strings.Join(rpt, " | "))

	case TypeMTASTSHost, TypeAutoconfig, TypeAutodiscover:
		return checkHost(ctx, r, rec.Host, rec.Expected)

	case TypeIMAPSRV, TypeSubmissionsSRV, TypeSubmissionSRV:
		return checkSRV(ctx, r, rec.Host, rec.Expected)
	}
	return Result{Status: StatusError}
}

// checkHost passes when host is a CNAME of target, or resolves to one of
// target's addresses (an A record, or a CNAME through a chain).
func checkHost(ctx context.Context, r Resolver, host, target string) Result {
	target = strings.TrimSuffix(strings.ToLower(target), ".")
	observed := ""
	if cr, ok := r.(CNAMEResolver); ok {
		cname, err := cr.LookupCNAME(ctx, host)
		if err == nil {
			cname = strings.TrimSuffix(strings.ToLower(cname), ".")
			if cname == target {
				return Result{Status: StatusPass, Observed: cname}
			}
			if cname != strings.TrimSuffix(strings.ToLower(host), ".") {
				observed = cname
			}
		}
	}
	ir, ok := r.(IPResolver)
	if !ok {
		if observed != "" {
			return Result{Status: StatusMismatch, Observed: observed}
		}
		return Result{Status: StatusMissing}
	}
	have, err := ir.LookupIPAddr(ctx, host)
	if res, done := lookupFailed(err, len(have)); done {
		return res
	}
	want, err := ir.LookupIPAddr(ctx, target)
	if err != nil {
		return Result{Status: StatusError}
	}
	var addrs []string
	match := false
	for _, h := range have {
		addrs = append(addrs, h.IP.String())
		for _, w := range want {
			match = match || h.IP.Equal(w.IP)
		}
	}
	if observed == "" {
		observed = strings.Join(addrs, ", ")
	}
	return verdict(match, observed)
}

func verdict(ok bool, observed string) Result {
	if ok {
		return Result{Status: StatusPass, Observed: observed}
	}
	return Result{Status: StatusMismatch, Observed: observed}
}

// lookupFailed classifies a lookup with no usable answer: "no such record"
// is missing, any other failure is an error.
func lookupFailed(err error, found int) (Result, bool) {
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return Result{Status: StatusMissing}, true
		}
		return Result{Status: StatusError}, true
	}
	if found == 0 {
		return Result{Status: StatusMissing}, true
	}
	return Result{}, false
}

func withPrefix(txts []string, prefix string) []string {
	var out []string
	for _, t := range txts {
		t = strings.TrimSpace(t)
		if strings.HasPrefix(strings.ToLower(t), prefix) {
			out = append(out, t)
		}
	}
	return out
}

// spfCovers reports whether the published SPF record contains every
// mechanism of the expected one and ends in an "all" mechanism that does
// not allow everyone.
func spfCovers(published, expected string) bool {
	have := map[string]bool{}
	fields := strings.Fields(strings.ToLower(published))
	for _, f := range fields {
		have[strings.TrimPrefix(f, "+")] = true
	}
	for _, f := range strings.Fields(strings.ToLower(expected)) {
		if strings.HasSuffix(f, "all") {
			continue
		}
		if !have[f] {
			return false
		}
	}
	last := fields[len(fields)-1]
	return last == "~all" || last == "-all"
}

// spfWithin reports whether every term of the SPF record old is in want,
// so that want can take its place without dropping a sender.
func spfWithin(old, want string) bool {
	have := map[string]bool{}
	for _, f := range strings.Fields(strings.ToLower(want)) {
		have[f] = true
	}
	for _, f := range strings.Fields(strings.ToLower(old)) {
		if !have[strings.TrimPrefix(f, "+")] {
			return false
		}
	}
	return true
}

// tags parses a "k=v; k=v" record (DKIM, DMARC). Whitespace inside values
// is dropped, since DNS providers split long keys into chunks.
func tags(record string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(record, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(k))] = strings.Join(strings.Fields(v), "")
	}
	return out
}
