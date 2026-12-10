package jmap

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
	"github.com/google/uuid"
)

func TestPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "::1": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false,
		"224.0.0.1": false, "198.18.0.1": false, "240.0.0.1": false, "64:ff9b::a00:1": false, "2001:db8::1": false,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}

func TestTextToHTML(t *testing.T) {
	got := textToHTML("See https://example.org/a?b=1&c=2 and <b>this</b>.")
	for _, want := range []string{`<a href="https://example.org/a?b=1&amp;c=2"`, "&lt;b&gt;this&lt;/b&gt;", `class="ms-text"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
}

func TestSanitizeEmailHTML(t *testing.T) {
	o := renderOptions{cid: map[string]string{"logo@x": "/dl/logo"}, proxy: func(u string) string { return "/proxy?u=" + u }}
	src := `<html><head><style>a{color:red}</style><script>x()</script></head><body>` +
		`<img src="cid:logo@x"><img src="https://t.example/p.gif" srcset="https://t.example/2x.gif 2x"><img src="cid:missing">` +
		`<a href="javascript:x()">j</a><svg onload="x()"></svg><p style="color:blue">ok</p></body></html>`
	out, blocked := sanitizeEmailHTML(src, o)
	if blocked != 1 {
		t.Errorf("blocked %d", blocked)
	}
	for _, bad := range []string{"script", "javascript", "onload", "t.example", "x()"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in %s", bad, out)
		}
	}
	for _, good := range []string{"a{color:red}", `src="/dl/logo"`, blankImage, "ok"} {
		if !strings.Contains(out, good) {
			t.Errorf("%q not in %s", good, out)
		}
	}
	o.showImages = true
	out, blocked = sanitizeEmailHTML(src, o)
	if blocked != 0 || !strings.Contains(out, "/proxy?u=https://t.example/p.gif") {
		t.Errorf("%d %s", blocked, out)
	}
}

func TestHeaderForms(t *testing.T) {
	cases := []struct {
		raw, form string
		want      any
	}{
		{" =?utf-8?b?5L2g5aW9?=\r\n world", "Text", "你好 world"},
		{" Raw value", "Raw", " Raw value"},
		{` "Smith, A" <a@example.org>, b@example.org`, "Addresses", []emailAddress{{Name: ptr("Smith, A"), Email: "a@example.org"}, {Email: "b@example.org"}}},
		{" <a@x> <b@y>", "MessageIds", []string{"a@x", "b@y"}},
		{" nothing", "MessageIds", nil},
		{" Tue, 1 Dec 2026 09:00:00 +0800", "Date", "2026-12-01T09:00:00+08:00"},
		{" not a date", "Date", nil},
		{" <https://x.example/u>, <mailto:u@x.example>", "URLs", []string{"https://x.example/u", "mailto:u@x.example"}},
		{" none", "URLs", nil},
		{" x", "Bogus", nil},
	}
	for _, c := range cases {
		got := headerForm(c.raw, c.form)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q: got %#v, want %#v", c.form, c.raw, got, c.want)
		}
	}
	g := headerForm(" a@example.org", "GroupedAddresses").([]any)
	if len(g) != 1 {
		t.Errorf("%v", g)
	}

	ent, err := message.Read(strings.NewReader("Subject: first\r\nX-Tag: one\r\nX-Tag: two\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	h := ent.Header
	// Raw values keep the space after the colon, in message order.
	if got := headerValue(h, "header:X-Tag:all"); !reflect.DeepEqual(got, []any{" one", " two"}) {
		t.Errorf("%#v", got)
	}
	if got := headerValue(h, "header:X-Missing:all"); !reflect.DeepEqual(got, []any{}) {
		t.Errorf("%#v", got)
	}
	if got := headerValue(h, "header:X-Missing"); got != nil {
		t.Errorf("%#v", got)
	}
	if got := headerValue(h, "header:Subject:asText"); got != "first" {
		t.Errorf("%#v", got)
	}
	if len(rawHeaders(h)) != 3 {
		t.Errorf("%v", rawHeaders(h))
	}
}

func ptr(s string) *string { return &s }

func TestBlobIDs(t *testing.T) {
	id := uuid.New()
	b := partBlobID(id, "1.2.3")
	got, part, ok := parsePartBlobID(b)
	if !ok || got != id || part != "1.2.3" {
		t.Errorf("%s → %v %s %v", b, got, part, ok)
	}
	for _, bad := range []string{"", "P", "Pnope_1", uuid.NewString(), "P" + id.String()} {
		if _, _, ok := parsePartBlobID(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestDatesAndAddresses(t *testing.T) {
	if _, ok := parseUTCDate("2026-01-02T03:04:05Z"); !ok {
		t.Error("UTC date")
	}
	if _, ok := parseUTCDate("yesterday"); ok {
		t.Error("parsed nonsense")
	}
	if got := jmapDate(time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("", 3600))); got != "2026-01-02T03:04:05+01:00" {
		t.Error(got)
	}
	for addr, want := range map[string]bool{"a@example.org": true, "a.b+c@sub.example.org": true, "nope": false, "a@": false, "@x": false, "a b@x.y": false} {
		if validEmail(addr) != want {
			t.Errorf("%s", addr)
		}
	}
}

func TestResultReferences(t *testing.T) {
	earlier := []Invocation{
		{Name: "Email/query", CallID: "q", Args: json.RawMessage(`{"ids":["a","b"]}`)},
		{Name: "Email/get", CallID: "g", Args: json.RawMessage(`{"list":[{"threadId":"t1","to":[{"email":"x"}]},{"threadId":"t2","to":[{"email":"y"},{"email":"z"}]}]}`)},
	}
	resolve := func(args string) (map[string]any, *MethodError) {
		out, err := resolveReferences(json.RawMessage(args), earlier)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		return m, nil
	}
	m, err := resolve(`{"#ids":{"resultOf":"g","name":"Email/get","path":"/list/*/threadId"}}`)
	if err != nil || !reflect.DeepEqual(m["ids"], []any{"t1", "t2"}) {
		t.Errorf("%v %v", m, err)
	}
	m, err = resolve(`{"#to":{"resultOf":"g","name":"Email/get","path":"/list/*/to/*/email"}}`)
	if err != nil || !reflect.DeepEqual(m["to"], []any{"x", "y", "z"}) {
		t.Errorf("%v %v", m, err)
	}
	m, err = resolve(`{"#first":{"resultOf":"q","name":"Email/query","path":"/ids/0"}}`)
	if err != nil || m["first"] != "a" {
		t.Errorf("%v %v", m, err)
	}
	for _, bad := range []string{
		`{"ids":[],"#ids":{"resultOf":"q","name":"Email/query","path":"/ids"}}`,
		`{"#ids":{"resultOf":"q","name":"Email/get","path":"/ids"}}`,
		`{"#ids":{"resultOf":"nope","name":"Email/query","path":"/ids"}}`,
		`{"#ids":{"resultOf":"q","name":"Email/query","path":"/nope"}}`,
		`{"#ids":{"resultOf":"q","name":"Email/query","path":"/ids/9"}}`,
		`{"#ids":{"resultOf":"q","name":"Email/query","path":"/ids/x"}}`,
		`{"#ids":{"resultOf":"q","name":"Email/query","path":"ids"}}`,
		`{"#ids":"q"}`,
		`[1]`,
	} {
		if _, err := resolve(bad); err == nil {
			t.Errorf("%s resolved", bad)
		}
	}
	if m, err := resolve(`{"a":1}`); err != nil || m["a"] != float64(1) {
		t.Errorf("%v", m)
	}

	var inv Invocation
	for _, bad := range []string{`{}`, `["a",{}]`, `[1,{},"c"]`, `["a",[],"c"]`, `["a",{},2]`} {
		if err := json.Unmarshal([]byte(bad), &inv); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if err := json.Unmarshal([]byte(`["Core/echo",{"x":1},"c1"]`), &inv); err != nil || inv.Name != "Core/echo" || inv.CallID != "c1" {
		t.Errorf("%v %+v", err, inv)
	}
	b, _ := json.Marshal(Invocation{Name: "x", CallID: "y"})
	if string(b) != `["x",{},"y"]` {
		t.Error(string(b))
	}
	if e := methodErr("invalidArguments", "bad %d", 1); e.Error() != "invalidArguments: bad 1" {
		t.Error(e.Error())
	}
}
