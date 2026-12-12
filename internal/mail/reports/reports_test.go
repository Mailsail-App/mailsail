package reports

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gz(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mailWith wraps an attachment in a report message as receivers send it.
func mailWith(ctype, name string, data []byte) []byte {
	enc := base64.StdEncoding.EncodeToString(data)
	var lines []string
	for len(enc) > 76 {
		lines = append(lines, enc[:76])
		enc = enc[76:]
	}
	lines = append(lines, enc)
	return []byte(fmt.Sprintf("From: noreply-dmarc-support@google.com\r\nTo: dmarc-reports@example.test\r\n"+
		"Subject: Report domain: example.test Submitter: google.com\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n--b1\r\nContent-Type: text/plain\r\n\r\n"+
		"This is an aggregate report from google.com.\r\n--b1\r\nContent-Type: %s; name=\"%s\"\r\n"+
		"Content-Disposition: attachment; filename=\"%s\"\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n--b1--\r\n",
		ctype, name, name, strings.Join(lines, "\r\n")))
}

func TestGoogleZipReport(t *testing.T) {
	att := zipOf(t, map[string][]byte{"google.com!example.test!1765411200!1765497599.xml": sample(t, "google.xml")})
	docs, err := Payloads(mailWith("application/zip", "google.com!example.test!1765411200!1765497599.zip", att))
	if err != nil || len(docs) != 1 {
		t.Fatalf("payloads = %d, %v", len(docs), err)
	}
	if Sniff(docs[0].Data) != KindDMARC {
		t.Fatal("not sniffed as DMARC")
	}
	r, err := ParseDMARC(docs[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	if r.OrgName != "google.com" || r.ReportID != "4102938475610293847" || r.Domain != "example.test" || r.Policy != "none" {
		t.Errorf("metadata = %+v", r)
	}
	if !r.Begin.Equal(time.Date(2025, 12, 11, 0, 0, 0, 0, time.UTC)) || r.End.Sub(r.Begin) != 24*time.Hour-time.Second {
		t.Errorf("range = %s – %s", r.Begin, r.End)
	}
	if len(r.Records) != 3 {
		t.Fatalf("records = %d", len(r.Records))
	}
	fail := r.Records[1]
	if fail.SourceIP.String() != "198.51.100.7" || fail.Count != 3 || fail.Pass() || fail.SPFDomain != "bulk-sender.example" || fail.SPFResult != "softfail" || fail.DKIMResult != "" {
		t.Errorf("failing row = %+v", fail)
	}
	if v6 := r.Records[2]; v6.SourceIP.String() != "2001:db8::25" || !v6.Pass() {
		t.Errorf("ipv6 row = %+v", v6)
	}
	if !r.About("example.test") || r.About("other.test") || r.About("sub.example.test") {
		t.Error("About")
	}
}

func TestMicrosoftGzipReport(t *testing.T) {
	docs, err := Payloads(mailWith("application/gzip", "enterprise.protection.outlook.com!example.test!1765411200!1765497600.xml.gz", gz(t, sample(t, "microsoft.xml"))))
	if err != nil || len(docs) != 1 {
		t.Fatalf("payloads = %d, %v", len(docs), err)
	}
	r, err := ParseDMARC(docs[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	if r.OrgName != "Enterprise Outlook" || r.Policy != "quarantine" || len(r.Records) != 2 {
		t.Fatalf("report = %+v", r)
	}
	if spoof := r.Records[0]; spoof.Disposition != "quarantine" || spoof.Pass() || spoof.Count != 17 || spoof.HeaderFrom != "example.test" {
		t.Errorf("spoof row = %+v", spoof)
	}
}

func TestPlainXMLAndMislabelled(t *testing.T) {
	// Plain XML attachment.
	docs, err := Payloads(mailWith("text/xml", "report.xml", sample(t, "google.xml")))
	if err != nil || len(docs) != 1 || Sniff(docs[0].Data) != KindDMARC {
		t.Fatalf("plain xml: %d, %v", len(docs), err)
	}
	// Gzip labelled as octet-stream with a .gz name is still found and sniffed.
	docs, err = Payloads(mailWith("application/octet-stream", "report.xml.gz", gz(t, sample(t, "google.xml"))))
	if err != nil || len(docs) != 1 {
		t.Fatalf("mislabelled gzip: %d, %v", len(docs), err)
	}
	// The whole message being the zip, with no multipart.
	att := base64.StdEncoding.EncodeToString(zipOf(t, map[string][]byte{"r.xml": sample(t, "microsoft.xml")}))
	raw := "From: a@b.test\r\nTo: dmarc-reports@example.test\r\nContent-Type: application/zip\r\nContent-Transfer-Encoding: base64\r\n\r\n" + att + "\r\n"
	docs, err = Payloads([]byte(raw))
	if err != nil || len(docs) != 1 {
		t.Fatalf("single part zip: %d, %v", len(docs), err)
	}
}

func TestISO88591Report(t *testing.T) {
	doc := bytes.Replace(sample(t, "google.xml"), []byte(`encoding="UTF-8"`), []byte(`encoding="ISO-8859-1"`), 1)
	doc = bytes.Replace(doc, []byte("<org_name>google.com</org_name>"), []byte("<org_name>Soci\xe9t\xe9</org_name>"), 1)
	r, err := ParseDMARC(doc)
	if err != nil {
		t.Fatal(err)
	}
	if r.OrgName != "Société" {
		t.Errorf("org = %q", r.OrgName)
	}
}

func TestTLSReportGzip(t *testing.T) {
	docs, err := Payloads(mailWith("application/tlsrpt+gzip", "google.com!example.test!1765411200!1765497599!001.json.gz", gz(t, sample(t, "google-tls.json"))))
	if err != nil || len(docs) != 1 {
		t.Fatalf("payloads = %d, %v", len(docs), err)
	}
	if Sniff(docs[0].Data) != KindTLS {
		t.Fatal("not sniffed as TLS")
	}
	r, err := ParseTLS(docs[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	ok, bad := r.Totals()
	if r.OrgName != "Google Inc." || ok != 120 || bad != 4 || !r.About("example.test") || r.About("elsewhere.test") {
		t.Fatalf("report = %+v", r)
	}
	f := r.Policies[0].Failures[0]
	if r.Policies[0].Type != "sts" || f.ResultType != "certificate-expired" || f.Count != 4 || f.ReceivingMX != "mx.mailsail.test" {
		t.Errorf("failure = %+v", f)
	}
}

func TestRejectsBadReports(t *testing.T) {
	for name, doc := range map[string]string{
		"not xml":     "hello",
		"no report":   "<feedback><report_metadata><org_name>x</org_name></report_metadata></feedback>",
		"wrong root":  "<html><body>hi</body></html>",
		"bad dates":   "<feedback><report_metadata><org_name>x</org_name><report_id>1</report_id><date_range><begin>5</begin><end>6</end></date_range></report_metadata><policy_published><domain>example.test</domain></policy_published></feedback>",
		"entity bomb": `<?xml version="1.0"?><!DOCTYPE lolz [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;">]><feedback><report_metadata><org_name>&lol2;</org_name></report_metadata></feedback>`,
	} {
		if _, err := ParseDMARC([]byte(doc)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	if _, err := ParseTLS([]byte(`{"organization-name":"x","report-id":"1","date-range":{"start-datetime":"nope"}}`)); err == nil {
		t.Error("bad TLS dates parsed")
	}
}

func TestZipBombs(t *testing.T) {
	// Highly compressible: zeros expand far past the ratio limit.
	huge := bytes.Repeat([]byte{' '}, 20<<20)
	if _, err := Decompress("r.xml.gz", "application/gzip", gz(t, huge)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("gzip bomb: %v", err)
	}
	if _, err := Decompress("r.zip", "application/zip", zipOf(t, map[string][]byte{"r.xml": huge})); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zip bomb: %v", err)
	}
	many := map[string][]byte{}
	for i := range MaxZipEntries + 1 {
		many[fmt.Sprintf("r%d.xml", i)] = []byte("<x/>")
	}
	if _, err := Decompress("r.zip", "application/zip", zipOf(t, many)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("many entries: %v", err)
	}
	if _, err := Decompress("r.xml", "text/xml", make([]byte, MaxCompressed+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized attachment: %v", err)
	}
	// A zip whose directory claims a tiny size but holds a big entry is
	// still capped while reading.
	if _, err := readCapped(bytes.NewReader(huge), 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("readCapped: %v", err)
	}
}

func TestRecordCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("<feedback><report_metadata><org_name>x</org_name><report_id>1</report_id><date_range><begin>1765411200</begin><end>1765497599</end></date_range></report_metadata><policy_published><domain>example.test</domain><p>none</p></policy_published>")
	for range MaxDMARCRecords + 10 {
		b.WriteString("<record><row><source_ip>192.0.2.1</source_ip><count>1</count><policy_evaluated><disposition>none</disposition><dkim>pass</dkim><spf>pass</spf></policy_evaluated></row></record>")
	}
	b.WriteString("</feedback>")
	r, err := ParseDMARC([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Records) != MaxDMARCRecords || !r.Truncated {
		t.Errorf("records = %d, truncated %v", len(r.Records), r.Truncated)
	}
}
