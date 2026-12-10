// Package msgauth checks where a received message really comes from: SPF,
// DKIM and DMARC (RFC 7208, 6376, 7489). Results are recorded on the
// message and feed the spam score; a DMARC failure under a reject or
// quarantine policy sends the message to junk.
package msgauth

import (
	"bytes"
	"context"
	"errors"
	"hash/fnv"
	"net"
	"strings"
	"sync"
	"time"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"golang.org/x/net/publicsuffix"
)

// Result values, as used in Authentication-Results (RFC 8601).
const (
	Pass      = "pass"
	Fail      = "fail"
	SoftFail  = "softfail"
	Neutral   = "neutral"
	None      = "none"
	TempError = "temperror"
	PermError = "permerror"
)

// Resolver is the DNS access the checks need; *net.Resolver satisfies it.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// Input describes one received message.
type Input struct {
	RemoteIP net.IP
	HELO     string
	MailFrom string // envelope sender; empty for bounces
	// FromDomain is the domain of the RFC 5322 From address.
	FromDomain string
	Raw        []byte
}

// Result is the outcome of all checks.
type Result struct {
	SPF       string `json:"spf"`
	SPFDomain string `json:"spf_domain,omitempty"`
	DKIM      string `json:"dkim"`
	// DKIMDomains are the d= domains of valid signatures.
	DKIMDomains []string `json:"dkim_domains,omitempty"`
	DMARC       string   `json:"dmarc"`
	// DMARCPolicy is the policy that applies to this message: none,
	// quarantine or reject; empty when the domain publishes no record.
	DMARCPolicy string `json:"dmarc_policy,omitempty"`
	FromDomain  string `json:"from_domain,omitempty"`
	// Source says who produced the verdicts: "local" or a relay kind.
	Source string `json:"source"`
}

// Checker runs the checks.
type Checker struct {
	Resolver Resolver
	// Timeout bounds all DNS work for one message. It is kept short so a
	// slow resolver cannot hold up delivery: checks that run out of time
	// report temperror, which costs no spam points.
	Timeout time.Duration
}

// New returns a checker using r, or the system resolver when r is nil.
func New(r Resolver) *Checker {
	if r == nil {
		r = net.DefaultResolver
	}
	return &Checker{Resolver: r, Timeout: 3 * time.Second}
}

// Check runs SPF, DKIM and DMARC. It never fails: DNS problems become
// temperror results.
func (c *Checker) Check(ctx context.Context, in Input) Result {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	res := Result{Source: "local", FromDomain: strings.ToLower(in.FromDomain)}
	// SPF and DKIM are independent; run them side by side.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		res.SPF, res.SPFDomain = c.checkSPF(ctx, in)
	}()
	res.DKIM, res.DKIMDomains = c.checkDKIM(ctx, in.Raw)
	wg.Wait()
	res.DMARC, res.DMARCPolicy = c.evaluateDMARC(ctx, res, in.Raw)
	return res
}

func (c *Checker) checkSPF(ctx context.Context, in Input) (string, string) {
	if in.RemoteIP == nil {
		return None, ""
	}
	sender := in.MailFrom
	if sender == "" {
		// Bounces are checked against the HELO identity (RFC 7208 §2.4).
		if in.HELO == "" {
			return None, ""
		}
		sender = "postmaster@" + in.HELO
	}
	domain := domainOf(sender)
	if domain == "" {
		return None, ""
	}
	r, _ := spf.CheckHostWithSender(in.RemoteIP, in.HELO, sender,
		spf.WithResolver(c.Resolver), spf.WithContext(ctx))
	return string(r), domain
}

func (c *Checker) checkDKIM(ctx context.Context, raw []byte) (string, []string) {
	vs, err := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT:        func(name string) ([]string, error) { return c.Resolver.LookupTXT(ctx, name) },
		MaxVerifications: 5,
	})
	if err != nil && !errors.Is(err, dkim.ErrTooManySignatures) {
		return PermError, nil
	}
	if len(vs) == 0 {
		return None, nil
	}
	var passed []string
	temp := false
	for _, v := range vs {
		switch {
		case v.Err == nil:
			passed = append(passed, strings.ToLower(v.Domain))
		case dkim.IsTempFail(v.Err):
			temp = true
		}
	}
	switch {
	case len(passed) > 0:
		return Pass, passed
	case temp:
		return TempError, nil
	default:
		return Fail, nil
	}
}

