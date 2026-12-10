//go:build integration

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const listMail = "From: Dev List <dev@lists.example>\r\nTo: harriet@northquay.co\r\nCc: \"Lee, Sam\" <sam@example.org>\r\n" +
	"Subject: =?utf-8?b?5ZGo5oql?= weekly\r\nMessage-ID: <digest-1@lists.example>\r\nIn-Reply-To: <older@lists.example>\r\n" +
	"References: <root@lists.example> <older@lists.example>\r\nDate: Wed, 2 Dec 2026 10:00:00 +0000\r\n" +
	"List-Unsubscribe: <https://lists.example/u>, <mailto:leave@lists.example>\r\nX-Tag: one\r\nX-Tag: two\r\n" +
	"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nThis week: see https://lists.example/w <b>not html</b>\r\n"

// Header properties, bodyStructure, import and parse.
func TestJMAPEmailDetails(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	w.e.deliver(listMail, w.address)
	id := ids(c.call("Email/query", map[string]any{"accountId": acct})["ids"])[0]
	props := []string{"header:Subject:asText", "header:List-Unsubscribe:asURLs", "header:Cc:asAddresses", "header:Cc:asGroupedAddresses",
		"header:References:asMessageIds", "header:Date:asDate", "header:X-Tag:all", "header:X-Missing", "headers", "bodyStructure",
		"inReplyTo", "references", "cc", "size", "receivedAt", "blobId", "replyTo", "sender", "bcc"}
	e := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{id}, "properties": props,
		"fetchTextBodyValues": true, "maxBodyValueBytes": 9, "bodyProperties": []string{"partId", "type", "size", "headers"}})["list"].([]any)[0].(map[string]any)
	checks := map[string]string{
		"header:Subject:asText":          "周报 weekly",
		"header:List-Unsubscribe:asURLs": "[https://lists.example/u mailto:leave@lists.example]",
		"header:Cc:asAddresses":          "[map[email:sam@example.org name:Lee, Sam]]",
		"header:References:asMessageIds": "[root@lists.example older@lists.example]",
		"header:Date:asDate":             "2026-12-02T10:00:00Z",
		"header:X-Tag:all":               "[ one  two]",
		"inReplyTo":                      "[older@lists.example]",
		"cc":                             "[map[email:sam@example.org name:Lee, Sam]]",
		"header:Cc:asGroupedAddresses":   "[map[addresses:[map[email:sam@example.org name:Lee, Sam]] name:<nil>]]",
		"header:X-Missing":               "<nil>",
	}
	for k, want := range checks {
		if got := fmt.Sprint(e[k]); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}
	if len(e["headers"].([]any)) < 10 || e["bodyStructure"].(map[string]any)["type"] != "text/plain" {
		t.Errorf("%v", e)
	}
	// The whole message is a blob, and parses back.
	raw := c.get(fmt.Sprintf("!/jmap/download/%s/%s/m.eml", acct, e["blobId"])).want(200)
	if !strings.Contains(string(raw.Body), "digest-1@lists.example") {
		t.Errorf("%s", raw.Body)
	}
	parsed := c.call("Email/parse", map[string]any{"accountId": acct, "blobIds": []string{e["blobId"].(string), "nope"},
		"properties": []string{"subject", "from", "textBody", "bodyValues", "attachments"}, "fetchAllBodyValues": true})
	if p := parsed["parsed"].(map[string]any)[e["blobId"].(string)].(map[string]any); p["subject"] != "周报 weekly" {
		t.Errorf("%v", parsed)
	}
	if !slices.Contains(ids(parsed["notFound"]), "nope") {
		t.Errorf("%v", parsed)
	}

	// Plain-text mail renders as text with links.
	page := string(c.get(fmt.Sprintf("!/jmap/render/%s/%s", acct, id)).want(200).Body)
	if !strings.Contains(page, `<a href="https://lists.example/w"`) || !strings.Contains(page, "&lt;b&gt;not html") {
		t.Errorf("%s", page)
	}

	// Import an uploaded message.
	blob := c.upload(acct, "message/rfc822", []byte(strings.Replace(listMail, "digest-1@", "digest-2@", 1)))
	imp := c.call("Email/import", map[string]any{"accountId": acct, "emails": map[string]any{
		"i": map[string]any{"blobId": blob, "mailboxIds": map[string]any{roles["archive"]: true}, "keywords": map[string]any{"$seen": true}, "receivedAt": "2026-12-03T00:00:00Z"},
		"x": map[string]any{"blobId": "missing", "mailboxIds": map[string]any{roles["archive"]: true}},
		"y": map[string]any{"blobId": blob, "mailboxIds": map[string]any{}},
	}})
	created := imp["created"].(map[string]any)["i"].(map[string]any)
	nc := imp["notCreated"].(map[string]any)
	if nc["x"].(map[string]any)["type"] != "blobNotFound" || nc["y"] == nil {
		t.Errorf("%v", imp)
	}
	got := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{created["id"].(string)}, "properties": []string{"threadId", "receivedAt", "mailboxIds"}})["list"].([]any)[0].(map[string]any)
	if got["receivedAt"] != "2026-12-03T00:00:00Z" {
		t.Errorf("%v", got)
	}
	if typ := c.callErr("Email/import", map[string]any{"accountId": acct, "ifInState": "0", "emails": map[string]any{}}); typ != "stateMismatch" {
		t.Errorf("%s", typ)
	}

	// Build a message from bodyStructure, with custom headers.
	set := c.call("Email/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{
		"mailboxIds": map[string]any{roles["drafts"]: true}, "subject": "Structured",
		"from":                     []any{map[string]any{"email": w.address}},
		"header:X-Priority:asText": "1",
		"header:List-Id":           " <x.example>",
		"replyTo":                  []any{map[string]any{"name": "Desk", "email": "desk@northquay.co"}},
		"bodyStructure": map[string]any{"type": "multipart/mixed", "subParts": []any{
			map[string]any{"type": "multipart/related", "subParts": []any{
				map[string]any{"type": "text/html", "partId": "h"},
				map[string]any{"type": "text/csv", "blobId": c.upload(acct, "text/csv", []byte("a,b")), "cid": "data@x", "disposition": "inline"},
			}},
			map[string]any{"type": "text/plain", "partId": "t", "name": "notes.txt", "disposition": "attachment", "language": []string{"en"}},
		}},
		"bodyValues": map[string]any{"h": map[string]any{"value": "<p>Hi</p>"}, "t": map[string]any{"value": "note"}},
	}, "bad1": map[string]any{"mailboxIds": map[string]any{roles["drafts"]: true}, "bodyStructure": map[string]any{"type": "multipart/mixed"}},
		"bad2": map[string]any{"mailboxIds": map[string]any{roles["drafts"]: true}, "textBody": []any{map[string]any{"partId": "nope"}}},
		"bad3": map[string]any{"mailboxIds": map[string]any{roles["drafts"]: true}, "from": []any{map[string]any{"email": "not an address"}}},
		"bad4": map[string]any{"mailboxIds": map[string]any{roles["drafts"]: true}, "id": "x"},
	}})
	nc = set["notCreated"].(map[string]any)
	for _, k := range []string{"bad1", "bad2", "bad3", "bad4"} {
		if nc[k] == nil {
			t.Errorf("%s created: %v", k, set)
		}
	}
	sid := set["created"].(map[string]any)["s"].(map[string]any)["id"].(string)
	s := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{sid}, "properties": []string{"header:X-Priority:asText", "replyTo", "attachments", "htmlBody", "bodyStructure"}})["list"].([]any)[0].(map[string]any)
	if s["header:X-Priority:asText"] != "1" || len(s["attachments"].([]any)) != 2 || len(s["htmlBody"].([]any)) != 1 {
		t.Errorf("%v", s)
	}
}

