package domain

import (
	"context"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
)

func TestMTASTSPolicyText(t *testing.T) {
	p := MTASTSPolicy(MTASTSTesting, "mx.mailsail.example")
	if p != "version: STSv1\r\nmode: testing\r\nmx: mx.mailsail.example\r\nmax_age: 86400\r\n" {
		t.Errorf("policy = %q", p)
	}
	e := MTASTSPolicy(MTASTSEnforce, "mx.mailsail.example")
	if !strings.Contains(e, "mode: enforce\r\n") || !strings.Contains(e, "max_age: 1209600\r\n") {
		t.Errorf("enforce = %q", e)
	}
	id := MTASTSPolicyID(p)
	if len(id) != 20 || id == MTASTSPolicyID(e) || id != MTASTSPolicyID(p) {
		t.Errorf("ids %s %s", id, MTASTSPolicyID(e))
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z') {
			t.Fatalf("id %q is not alphanumeric (RFC 8461 §3.1)", id)
		}
	}
}

func TestPolicyDomain(t *testing.T) {
	for host, want := range map[string]string{
		"mta-sts.northquay.co":      "northquay.co",
		"MTA-STS.Northquay.CO.":     "northquay.co",
		"mta-sts.northquay.co:443":  "northquay.co",
		"mta-sts.mail.northquay.co": "mail.northquay.co",
		"northquay.co":              "",
		"mta-sts.com":               "",
		"www.mta-sts.northquay.co":  "",
	} {
		got, ok := policyDomain(host)
		if (want == "") == ok || (ok && got != want) {
			t.Errorf("%s: %q %v, want %q", host, got, ok, want)
		}
	}
}

func TestReportingRecords(t *testing.T) {
	recs := ReportingRecords(testDomain, "app.mailsail.example", "abc123")
	if len(recs) != 3 || recs[0].Expected != "v=STSv1; id=abc123" || recs[1].Host != "mta-sts."+testDomain || recs[1].DNSType != "CNAME" ||
		recs[2].Host != "_smtp._tls."+testDomain || recs[2].Expected != "v=TLSRPTv1; rua=mailto:tls-reports@"+testDomain {
		t.Errorf("records = %+v", recs)
	}
	for _, r := range recs {
		if r.Required {
			t.Errorf("%s is required", r.Type)
		}
	}
	// Without a web host there is nowhere to serve the policy from.
	if recs := ReportingRecords(testDomain, "", "abc123"); len(recs) != 1 || recs[0].Type != TypeTLSRPT {
		t.Errorf("without web host: %+v", recs)
	}
}

func TestCheckReportingRecords(t *testing.T) {
	ctx := context.Background()
	recs := map[string]Record{}
	for _, r := range ReportingRecords(testDomain, "app.mailsail.example", "abc123") {
		recs[r.Type] = r
	}
	r := domaintest.New()
	for typ, want := range map[string]string{TypeMTASTS: StatusMissing, TypeTLSRPT: StatusMissing, TypeMTASTSHost: StatusMissing} {
		if got := CheckRecord(ctx, r, recs[typ], testMailHost).Status; got != want {
			t.Errorf("empty %s: %s", typ, got)
		}
	}

	r.SetTXT("_mta-sts."+testDomain, "v=STSv1; id=old")
	r.SetTXT("_smtp._tls."+testDomain, "v=TLSRPTv1; rua=mailto:someone@elsewhere.example")
	r.SetIP("app.mailsail.example", "192.0.2.1")
	r.SetIP("mta-sts."+testDomain, "198.51.100.1")
	for _, typ := range []string{TypeMTASTS, TypeTLSRPT, TypeMTASTSHost} {
		if got := CheckRecord(ctx, r, recs[typ], testMailHost); got.Status != StatusMismatch {
			t.Errorf("wrong %s: %+v", typ, got)
		}
	}

	r.SetTXT("_mta-sts."+testDomain, "v=STSv1;  id=abc123")
	r.SetTXT("_smtp._tls."+testDomain, "v=TLSRPTv1; rua=mailto:someone@elsewhere.example, mailto:tls-reports@northquay.co")
	r.SetIP("mta-sts."+testDomain, "192.0.2.1", "2001:db8::1")
	for _, typ := range []string{TypeMTASTS, TypeTLSRPT, TypeMTASTSHost} {
		if got := CheckRecord(ctx, r, recs[typ], testMailHost); got.Status != StatusPass {
			t.Errorf("right %s: %+v", typ, got)
		}
	}

	// Two STS records are an error the sender would trip over too.
	r.SetTXT("_mta-sts."+testDomain, "v=STSv1; id=abc123", "v=STSv1; id=other")
	if got := CheckRecord(ctx, r, recs[TypeMTASTS], testMailHost).Status; got != StatusMismatch {
		t.Errorf("two records: %s", got)
	}
}

// cnameResolver adds CNAME answers to the test resolver.
type cnameResolver struct {
	*domaintest.Resolver
	cname map[string]string
}

func (c cnameResolver) LookupCNAME(_ context.Context, host string) (string, error) {
	if v, ok := c.cname[host]; ok {
		return v, nil
	}
	return host + ".", nil
}

func TestCheckPolicyHostCNAME(t *testing.T) {
	rec := ReportingRecords(testDomain, "app.mailsail.example", "x")[1]
	r := cnameResolver{Resolver: domaintest.New(), cname: map[string]string{"mta-sts." + testDomain: "App.Mailsail.Example."}}
	if got := CheckRecord(context.Background(), r, rec, testMailHost); got.Status != StatusPass || got.Observed != "app.mailsail.example" {
		t.Errorf("cname: %+v", got)
	}
	r.cname["mta-sts."+testDomain] = "someone-else.example."
	r.SetIP("mta-sts."+testDomain, "198.51.100.9")
	r.SetIP("app.mailsail.example", "192.0.2.1")
	if got := CheckRecord(context.Background(), r, rec, testMailHost); got.Status != StatusMismatch || got.Observed != "someone-else.example" {
		t.Errorf("other cname: %+v", got)
	}
}

func TestCloudflareIncludesReportingRecords(t *testing.T) {
	v := View{Name: testDomain}
	for _, r := range ExpectedRecords(testDomain, testMailHost, "ms1", testKey, Sending{}) {
		v.Records = append(v.Records, RecordView{Record: r})
	}
	for _, r := range ReportingRecords(testDomain, "app.mailsail.example", "abc") {
		v.Reporting = append(v.Reporting, RecordView{Record: r})
	}
	got := map[string]cfRecord{}
	for _, r := range wantedRecords(v) {
		got[r.Name] = r
	}
	if c := got["mta-sts."+testDomain]; c.Type != "CNAME" || c.Content != "app.mailsail.example" {
		t.Errorf("cname = %+v", c)
	}
	if c := got["_smtp._tls."+testDomain]; c.Type != "TXT" || family(c.Content) != "v=tlsrptv1" {
		t.Errorf("tls-rpt = %+v", c)
	}
	if c := got["_mta-sts."+testDomain]; c.Type != "TXT" || family(c.Content) != "v=stsv1" {
		t.Errorf("mta-sts = %+v", c)
	}
}
