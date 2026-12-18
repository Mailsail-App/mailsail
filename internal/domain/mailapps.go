package domain

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mailapps"
)

// Records that let mail apps set themselves up, all optional: SRV records
// for IMAP and SMTP submission (RFC 6186, RFC 8314) and the hosts
// Thunderbird and Outlook ask for their settings.
const (
	TypeIMAPSRV        = "imap_srv"        // _imaps._tcp
	TypeSubmissionsSRV = "submissions_srv" // _submissions._tcp (465)
	TypeSubmissionSRV  = "submission_srv"  // _submission._tcp (587)
	TypeAutoconfig     = "autoconfig"      // autoconfig.<domain>
	TypeAutodiscover   = "autodiscover"    // autodiscover.<domain>
)

// isMailApp reports whether a record type is one of the mail-app ones.
func isMailApp(t string) bool {
	switch t {
	case TypeIMAPSRV, TypeSubmissionsSRV, TypeSubmissionSRV, TypeAutoconfig, TypeAutodiscover:
		return true
	}
	return false
}

// SetMailApps tells the service how mail apps reach this server, for the
// records it suggests. Settings that are not Enabled leave them out.
func (s *Service) SetMailApps(m mailapps.Settings) { s.mailApps = m }

// MailAppRecords lists the records for mail apps: an SRV record per
// listener that is on, and, when this server has a web host, the
// autoconfig and autodiscover hosts pointing at it.
func MailAppRecords(name, webHost string, m mailapps.Settings) []Record {
	if !m.Enabled() {
		return nil
	}
	srv := func(typ, service string, sv mailapps.Server) Record {
		return Record{Type: typ, DNSType: "SRV", Host: service + "._tcp." + name, Expected: fmt.Sprintf("0 1 %d %s", sv.Port, sv.Host)}
	}
	var out []Record
	for _, sv := range m.Incoming() {
		if sv.Socket == mailapps.SocketTLS {
			out = append(out, srv(TypeIMAPSRV, "_imaps", sv))
		}
	}
	for _, sv := range m.Outgoing() {
		if sv.Socket == mailapps.SocketTLS {
			out = append(out, srv(TypeSubmissionsSRV, "_submissions", sv))
		} else {
			out = append(out, srv(TypeSubmissionSRV, "_submission", sv))
		}
	}
	if webHost != "" {
		out = append(out,
			Record{Type: TypeAutoconfig, DNSType: "CNAME", Host: "autoconfig." + name, Expected: webHost},
			Record{Type: TypeAutodiscover, DNSType: "CNAME", Host: "autodiscover." + name, Expected: webHost})
	}
	return out
}

func (s *Service) mailAppRecords(d dbgen.Domain) []Record {
	if s.isHosted(d.Name) {
		return nil // the operator's records cover hosted subdomains
	}
	return MailAppRecords(d.Name, s.webHost, s.mailApps)
}

// SRVResolver looks up SRV records; the system resolver does.
type SRVResolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
}

// checkSRV passes when one of the SRV records at host names the expected
// port and target ("priority weight port target"; priority and weight are
// the owner's choice).
func checkSRV(ctx context.Context, r Resolver, host, expected string) Result {
	sr, ok := r.(SRVResolver)
	if !ok {
		return Result{Status: StatusError}
	}
	var port uint16
	var target string
	if _, err := fmt.Sscanf(expected, "0 1 %d %s", &port, &target); err != nil {
		return Result{Status: StatusError}
	}
	_, srvs, err := sr.LookupSRV(ctx, "", "", host)
	if res, done := lookupFailed(err, len(srvs)); done {
		return res
	}
	var seen []string
	match := false
	for _, s := range srvs {
		t := strings.TrimSuffix(strings.ToLower(s.Target), ".")
		seen = append(seen, fmt.Sprintf("%d %d %d %s", s.Priority, s.Weight, s.Port, t))
		match = match || (s.Port == port && t == strings.ToLower(target))
	}
	return verdict(match, strings.Join(seen, ", "))
}

// Serves reports whether name is a verified domain of a workspace on this
// server, or the hosted service's own domain, so autoconfiguration may
// answer for it.
func (s *Service) Serves(ctx context.Context, name string) (bool, error) {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if !strings.Contains(name, ".") {
		return false, nil
	}
	if s.hosted != "" && name == s.hosted {
		// Thunderbird asks autoconfig.<hosted domain> for workspaces on
		// its subdomains, after finding the MX there.
		return true, nil
	}
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		_, err := q.MTASTSPolicyDomain(ctx, name)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// MailAppHostDomain returns the domain an autoconfig.<domain> or
// autodiscover.<domain> host stands for.
func MailAppHostDomain(host string) (string, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	for _, p := range []string{"autoconfig.", "autodiscover."} {
		if name, ok := strings.CutPrefix(host, p); ok && strings.Contains(name, ".") {
			return name, true
		}
	}
	return "", false
}

// IsMailAppHost reports whether host is autoconfig.<domain> or
// autodiscover.<domain> for a verified domain, so the TLS proxy may get a
// certificate for it. False while mail apps are off.
func (s *Service) IsMailAppHost(ctx context.Context, host string) (bool, error) {
	name, ok := MailAppHostDomain(host)
	if !ok || !s.mailApps.Enabled() {
		return false, nil
	}
	return s.Serves(ctx, name)
}