// changes and queryChanges for the other types.
func TestJMAPOtherChanges(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)

	identState := c.state(acct, "Identity/get")
	ident := c.call("Identity/get", map[string]any{"accountId": acct})["list"].([]any)[0].(map[string]any)["id"].(string)
	c.call("Identity/set", map[string]any{"accountId": acct, "update": map[string]any{ident: map[string]any{
		"name": "H. Chen", "replyTo": []any{map[string]any{"email": "desk@northquay.co"}}, "htmlSignature": "<b>H</b>"}}})
	bad := c.call("Identity/set", map[string]any{"accountId": acct, "update": map[string]any{
		ident: map[string]any{"email": "other@northquay.co"}, "nope": map[string]any{"name": "x"}}, "destroy": []string{ident}})
	if len(bad["notUpdated"].(map[string]any)) != 2 || len(bad["notDestroyed"].(map[string]any)) != 1 {
		t.Errorf("%v", bad)
	}
	ic := c.call("Identity/changes", map[string]any{"accountId": acct, "sinceState": identState})
	if !slices.Equal(ids(ic["updated"]), []string{ident}) {
		t.Errorf("%v", ic)
	}
	if got := c.call("Identity/get", map[string]any{"accountId": acct, "ids": []string{ident}})["list"].([]any)[0].(map[string]any); got["name"] != "H. Chen" || got["htmlSignature"] != "<b>H</b>" {
		t.Errorf("%v", got)
	}

	// Mailbox queries and their changes.
	mq := c.call("Mailbox/query", map[string]any{"accountId": acct, "filter": map[string]any{"parentId": nil}, "sortAsTree": true, "filterAsTree": true})
	qs := mq["queryState"].(string)
	made := c.call("Mailbox/set", map[string]any{"accountId": acct, "create": map[string]any{"a": map[string]any{"name": "Accounts", "sortOrder": 5}}})
	newBox := made["created"].(map[string]any)["a"].(map[string]any)["id"].(string)
	qc := c.call("Mailbox/queryChanges", map[string]any{"accountId": acct, "filter": map[string]any{"parentId": nil}, "sinceQueryState": qs})
	if a := qc["added"].([]any); len(a) != 1 || a[0].(map[string]any)["id"] != newBox {
		t.Errorf("%v", qc)
	}
	for _, f := range []map[string]any{
		{"name": "acc"}, {"role": nil}, {"isSubscribed": true},
		{"operator": "AND", "conditions": []any{map[string]any{"hasAnyRole": false}, map[string]any{"name": "acc"}}},
		{"operator": "NOT", "conditions": []any{map[string]any{"hasAnyRole": true}}},
	} {
		if got := ids(c.call("Mailbox/query", map[string]any{"accountId": acct, "filter": f})["ids"]); !slices.Contains(got, newBox) {
			t.Errorf("%v: %v", f, got)
		}
	}
	if got := ids(c.call("Mailbox/query", map[string]any{"accountId": acct, "filter": map[string]any{"role": "inbox"}})["ids"]); !slices.Equal(got, []string{roles["inbox"]}) {
		t.Errorf("%v", got)
	}
	if typ := c.callErr("Mailbox/query", map[string]any{"accountId": acct, "filter": map[string]any{"operator": "XOR", "conditions": []any{}}}); typ != "unsupportedFilter" {
		t.Errorf("%s", typ)
	}
	// Every mailbox stays subscribed; renaming works.
	upd := c.call("Mailbox/set", map[string]any{"accountId": acct, "update": map[string]any{newBox: map[string]any{"isSubscribed": false}}})
	if upd["notUpdated"].(map[string]any)[newBox].(map[string]any)["type"] != "invalidProperties" {
		t.Errorf("%v", upd)
	}
	c.call("Mailbox/set", map[string]any{"accountId": acct, "update": map[string]any{newBox: map[string]any{"name": "Accounts 2026", "sortOrder": 2}}})
	got := c.call("Mailbox/get", map[string]any{"accountId": acct, "ids": []string{newBox}, "properties": []string{"name", "sortOrder"}})["list"].([]any)[0].(map[string]any)
	if got["name"] != "Accounts 2026" || got["sortOrder"] != float64(2) {
		t.Errorf("%v", got)
	}

	// Submissions.
	subState := c.state(acct, "EmailSubmission/get")
	sq := c.call("EmailSubmission/query", map[string]any{"accountId": acct})["queryState"].(string)
	out := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": map[string]any{
			"mailboxIds": map[string]any{roles["drafts"]: true}, "from": []any{map[string]any{"email": w.address}},
			"to": []any{map[string]any{"email": "dana@example.org"}}, "subject": "later",
			"textBody": []any{map[string]any{"partId": "1"}}, "bodyValues": map[string]any{"1": map[string]any{"value": "x"}}}}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{
			"identityId": ident, "emailId": "#d", "envelope": map[string]any{
				"mailFrom": map[string]any{"email": w.address, "parameters": map[string]any{"HOLDUNTIL": "2099-01-01T00:00:00Z"}},
				"rcptTo":   []any{map[string]any{"email": "dana@example.org"}}}}},
			"onSuccessDestroyEmail": []string{}}, "1"},
	)
	nc := out[1].Args["notCreated"].(map[string]any)
	if nc["s"] == nil {
		t.Fatalf("held for years: %v", out[1].Args)
	}
	out = c.jmapDo([]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{
		"s": map[string]any{"identityId": ident, "emailId": out[0].Args["created"].(map[string]any)["d"].(map[string]any)["id"],
			"envelope": map[string]any{"mailFrom": map[string]any{"email": w.address, "parameters": map[string]any{"HOLDFOR": "60"}},
				"rcptTo": []any{map[string]any{"email": "dana@example.org"}}}},
		"x": map[string]any{"identityId": "nope", "emailId": "nope"},
	}}, "1"})
	s := out[0].Args["created"].(map[string]any)["s"].(map[string]any)["id"].(string)
	if out[0].Args["notCreated"].(map[string]any)["x"] == nil {
		t.Errorf("%v", out[0].Args)
	}
	sc := c.call("EmailSubmission/changes", map[string]any{"accountId": acct, "sinceState": subState})
	if !slices.Equal(ids(sc["created"]), []string{s}) {
		t.Errorf("%v", sc)
	}
	sqc := c.call("EmailSubmission/queryChanges", map[string]any{"accountId": acct, "sinceQueryState": sq})
	if len(sqc["added"].([]any)) != 1 {
		t.Errorf("%v", sqc)
	}
	for _, f := range []map[string]any{{"identityIds": []string{ident}}, {"undoStatus": "pending"}, {"after": "2020-01-01T00:00:00Z"}, {"before": "2099-01-01T00:00:00Z"}} {
		if got := ids(c.call("EmailSubmission/query", map[string]any{"accountId": acct, "filter": f, "sort": []any{map[string]any{"property": "sentAt", "isAscending": false}}})["ids"]); !slices.Contains(got, s) {
			t.Errorf("%v: %v", f, got)
		}
	}
	if got := c.call("EmailSubmission/query", map[string]any{"accountId": acct, "filter": map[string]any{"emailIds": []string{"none"}}})["ids"].([]any); len(got) != 0 {
		t.Errorf("%v", got)
	}
	c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{s: map[string]any{"undoStatus": "canceled"}}})

	// Email/queryChanges reports removals too.
	inboxFilter := map[string]any{"inMailbox": roles["inbox"]}
	w.e.deliver(welcome, w.address)
	q := c.call("Email/query", map[string]any{"accountId": acct, "filter": inboxFilter, "calculateTotal": true})
	email := ids(q["ids"])[0]
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{email: map[string]any{"mailboxIds": map[string]any{roles["archive"]: true}}}})
	eqc := c.call("Email/queryChanges", map[string]any{"accountId": acct, "filter": inboxFilter, "sinceQueryState": q["queryState"], "calculateTotal": true})
	if !slices.Equal(ids(eqc["removed"]), []string{email}) || eqc["total"] != float64(0) {
		t.Errorf("%v", eqc)
	}
	tc := c.call("Thread/changes", map[string]any{"accountId": acct, "sinceState": "0"})
	if len(ids(tc["created"])) == 0 {
		t.Errorf("%v", tc)
	}
}

