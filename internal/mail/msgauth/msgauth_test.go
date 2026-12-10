package msgauth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
)

const plain = "From: Alice <alice@example.com>\r\nTo: bob@mailsail.test\r\nSubject: hi\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\nMessage-ID: <1@example.com>\r\n\r\nHello\r\n"

type signer struct {
	key    ed25519.PrivateKey
	domain string
}

func newSigner(t *testing.T, r *domaintest.Resolver, domain string) signer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.SetTXT("sel._domainkey."+domain, "v=DKIM1; k=ed25519; p="+base64.StdEncoding.EncodeToString(pub))
	return signer{key: priv, domain: domain}
}

func (s signer) sign(t *testing.T, raw string) []byte {
	t.Helper()
	var out bytes.Buffer
	err := dkim.Sign(&out, strings.NewReader(raw), &dkim.SignOptions{Domain: s.domain, Selector: "sel", Signer: s.key})
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSPF(t *testing.T) {
	r := domaintest.New()
	r.SetTXT("example.com", "v=spf1 ip4:192.0.2.1 -all")
	r.SetTXT("soft.example", "v=spf1 ip4:192.0.2.1 ~all")
	r.SetTXT("broken.example", "v=spf1 frobnicate -all")
	r.SetTXT("helo.example", "v=spf1 a -all")
	r.SetIP("helo.example", "192.0.2.9")
	c := New(r)
	cases := []struct {
		name string
		in   Input
		want string
	}{
		{"pass", Input{RemoteIP: net.ParseIP("192.0.2.1"), MailFrom: "a@example.com"}, Pass},
		{"fail", Input{RemoteIP: net.ParseIP("198.51.100.7"), MailFrom: "a@example.com"}, Fail},
		{"softfail", Input{RemoteIP: net.ParseIP("198.51.100.7"), MailFrom: "a@soft.example"}, SoftFail},
		{"no record", Input{RemoteIP: net.ParseIP("198.51.100.7"), MailFrom: "a@nothing.example"}, None},
		{"permerror", Input{RemoteIP: net.ParseIP("198.51.100.7"), MailFrom: "a@broken.example"}, PermError},
		{"bounce uses helo", Input{RemoteIP: net.ParseIP("192.0.2.9"), HELO: "helo.example"}, Pass},
		{"bounce without helo", Input{RemoteIP: net.ParseIP("192.0.2.9")}, None},
		{"no ip", Input{MailFrom: "a@example.com"}, None},
		{"no domain", Input{RemoteIP: net.ParseIP("192.0.2.1"), MailFrom: "nobody"}, None},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.in.Raw = []byte(plain)
			if got := c.Check(context.Background(), tc.in).SPF; got != tc.want {
				t.Errorf("SPF %s, want %s", got, tc.want)
			}
		})
	}
	r.Err = &net.DNSError{Err: "timeout", IsTimeout: true, IsTemporary: true}
	if got := c.Check(context.Background(), Input{RemoteIP: net.ParseIP("192.0.2.1"), MailFrom: "a@example.com", Raw: []byte(plain)}).SPF; got != TempError {
		t.Errorf("DNS timeout: SPF %s", got)
	}
}

func TestDKIM(t *testing.T) {
	r := domaintest.New()
	s := newSigner(t, r, "example.com")
	c := New(r)

	signed := s.sign(t, plain)
	res := c.Check(context.Background(), Input{Raw: signed})
	if res.DKIM != Pass || len(res.DKIMDomains) != 1 || res.DKIMDomains[0] != "example.com" {
		t.Errorf("valid signature: %+v", res)
	}

	tampered := bytes.Replace(signed, []byte("Hello"), []byte("Hacked"), 1)
	if res := c.Check(context.Background(), Input{Raw: tampered}); res.DKIM != Fail {
		t.Errorf("tampered body: %s", res.DKIM)
	}
	if res := c.Check(context.Background(), Input{Raw: []byte(plain)}); res.DKIM != None {
		t.Errorf("unsigned: %s", res.DKIM)
	}
	r.Err = &net.DNSError{Err: "timeout", IsTimeout: true, IsTemporary: true}
	if res := c.Check(context.Background(), Input{Raw: signed}); res.DKIM != TempError {
		t.Errorf("DNS failure: %s", res.DKIM)
	}
	r.Err = nil
	if res := c.Check(context.Background(), Input{Raw: []byte("DKIM-Signature: garbage\r\n")}); res.DKIM == Pass {
		t.Errorf("garbage header passed")
	}
}

