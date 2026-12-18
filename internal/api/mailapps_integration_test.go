//go:build integration

package api

import (
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emersion/go-sasl"

	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mailapps"
	"github.com/mailsail-app/mailsail/internal/obs"
)

var testMailApps = mailapps.Settings{Host: "imap.mailsail.test", IMAPTLS: true, SubmissionTLS: true, SubmissionStartTLS: true}

// enableMailApps turns on autoconfiguration: the router is built again
// with mail-app settings, and domains suggest their records.
func enableMailApps(e *env) {
	e.domains.SetMailApps(testMailApps)
	e.domains.SetWebHost("web.mailsail.test")
	d := e.deps
	d.MailApps = testMailApps
	d.Registry = obs.NewRegistry()
	old := e.srv
	e.handler = NewRouter(d)
	e.srv = httptest.NewServer(e.handler)
	old.Close()
	e.t.Cleanup(e.srv.Close)
}

func TestMailAppsOff(t *testing.T) {
	w := newJMAPWorld(t)
	var info mailAppsInfo
	w.owner.get("/account/mail-apps").want(200).decode(&info)
	if info.Enabled || len(info.Incoming) != 0 {
		t.Fatalf("%+v", info)
	}
	w.owner.get("/account/mail-apps/apple-profile").want(404)
	if r := w.owner.get("!/mail/config-v1.1.xml?emailaddress=harriet@northquay.co"); r.Status == 200 && strings.Contains(string(r.Body), "clientConfig") {
		t.Fatal("autoconfig served while IMAP is off")
	}
	var v []domain.View
	w.owner.get("/admin/domains").want(200).decode(&v)
	if len(v) != 1 || len(v[0].MailApps) != 0 {
		t.Fatalf("mail-app records while IMAP is off: %+v", v)
	}
}

func TestMailApps(t *testing.T) {
	w := newIMAPWorld(t)
	enableMailApps(w.e)

	// Thunderbird: by email address, and on the autoconfig host.
	r := w.owner.get("!/mail/config-v1.1.xml?emailaddress=harriet@northquay.co").want(200)
	body := string(r.Body)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/xml") || !strings.Contains(body, "<domain>northquay.co</domain>") ||
		!strings.Contains(body, "<hostname>imap.mailsail.test</hostname>") || !strings.Contains(body, "<port>993</port>") ||
		!strings.Contains(body, "<port>587</port>") {
		t.Fatalf("%s\n%s", r.Header, body)
	}
	anon := w.e.client()
	anon.host = "autoconfig.northquay.co"
	if r := anon.get("!/.well-known/autoconfig/mail/config-v1.1.xml").want(200); !strings.Contains(string(r.Body), "<domain>northquay.co</domain>") {
		t.Fatalf("%s", r.Body)
	}
	anon.host = ""
	anon.get("!/mail/config-v1.1.xml?emailaddress=someone@unknown.test").want(404)
	anon.get("!/mail/config-v1.1.xml").want(404)

	// Outlook.
	req := `<?xml version="1.0" encoding="utf-8"?><Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/requestschema/2006"><Request><EMailAddress>harriet@northquay.co</EMailAddress><AcceptableResponseSchema>http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a</AcceptableResponseSchema></Request></Autodiscover>`
	for _, p := range []string{"!/autodiscover/autodiscover.xml", "!/Autodiscover/Autodiscover.xml"} {
		r := anon.post(p, []byte(req)).want(200)
		if b := string(r.Body); !strings.Contains(b, "<LoginName>harriet@northquay.co</LoginName>") || !strings.Contains(b, "<Port>993</Port>") || !strings.Contains(b, "<Port>465</Port>") {
			t.Fatalf("%s", b)
		}
	}
	anon.post("!/autodiscover/autodiscover.xml", []byte(strings.ReplaceAll(req, "northquay.co", "unknown.test"))).want(404)
	anon.post("!/autodiscover/autodiscover.xml", []byte("not xml")).want(400)

	// Certificates on demand for the autoconfig hosts of verified domains.
	anon.get("!/tls/allowed?domain=autoconfig.northquay.co").want(200)
	anon.get("!/tls/allowed?domain=autodiscover.northquay.co").want(200)
	anon.get("!/tls/allowed?domain=autoconfig.unknown.test").want(404)

	// The settings page and the Apple profile.
	var info mailAppsInfo
	w.owner.get("/account/mail-apps").want(200).decode(&info)
	if !info.Enabled || len(info.Incoming) != 1 || info.Incoming[0].Port != 993 || len(info.Outgoing) != 2 ||
		strings.Join(info.Addresses, ",") != "harriet@northquay.co" || info.Username != "owner@northquay.co" {
		t.Fatalf("%+v", info)
	}
	r = w.owner.get("/account/mail-apps/apple-profile").want(200)
	if r.Header.Get("Content-Type") != "application/x-apple-aspen-config" || !strings.Contains(r.Header.Get("Content-Disposition"), ".mobileconfig") ||
		!strings.Contains(string(r.Body), "<string>harriet@northquay.co</string>") {
		t.Fatalf("%s\n%s", r.Header, r.Body)
	}
	w.owner.get("/account/mail-apps/apple-profile?address=harriet@northquay.co").want(200)
	w.owner.get("/account/mail-apps/apple-profile?address=nobody@northquay.co").want(404)
	anon.get("/account/mail-apps/apple-profile").want(401)

	// The domain suggests the records, and checks them.
	var list []domain.View
	w.owner.get("/admin/domains").want(200).decode(&list)
	d := list[0]
	if len(d.MailApps) != 5 {
		t.Fatalf("mail-app records: %+v", d.MailApps)
	}
	for _, rec := range d.MailApps {
		if rec.Status != domain.StatusMissing {
			t.Errorf("%s before publishing: %s", rec.Type, rec.Status)
		}
		switch rec.DNSType {
		case "SRV":
			var port uint16
			parts := strings.Fields(rec.Expected)
			for _, c := range parts[2] {
				port = port*10 + uint16(c-'0')
			}
			w.e.dns.SetSRV(rec.Host, &net.SRV{Target: parts[3] + ".", Port: port, Priority: 0, Weight: 1})
		case "CNAME":
			w.e.dns.SetCNAME(rec.Host, rec.Expected)
		}
	}
	w.owner.post("/admin/domains/"+d.ID.String()+"/check", nil).want(200).decode(&d)
	for _, rec := range d.MailApps {
		if rec.Status != domain.StatusPass {
			t.Errorf("%s after publishing: %s (%s)", rec.Type, rec.Status, rec.Observed)
		}
	}
	if d.Status != domain.Active {
		t.Fatalf("status %s", d.Status)
	}

	// Mail apps set up this way sign in with the mailbox address.
	c := w.dial(t, nil)
	if err := c.Login("harriet@northquay.co", w.secret).Wait(); err != nil {
		t.Fatalf("IMAP sign-in with the mailbox address: %v", err)
	}
	c2 := w.dial(t, nil)
	if err := c2.Login("someone@northquay.co", w.secret).Wait(); err == nil {
		t.Fatal("signed in as an address that is not the user's")
	}
	sc := smtpDial(t, startSubmission(t, w))
	if err := sc.Auth(sasl.NewPlainClient("", "harriet@northquay.co", w.secret)); err != nil {
		t.Fatalf("SMTP sign-in with the mailbox address: %v", err)
	}
}