// The image proxy fetches images only, and refuses private addresses.
func TestJMAPImageProxy(t *testing.T) {
	w := newJMAPWorld(t)
	w.e.deliver("From: a@example.org\r\nTo: harriet@northquay.co\r\nSubject: pics\r\nContent-Type: text/html\r\n\r\n<img src=\"http://127.0.0.1/x.png\">", w.address)
	id := ids(w.owner.call("Email/query", map[string]any{"accountId": w.account})["ids"])[0]
	proxied := func(src string) string {
		w.e.deliver("From: a@example.org\r\nTo: harriet@northquay.co\r\nSubject: pics\r\nContent-Type: text/html\r\n\r\n<img src=\""+src+"\">", w.address)
		id := ids(w.owner.call("Email/query", map[string]any{"accountId": w.account, "sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}, "limit": 1})["ids"])[0]
		body := string(w.owner.get(fmt.Sprintf("!/jmap/render/%s/%s?images=1", w.account, id)).want(200).Body)
		i := strings.Index(body, "/jmap/image?u=")
		return strings.ReplaceAll(body[i:i+strings.Index(body[i:], `"`)], "&amp;", "&")
	}
	// The guarded client will not connect to the loopback address.
	body := string(w.owner.get(fmt.Sprintf("!/jmap/render/%s/%s?images=1", w.account, id)).want(200).Body)
	i := strings.Index(body, "/jmap/image?u=")
	w.owner.get("!" + strings.ReplaceAll(body[i:i+strings.Index(body[i:], `"`)], "&amp;", "&")).want(502)

	img := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write([]byte("\x89PNG fake"))
		case "/a.svg":
			rw.Header().Set("Content-Type", "image/svg+xml")
			_, _ = rw.Write([]byte("<svg/>"))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer img.Close()
	// Other ports are refused before connecting.
	w.owner.get("!" + proxied(img.URL+"/a.png")).want(403)

	w.e.jmap.SetImageClient(img.Client())
	res := w.owner.get("!" + proxied(img.URL+"/a.png")).want(200)
	if string(res.Body) != "\x89PNG fake" || res.Header.Get("Content-Type") != "image/png" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("%q %v", res.Body, res.Header)
	}
	w.owner.get("!" + proxied(img.URL+"/a.svg")).want(415)
	w.owner.get("!" + proxied(img.URL+"/gone.png")).want(502)
}

// The rest of the filter and sort conditions, and request errors.
func TestJMAPQueryEdges(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	w.e.deliver(listMail, w.address)
	w.e.deliver(welcome, w.address)
	all := ids(c.call("Email/query", map[string]any{"accountId": acct})["ids"])
	if len(all) != 2 {
		t.Fatalf("%v", all)
	}
	for _, f := range []map[string]any{
		{"cc": "sam"}, {"body": "weekly"}, {"minSize": 10}, {"maxSize": 100000}, {"inMailboxOtherThan": []string{roles["trash"]}},
		{"allInThreadHaveKeyword": "$seen"}, {"someInThreadHaveKeyword": "$flagged"}, {"noneInThreadHaveKeyword": "$flagged"},
		{"header": []string{"Message-ID"}}, {"header": []string{"References", "root@lists.example"}}, {"bcc": "nobody"}, {"text": "  "},
	} {
		c.call("Email/query", map[string]any{"accountId": acct, "filter": f})
	}
	if got := ids(c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"cc": "sam"}})["ids"]); len(got) != 1 {
		t.Errorf("cc: %v", got)
	}
	if got := c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"maxSize": 1}})["ids"].([]any); len(got) != 0 {
		t.Errorf("maxSize: %v", got)
	}
	for _, p := range []string{"receivedAt", "sentAt", "size", "from", "to", "subject", "hasKeyword"} {
		cmp := map[string]any{"property": p, "isAscending": true}
		if strings.Contains(p, "eyword") {
			cmp["keyword"] = "$seen"
		}
		res := c.call("Email/query", map[string]any{"accountId": acct, "sort": []any{cmp, map[string]any{"property": "receivedAt"}}})
		if len(ids(res["ids"])) != 2 {
			t.Errorf("%s: %v", p, res)
		}
	}
	for _, bad := range []map[string]any{
		{"filter": map[string]any{"before": "yesterday"}},
		{"filter": map[string]any{"header": []string{}}},
		{"filter": map[string]any{"header": []string{"X-Tag"}}},
		{"sort": []any{map[string]any{"property": "hasKeyword"}}},
		{"sort": []any{map[string]any{"property": "allInThreadHaveKeyword", "keyword": "$seen"}}},
		{"limit": -5},
	} {
		bad["accountId"] = acct
		c.callErr("Email/query", bad)
	}
	// Collapsed thread queries can be caught up too.
	qs := c.call("Email/query", map[string]any{"accountId": acct, "collapseThreads": true})["queryState"]
	c.call("Email/set", map[string]any{"accountId": acct, "destroy": []string{all[0]}})
	qc := c.call("Email/queryChanges", map[string]any{"accountId": acct, "collapseThreads": true, "sinceQueryState": qs, "upToId": all[1]})
	if !slices.Contains(ids(qc["removed"]), all[0]) {
		t.Errorf("%v", qc)
	}
	c.callErr("Email/queryChanges", map[string]any{"accountId": acct, "sinceQueryState": "x"})
	c.callErr("Email/queryChanges", map[string]any{"accountId": acct, "sinceQueryState": qs, "maxChanges": 0, "filter": map[string]any{"nope": 1}})

	// Vacation responses validate their fields.
	c.callErr("VacationResponse/get", map[string]any{"accountId": acct, "ids": []string{"other"}, "properties": []string{"color"}})
	v := c.call("VacationResponse/get", map[string]any{"accountId": acct, "ids": []string{"singleton", "other"}})
	if len(ids(v["notFound"])) != 1 {
		t.Errorf("%v", v)
	}
	vs := c.call("VacationResponse/set", map[string]any{"accountId": acct,
		"create":  map[string]any{"x": map[string]any{}},
		"destroy": []string{"singleton"},
		"update":  map[string]any{"singleton": map[string]any{"fromDate": "soon", "htmlBody": "<p>Away</p>"}, "other": map[string]any{}}})
	if len(vs["notCreated"].(map[string]any)) != 1 || len(vs["notDestroyed"].(map[string]any)) != 1 || len(vs["notUpdated"].(map[string]any)) != 2 {
		t.Errorf("%v", vs)
	}

	// Uploads.
	shared := struct{ ID string }{}
	w.owner.post("/admin/mailboxes", map[string]any{"address": "ro@northquay.co", "type": "shared"}).want(200).decode(&shared)
	w.owner.do("PUT", "/admin/mailboxes/"+shared.ID+"/members/"+w.ownerID.String(), map[string]string{"permission": "read"}).want(204)
	up := func(acct string, body string) int {
		req, _ := http.NewRequest("POST", w.e.srv.URL+"/jmap/upload/"+acct+"/", strings.NewReader(body))
		req.Header.Set("Content-Type", "not a type;;")
		req.Header.Set("Origin", testOrigin)
		for k, v := range c.cookies {
			req.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if s := up(acct, "data"); s != 201 {
		t.Errorf("upload %d", s)
	}
	if s := up(shared.ID, "data"); s != 403 {
		t.Errorf("read-only upload %d", s)
	}
	if s := up("nope", "data"); s != 404 {
		t.Errorf("unknown account upload %d", s)
	}
	// Session and API requests that are not JMAP.
	c.post("!/jmap/api", "not an object").want(400)
	req, _ := http.NewRequest("POST", w.e.srv.URL+"/jmap/api", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", testOrigin)
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 400 {
		t.Errorf("text/plain api: %v %v", res.StatusCode, err)
	}
	c.post("!/jmap/api", map[string]any{"using": allCaps, "methodCalls": make([]any, 40)}).want(400)
}