func TestDMARC(t *testing.T) {
	r := domaintest.New()
	r.SetTXT("_dmarc.example.com", "v=DMARC1; p=reject; sp=quarantine")
	r.SetTXT("_dmarc.strict.example", "v=DMARC1; p=quarantine; adkim=s; aspf=s")
	r.SetTXT("_dmarc.lax.example", "v=DMARC1; p=none")
	r.SetTXT("_dmarc.half.example", "v=DMARC1; p=reject; pct=0")
	r.SetTXT("example.com", "v=spf1 ip4:192.0.2.1 -all")
	r.SetTXT("bounce.example.com", "v=spf1 ip4:192.0.2.1 -all")
	r.SetTXT("strict.example", "v=spf1 ip4:192.0.2.1 -all")
	r.SetTXT("mail.strict.example", "v=spf1 ip4:192.0.2.1 -all")
	r.SetTXT("evil.example", "v=spf1 ip4:203.0.113.5 -all")
	exampleKey := newSigner(t, r, "example.com")
	subKey := newSigner(t, r, "news.example.com")
	evilKey := newSigner(t, r, "evil.example")
	c := New(r)
	good, spoof := net.ParseIP("192.0.2.1"), net.ParseIP("203.0.113.5")

	cases := []struct {
		name       string
		in         Input
		wantDMARC  string
		wantPolicy string
	}{
		{"spf aligned", Input{RemoteIP: good, MailFrom: "a@example.com", FromDomain: "example.com", Raw: []byte(plain)}, Pass, "reject"},
		{"spf relaxed subdomain", Input{RemoteIP: good, MailFrom: "a@bounce.example.com", FromDomain: "example.com", Raw: []byte(plain)}, Pass, "reject"},
		{"dkim aligned", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "example.com", Raw: exampleKey.sign(t, plain)}, Pass, "reject"},
		{"dkim relaxed subdomain", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "example.com", Raw: subKey.sign(t, plain)}, Pass, "reject"},
		{"spoofed", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "example.com", Raw: evilKey.sign(t, plain)}, Fail, "reject"},
		{"subdomain policy", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "shop.example.com", Raw: []byte(plain)}, Fail, "quarantine"},
		{"strict rejects subdomain", Input{RemoteIP: good, MailFrom: "a@mail.strict.example", FromDomain: "strict.example", Raw: []byte(plain)}, Fail, "quarantine"},
		{"strict exact", Input{RemoteIP: good, MailFrom: "a@strict.example", FromDomain: "strict.example", Raw: []byte(plain)}, Pass, "quarantine"},
		{"p=none", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "lax.example", Raw: []byte(plain)}, Fail, "none"},
		{"pct=0 softens", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "half.example", Raw: []byte(plain)}, Fail, "quarantine"},
		{"no record", Input{RemoteIP: spoof, MailFrom: "x@evil.example", FromDomain: "nothing.example", Raw: []byte(plain)}, None, ""},
		{"no from", Input{RemoteIP: spoof, MailFrom: "x@evil.example", Raw: []byte(plain)}, None, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := c.Check(context.Background(), tc.in)
			if res.DMARC != tc.wantDMARC || res.DMARCPolicy != tc.wantPolicy {
				t.Errorf("DMARC %s policy %q, want %s %q (%+v)", res.DMARC, res.DMARCPolicy, tc.wantDMARC, tc.wantPolicy, res)
			}
		})
	}

	r.SetTXT("_dmarc.bad.example", "v=DMARC1; p=bogus")
	if res := c.Check(context.Background(), Input{FromDomain: "bad.example", Raw: []byte(plain)}); res.DMARC != PermError {
		t.Errorf("bad record: %s", res.DMARC)
	}
	r.Err = &net.DNSError{Err: "timeout", IsTimeout: true, IsTemporary: true}
	if res := c.Check(context.Background(), Input{FromDomain: "example.com", Raw: []byte(plain)}); res.DMARC != TempError {
		t.Errorf("DNS failure: %s", res.DMARC)
	}
}

func TestPolicyFor(t *testing.T) {
	r := domaintest.New()
	r.SetTXT("_dmarc.example.com", "v=DMARC1; p=reject; sp=none")
	c := New(r)
	if p := c.PolicyFor(context.Background(), "Example.COM"); p != "reject" {
		t.Errorf("org: %q", p)
	}
	if p := c.PolicyFor(context.Background(), "a.example.com"); p != "none" {
		t.Errorf("sub: %q", p)
	}
	if p := c.PolicyFor(context.Background(), "other.example"); p != "" {
		t.Errorf("none: %q", p)
	}
}

func TestOrgDomain(t *testing.T) {
	cases := map[string]string{
		"mail.example.co.uk": "example.co.uk",
		"Example.COM.":       "example.com",
		"a.b.example.com":    "example.com",
		"localhost":          "localhost",
	}
	for in, want := range cases {
		if got := OrgDomain(in); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
	if DomainOf("A@Example.COM") != "example.com" || DomainOf("nobody") != "" {
		t.Error("DomainOf")
	}
}

func TestNewDefaultsToSystemResolver(t *testing.T) {
	if c := New(nil); c.Resolver != net.DefaultResolver {
		t.Error("want net.DefaultResolver")
	}
}

// An unreachable DNS server must not hold a message up for long: the
// checks give up within the budget and report temperror.
func TestHangingDNSStaysWithinBudget(t *testing.T) {
	r := domaintest.New()
	r.Hang = true
	c := New(r)
	c.Timeout = 300 * time.Millisecond
	start := time.Now()
	res := c.Check(context.Background(), Input{RemoteIP: net.ParseIP("192.0.2.1"), MailFrom: "a@example.com", FromDomain: "example.com", Raw: newSigner(t, domaintest.New(), "example.com").sign(t, plain)})
	if took := time.Since(start); took > time.Second {
		t.Errorf("checks took %v with a %v budget", took, c.Timeout)
	}
	if res.SPF != TempError || res.DKIM != TempError || res.DMARC != TempError {
		t.Errorf("%+v", res)
	}
	if v := Evaluate(Signals{Auth: res, HasFrom: true, HasDate: true, HasMessageID: true}); v.Score != 0 || v.Junk {
		t.Errorf("DNS trouble was scored as spam: %+v", v)
	}
}
