package domain

import (
	"context"
	"testing"

	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
)

// One-step setup is offered while any record is missing, also when the
// domain is still active from a check made before the records changed.
func TestDNSHostOffered(t *testing.T) {
	dns := domaintest.New()
	dns.SetNS(testDomain, "ada.ns.cloudflare.com.")
	s := &Service{resolver: dns, cf: &Cloudflare{}}
	rec := func(typ, status string, required bool) RecordView {
		return RecordView{Record: Record{Type: typ, Required: required}, Status: status}
	}
	for name, c := range map[string]struct {
		v    View
		want string
	}{
		"active, stale SPF":       {View{Status: Active, Records: []RecordView{rec(TypeSPF, StatusMissing, true)}}, DNSHostCloudflare},
		"active, reporting unset": {View{Status: Active, Reporting: []RecordView{rec(TypeTLSRPT, StatusMissing, false)}}, DNSHostCloudflare},
		"failing":                 {View{Status: Failing}, DNSHostCloudflare},
		"all set":                 {View{Status: Active, Records: []RecordView{rec(TypeSPF, StatusPass, true)}}, ""},
		"free subdomain":          {View{Status: Active, Hosted: true, Records: []RecordView{rec(TypeSPF, StatusMissing, true)}}, ""},
	} {
		c.v.Name = testDomain
		s.setDNSHost(context.Background(), &c.v)
		if c.v.DNSHost != c.want {
			t.Errorf("%s: dns host %q, want %q", name, c.v.DNSHost, c.want)
		}
	}
}
