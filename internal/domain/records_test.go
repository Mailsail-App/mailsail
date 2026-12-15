package domain

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

// FakeResolver answers from maps; a missing key is NXDOMAIN.
type fakeResolver struct {
	mx  map[string][]string
	txt map[string][]string
	err error
}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *fakeResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if f.err != nil {
		return nil, f.err
	}
	hosts, ok := f.mx[name]
	if !ok {
		return nil, notFound(name)
	}
	var out []*net.MX
	for _, h := range hosts {
		out = append(out, &net.MX{Host: h, Pref: 10})
	}
	return out, nil
}

func (f *fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	txts, ok := f.txt[name]
	if !ok {
		return nil, notFound(name)
	}
	return txts, nil
}

const (
	testDomain   = "northquay.co"
	testMailHost = "mx.mailsail.example"
	testKey      = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAtest"
)

func correctDNS() *fakeResolver {
	return &fakeResolver{
		mx: map[string][]string{testDomain: {"mx.mailsail.example."}},
		txt: map[string][]string{
			testDomain:                     {"google-site-verification=abc", "v=spf1 mx ~all"},
			"ms1._domainkey." + testDomain: {"v=DKIM1; k=rsa; p=" + testKey},
			"_dmarc." + testDomain:         {"v=DMARC1; p=none"},
		},
	}
}

func check(r Resolver) map[string]Result {
	out := map[string]Result{}
	for _, rec := range ExpectedRecords(testDomain, testMailHost, "ms1", testKey, Sending{}) {
		out[rec.Type] = CheckRecord(context.Background(), r, rec, testMailHost)
	}
	return out
}

// M1 acceptance: with a simulated resolver, records that are all correct,
// absent, or present with the wrong value are reported as pass, missing and
// mismatch respectively.
func TestCheckRecordStates(t *testing.T) {
	t.Run("all correct", func(t *testing.T) {
		for typ, res := range check(correctDNS()) {
			if res.Status != StatusPass {
				t.Errorf("%s = %s (%q), want pass", typ, res.Status, res.Observed)
			}
		}
	})

	t.Run("missing", func(t *testing.T) {
		for typ, res := range check(&fakeResolver{}) {
			if res.Status != StatusMissing {
				t.Errorf("%s = %s, want missing", typ, res.Status)
			}
		}
		// A name that exists but has no record of the right kind is missing too.
		r := &fakeResolver{txt: map[string][]string{testDomain: {"some-other-verification=1"}, "_dmarc." + testDomain: {"unrelated"}}}
		res := check(r)
		if res[TypeSPF].Status != StatusMissing || res[TypeDMARC].Status != StatusMissing {
			t.Errorf("spf=%s dmarc=%s, want missing", res[TypeSPF].Status, res[TypeDMARC].Status)
		}
	})

	t.Run("wrong value", func(t *testing.T) {
		r := &fakeResolver{
			mx: map[string][]string{testDomain: {"aspmx.l.google.com."}},
			txt: map[string][]string{
				testDomain:                     {"v=spf1 include:_spf.google.com ~all"},
				"ms1._domainkey." + testDomain: {"v=DKIM1; k=rsa; p=SOMEOTHERKEY"},
				"_dmarc." + testDomain:         {"v=DMARC1; p=sometimes"},
			},
		}
		for typ, res := range check(r) {
			if res.Status != StatusMismatch {
				t.Errorf("%s = %s, want mismatch", typ, res.Status)
			}
			if res.Observed == "" {
				t.Errorf("%s: observed value not reported", typ)
			}
		}
	})

	t.Run("lookup failure is an error, not missing", func(t *testing.T) {
		for typ, res := range check(&fakeResolver{err: errors.New("i/o timeout")}) {
			if res.Status != StatusError {
				t.Errorf("%s = %s, want error", typ, res.Status)
			}
		}
	})
}

func TestCheckRecordDetails(t *testing.T) {
	ctx := context.Background()
	recs := map[string]Record{}
	for _, r := range ExpectedRecords(testDomain, testMailHost, "ms1", testKey, Sending{}) {
		recs[r.Type] = r
	}
	spf := func(values ...string) string {
		r := &fakeResolver{txt: map[string][]string{testDomain: values}}
		return CheckRecord(ctx, r, recs[TypeSPF], testMailHost).Status
	}
	for value, want := range map[string]string{
		"v=spf1 mx ~all":                       StatusPass,
		"v=spf1 mx -all":                       StatusPass,
		"V=SPF1 MX include:amazonses.com ~all": StatusPass, // extra mechanisms are fine
		"v=spf1 +mx ~all":                      StatusPass,
		"v=spf1 mx +all":                       StatusMismatch, // authorises everyone
		"v=spf1 mx ?all":                       StatusMismatch,
		"v=spf1 mx":                            StatusMismatch,
		"v=spf1 a ~all":                        StatusMismatch,
	} {
		if got := spf(value); got != want {
			t.Errorf("SPF %q = %s, want %s", value, got, want)
		}
	}
	if got := spf("v=spf1 mx ~all", "v=spf1 include:other.example ~all"); got != StatusMismatch {
		t.Errorf("two SPF records = %s, want mismatch", got)
	}

	// DKIM: providers split long keys into chunks and vary spacing.
	dkim := &fakeResolver{txt: map[string][]string{"ms1._domainkey." + testDomain: {"k=rsa;v=DKIM1;  p=" + testKey[:20] + " " + testKey[20:]}}}
	if got := CheckRecord(ctx, dkim, recs[TypeDKIM], testMailHost).Status; got != StatusPass {
		t.Errorf("reformatted DKIM = %s, want pass", got)
	}

	// MX: any priority, extra hosts allowed, case-insensitive.
	mx := &fakeResolver{mx: map[string][]string{testDomain: {"backup.example.", "MX.Mailsail.Example."}}}
	if got := CheckRecord(ctx, mx, recs[TypeMX], testMailHost).Status; got != StatusPass {
		t.Errorf("MX with a backup host = %s, want pass", got)
	}

	// DMARC: a stricter policy than suggested passes.
	for _, policy := range []string{"none", "quarantine", "reject"} {
		r := &fakeResolver{txt: map[string][]string{"_dmarc." + testDomain: {"v=DMARC1; p=" + policy + "; rua=mailto:d@" + testDomain}}}
		if got := CheckRecord(ctx, r, recs[TypeDMARC], testMailHost).Status; got != StatusPass {
			t.Errorf("DMARC p=%s = %s, want pass", policy, got)
		}
	}
	if got := CheckRecord(ctx, correctDNS(), Record{Type: "bogus"}, testMailHost).Status; got != StatusError {
		t.Errorf("unknown record type = %s", got)
	}
}