// evaluateDMARC applies the From domain's DMARC record to SPF and DKIM
// results already in res.
func (c *Checker) evaluateDMARC(ctx context.Context, res Result, raw []byte) (string, string) {
	if res.FromDomain == "" {
		return None, ""
	}
	rec, org, err := c.lookupDMARC(ctx, res.FromDomain)
	switch {
	case errors.Is(err, dmarc.ErrNoPolicy):
		return None, ""
	case err != nil && dmarc.IsTempFail(err):
		return TempError, ""
	case err != nil:
		return PermError, ""
	}
	policy := rec.Policy
	if org != res.FromDomain && rec.SubdomainPolicy != "" {
		policy = rec.SubdomainPolicy
	}
	if aligned(res, rec) {
		return Pass, string(policy)
	}
	// pct: the policy applies to that share of failing mail; the rest is
	// treated one step more leniently (RFC 7489 §6.6.4). Sampling is by a
	// hash of the message, so a redelivery gets the same answer.
	if rec.Percent != nil && *rec.Percent < 100 && sample(raw) >= *rec.Percent {
		switch policy {
		case dmarc.PolicyReject:
			policy = dmarc.PolicyQuarantine
		case dmarc.PolicyQuarantine:
			policy = dmarc.PolicyNone
		}
	}
	return Fail, string(policy)
}

// PolicyFor looks up the DMARC policy that applies to mail from domain,
// for relays that report a DMARC failure without the policy.
func (c *Checker) PolicyFor(ctx context.Context, domain string) string {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	domain = strings.ToLower(domain)
	rec, org, err := c.lookupDMARC(ctx, domain)
	if err != nil {
		return ""
	}
	if org != domain && rec.SubdomainPolicy != "" {
		return string(rec.SubdomainPolicy)
	}
	return string(rec.Policy)
}

// lookupDMARC finds the record for domain, falling back to its
// organizational domain. It returns the domain the record was found at.
func (c *Checker) lookupDMARC(ctx context.Context, domain string) (*dmarc.Record, string, error) {
	opts := &dmarc.LookupOptions{LookupTXT: func(name string) ([]string, error) { return c.Resolver.LookupTXT(ctx, name) }}
	rec, err := dmarc.LookupWithOptions(domain, opts)
	if err == nil || !errors.Is(err, dmarc.ErrNoPolicy) {
		return rec, domain, err
	}
	org := OrgDomain(domain)
	if org == domain {
		return nil, domain, err
	}
	rec, err = dmarc.LookupWithOptions(org, opts)
	return rec, org, err
}

func aligned(res Result, rec *dmarc.Record) bool {
	if res.SPF == Pass && alignedDomain(res.SPFDomain, res.FromDomain, rec.SPFAlignment) {
		return true
	}
	for _, d := range res.DKIMDomains {
		if alignedDomain(d, res.FromDomain, rec.DKIMAlignment) {
			return true
		}
	}
	return false
}

func alignedDomain(a, from string, mode dmarc.AlignmentMode) bool {
	a, from = strings.ToLower(strings.TrimSuffix(a, ".")), strings.ToLower(strings.TrimSuffix(from, "."))
	if a == "" {
		return false
	}
	if mode == dmarc.AlignmentStrict {
		return a == from
	}
	return OrgDomain(a) == OrgDomain(from)
}

// OrgDomain is the organizational domain (registrable domain) of d:
// mail.example.co.uk → example.co.uk.
func OrgDomain(d string) string {
	d = strings.ToLower(strings.TrimSuffix(d, "."))
	if org, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil {
		return org
	}
	return d
}

func sample(raw []byte) int {
	h := fnv.New32a()
	h.Write(raw)
	return int(h.Sum32() % 100)
}

func domainOf(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 {
		return strings.ToLower(strings.TrimSuffix(addr[i+1:], "."))
	}
	return ""
}

// DomainOf returns the domain part of an address, lowercased.
func DomainOf(addr string) string { return domainOf(addr) }
