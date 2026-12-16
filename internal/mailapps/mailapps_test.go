package mailapps

import (
	"encoding/xml"
	"strings"
	"testing"
)

var all = Settings{Host: "mail.example.com", IMAPTLS: true, IMAPStartTLS: true, SubmissionTLS: true, SubmissionStartTLS: true}

func TestServers(t *testing.T) {
	if (Settings{}).Enabled() || (Settings{Host: "h", SubmissionTLS: true}).Enabled() || !(Settings{Host: "h", IMAPStartTLS: true}).Enabled() {
		t.Fatal("Enabled is wrong")
	}
	in, out := all.Incoming(), all.Outgoing()
	if len(in) != 2 || in[0] != (Server{"imap", "mail.example.com", 993, SocketTLS}) || in[1].Port != 143 || in[1].Socket != SocketSTARTTLS {
		t.Fatalf("incoming %+v", in)
	}
	if len(out) != 2 || out[0].Port != 465 || out[1] != (Server{"smtp", "mail.example.com", 587, SocketSTARTTLS}) {
		t.Fatalf("outgoing %+v", out)
	}
	for email, want := range map[string]string{"a@Example.COM": "example.com", "a@b@c.test": "c.test", "x": "", "@b.test": "", "a@": ""} {
		if got := DomainOf(email); got != want {
			t.Errorf("DomainOf(%q) = %q", email, got)
		}
	}
}

func TestAutoconfig(t *testing.T) {
	var c struct {
		Provider struct {
			ID       string `xml:"id,attr"`
			Domain   string `xml:"domain"`
			Incoming []struct {
				Type     string `xml:"type,attr"`
				Hostname string `xml:"hostname"`
				Port     int    `xml:"port"`
				Socket   string `xml:"socketType"`
				Username string `xml:"username"`
				Auth     string `xml:"authentication"`
			} `xml:"incomingServer"`
			Outgoing []struct {
				Type   string `xml:"type,attr"`
				Port   int    `xml:"port"`
				Socket string `xml:"socketType"`
			} `xml:"outgoingServer"`
		} `xml:"emailProvider"`
	}
	raw := all.Autoconfig("northquay.co")
	if !strings.HasPrefix(string(raw), "<?xml") {
		t.Fatalf("no XML header:\n%s", raw)
	}
	if err := xml.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	p := c.Provider
	if p.ID != "northquay.co" || p.Domain != "northquay.co" || len(p.Incoming) != 2 || len(p.Outgoing) != 2 {
		t.Fatalf("%+v", p)
	}
	in := p.Incoming[0]
	if in.Type != "imap" || in.Hostname != "mail.example.com" || in.Port != 993 || in.Socket != "SSL" ||
		in.Username != "%EMAILADDRESS%" || in.Auth != "password-cleartext" {
		t.Fatalf("incoming %+v", in)
	}
	if p.Incoming[1].Socket != "STARTTLS" || p.Outgoing[0].Type != "smtp" || p.Outgoing[0].Port != 465 || p.Outgoing[1].Socket != "STARTTLS" {
		t.Fatalf("%+v", p)
	}
}

func TestAutodiscover(t *testing.T) {
	req := `<?xml version="1.0" encoding="utf-8"?>
<Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/requestschema/2006">
  <Request>
    <EMailAddress>harriet@northquay.co</EMailAddress>
    <AcceptableResponseSchema>http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a</AcceptableResponseSchema>
  </Request>
</Autodiscover>`
	email, err := AutodiscoverEmail(strings.NewReader(req))
	if err != nil || email != "harriet@northquay.co" {
		t.Fatalf("%q %v", email, err)
	}
	for _, bad := range []string{"", "<x", "<Autodiscover><Request><EMailAddress>nobody</EMailAddress></Request></Autodiscover>"} {
		if _, err := AutodiscoverEmail(strings.NewReader(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}

	var r struct {
		XMLName  xml.Name
		Response struct {
			XMLName xml.Name
			Account struct {
				Type     string `xml:"AccountType"`
				Action   string `xml:"Action"`
				Protocol []struct {
					Type, Server, LoginName, Encryption string
					Port                                int
				} `xml:"Protocol"`
			} `xml:"Account"`
		} `xml:"Response"`
	}
	if err := xml.Unmarshal(all.Autodiscover(email), &r); err != nil {
		t.Fatal(err)
	}
	if r.XMLName.Space != adResponseNS || r.Response.XMLName.Space != adOutlookNS {
		t.Fatalf("namespaces %v %v", r.XMLName, r.Response.XMLName)
	}
	a := r.Response.Account
	if a.Type != "email" || a.Action != "settings" || len(a.Protocol) != 2 {
		t.Fatalf("%+v", a)
	}
	if p := a.Protocol[0]; p.Type != "IMAP" || p.Server != "mail.example.com" || p.Port != 993 || p.Encryption != "SSL" || p.LoginName != email {
		t.Fatalf("imap %+v", p)
	}
	if p := a.Protocol[1]; p.Type != "SMTP" || p.Port != 465 {
		t.Fatalf("smtp %+v", p)
	}
	// STARTTLS only.
	s := Settings{Host: "h.test", IMAPStartTLS: true, SubmissionStartTLS: true}
	r.Response.Account.Protocol = nil
	if err := xml.Unmarshal(s.Autodiscover(email), &r); err != nil {
		t.Fatal(err)
	}
	if p := r.Response.Account.Protocol; p[0].Port != 143 || p[0].Encryption != "TLS" || p[1].Port != 587 || p[1].Encryption != "TLS" {
		t.Fatalf("%+v", p)
	}
}

func TestAppleProfile(t *testing.T) {
	accts := []Account{{Address: "harriet@northquay.co", DisplayName: "Harriet <Chen> & Co"}, {Address: "h@other.test", DisplayName: "H"}}
	raw := all.AppleProfile(accts)
	// A well-formed plist.
	d := xml.NewDecoder(strings.NewReader(string(raw)))
	d.Strict = true
	for {
		_, err := d.Token()
		if err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("%v:\n%s", err, raw)
			}
			break
		}
	}
	s := string(raw)
	for _, want := range []string{
		"<string>EmailTypeIMAP</string>", "<string>com.apple.mail.managed</string>", "<string>Configuration</string>",
		"<key>IncomingMailServerHostName</key>\n<string>mail.example.com</string>",
		"<key>IncomingMailServerPortNumber</key>\n<integer>993</integer>",
		"<key>OutgoingMailServerPortNumber</key>\n<integer>465</integer>",
		"<key>IncomingMailServerUsername</key>\n<string>harriet@northquay.co</string>",
		"Harriet &lt;Chen&gt; &amp; Co", "<string>com.example.mail.mail.harriet@northquay.co</string>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "<key>IncomingPassword</key>") || strings.Contains(s, "<key>OutgoingPassword</key>") {
		t.Fatal("the profile holds a password")
	}
	if strings.Count(s, "com.apple.mail.managed") != 2 {
		t.Fatal("want one payload per account")
	}
	// The same accounts give the same UUIDs, so a new profile replaces the old.
	if string(all.AppleProfile(accts)) != s {
		t.Fatal("profile is not stable")
	}
	if string(all.AppleProfile(accts[:1])) == s {
		t.Fatal("different accounts, same profile")
	}
}
