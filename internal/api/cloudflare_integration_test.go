//go:build integration

package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mailsail-app/mailsail/internal/domain"
)

// fakeCloudflare answers like Cloudflare's OAuth token endpoint and DNS API
// for one zone, and publishes what it creates to the test resolver.
type fakeCloudflare struct {
	t         *testing.T
	e         *env
	srv       *httptest.Server
	mu        sync.Mutex
	challenge string
	records   []cfRecord
	nextID    int
}

func newFakeCloudflare(t *testing.T, e *env, zone string) *fakeCloudflare {
	f := &fakeCloudflare{t: t, e: e}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		f.mu.Lock()
		okPKCE := base64.RawURLEncoding.EncodeToString(sum[:]) == f.challenge
		f.mu.Unlock()
		if id != "cf-client" || secret != "cf-secret" || r.Form.Get("code") != "good-code" || !okPKCE ||
			r.Form.Get("redirect_uri") != testOrigin+domain.CloudflareCallbackPath {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"cf-token","token_type":"bearer"}`))
	})
	api := func(w http.ResponseWriter, r *http.Request, result any) {
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"Authentication error"}]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": result})
	}
	mux.HandleFunc("GET /client/v4/zones", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]string{}
		if r.URL.Query().Get("name") == zone {
			out = append(out, map[string]string{"id": "zone-1", "name": zone})
		}
		api(w, r, out)
	})
	mux.HandleFunc("GET /client/v4/zones/zone-1/dns_records", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []cfRecord{}
		for _, rec := range f.records {
			if rec.Type == r.URL.Query().Get("type") && rec.Name == r.URL.Query().Get("name") {
				out = append(out, rec)
			}
		}
		api(w, r, out)
	})
	mux.HandleFunc("POST /client/v4/zones/zone-1/dns_records", func(w http.ResponseWriter, r *http.Request) {
		var rec cfRecord
		_ = json.NewDecoder(r.Body).Decode(&rec)
		f.add(rec)
		api(w, r, rec)
	})
	mux.HandleFunc("DELETE /client/v4/zones/zone-1/dns_records/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.remove(r.PathValue("id"))
		api(w, r, map[string]string{"id": r.PathValue("id")})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type cfRecord struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	Priority *int   `json:"priority,omitempty"`
}

// add stores a record and publishes it, as a zone would.
func (f *fakeCloudflare) add(rec cfRecord) {
	f.mu.Lock()
	f.nextID++
	rec.ID = fmt.Sprintf("rec-%d", f.nextID)
	f.records = append(f.records, rec)
	f.mu.Unlock()
	f.publish()
}

// remove deletes a record and publishes the zone again.
func (f *fakeCloudflare) remove(id string) {
	f.mu.Lock()
	f.records = slices.DeleteFunc(f.records, func(r cfRecord) bool { return r.ID == id })
	f.mu.Unlock()
	f.publish()
}

// publish puts the zone's records in the test DNS.
func (f *fakeCloudflare) publish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	mx, txt := map[string][]string{}, map[string][]string{}
	for _, r := range f.records {
		switch r.Type {
		case "MX":
			mx[r.Name] = append(mx[r.Name], r.Content+".")
		case "TXT":
			txt[r.Name] = append(txt[r.Name], strings.Trim(r.Content, `"`))
		}
	}
	for _, r := range f.records {
		f.e.dns.SetMX(r.Name, mx[r.Name]...)
		f.e.dns.SetTXT(r.Name, txt[r.Name]...)
	}
}

func (f *fakeCloudflare) has(typ, name, content string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.records {
		if r.Type == typ && r.Name == name && strings.HasPrefix(r.Content, content) {
			return true
		}
	}
	return false
}