func TestExpectedRecords(t *testing.T) {
	recs := ExpectedRecords(testDomain, testMailHost, "ms1", testKey, Sending{})
	want := []Record{
		{TypeMX, "MX", "northquay.co", "10 mx.mailsail.example", true},
		{TypeSPF, "TXT", "northquay.co", "v=spf1 mx ~all", true},
		{TypeDKIM, "TXT", "ms1._domainkey.northquay.co", "v=DKIM1; k=rsa; p=" + testKey, true},
		{TypeDMARC, "TXT", "_dmarc.northquay.co", "v=DMARC1; p=none; rua=mailto:dmarc-reports@northquay.co", false},
	}
	if len(recs) != len(want) {
		t.Fatalf("%d records", len(recs))
	}
	for i := range want {
		if recs[i] != want[i] {
			t.Errorf("record %d = %+v, want %+v", i, recs[i], want[i])
		}
	}
}

func TestNormalizeName(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM":         "example.com",
		" mail.example.com. ": "mail.example.com",
		"bücher.example":      "xn--bcher-kva.example",
	} {
		got, err := NormalizeName(in)
		if err != nil || got != want {
			t.Errorf("NormalizeName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "localhost", "192.168.1.1", "exa mple.com", "-bad.example.com", "a..b.com", "under_score.com", "http://example.com", "example.com/path"} {
		if got, err := NormalizeName(bad); err == nil {
			t.Errorf("NormalizeName(%q) = %q, want an error", bad, got)
		}
	}
}

func TestRecordsFollowTheRelay(t *testing.T) {
	byType := func(snd Sending) map[string]Record {
		out := map[string]Record{}
		for _, r := range ExpectedRecords(testDomain, testMailHost, "ms1", testKey, snd) {
			out[r.Type] = r
		}
		return out
	}
	ses := byType(Sending{Kind: "ses"})
	if ses[TypeSPF].Expected != "v=spf1 mx include:amazonses.com ~all" || !ses[TypeDKIM].Required {
		t.Errorf("SES: %+v", ses)
	}
	for _, kind := range []string{"resend", "postmark"} {
		r := byType(Sending{Kind: kind})
		if r[TypeSPF].Expected != "v=spf1 mx ~all" || r[TypeDKIM].Required {
			t.Errorf("%s: %+v", kind, r)
		}
	}
	if r := byType(Sending{Kind: "smtp"}); !r[TypeDKIM].Required {
		t.Errorf("smtp: %+v", r)
	}
	// An SPF record with more than asked for still covers it.
	if !spfCovers("v=spf1 mx include:amazonses.com include:_spf.example.net -all", "v=spf1 mx include:amazonses.com ~all") {
		t.Error("extra mechanisms refused")
	}
	for old, ok := range map[string]bool{
		"v=spf1 mx ~all": true, "V=SPF1 +mx ~all": true, "v=spf1 mx -all": false,
		"v=spf1 include:_spf.google.com ~all": false, "v=spf1 mx ip4:192.0.2.1 ~all": false,
	} {
		if spfWithin(old, "v=spf1 mx include:_spf.example.net ~all") != ok {
			t.Errorf("spfWithin(%q) != %v", old, ok)
		}
	}
	if spfCovers("v=spf1 mx ~all", "v=spf1 mx include:amazonses.com ~all") {
		t.Error("missing include accepted")
	}
}

func TestMailElsewhere(t *testing.T) {
	for _, c := range []struct {
		observed string
		want     []string
	}{
		{"", []string{}},
		{"isaac.mx.cloudflare.net, amir.mx.cloudflare.net", []string{"isaac.mx.cloudflare.net", "amir.mx.cloudflare.net"}},
		{"mx.mailsail.test, old.example.net", []string{"old.example.net"}},
		{"MX.Mailsail.test", []string{}},
		{".", []string{}},
	} {
		got := elsewhere(c.observed, "mx.mailsail.test")
		if strings.Join(got, "|") != strings.Join(c.want, "|") || got == nil {
			t.Errorf("elsewhere(%q) = %q, want %q", c.observed, got, c.want)
		}
	}
}
