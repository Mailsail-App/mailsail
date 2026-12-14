package jmap

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/domain/domaintest"
)

const testLogo = `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 100 100">` +
	`<title>Example</title><rect width="100" height="100" fill="#1a73e8"/><circle cx="50" cy="50" r="30" fill="#fff"/></svg>`

func TestParseBIMI(t *testing.T) {
	cases := []struct {
		name string
		txts []string
		logo string
		ok   bool
	}{
		{"record", []string{"v=BIMI1; l=https://example.com/logo.svg; a=https://example.com/vmc.pem"}, "https://example.com/logo.svg", true},
		{"spaces and case", []string{" V=BIMI1 ;L= https://example.com/l.svg ; "}, "https://example.com/l.svg", true},
		{"first https of a list", []string{"v=BIMI1; l=http://x.example/a.svg,https://x.example/b.svg"}, "https://x.example/b.svg", true},
		{"declined", []string{"v=BIMI1; l=; a=;"}, "", true},
		{"no l", []string{"v=BIMI1;"}, "", true},
		{"http only", []string{"v=BIMI1; l=http://example.com/logo.svg"}, "", true},
		{"other records ignored", []string{"v=spf1 -all", "v=BIMI1; l=https://example.com/logo.svg"}, "https://example.com/logo.svg", true},
		{"none", []string{"v=spf1 -all"}, "", false},
		{"two records", []string{"v=BIMI1; l=https://a.example/1.svg", "v=BIMI1; l=https://a.example/2.svg"}, "", false},
		{"bad version", []string{"v=BIMI1x; l=https://a.example/1.svg"}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logo, ok := parseBIMI(tc.txts)
			if logo != tc.logo || ok != tc.ok {
				t.Errorf("got %q %v, want %q %v", logo, ok, tc.logo, tc.ok)
			}
		})
	}
}

