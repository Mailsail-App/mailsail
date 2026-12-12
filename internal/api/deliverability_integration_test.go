//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
)

// dmarcXML is an aggregate report about domainName for yesterday: 40
// passing messages from Mailsail's address and 6 failing ones from a
// spoofer.
func dmarcXML(org, reportID, domainName string) []byte {
	end := time.Now().UTC().Truncate(24 * time.Hour)
	begin := end.Add(-24 * time.Hour)
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<feedback>
  <report_metadata><org_name>%s</org_name><email>dmarc@%s</email><report_id>%s</report_id>
    <date_range><begin>%d</begin><end>%d</end></date_range></report_metadata>
  <policy_published><domain>%s</domain><adkim>r</adkim><aspf>r</aspf><p>none</p><pct>100</pct></policy_published>
  <record><row><source_ip>203.0.113.25</source_ip><count>40</count>
    <policy_evaluated><disposition>none</disposition><dkim>pass</dkim><spf>pass</spf></policy_evaluated></row>
    <identifiers><header_from>%s</header_from></identifiers>
    <auth_results><dkim><domain>%s</domain><result>pass</result><selector>ms1</selector></dkim><spf><domain>%s</domain><result>pass</result></spf></auth_results></record>
  <record><row><source_ip>198.51.100.66</source_ip><count>6</count>
    <policy_evaluated><disposition>none</disposition><dkim>fail</dkim><spf>fail</spf></policy_evaluated></row>
    <identifiers><header_from>%s</header_from></identifiers>
    <auth_results><spf><domain>spoofer.example</domain><result>fail</result></spf></auth_results></record>
</feedback>`, org, org, reportID, begin.Unix(), end.Unix()-1, domainName, domainName, domainName, domainName, domainName))
}

func tlsJSON(org, reportID, domainName string) []byte {
	end := time.Now().UTC().Truncate(24 * time.Hour)
	begin := end.Add(-24 * time.Hour)
	return []byte(fmt.Sprintf(`{"organization-name":%q,"date-range":{"start-datetime":%q,"end-datetime":%q},
  "contact-info":"tls@%s","report-id":%q,
  "policies":[{"policy":{"policy-type":"sts","policy-domain":%q,"mx-host":["%s"]},
    "summary":{"total-successful-session-count":30,"total-failure-session-count":2},
    "failure-details":[{"result-type":"certificate-host-mismatch","sending-mta-ip":"209.85.220.41","receiving-mx-hostname":"%s","failed-session-count":2}]}]}`,
		org, begin.Format(time.RFC3339), end.Add(-time.Second).Format(time.RFC3339), org, reportID, domainName, testMailHost, testMailHost))
}

func zipped(name string, data []byte) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create(name)
	_, _ = f.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func gzipped(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

// reportMail is a report message with one attachment.
func reportMail(to, subject, ctype, name string, data []byte) string {
	return "From: reports@reporter.example\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nMessage-ID: <" + name + "@reporter.example>\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=R\r\n\r\n--R\r\nContent-Type: text/plain\r\n\r\nReport attached.\r\n" +
		"--R\r\nContent-Type: " + ctype + "; name=\"" + name + "\"\r\nContent-Disposition: attachment; filename=\"" + name + "\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(data) + "\r\n--R--\r\n"
}

// deliverReports receives raw for the addresses and waits until every
// delivery is processed. Report addresses file no message, so the
// deliveries themselves are watched.
func (e *env) deliverReports(raw string, to ...string) {
	e.t.Helper()
	ctx := context.Background()
	var rcpts []inbound.Recipient
	for _, a := range to {
		r, err := e.inbound.Resolve(ctx, a)
		if err != nil {
			e.t.Fatalf("resolve %s: %v", a, err)
		}
		rcpts = append(rcpts, r)
	}
	if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: "reports@reporter.example", Recipients: rcpts}, []byte(raw)); err != nil {
		e.t.Fatal(err)
	}
	e.waitProcessed()
}

func (e *env) waitProcessed() {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NULL`).Scan(&n)
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatal("deliveries not processed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.store.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// Reports sent to a domain's report addresses are read into the domain's
// report view and never filed as mail; anything else about them is
// dropped.
func TestDeliverabilityReportsInbound(t *testing.T) {
	e := newEnv(t)
	admin := e.setup()
	d := e.verifyDomain(admin, "northquay.co")
	ctx := context.Background()
	messagesBefore := e.count(`SELECT count(*) FROM messages`)

	// The suggested DMARC record sends aggregate reports here.
	for _, r := range d.Records {
		if r.Type == domain.TypeDMARC && r.Expected != "v=DMARC1; p=none; rua=mailto:dmarc-reports@northquay.co" {
			t.Errorf("dmarc record = %q", r.Expected)
		}
	}

	// Google style: a zip over SMTP.
	google := reportMail("dmarc-reports@northquay.co", "Report domain: northquay.co Submitter: google.com", "application/zip",
		"google.com!northquay.co!1!2.zip", zipped("google.com!northquay.co!1!2.xml", dmarcXML("google.com", "g-1", "northquay.co")))
	e.deliverReports(google, "dmarc-reports@northquay.co")
	// Again: the same report is kept once.
	e.deliverReports(strings.Replace(google, "Message-ID: <", "Message-ID: <again-", 1), "dmarc-reports@northquay.co")
	// Microsoft style: gzip over the HTTP hand-over (an Email Worker).
	ms := reportMail("dmarc-reports@northquay.co", "Report Domain: northquay.co Submitter: protection.outlook.com", "application/gzip",
		"protection.outlook.com!northquay.co!1!2.xml.gz", gzipped(dmarcXML("Enterprise Outlook", "ms-1", "northquay.co")))
	if code, body := e.postInbound(testInboundSecret, "dmarcreport@microsoft.com", "dmarc-reports@northquay.co", ms); code != http.StatusOK {
		t.Fatalf("http report: %d %s", code, body)
	}
	e.waitProcessed()
	// A report about someone else's domain, and a DMARC report sent to the
	// TLS address, are dropped.
	e.deliverReports(reportMail("dmarc-reports@northquay.co", "other", "text/xml", "x.xml", dmarcXML("evil.example", "e-1", "rival.example")), "dmarc-reports@northquay.co")
	e.deliverReports(reportMail("tls-reports@northquay.co", "wrong box", "text/xml", "y.xml", dmarcXML("evil.example", "e-2", "northquay.co")), "tls-reports@northquay.co")
	// Garbage and a zip bomb do not break anything.
	e.deliverReports(reportMail("dmarc-reports@northquay.co", "junk", "application/zip", "bomb.zip", zipped("bomb.xml", bytes.Repeat([]byte(" "), 20<<20))), "dmarc-reports@northquay.co")
	e.deliverReports("From: x@y.example\r\nSubject: hi\r\n\r\nnot a report\r\n", "dmarc-reports@northquay.co")

	// TLS report, gzip.
	e.deliverReports(reportMail("tls-reports@northquay.co", "Report Domain: northquay.co", "application/tlsrpt+gzip", "google.com!northquay.co!1!2.json.gz",
		gzipped(tlsJSON("Google Inc.", "t-1", "northquay.co"))), "tls-reports@northquay.co")

	if n := e.count(`SELECT count(*) FROM dmarc_reports`); n != 2 {
		t.Errorf("dmarc reports = %d, want 2", n)
	}
	if n := e.count(`SELECT count(*) FROM dmarc_report_records`); n != 4 {
		t.Errorf("dmarc rows = %d, want 4", n)
	}
	if n := e.count(`SELECT count(*) FROM tls_reports`); n != 1 {
		t.Errorf("tls reports = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM messages`); n != messagesBefore {
		t.Errorf("reports were filed as mail: %d messages, had %d", n, messagesBefore)
	}

	var v domain.ReportsView
	admin.get("/admin/domains/" + d.ID.String() + "/reports").want(200).decode(&v)
	if v.Days != 30 || v.DMARCAddress != "dmarc-reports@northquay.co" || v.TLSAddress != "tls-reports@northquay.co" {
		t.Errorf("view = %+v", v)
	}
	if v.DMARC.Messages != 92 || v.DMARC.Passed != 80 || len(v.DMARC.Daily) != 1 || v.DMARC.Daily[0].Failed != 12 || len(v.DMARC.Reports) != 2 {
		t.Errorf("dmarc = %+v", v.DMARC)
	}
	if len(v.DMARC.Failing) != 1 || v.DMARC.Failing[0].SourceIP != "198.51.100.66" || v.DMARC.Failing[0].Messages != 12 ||
		len(v.DMARC.Failing[0].Reporters) != 2 || v.DMARC.Failing[0].SPFDomain != "spoofer.example" {
		t.Errorf("failing = %+v", v.DMARC.Failing)
	}
	if v.TLS.Success != 30 || v.TLS.Failure != 2 || len(v.TLS.Reports) != 1 || v.TLS.Reports[0].Policies[0].Failures[0].ResultType != "certificate-host-mismatch" {
		t.Errorf("tls = %+v", v.TLS)
	}

	// A mailbox or alias of the same address takes the mail instead.
	var mb struct {
		ID string `json:"id"`
	}
	admin.post("/admin/mailboxes", map[string]any{"address": "postmaster@northquay.co", "type": "shared"}).want(200).decode(&mb)
	admin.post("/admin/aliases", map[string]any{"mailbox_id": mb.ID, "address": "dmarc-reports@northquay.co"}).want(200)
	r, err := e.inbound.Resolve(ctx, "dmarc-reports@northquay.co")
	if err != nil || r.Report != "" || r.MailboxID.String() != mb.ID {
		t.Errorf("with an alias: %+v %v", r, err)
	}
	// Other addresses are still unknown without a catch-all, and so is a
	// domain that is not verified.
	if _, err := e.inbound.Resolve(ctx, "dmarc@northquay.co"); err != inbound.ErrUnknownRecipient {
		t.Errorf("dmarc@: %v", err)
	}
	e.addDomain(admin, "pending.example")
	if _, err := e.inbound.Resolve(ctx, "tls-reports@pending.example"); err != inbound.ErrUnknownRecipient {
		t.Errorf("unverified domain: %v", err)
	}
}

// Each workspace sees only its own domains' reports, and the report view
// of another workspace's domain is not found.
func TestDeliverabilityReportsIsolation(t *testing.T) {
	e := newEnv(t)
	ownerA := e.setup()
	ownerB, _ := e.otherTenant("Rival Ltd", "owner@rival.example")
	a := e.verifyDomain(ownerA, "northquay.co")
	b := e.verifyDomain(ownerB, "rival.example")
	e.deliverReports(reportMail("dmarc-reports@rival.example", "r", "application/zip", "r.zip", zipped("r.xml", dmarcXML("google.com", "b-1", "rival.example"))), "dmarc-reports@rival.example")
	e.deliverReports(reportMail("tls-reports@rival.example", "r", "application/tlsrpt+gzip", "r.json.gz", gzipped(tlsJSON("Google Inc.", "b-2", "rival.example"))), "tls-reports@rival.example")

	var va, vb domain.ReportsView
	ownerA.get("/admin/domains/" + a.ID.String() + "/reports").want(200).decode(&va)
	if va.DMARC.Messages != 0 || len(va.DMARC.Reports) != 0 || len(va.TLS.Reports) != 0 || len(va.DMARC.Failing) != 0 {
		t.Errorf("A sees B's reports: %+v", va)
	}
	ownerA.get("/admin/domains/" + b.ID.String() + "/reports").want(404)
	ownerA.do("PUT", "/admin/domains/"+b.ID.String()+"/mta-sts", map[string]string{"mode": "enforce"}).want(404)
	ownerB.get("/admin/domains/" + b.ID.String() + "/reports").want(200).decode(&vb)
	if vb.DMARC.Messages != 46 || len(vb.TLS.Reports) != 1 {
		t.Errorf("B's view = %+v", vb)
	}
}

func (e *env) fetch(host, path string) (int, string, http.Header) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Host = host
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// The MTA-STS policy is served on mta-sts.<domain> for verified domains,
// its records are suggested and checked, and the mode can be changed.
func TestMTASTSPolicy(t *testing.T) {
	e := newEnv(t)
	e.domains.SetWebHost("mail.test")
	admin := e.setup()
	d := e.verifyDomain(admin, "northquay.co")

	byType := map[string]domain.RecordView{}
	for _, r := range d.Reporting {
		byType[r.Type] = r
	}
	policy := domain.MTASTSPolicy(domain.MTASTSTesting, testMailHost)
	if len(d.Reporting) != 3 || d.MTASTSMode != "testing" ||
		byType[domain.TypeMTASTS].Expected != "v=STSv1; id="+domain.MTASTSPolicyID(policy) || byType[domain.TypeMTASTS].Host != "_mta-sts.northquay.co" ||
		byType[domain.TypeMTASTSHost].Expected != "mail.test" || byType[domain.TypeMTASTSHost].DNSType != "CNAME" ||
		byType[domain.TypeTLSRPT].Expected != "v=TLSRPTv1; rua=mailto:tls-reports@northquay.co" {
		t.Fatalf("reporting records = %+v", d.Reporting)
	}
	// Reporting records are optional: missing, the domain is still active.
	if d.Status != domain.Active || byType[domain.TypeTLSRPT].Status != domain.StatusMissing {
		t.Errorf("status %s, tls_rpt %s", d.Status, byType[domain.TypeTLSRPT].Status)
	}

	code, body, h := e.fetch("mta-sts.northquay.co", "/.well-known/mta-sts.txt")
	if code != 200 || body != "version: STSv1\r\nmode: testing\r\nmx: "+testMailHost+"\r\nmax_age: 86400\r\n" || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") {
		t.Fatalf("policy: %d %q %v", code, body, h)
	}
	if code, _, _ := e.fetch("mta-sts.unknown.example", "/.well-known/mta-sts.txt"); code != 404 {
		t.Errorf("unknown domain: %d", code)
	}
	e.addDomain(admin, "pending.example")
	if code, _, _ := e.fetch("mta-sts.pending.example", "/.well-known/mta-sts.txt"); code != 404 {
		t.Errorf("unverified domain: %d", code)
	}
	if _, body, _ := e.fetch("mail.test", "/.well-known/mta-sts.txt"); strings.Contains(body, "STSv1") {
		t.Errorf("served on the app's own host")
	}
	// The TLS proxy may get a certificate for the policy host.
	if code, _, _ := e.fetch("mail.test", "/tls/allowed?domain=mta-sts.northquay.co"); code != 200 {
		t.Errorf("tls allowed: %d", code)
	}
	if code, _, _ := e.fetch("mail.test", "/tls/allowed?domain=mta-sts.pending.example"); code != 404 {
		t.Errorf("tls allowed for unverified: %d", code)
	}

	// Published records pass: TXT records, and the policy host at the
	// app's address.
	e.dns.AddTXT("_mta-sts.northquay.co", byType[domain.TypeMTASTS].Expected)
	e.dns.AddTXT("_smtp._tls.northquay.co", "v=TLSRPTv1; rua=mailto:tls-reports@northquay.co,mailto:other@elsewhere.example")
	e.dns.SetIP("mail.test", "192.0.2.80")
	e.dns.SetIP("mta-sts.northquay.co", "192.0.2.80")
	admin.post("/admin/domains/"+d.ID.String()+"/check", nil).want(200).decode(&d)
	for _, r := range d.Reporting {
		if r.Status != domain.StatusPass {
			t.Errorf("%s: %s (%s)", r.Type, r.Status, r.Observed)
		}
	}

	// Enforce: the policy changes, so does its id, and the old TXT record
	// no longer matches.
	admin.do("PUT", "/admin/domains/"+d.ID.String()+"/mta-sts", map[string]string{"mode": "bogus"}).wantError(400, "invalid_mta_sts_mode")
	admin.do("PUT", "/admin/domains/"+d.ID.String()+"/mta-sts", map[string]string{"mode": "enforce"}).want(200).decode(&d)
	if d.MTASTSMode != "enforce" {
		t.Fatalf("mode = %s", d.MTASTSMode)
	}
	_, body, _ = e.fetch("mta-sts.northquay.co", "/.well-known/mta-sts.txt")
	if !strings.Contains(body, "mode: enforce\r\n") || !strings.Contains(body, "max_age: 1209600") {
		t.Errorf("enforced policy = %q", body)
	}
	admin.post("/admin/domains/"+d.ID.String()+"/check", nil).want(200).decode(&d)
	for _, r := range d.Reporting {
		if r.Type == domain.TypeMTASTS && (r.Status != domain.StatusMismatch || r.Expected != "v=STSv1; id="+domain.MTASTSPolicyID(domain.MTASTSPolicy("enforce", testMailHost))) {
			t.Errorf("after enforce: %+v", r)
		}
	}
	if e.count(`SELECT count(*) FROM audit_logs WHERE action = 'domain.mta_sts'`) != 1 {
		t.Error("mode change not audited")
	}
}
