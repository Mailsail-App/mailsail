//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/domain"
)

// A domain whose MX points at another mail service says so, so the admin
// knows that changing it moves the domain's mail here.
func TestDomainReceivesElsewhere(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	v := e.addDomain(owner, "harbour.test")
	if v.MailElsewhere == nil || len(v.MailElsewhere) != 0 {
		t.Fatalf("new domain without MX: %#v", v.MailElsewhere)
	}

	e.dns.SetMX("harbour.test", "isaac.mx.cloudflare.net.", "amir.mx.cloudflare.net.")
	owner.post("/admin/domains/"+v.ID.String()+"/check", nil).want(200).decode(&v)
	if strings.Join(v.MailElsewhere, ",") != "isaac.mx.cloudflare.net,amir.mx.cloudflare.net" {
		t.Fatalf("mail elsewhere: %#v", v.MailElsewhere)
	}

	// Pointing MX here clears it.
	e.publishDNS(v)
	owner.post("/admin/domains/"+v.ID.String()+"/check", nil).want(200).decode(&v)
	if len(v.MailElsewhere) != 0 || !v.Receiving {
		t.Fatalf("after moving MX: %#v receiving=%v", v.MailElsewhere, v.Receiving)
	}
	_ = domain.TypeMX
}
