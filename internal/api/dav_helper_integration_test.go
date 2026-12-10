//go:build integration

package api

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// davClient talks to the DAV tree like a calendar or contacts app: Basic
// auth with an app password.
type davClient struct {
	e     *env
	user  string
	pass  string
	agent string
	id    uuid.UUID
}

// davFor gives a signed-in web client's user an app password and a DAV
// client using it.
func (e *env) davFor(c *client, email, agent string) *davClient {
	e.t.Helper()
	var pw struct {
		Secret string `json:"secret"`
	}
	c.post("/account/app-passwords", map[string]string{"name": agent}).want(200).decode(&pw)
	d := &davClient{e: e, user: email, pass: pw.Secret, agent: agent}
	if err := e.store.Pool().QueryRow(e.t.Context(), `SELECT id FROM users WHERE email = $1`, email).Scan(&d.id); err != nil {
		e.t.Fatal(err)
	}
	return d
}

type davResponse struct {
	t      *testing.T
	Status int
	Header http.Header
	Body   string
}

func (r *davResponse) want(status int) *davResponse {
	r.t.Helper()
	if r.Status != status {
		r.t.Fatalf("status %d, want %d; body: %s", r.Status, status, r.Body)
	}
	return r
}

func (d *davClient) do(method, path string, headers map[string]string, body string) *davResponse {
	d.e.t.Helper()
	req, err := http.NewRequest(method, d.e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		d.e.t.Fatal(err)
	}
	if d.user != "" {
		req.SetBasicAuth(d.user, d.pass)
	}
	req.Header.Set("User-Agent", d.agent)
	if body != "" {
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noRedirect.Do(req)
	if err != nil {
		d.e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return &davResponse{t: d.e.t, Status: res.StatusCode, Header: res.Header, Body: string(data)}
}

func (d *davClient) propfind(path, depth, props string) *davResponse {
	d.e.t.Helper()
	return d.do("PROPFIND", path, map[string]string{"Depth": depth},
		`<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav" xmlns:card="urn:ietf:params:xml:ns:carddav" xmlns:cs="http://calendarserver.org/ns/" xmlns:ical="http://apple.com/ns/ical/"><d:prop>`+props+`</d:prop></d:propfind>`)
}

func (d *davClient) report(path, depth, body string) *davResponse {
	d.e.t.Helper()
	return d.do("REPORT", path, map[string]string{"Depth": depth}, `<?xml version="1.0" encoding="utf-8"?>`+body)
}

func (d *davClient) put(path, contentType, body string, headers map[string]string) *davResponse {
	d.e.t.Helper()
	h := map[string]string{"Content-Type": contentType}
	for k, v := range headers {
		h[k] = v
	}
	return d.do("PUT", path, h, body)
}

// ms is a parsed multistatus.
type ms struct {
	Responses []msResponse
	SyncToken string
}

type msResponse struct {
	Href   string
	Status int
	// Props are the 200 properties: local name to inner XML (text for
	// simple values); Missing are the 404 ones.
	Props   map[string]string
	Missing []string
}

func (r msResponse) has(name string) bool { _, ok := r.Props[name]; return ok }

func parseMS(t *testing.T, r *davResponse) ms {
	t.Helper()
	if r.Status != http.StatusMultiStatus {
		t.Fatalf("status %d, want 207; body: %s", r.Status, r.Body)
	}
	var doc struct {
		Responses []struct {
			Href      string `xml:"DAV: href"`
			Status    string `xml:"DAV: status"`
			Propstats []struct {
				Prop struct {
					Inner []struct {
						XMLName xml.Name
						Inner   string `xml:",innerxml"`
					} `xml:",any"`
				} `xml:"DAV: prop"`
				Status string `xml:"DAV: status"`
			} `xml:"DAV: propstat"`
		} `xml:"DAV: response"`
		SyncToken string `xml:"DAV: sync-token"`
	}
	if err := xml.NewDecoder(bytes.NewReader([]byte(r.Body))).Decode(&doc); err != nil {
		t.Fatalf("%v: %s", err, r.Body)
	}
	out := ms{SyncToken: doc.SyncToken}
	for _, resp := range doc.Responses {
		m := msResponse{Href: resp.Href, Props: map[string]string{}, Status: statusCode(resp.Status)}
		for _, ps := range resp.Propstats {
			code := statusCode(ps.Status)
			for _, p := range ps.Prop.Inner {
				if code == 200 {
					m.Props[p.XMLName.Local] = unescape(p.Inner)
				} else {
					m.Missing = append(m.Missing, p.XMLName.Local)
				}
			}
		}
		out.Responses = append(out.Responses, m)
	}
	return out
}

func unescape(s string) string {
	if strings.Contains(s, "<") {
		return s
	}
	var v string
	if err := xml.Unmarshal([]byte("<x>"+s+"</x>"), &v); err != nil {
		return s
	}
	return v
}

func statusCode(line string) int {
	f := strings.Fields(line)
	if len(f) < 2 {
		return 0
	}
	n := 0
	for _, c := range f[1] {
		n = n*10 + int(c-'0')
	}
	return n
}

// find returns the response whose href ends with suffix.
func (m ms) find(t *testing.T, suffix string) msResponse {
	t.Helper()
	for _, r := range m.Responses {
		if strings.HasSuffix(r.Href, suffix) {
			return r
		}
	}
	t.Fatalf("no response for %s in %+v", suffix, m.Responses)
	return msResponse{}
}

// hrefIn reads the first <href> out of a property's inner XML.
func hrefIn(t *testing.T, inner string) string {
	t.Helper()
	var v struct {
		Href []string `xml:"href"`
	}
	if err := xml.Unmarshal([]byte("<x>"+inner+"</x>"), &v); err != nil || len(v.Href) == 0 {
		t.Fatalf("no href in %q", inner)
	}
	return v.Href[0]
}

const icsHeader = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//Client//EN\r\n"

// vevent builds a calendar object with one or more components.
func vevent(components ...string) string {
	body := icsHeader
	for _, c := range components {
		body += "BEGIN:VEVENT\r\n" + strings.ReplaceAll(strings.TrimSpace(c), "\n", "\r\n") + "\r\nEND:VEVENT\r\n"
	}
	return body + "END:VCALENDAR\r\n"
}

func vcardText(uid, name, email string) string {
	return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nN:" + name + ";;;;\r\nEMAIL;TYPE=INTERNET:" + email + "\r\nEND:VCARD\r\n"
}
