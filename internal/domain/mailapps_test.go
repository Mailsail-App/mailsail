package domain

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/mailsail-app/mailsail/internal/mailapps"
)

// srvResolver adds SRV and CNAME answers to fakeResolver.
type srvResolver struct {
	fakeResolver
	srv   map[string][]*net.SRV
	cname map[string]string
}

func (f *srvResolver) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if service != "" || proto != "" {
		return "", nil, errors.New("look the name up directly")
	}
	if f.err != nil {
		return "", nil, f.err
	}
	s, ok := f.srv[name]
	if !ok {
		return "", nil, notFound(name)
	}
	return name, s, nil
}

func (f *srvResolver) LookupCNAME(_ context.Context, host string) (string, error) {
	if c, ok := f.cname[host]; ok {
		return c + ".", nil
	}
	return "", notFound(host)
}

var appSettings = mailapps.Settings{Host: "mail.example.com", IMAPTLS: true, IMAPStartTLS: true, SubmissionTLS: true, SubmissionStartTLS: true}

func TestMailAppRecords(t *testing.T) {
	if r := MailAppRecords("northquay.co", "web.test", mailapps.Settings{Host: "h", SubmissionTLS: true}); r != nil {
		t.Fatalf("records without IMAP: %v", r)
	}
	recs := map[string]Record{}
	for _, r := range MailAppRecords("northquay.co", "web.test", appSettings) {
		recs[r.Type] = r
		if r.Required || !isMailApp(r.Type) || isMailApp(TypeMX) {
			t.Errorf("%+v", r)
		}
	}
	want := map[string][3]string{
		TypeIMAPSRV:        {"SRV", "_imaps._tcp.northquay.co", "0 1 993 mail.example.com"},
		TypeSubmissionsSRV: {"SRV", "_submissions._tcp.northquay.co", "0 1 465 mail.example.com"},
		TypeSubmissionSRV:  {"SRV", "_submission._tcp.northquay.co", "0 1 587 mail.example.com"},
		TypeAutoconfig:     {"CNAME", "autoconfig.northquay.co", "web.test"},
		TypeAutodiscover:   {"CNAME", "autodiscover.northquay.co", "web.test"},
	}
	if len(recs) != len(want) {
		t.Fatalf("%v", recs)
	}
	for typ, w := range want {
		if r := recs[typ]; r.DNSType != w[0] || r.Host != w[1] || r.Expected != w[2] {
			t.Errorf("%s: %+v", typ, r)
		}
	}
	// No web host: no autoconfig hosts. STARTTLS-only IMAP: no _imaps.
	got := MailAppRecords("northquay.co", "", mailapps.Settings{Host: "h", IMAPStartTLS: true, SubmissionStartTLS: true})
	if len(got) != 1 || got[0].Type != TypeSubmissionSRV {
		t.Fatalf("%+v", got)
	}
}

func TestCheckMailAppRecords(t *testing.T) {
	ctx := context.Background()
	recs := map[string]Record{}
	for _, r := range MailAppRecords("northquay.co", "web.test", appSettings) {
		recs[r.Type] = r
	}
	r := &srvResolver{
		srv: map[string][]*net.SRV{
			"_imaps._tcp.northquay.co":       {{Target: "Mail.Example.com.", Port: 993, Priority: 5, Weight: 0}},
			"_submissions._tcp.northquay.co": {{Target: "other.example.com.", Port: 465}},
		},
		cname: map[string]string{"autoconfig.northquay.co": "web.test"},
	}
	for typ, want := range map[string]string{
		TypeIMAPSRV: StatusPass, TypeSubmissionsSRV: StatusMismatch, TypeSubmissionSRV: StatusMissing,
		TypeAutoconfig: StatusPass, TypeAutodiscover: StatusMissing,
	} {
		if got := CheckRecord(ctx, r, recs[typ], testMailHost); got.Status != want {
			t.Errorf("%s: %+v, want %s", typ, got, want)
		}
	}
	if got := CheckRecord(ctx, r, recs[TypeSubmissionsSRV], testMailHost); got.Observed != "0 0 465 other.example.com" {
		t.Errorf("observed %q", got.Observed)
	}
	// A resolver without SRV lookups, a failing lookup, a bad expectation.
	if got := CheckRecord(ctx, &fakeResolver{}, recs[TypeIMAPSRV], testMailHost); got.Status != StatusError {
		t.Errorf("no SRV lookups: %+v", got)
	}
	r.err = errors.New("timeout")
	if got := CheckRecord(ctx, r, recs[TypeIMAPSRV], testMailHost); got.Status != StatusError {
		t.Errorf("failed lookup: %+v", got)
	}
	if got := checkSRV(ctx, r, "x", "nonsense"); got.Status != StatusError {
		t.Errorf("bad expectation: %+v", got)
	}
}

func TestMailAppHostDomain(t *testing.T) {
	for host, want := range map[string]string{
		"autoconfig.northquay.co": "northquay.co", "AUTODISCOVER.northquay.co.": "northquay.co",
		"autoconfig.northquay.co:443": "northquay.co", "autoconfig.com": "", "mta-sts.northquay.co": "", "northquay.co": "",
	} {
		got, ok := MailAppHostDomain(host)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", host, got, ok)
		}
	}
}

func TestCloudflareSRV(t *testing.T) {
	v := View{Name: "northquay.co"}
	for _, r := range MailAppRecords("northquay.co", "web.test", appSettings) {
		v.MailApps = append(v.MailApps, RecordView{Record: r})
	}
	var srv []cfRecord
	for _, r := range wantedRecords(v) {
		if r.Type == "SRV" {
			srv = append(srv, r)
		}
	}
	if len(srv) != 3 {
		t.Fatalf("%+v", srv)
	}
	s := srv[0]
	if s.Name != "_imaps._tcp.northquay.co" || s.Content != "1 993 mail.example.com" || s.Priority == nil || *s.Priority != 0 ||
		s.Data == nil || *s.Data != (cfSRV{Priority: 0, Weight: 1, Port: 993, Target: "mail.example.com"}) {
		t.Fatalf("%+v %+v", s, s.Data)
	}
	// What Cloudflare lists back compares equal.
	if !sameContent(cfRecord{Type: "SRV", Content: "1 993 Mail.Example.com."}, s) {
		t.Fatal("listed SRV record does not match")
	}
}

func TestServesHostedDomain(t *testing.T) {
	s := &Service{hosted: "hosted.test"} // no store: answered without one
	for name, want := range map[string]bool{"hosted.test": true, "Hosted.Test.": true, "localhost": false} {
		if got, err := s.Serves(context.Background(), name); got != want || err != nil {
			t.Errorf("%q: %v %v", name, got, err)
		}
	}
}