func TestBIMIDomain(t *testing.T) {
	cases := []struct {
		in   avatarInput
		want string
	}{
		{avatarInput{from: "news@shop.example.com", dmarc: "pass", dmarcPolicy: "reject"}, "shop.example.com"},
		{avatarInput{from: "news@shop.example.com", dmarc: "pass", dmarcPolicy: "quarantine"}, "shop.example.com"},
		{avatarInput{from: "news@shop.example.com", dmarc: "pass", dmarcPolicy: "none"}, ""},
		{avatarInput{from: "news@shop.example.com", dmarc: "pass"}, ""},
		{avatarInput{from: "news@shop.example.com", dmarc: "fail", dmarcPolicy: "reject"}, ""},
		{avatarInput{from: "news@localhost", dmarc: "pass", dmarcPolicy: "reject"}, ""},
		{avatarInput{from: "news@bad_domain.example", dmarc: "pass", dmarcPolicy: "reject"}, ""},
	}
	for _, tc := range cases {
		if got := bimiDomain(tc.in); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAvatarURL(t *testing.T) {
	s := &Server{imageKey: []byte("k")}
	user := uuid.New()
	photos := map[string]string{"friend@example.com": "/jmap/avatar/contact/x?v=1"}
	if got := s.avatarURL(user, avatarInput{from: "friend@example.com", dmarc: "pass", dmarcPolicy: "reject"}, photos); got != photos["friend@example.com"] {
		t.Errorf("contact photo first: %q", got)
	}
	got := s.avatarURL(user, avatarInput{from: "news@shop.example", dmarc: "pass", dmarcPolicy: "reject"}, photos)
	if want := "/jmap/avatar/bimi/shop.example?s=" + s.signImage(user, "bimi\x00shop.example"); got != want {
		t.Errorf("bimi: %q, want %q", got, want)
	}
	if got := s.avatarURL(user, avatarInput{from: "someone@example.org", dmarc: "none"}, photos); got != "" {
		t.Errorf("none: %q", got)
	}
	if got := s.avatarURL(user, avatarInput{}, photos); got != "" {
		t.Errorf("no sender: %q", got)
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCardPhoto(t *testing.T) {
	pic := testPNG(t, 4, 4)
	b64 := base64.StdEncoding.EncodeToString(pic)
	folded := b64[:10] + "\r\n " + b64[10:]
	card := func(photo string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann\r\nEMAIL:ann@example.com\r\n" + photo + "END:VCARD\r\n"
	}
	for name, text := range map[string]string{
		"vcard3":  card("PHOTO;ENCODING=b;TYPE=PNG:" + folded + "\r\n"),
		"vcard4":  card("PHOTO:data:image/png;base64," + b64 + "\r\n"),
		"no pads": card("PHOTO;ENCODING=b:" + strings.TrimRight(b64, "=") + "\r\n"),
	} {
		data, typ, err := cardPhoto(text)
		if err != nil || typ != "image/png" || !bytes.Equal(data, pic) {
			t.Errorf("%s: %v %q %d bytes", name, err, typ, len(data))
		}
	}
	for name, text := range map[string]string{
		"link":      card("PHOTO;VALUE=uri:https://example.com/ann.jpg\r\n"),
		"not image": card("PHOTO;ENCODING=b:" + base64.StdEncoding.EncodeToString([]byte("hello world")) + "\r\n"),
		"bad b64":   card("PHOTO;ENCODING=b:!!!\r\n"),
		"no photo":  card(""),
		"not vcard": "hello",
	} {
		if _, _, err := cardPhoto(text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRasterSVG(t *testing.T) {
	out, err := rasterSVG([]byte(testLogo), 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Errorf("size %v", b)
	}
	if r, g, b, _ := img.At(2, 2).RGBA(); r>>8 != 0x1a || g>>8 != 0x73 || b>>8 != 0xe8 {
		t.Errorf("corner %x %x %x", r>>8, g>>8, b>>8)
	}
	if r, _, _, _ := img.At(32, 32).RGBA(); r>>8 != 0xff {
		t.Errorf("centre %x", r>>8)
	}
	// A wide logo is fitted and centred, leaving the top transparent.
	wide := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100"><rect width="200" height="100" fill="#000"/></svg>`
	out, err = rasterSVG([]byte(wide), 64)
	if err != nil {
		t.Fatal(err)
	}
	img, _ = png.Decode(bytes.NewReader(out))
	if _, _, _, a := img.At(32, 2).RGBA(); a != 0 {
		t.Errorf("top not transparent")
	}
	if _, _, _, a := img.At(32, 32).RGBA(); a == 0 {
		t.Errorf("middle transparent")
	}
	for name, bad := range map[string]string{
		"not svg":  "<html></html>",
		"broken":   "<svg",
		"no size":  `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		"empty":    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"></svg>`,
		"no shape": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><script>alert(1)</script></svg>`,
	} {
		if _, err := rasterSVG([]byte(bad), 64); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidDomain(t *testing.T) {
	for _, d := range []string{"example.com", "a-b.example.co.uk", "xn--fsqu00a.example"} {
		if !validDomain(d) {
			t.Errorf("%s refused", d)
		}
	}
	for _, d := range []string{"", "localhost", "a..b", "-a.com", "a-.com", "A.com", "a.com/x", "a_b.com", strings.Repeat("a", 64) + ".com"} {
		if validDomain(d) {
			t.Errorf("%q accepted", d)
		}
	}
}

// bimiServer serves logos over TLS and counts requests.
func bimiServer(t *testing.T, body string, typ string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/missing.svg" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", typ)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	return ts, &hits
}

func avatarServer(t *testing.T, r *domaintest.Resolver, client *http.Client) *Server {
	t.Helper()
	s := New(nil, nil, nil, nil, slog.New(slog.DiscardHandler))
	s.SetImageKey([]byte("test key"))
	s.SetResolver(r)
	s.SetImageClient(client)
	return s
}

func getBIMI(s *Server, user uuid.UUID, domain, sig string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/jmap/avatar/bimi/"+domain+"?s="+sig, nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("domain", domain)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rc)
	ctx = context.WithValue(ctx, ctxKey{}, &auth.Identity{UserID: user})
	w := httptest.NewRecorder()
	(&handler{s: s}).avatarBIMI(w, req.WithContext(ctx))
	return w
}

func TestAvatarBIMIHandler(t *testing.T) {
	ts, hits := bimiServer(t, testLogo, "image/svg+xml")
	r := domaintest.New()
	r.SetTXT("default._bimi.shop.example", "v=BIMI1; l="+ts.URL+"/logo.svg")
	r.SetTXT("default._bimi.brand.example", "v=BIMI1; l="+ts.URL+"/logo.svg")
	r.SetTXT("default._bimi.declined.example", "v=BIMI1; l=;")
	r.SetTXT("default._bimi.gone.example", "v=BIMI1; l="+ts.URL+"/missing.svg")
	s := avatarServer(t, r, ts.Client())
	user := uuid.New()
	sign := func(d string) string { return s.signImage(user, "bimi\x00"+d) }

	w := getBIMI(s, user, "shop.example", sign("shop.example"))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Cache-Control"), "max-age") {
		t.Fatalf("logo: %d %v", w.Code, w.Header())
	}
	if _, err := png.Decode(w.Body); err != nil {
		t.Errorf("not a png: %v", err)
	}
	// Cached: the logo is not fetched again.
	if w := getBIMI(s, user, "shop.example", sign("shop.example")); w.Code != 200 || hits.Load() != 1 {
		t.Errorf("cache: %d, %d fetches", w.Code, hits.Load())
	}
	// A subdomain without its own record uses its organisational domain's.
	if w := getBIMI(s, user, "mail.brand.example", sign("mail.brand.example")); w.Code != 200 {
		t.Errorf("org domain: %d", w.Code)
	}
	for _, d := range []string{"declined.example", "nothing.example", "gone.example"} {
		if w := getBIMI(s, user, d, sign(d)); w.Code != 404 || !strings.Contains(w.Header().Get("Cache-Control"), "max-age") {
			t.Errorf("%s: %d %v", d, w.Code, w.Header())
		}
	}
	// Unsigned, signed for someone else, or not a domain.
	if w := getBIMI(s, user, "shop.example", "nope"); w.Code != 403 {
		t.Errorf("bad signature: %d", w.Code)
	}
	if w := getBIMI(s, uuid.New(), "shop.example", sign("shop.example")); w.Code != 403 {
		t.Errorf("other user: %d", w.Code)
	}
	if w := getBIMI(s, user, "Shop.example", sign("Shop.example")); w.Code != 403 {
		t.Errorf("invalid domain: %d", w.Code)
	}
}

func TestFetchBIMIFailures(t *testing.T) {
	big, _ := bimiServer(t, "<svg>"+strings.Repeat(" ", maxBIMISVG)+"</svg>", "image/svg+xml")
	html, _ := bimiServer(t, testLogo, "text/html")
	r := domaintest.New()
	r.SetTXT("default._bimi.big.example", "v=BIMI1; l="+big.URL+"/l.svg")
	r.SetTXT("default._bimi.html.example", "v=BIMI1; l="+html.URL+"/l.svg")
	s := avatarServer(t, r, big.Client())
	ctx := context.Background()
	if data, ttl, err := s.fetchBIMI(ctx, "big.example"); err == nil || data != nil || ttl != bimiFailed {
		t.Errorf("too large: %v %v", err, ttl)
	}
	s.SetImageClient(html.Client())
	if _, _, err := s.fetchBIMI(ctx, "html.example"); err == nil {
		t.Errorf("html accepted")
	}
	r.Err = context.DeadlineExceeded
	if data, ttl, err := s.fetchBIMI(ctx, "big.example"); err == nil || data != nil || ttl != bimiFailed {
		t.Errorf("dns failure: %v %v", err, ttl)
	}
	if _, err := s.fetchSVG(ctx, "http://example.com/l.svg"); err == nil {
		t.Errorf("http accepted")
	}
}

func TestBIMICache(t *testing.T) {
	var c bimiCache
	now := time.Now()
	c.put("a.example", bimiEntry{png: []byte{1}, until: now.Add(time.Hour)}, now)
	if e, ok := c.get("a.example", now); !ok || len(e.png) != 1 {
		t.Errorf("get: %v %v", e, ok)
	}
	if _, ok := c.get("a.example", now.Add(2*time.Hour)); ok {
		t.Errorf("expired entry returned")
	}
	for range bimiCacheSize + 10 {
		c.put(uuid.NewString()+".example", bimiEntry{until: now.Add(time.Hour)}, now)
	}
	if len(c.entries) > bimiCacheSize {
		t.Errorf("cache grew to %d", len(c.entries))
	}
}