// An admin whose DNS is on Cloudflare lets Mailsail add the domain's
// records: the missing ones are added, a different SPF already there is
// left alone, and the admin comes back to the domain's page.
func TestCloudflareDNSSetup(t *testing.T) {
	e := newEnv(t)
	e.domains.SetWebHost("mail.test") // MTA-STS records too
	owner := e.setup()
	v := e.addDomain(owner, "northquay.co")

	// Not configured: not offered.
	owner.post("/admin/domains/"+v.ID.String()+"/cloudflare", nil).wantError(404, "cloudflare_not_configured")

	cf := newFakeCloudflare(t, e, "northquay.co")
	e.domains.SetCloudflare(domain.Cloudflare{ClientID: "cf-client", ClientSecret: "cf-secret",
		RedirectURL: testOrigin + domain.CloudflareCallbackPath,
		AuthURL:     cf.srv.URL + "/auth", TokenURL: cf.srv.URL + "/token", APIURL: cf.srv.URL + "/client/v4"})

	var got domain.View
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	if got.DNSHost != "" {
		t.Fatalf("dns host before NS = %q", got.DNSHost)
	}
	e.dns.SetNS("northquay.co", "ada.ns.cloudflare.com.", "bob.ns.cloudflare.com.")
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	if got.DNSHost != domain.DNSHostCloudflare {
		t.Fatalf("dns host = %q", got.DNSHost)
	}

	// The zone already sends through Google, and has an unrelated TXT.
	cf.add(cfRecord{Type: "TXT", Name: "northquay.co", Content: `"v=spf1 include:_spf.google.com ~all"`})
	cf.add(cfRecord{Type: "TXT", Name: "northquay.co", Content: "google-site-verification=abc"})

	start := func(body ...any) url.Values {
		t.Helper()
		var s struct {
			URL string `json:"url"`
		}
		var b any
		if len(body) > 0 {
			b = body[0]
		}
		owner.post("/admin/domains/"+v.ID.String()+"/cloudflare", b).want(200).decode(&s)
		u, err := url.Parse(s.URL)
		if err != nil || !strings.HasPrefix(s.URL, cf.srv.URL+"/auth?") {
			t.Fatalf("authorize url %q", s.URL)
		}
		q := u.Query()
		if q.Get("client_id") != "cf-client" || q.Get("redirect_uri") != testOrigin+domain.CloudflareCallbackPath ||
			q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("response_type") != "code" {
			t.Fatalf("authorize query %v", q)
		}
		cf.mu.Lock()
		cf.challenge = q.Get("code_challenge")
		cf.mu.Unlock()
		return q
	}
	back := func(query string) url.Values {
		t.Helper()
		// Cloudflare sends the browser back with no Mailsail cookie needed.
		res := e.client().get("!" + domain.CloudflareCallbackPath + "?" + query)
		if res.Status != http.StatusFound {
			t.Fatalf("callback = %d %s", res.Status, res.Body)
		}
		loc, _ := url.Parse(res.Header.Get("Location"))
		if want := testOrigin + "/admin/domains/" + v.ID.String(); loc.Scheme+"://"+loc.Host+loc.Path != want {
			t.Fatalf("back to %s, want %s", loc, want)
		}
		return loc.Query()
	}

	// Denied at Cloudflare, or a forged state.
	q := start()
	if r := back("error=access_denied&state=" + url.QueryEscape(q.Get("state"))); r.Get("cloudflare_error") != "cloudflare_denied" {
		t.Fatalf("denied: %v", r)
	}
	res := e.client().get("!" + domain.CloudflareCallbackPath + "?code=good-code&state=forged")
	if loc := res.Header.Get("Location"); res.Status != http.StatusFound || !strings.Contains(loc, "cloudflare_error=cloudflare_state") {
		t.Fatalf("forged state: %d %s", res.Status, loc)
	}

	// Allowed.
	q = start()
	r := back("code=good-code&state=" + url.QueryEscape(q.Get("state")))
	if r.Get("cloudflare") != "done" || r.Get("added") != "6" || r.Get("kept") != "1" || r.Get("failed") != "0" {
		t.Fatalf("result %v", r)
	}
	for _, w := range [][3]string{
		{"MX", "northquay.co", testMailHost},
		{"TXT", "ms1._domainkey.northquay.co", "v=DKIM1; k=rsa; p="},
		{"TXT", "_dmarc.northquay.co", "v=DMARC1; p=none; rua=mailto:dmarc-reports@northquay.co"},
		{"TXT", "_mta-sts.northquay.co", "v=STSv1; id="},
		{"CNAME", "mta-sts.northquay.co", "mail.test"},
		{"TXT", "_smtp._tls.northquay.co", "v=TLSRPTv1; rua=mailto:tls-reports@northquay.co"},
	} {
		if !cf.has(w[0], w[1], w[2]) {
			t.Errorf("missing %v", w)
		}
	}
	if cf.has("TXT", "northquay.co", "v=spf1 mx") {
		t.Error("a second SPF record was added")
	}

	// The records were checked at once: MX and DKIM pass, the kept SPF
	// does not.
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	st := recordStatuses(got)
	if st["mx"] != domain.StatusPass || st["dkim"] != domain.StatusPass || st["spf"] == domain.StatusPass {
		t.Fatalf("after setup: %v", st)
	}

	// Running it again adds nothing.
	q = start()
	if r := back("code=good-code&state=" + url.QueryEscape(q.Get("state"))); r.Get("added") != "0" || r.Get("present") != "6" {
		t.Fatalf("again: %v", r)
	}

	// Replacing removes the other SPF for Mailsail's, and leaves the
	// unrelated TXT alone.
	q = start(map[string]bool{"replace": true})
	if r := back("code=good-code&state=" + url.QueryEscape(q.Get("state"))); r.Get("replaced") != "1" || r.Get("kept") != "0" || r.Get("failed") != "0" {
		t.Fatalf("replace: %v", r)
	}
	if cf.has("TXT", "northquay.co", `"v=spf1 include:_spf.google.com`) || !cf.has("TXT", "northquay.co", "v=spf1 mx") ||
		!cf.has("TXT", "northquay.co", "google-site-verification=abc") {
		t.Fatal("replace changed the wrong records")
	}
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	if st := recordStatuses(got); st["spf"] != domain.StatusPass || got.Status != domain.Active {
		t.Fatalf("after replace: %v %s", st, got.Status)
	}

	// The sending relay changes what the SPF record should say. The domain
	// stays active until its next check, but setup is offered at once, and
	// still after a check; it updates the old record without replace.
	e.domains.SetSPFInclude("_spf.hosted.test")
	got = domain.View{}
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	if got.Status != domain.Active || got.DNSHost != domain.DNSHostCloudflare {
		t.Fatalf("after the relay changed: %s, dns host %q", got.Status, got.DNSHost)
	}
	got = domain.View{}
	owner.post("/admin/domains/"+v.ID.String()+"/check", nil).want(200).decode(&got)
	if got.Status != domain.Failing || got.DNSHost != domain.DNSHostCloudflare {
		t.Fatalf("after the check: %s, dns host %q", got.Status, got.DNSHost)
	}
	q = start()
	if r := back("code=good-code&state=" + url.QueryEscape(q.Get("state"))); r.Get("replaced") != "1" || r.Get("kept") != "0" || r.Get("failed") != "0" {
		t.Fatalf("outdated SPF: %v", r)
	}
	got = domain.View{}
	owner.get("/admin/domains/" + v.ID.String()).want(200).decode(&got)
	if got.Status != domain.Active || cf.has("TXT", "northquay.co", "v=spf1 mx ~all") {
		t.Fatalf("after the update: %s", got.Status)
	}

	// A member cannot start it.
	member, _ := e.member(owner, "ivy@northquay.co", "member")
	member.post("/admin/domains/"+v.ID.String()+"/cloudflare", nil).want(403)
}
