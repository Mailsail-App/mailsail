//go:build integration

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
)

const welcome = "From: Alice Smith <alice@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Welcome aboard\r\n" +
	"Message-ID: <welcome@example.org>\r\nDate: Tue, 1 Dec 2026 09:00:00 +0800\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=OUT\r\n\r\n" +
	"--OUT\r\nContent-Type: multipart/alternative; boundary=ALT\r\n\r\n" +
	"--ALT\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello Harriet, the budget is attached.\r\n" +
	"--ALT\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hello <b>Harriet</b>, the budget is attached.</p>\r\n" +
	"--ALT--\r\n" +
	"--OUT\r\nContent-Type: application/pdf; name=budget.pdf\r\nContent-Disposition: attachment; filename=budget.pdf\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQgYnVkZ2V0\r\n--OUT--\r\n"

// M4 acceptance 1: the session resource.
func TestJMAPSession(t *testing.T) {
	w := newJMAPWorld(t)
	var shared struct{ ID uuid.UUID }
	w.owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&shared)
	w.owner.do("PUT", "/admin/mailboxes/"+shared.ID.String()+"/members/"+w.ownerID.String(), map[string]string{"permission": "read"}).want(204)

	var s map[string]any
	w.owner.get("!/.well-known/jmap").want(200).decode(&s)
	caps := s["capabilities"].(map[string]any)
	for _, c := range allCaps {
		if _, ok := caps[c]; !ok {
			t.Errorf("capability %s missing", c)
		}
	}
	if s["apiUrl"] != testOrigin+"/jmap/api" || s["username"] != "owner@northquay.co" {
		t.Errorf("%v %v", s["apiUrl"], s["username"])
	}
	accounts := s["accounts"].(map[string]any)
	if len(accounts) != 2 {
		t.Fatalf("accounts: %v", accounts)
	}
	mine := accounts[w.account].(map[string]any)
	team := accounts[shared.ID.String()].(map[string]any)
	if mine["isPersonal"] != true || mine["isReadOnly"] != false || team["isPersonal"] != false || team["isReadOnly"] != true {
		t.Errorf("mine %v, team %v", mine, team)
	}
	if s["primaryAccounts"].(map[string]any)["urn:ietf:params:jmap:mail"] != w.account {
		t.Errorf("primary: %v", s["primaryAccounts"])
	}
	// A read-only shared mailbox refuses changes.
	if typ := w.owner.callErr("Mailbox/set", map[string]any{"accountId": shared.ID.String(), "create": map[string]any{"a": map[string]any{"name": "x"}}}); typ != "accountReadOnly" {
		t.Errorf("got %s", typ)
	}

	anon := w.e.client()
	res := anon.get("!/.well-known/jmap").want(401)
	if !strings.Contains(res.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("WWW-Authenticate: %q", res.Header.Get("WWW-Authenticate"))
	}
	// Request-level errors.
	w.owner.post("!/jmap/api", map[string]any{"using": []string{"urn:x"}, "methodCalls": []any{}}).want(400)
	w.owner.post("!/jmap/api", map[string]any{"nope": 1}).want(400)
	out := w.owner.jmapDo([]any{"Nope/get", map[string]any{}, "a"}, []any{"Core/echo", map[string]any{"x": 1}, "b"})
	if out[0].Args["type"] != "unknownMethod" || out[1].Args["x"] != float64(1) {
		t.Errorf("%v", out)
	}
}

// M4 acceptance 1: reading, changing and querying mail.
func TestJMAPMail(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	if len(roles) != 6 {
		t.Fatalf("roles: %v", roles)
	}
	mailboxState := c.state(acct, "Mailbox/get")
	emailState := c.state(acct, "Email/get")
	w.e.deliver(welcome, w.address)

	// Query and get in one request, with a result reference.
	out := c.jmapDo(
		[]any{"Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["inbox"]}, "calculateTotal": true}, "q"},
		[]any{"Email/get", map[string]any{"accountId": acct, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties":         []string{"subject", "from", "threadId", "mailboxIds", "keywords", "textBody", "htmlBody", "attachments", "bodyValues", "sentAt", "messageId", "preview", "hasAttachment"},
			"fetchAllBodyValues": true}, "g"},
	)
	if out[0].Args["total"] != float64(1) {
		t.Fatalf("query: %v", out[0].Args)
	}
	list := out[1].Args["list"].([]any)
	if len(list) != 1 {
		t.Fatalf("get: %v", out[1].Args)
	}
	email := list[0].(map[string]any)
	id := email["id"].(string)
	if email["subject"] != "Welcome aboard" || email["hasAttachment"] != true || email["sentAt"] != "2026-12-01T09:00:00+08:00" {
		t.Errorf("%v", email)
	}
	if from := email["from"].([]any)[0].(map[string]any); from["email"] != "alice@example.org" || from["name"] != "Alice Smith" {
		t.Errorf("from %v", from)
	}
	text := email["textBody"].([]any)
	html := email["htmlBody"].([]any)
	atts := email["attachments"].([]any)
	if len(text) != 1 || len(html) != 1 || len(atts) != 1 {
		t.Fatalf("parts: %v %v %v", text, html, atts)
	}
	values := email["bodyValues"].(map[string]any)
	tv := values[text[0].(map[string]any)["partId"].(string)].(map[string]any)
	if !strings.Contains(tv["value"].(string), "the budget is attached") {
		t.Errorf("text %v", tv)
	}
	att := atts[0].(map[string]any)
	if att["name"] != "budget.pdf" || att["type"] != "application/pdf" {
		t.Errorf("attachment %v", att)
	}
	dl := c.get(fmt.Sprintf("!/jmap/download/%s/%s/budget.pdf?accept=application/pdf", acct, att["blobId"])).want(200)
	if string(dl.Body) != "%PDF-1.4 budget" || dl.Header.Get("Content-Type") != "application/pdf" || !strings.Contains(dl.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("download %q %v", dl.Body, dl.Header)
	}
	// Text parts are blobs too.
	c.get(fmt.Sprintf("!/jmap/download/%s/%s/a.txt", acct, text[0].(map[string]any)["blobId"])).want(200)
	c.get(fmt.Sprintf("!/jmap/download/%s/%s/a.txt", acct, uuid.New())).want(404)

	thread := c.call("Thread/get", map[string]any{"accountId": acct, "ids": []string{email["threadId"].(string)}})
	if got := ids(thread["list"].([]any)[0].(map[string]any)["emailIds"]); !slices.Equal(got, []string{id}) {
		t.Errorf("thread %v", got)
	}
	// The message's arrival changed the inbox counts.
	mc := c.call("Mailbox/changes", map[string]any{"accountId": acct, "sinceState": mailboxState})
	if !slices.Contains(ids(mc["updated"]), roles["inbox"]) || mc["updatedProperties"] == nil {
		t.Errorf("mailbox changes %v", mc)
	}
	ec := c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": emailState})
	if !slices.Equal(ids(ec["created"]), []string{id}) {
		t.Errorf("email changes %v", ec)
	}

	// Read, flag and archive it.
	emailState = ec["newState"].(string)
	set := c.call("Email/set", map[string]any{"accountId": acct, "ifInState": emailState, "update": map[string]any{
		id: map[string]any{"keywords/$seen": true, "keywords/$flagged": true, "mailboxIds/" + roles["inbox"]: nil, "mailboxIds/" + roles["archive"]: true},
	}})
	if _, ok := set["updated"].(map[string]any)[id]; !ok {
		t.Fatalf("%v", set)
	}
	if typ := c.callErr("Email/set", map[string]any{"accountId": acct, "ifInState": emailState, "update": map[string]any{}}); typ != "stateMismatch" {
		t.Errorf("got %s", typ)
	}
	bad := c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{
		id:            map[string]any{"mailboxIds/" + roles["inbox"]: true},
		"nonexistent": map[string]any{"keywords/$seen": true},
	}})
	if nu := bad["notUpdated"].(map[string]any); nu[id].(map[string]any)["type"] != "tooManyMailboxes" || nu["nonexistent"].(map[string]any)["type"] != "notFound" {
		t.Errorf("%v", bad)
	}
	ec = c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": emailState})
	if !slices.Equal(ids(ec["updated"]), []string{id}) {
		t.Errorf("%v", ec)
	}
	got := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{id}, "properties": []string{"keywords", "mailboxIds"}})
	e := got["list"].([]any)[0].(map[string]any)
	if e["mailboxIds"].(map[string]any)[roles["archive"]] != true || e["keywords"].(map[string]any)["$flagged"] != true {
		t.Errorf("%v", e)
	}
	q := c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["archive"], "hasKeyword": "$flagged"}})
	if !slices.Equal(ids(q["ids"]), []string{id}) {
		t.Errorf("%v", q)
	}
	snips := c.call("SearchSnippet/get", map[string]any{"accountId": acct, "filter": map[string]any{"text": "budget"}, "emailIds": []string{id}})
	snip := snips["list"].([]any)[0].(map[string]any)
	if !strings.Contains(snip["preview"].(string), "<mark>budget</mark>") {
		t.Errorf("%v", snip)
	}

	// Folders.
	mset := c.call("Mailbox/set", map[string]any{"accountId": acct, "create": map[string]any{
		"p": map[string]any{"name": "Projects"},
		"k": map[string]any{"name": "2026", "parentId": "#p"},
	}})
	created := mset["created"].(map[string]any)
	projects := created["p"].(map[string]any)["id"].(string)
	child := created["k"].(map[string]any)["id"].(string)
	dup := c.call("Mailbox/set", map[string]any{"accountId": acct, "create": map[string]any{"d": map[string]any{"name": "projects"}},
		"update": map[string]any{projects: map[string]any{"parentId": child}, roles["inbox"]: map[string]any{"name": "Renamed"}}})
	if dup["notCreated"].(map[string]any)["d"] == nil || dup["notUpdated"].(map[string]any)[projects] == nil || dup["notUpdated"].(map[string]any)[roles["inbox"]] == nil {
		t.Errorf("%v", dup)
	}
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{id: map[string]any{"mailboxIds": map[string]any{child: true}}}})
	del := c.call("Mailbox/set", map[string]any{"accountId": acct, "destroy": []string{projects, child, roles["trash"]}})
	nd := del["notDestroyed"].(map[string]any)
	if nd[projects].(map[string]any)["type"] != "mailboxHasChild" || nd[child].(map[string]any)["type"] != "mailboxHasEmail" || nd[roles["trash"]].(map[string]any)["type"] != "forbidden" {
		t.Errorf("%v", del)
	}
	c.call("Mailbox/set", map[string]any{"accountId": acct, "destroy": []string{child}, "onDestroyRemoveEmails": true})
	c.call("Mailbox/set", map[string]any{"accountId": acct, "destroy": []string{projects}})
	if nf := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{id}})["notFound"]; len(ids(nf)) != 1 {
		t.Errorf("email survived its mailbox: %v", nf)
	}
	mq := c.call("Mailbox/query", map[string]any{"accountId": acct, "filter": map[string]any{"hasAnyRole": true}, "sort": []any{map[string]any{"property": "name"}}})
	if len(ids(mq["ids"])) != 6 {
		t.Errorf("%v", mq)
	}
}

// Undo send and EmailSubmission.
func TestJMAPSubmission(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	idents := c.call("Identity/get", map[string]any{"accountId": acct})["list"].([]any)
	ident := idents[0].(map[string]any)
	if ident["email"] != w.address || ident["name"] != "Harriet Chen" {
		t.Fatalf("%v", ident)
	}
	identityID := ident["id"].(string)
	upd := c.call("Identity/set", map[string]any{"accountId": acct, "update": map[string]any{identityID: map[string]any{"textSignature": "-- \nHarriet"}},
		"create": map[string]any{"x": map[string]any{"email": "someone@else.example"}}})
	if upd["notCreated"].(map[string]any)["x"].(map[string]any)["type"] != "forbiddenFrom" {
		t.Errorf("%v", upd)
	}
	blob := c.upload(acct, "text/csv", []byte("a,b\n1,2\n"))

	draft := func(subject string) map[string]any {
		return map[string]any{
			"mailboxIds": map[string]any{roles["drafts"]: true}, "keywords": map[string]any{"$draft": true, "$seen": true},
			"from": []any{map[string]any{"name": "Harriet Chen", "email": w.address}},
			"to":   []any{map[string]any{"email": "dana@example.org"}}, "bcc": []any{map[string]any{"email": "secret@example.org"}},
			"subject": subject, "textBody": []any{map[string]any{"partId": "t", "type": "text/plain"}},
			"htmlBody":    []any{map[string]any{"partId": "h", "type": "text/html"}},
			"bodyValues":  map[string]any{"t": map[string]any{"value": "Numbers attached."}, "h": map[string]any{"value": "<p>Numbers attached.</p>"}},
			"attachments": []any{map[string]any{"blobId": blob, "type": "text/csv", "name": "numbers.csv"}},
		}
	}
	out := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": draft("Q3 numbers")}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct,
			"create": map[string]any{"s": map[string]any{"identityId": identityID, "emailId": "#d"}},
			"onSuccessUpdateEmail": map[string]any{"#s": map[string]any{
				"mailboxIds/" + roles["drafts"]: nil, "mailboxIds/" + roles["sent"]: true, "keywords/$draft": nil}}}, "1"},
	)
	if len(out) != 3 || out[1].Name != "EmailSubmission/set" || out[2].Name != "Email/set" {
		t.Fatalf("%v", out)
	}
	sub := out[1].Args["created"].(map[string]any)["s"].(map[string]any)
	if sub["undoStatus"] != "final" {
		t.Errorf("%v", sub)
	}
	var job uuid.UUID
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT id FROM outbound_jobs WHERE id = $1`, sub["id"]).Scan(&job)
	w.e.waitSent(job)
	msgs := w.e.relay.messages()
	if len(msgs) != 1 {
		t.Fatalf("relay got %d", len(msgs))
	}
	raw := string(msgs[0].Raw)
	if strings.Contains(raw, "secret@example.org") || !slices.Contains(msgs[0].To, "secret@example.org") || !strings.Contains(raw, "numbers.csv") {
		t.Errorf("Bcc leaked or missing; rcpt %v\n%s", msgs[0].To, raw)
	}
	emailID := out[0].Args["created"].(map[string]any)["d"].(map[string]any)["id"].(string)
	e := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{emailID}, "properties": []string{"mailboxIds", "keywords"}})["list"].([]any)[0].(map[string]any)
	if e["mailboxIds"].(map[string]any)[roles["sent"]] != true || e["keywords"].(map[string]any)["$draft"] != nil {
		t.Errorf("after sending: %v", e)
	}

	// Undo send: held for 30 seconds, then cancelled.
	held := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": draft("Oops")}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{
			"identityId": identityID, "emailId": "#d",
			"envelope": map[string]any{"mailFrom": map[string]any{"email": w.address, "parameters": map[string]any{"HOLDFOR": "30"}},
				"rcptTo": []any{map[string]any{"email": "dana@example.org"}}}}}}, "1"},
	)
	hs := held[1].Args["created"].(map[string]any)["s"].(map[string]any)
	if hs["undoStatus"] != "pending" {
		t.Fatalf("%v", held[1].Args)
	}
	cancel := c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{hs["id"].(string): map[string]any{"undoStatus": "canceled"}}})
	if _, ok := cancel["updated"].(map[string]any)[hs["id"].(string)]; !ok {
		t.Fatalf("%v", cancel)
	}
	got := c.call("EmailSubmission/get", map[string]any{"accountId": acct, "ids": []string{hs["id"].(string)}})["list"].([]any)[0].(map[string]any)
	if got["undoStatus"] != "canceled" {
		t.Errorf("%v", got)
	}
	// Too late to cancel one that went out.
	late := c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{sub["id"].(string): map[string]any{"undoStatus": "canceled"}}})
	if late["notUpdated"].(map[string]any)[sub["id"].(string)].(map[string]any)["type"] != "cannotUnsend" {
		t.Errorf("%v", late)
	}
	q := c.call("EmailSubmission/query", map[string]any{"accountId": acct, "filter": map[string]any{"undoStatus": "canceled"}})
	if !slices.Equal(ids(q["ids"]), []string{hs["id"].(string)}) {
		t.Errorf("%v", q)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(w.e.relay.messages()); n != 1 {
		t.Errorf("a cancelled message was sent (%d)", n)
	}

	// The From address must be the identity's.
	forged := draft("forged")
	forged["from"] = []any{map[string]any{"email": "ceo@northquay.co"}}
	f := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": forged}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{"identityId": identityID, "emailId": "#d"}}}, "1"},
	)
	if f[1].Args["notCreated"].(map[string]any)["s"].(map[string]any)["type"] != "forbiddenFrom" {
		t.Errorf("%v", f[1].Args)
	}
}

// M4 acceptance 3: a correct delta after 1,000 changes, and
// cannotCalculateChanges once the log is gone.
func TestJMAPChangesAfterManyChanges(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	mk := func(n int, prefix string) []string {
		create := map[string]any{}
		for i := 0; i < n; i++ {
			create[fmt.Sprint(prefix, i)] = map[string]any{"mailboxIds": map[string]any{roles["inbox"]: true}, "subject": fmt.Sprint(prefix, i),
				"from": []any{map[string]any{"email": "a@example.org"}}, "textBody": []any{map[string]any{"partId": "1"}},
				"bodyValues": map[string]any{"1": map[string]any{"value": "x"}}}
		}
		res := c.call("Email/set", map[string]any{"accountId": acct, "create": create})
		var out []string
		for _, v := range res["created"].(map[string]any) {
			out = append(out, v.(map[string]any)["id"].(string))
		}
		if len(out) != n {
			t.Fatalf("created %d of %d: %v", len(out), n, res["notCreated"])
		}
		return out
	}
	existing := mk(50, "old")
	since := c.state(acct, "Email/get")

	// While the client is away: 1,000 keyword changes, 5 deletions and 5
	// new emails, one of which is deleted again.
	for round := 0; round < 20; round++ {
		upd := map[string]any{}
		for _, id := range existing {
			upd[id] = map[string]any{"keywords/$flagged": map[bool]any{true: true, false: nil}[round%2 == 0]}
		}
		c.call("Email/set", map[string]any{"accountId": acct, "update": upd})
	}
	c.call("Email/set", map[string]any{"accountId": acct, "destroy": existing[:5]})
	fresh := mk(5, "new")
	c.call("Email/set", map[string]any{"accountId": acct, "destroy": fresh[:1]})

	var created, updated, destroyed []string
	state := since
	for pages := 0; ; pages++ {
		res := c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": state, "maxChanges": 25})
		created = append(created, ids(res["created"])...)
		updated = append(updated, ids(res["updated"])...)
		destroyed = append(destroyed, ids(res["destroyed"])...)
		state = res["newState"].(string)
		if res["hasMoreChanges"] != true {
			break
		}
		if pages > 200 {
			t.Fatal("changes never end")
		}
	}
	// A client applying the pages in order ends up with exactly this.
	final := map[string]string{}
	for _, id := range created {
		final[id] = "created"
	}
	for _, id := range updated {
		if final[id] == "" {
			final[id] = "updated"
		}
	}
	for _, id := range destroyed {
		final[id] = "destroyed"
	}
	want := map[string]string{}
	for _, id := range existing[5:] {
		want[id] = "updated"
	}
	for _, id := range existing[:5] {
		want[id] = "destroyed"
	}
	for _, id := range fresh[1:] {
		want[id] = "created"
	}
	for id, v := range want {
		if final[id] != v {
			t.Errorf("%s: got %q, want %q", id, final[id], v)
		}
	}
	for id, v := range final {
		if want[id] == "" && id != fresh[0] {
			t.Errorf("unexpected %s %s", id, v)
		}
	}
	if state != c.state(acct, "Email/get") {
		t.Errorf("paging ended at %s", state)
	}

	// Once the log is pruned, old states cannot be caught up.
	if _, err := w.e.store.Pool().Exec(context.Background(), `UPDATE jmap_changes SET created_at = now() - interval '31 days'`); err != nil {
		t.Fatal(err)
	}
	if n, err := w.e.jmap.PruneChanges(context.Background()); err != nil || n == 0 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if typ := c.callErr("Email/changes", map[string]any{"accountId": acct, "sinceState": since}); typ != "cannotCalculateChanges" {
		t.Errorf("got %s", typ)
	}
	if typ := c.callErr("Email/changes", map[string]any{"accountId": acct, "sinceState": "garbage"}); typ != "cannotCalculateChanges" {
		t.Errorf("got %s", typ)
	}
	cur := c.state(acct, "Email/get")
	if res := c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": cur}); len(ids(res["created"]))+len(res["updated"].([]any)) != 0 {
		t.Errorf("%v", res)
	}
	// queryChanges reports the new email at its position.
	qs := c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["inbox"]}})["queryState"].(string)
	n := mk(1, "latest")
	qc := c.call("Email/queryChanges", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["inbox"]}, "sinceQueryState": qs})
	added := qc["added"].([]any)
	if len(added) != 1 || added[0].(map[string]any)["id"] != n[0] {
		t.Errorf("%v", qc)
	}
}

// M4 acceptance 5: someone else's accountId is accountNotFound, in the
// same workspace and in another.
func TestJMAPAccountIsolation(t *testing.T) {
	w := newJMAPWorld(t)
	staff, staffMember := w.e.member(w.owner, "staff@northquay.co", "member")
	var staffBox struct{ ID uuid.UUID }
	w.owner.post("/admin/mailboxes", map[string]any{"address": "staff@northquay.co", "type": "personal", "user_id": staffMember.ID}).want(200).decode(&staffBox)
	rival, _ := w.e.otherTenant("Rival Ltd", "owner@rival.example")
	w.e.deliver(welcome, w.address)

	var emailID string
	q := w.owner.call("Email/query", map[string]any{"accountId": w.account})
	emailID = ids(q["ids"])[0]
	methods := map[string]map[string]any{
		"Mailbox/get": {}, "Mailbox/changes": {"sinceState": "0"}, "Mailbox/query": {}, "Mailbox/set": {"create": map[string]any{"x": map[string]any{"name": "x"}}},
		"Email/get": {"ids": []string{emailID}}, "Email/query": {}, "Email/changes": {"sinceState": "0"},
		"Email/set": {"destroy": []string{emailID}}, "Email/queryChanges": {"sinceQueryState": "0"},
		"Thread/get": {"ids": []string{emailID}}, "Thread/changes": {"sinceState": "0"},
		"SearchSnippet/get": {"emailIds": []string{emailID}}, "Identity/get": {}, "Identity/set": {},
		"EmailSubmission/get": {}, "EmailSubmission/set": {}, "EmailSubmission/query": {},
		"VacationResponse/get": {}, "VacationResponse/set": {}, "Email/import": {"emails": map[string]any{}},
		"Email/parse": {"blobIds": []string{}},
	}
	for _, intruder := range []*client{staff, rival} {
		for m, args := range methods {
			a := map[string]any{"accountId": w.account}
			for k, v := range args {
				a[k] = v
			}
			if typ := intruder.callErr(m, a); typ != "accountNotFound" {
				t.Errorf("%s: got %s", m, typ)
			}
		}
		intruder.get(fmt.Sprintf("!/jmap/download/%s/%s/x", w.account, uuid.New())).want(404)
		intruder.get(fmt.Sprintf("!/jmap/render/%s/%s", w.account, emailID)).want(404)
	}
	// The mail itself is still there.
	if len(ids(w.owner.call("Email/query", map[string]any{"accountId": w.account})["ids"])) != 1 {
		t.Error("mail was deleted")
	}
	// The intruder's own blobs cannot be read through another account
	// either.
	blob := staff.upload(staffBox.ID.String(), "text/plain", []byte("staff only"))
	w.owner.get(fmt.Sprintf("!/jmap/download/%s/%s/x", w.account, blob)).want(404)
}

// M4 acceptance 4: an EventSource client hears of new mail within 2 s.
func TestJMAPEventSource(t *testing.T) {
	w := newJMAPWorld(t)
	req, _ := http.NewRequest("GET", w.e.srv.URL+"/jmap/eventsource?types=*&closeafter=no&ping=0", nil)
	for k, v := range w.owner.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%v", res.Header)
	}
	events := make(chan map[string]any, 10)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var m map[string]any
				_ = json.Unmarshal([]byte(data), &m)
				events <- m
			}
		}
	}()
	first := <-events
	if first["@type"] != "StateChange" {
		t.Fatalf("%v", first)
	}
	// deliver returns once the message is filed; the 2 s count from there.
	w.e.deliver(welcome, w.address)
	filed := time.Now()
	for {
		select {
		case ev := <-events:
			changed := ev["changed"].(map[string]any)[w.account]
			if changed == nil {
				continue
			}
			if _, ok := changed.(map[string]any)["Email"]; !ok {
				continue
			}
			t.Logf("state change %v after filing", time.Since(filed))
			return
		case <-time.After(2*time.Second - time.Since(filed)):
			t.Fatal("no state change within 2 s of the message being filed")
		}
	}
}

// The notification itself arrives within 2 s of the message being filed.
func TestJMAPPushLatency(t *testing.T) {
	w := newJMAPWorld(t)
	accts, err := w.e.jmap.Accounts(context.Background(), &auth.Identity{UserID: w.ownerID, TenantID: tenantOf(w)})
	if err != nil {
		t.Fatal(err)
	}
	sub := w.e.jmap.Hub().Subscribe(accts)
	defer sub.Close()
	time.Sleep(200 * time.Millisecond) // the listener is up
	w.e.deliver(welcome, w.address)
	select {
	case <-sub.C:
	case <-time.After(2 * time.Second):
		t.Fatal("no notification within 2 s of the message being filed")
	}
}

func tenantOf(w *jmapWorld) uuid.UUID {
	var id uuid.UUID
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT tenant_id FROM users WHERE id = $1`, w.ownerID).Scan(&id)
	return id
}

// JMAP over WebSocket (RFC 8887), with push.
func TestJMAPWebSocket(t *testing.T) {
	w := newJMAPWorld(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("Origin", testOrigin)
	for k, v := range w.owner.cookies {
		hdr.Add("Cookie", k+"="+v)
	}
	url := strings.Replace(w.e.srv.URL, "http", "ws", 1) + "/jmap/ws"
	// Another site's page cannot open the socket with the cookie.
	bad := hdr.Clone()
	bad.Set("Origin", "https://evil.example")
	if _, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: bad, Subprotocols: []string{"jmap"}}); err == nil {
		t.Error("cross-site socket accepted")
	}
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr, Subprotocols: []string{"jmap"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	send := func(v any) {
		b, _ := json.Marshal(v)
		if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]any {
		_, b, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	send(map[string]any{"@type": "Request", "id": "r1", "using": allCaps, "methodCalls": []any{[]any{"Mailbox/get", map[string]any{"accountId": w.account}, "a"}}})
	resp := read()
	if resp["@type"] != "Response" || resp["requestId"] != "r1" {
		t.Fatalf("%v", resp)
	}
	send(map[string]any{"@type": "WebSocketPushEnable", "dataTypes": []string{"Email"}})
	time.Sleep(200 * time.Millisecond)
	w.e.deliver(welcome, w.address)
	for {
		m := read()
		if m["@type"] == "StateChange" {
			ch := m["changed"].(map[string]any)[w.account].(map[string]any)
			if _, ok := ch["Email"]; !ok || len(ch) != 1 {
				t.Errorf("%v", ch)
			}
			break
		}
	}
	send(map[string]any{"@type": "Nope"})
	if m := read(); m["@type"] != "RequestError" {
		t.Errorf("%v", m)
	}
}

// M4 acceptance 8: search operators, in Chinese and English.
func TestJMAPSearch(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	pdf := c.upload(acct, "application/pdf", []byte("%PDF-1.4"))
	mk := func(subject, from, to, body, received string, attach, seen bool) string {
		e := map[string]any{"mailboxIds": map[string]any{roles["inbox"]: true}, "subject": subject,
			"from": []any{map[string]any{"email": from}}, "to": []any{map[string]any{"email": to}},
			"receivedAt": received, "textBody": []any{map[string]any{"partId": "1"}},
			"bodyValues": map[string]any{"1": map[string]any{"value": body}}}
		if attach {
			e["attachments"] = []any{map[string]any{"blobId": pdf, "type": "application/pdf", "name": "report.pdf"}}
		}
		if seen {
			e["keywords"] = map[string]any{"$seen": true}
		}
		res := c.call("Email/set", map[string]any{"accountId": acct, "create": map[string]any{"x": e}})
		return res["created"].(map[string]any)["x"].(map[string]any)["id"].(string)
	}
	budget := mk("Quarterly budget", "alice@example.org", w.address, "Please review the budget numbers.", "2026-10-05T10:00:00Z", true, true)
	chinese := mk("第三季度预算", "wang@example.cn", w.address, "请查看附件中的预算报告，谢谢。", "2026-11-12T10:00:00Z", false, false)
	lunch := mk("Lunch on Friday?", "bob@example.org", "team@northquay.co", "Shall we try the new place?", "2026-12-01T10:00:00Z", false, false)

	cases := []struct {
		name   string
		filter any
		want   []string
	}{
		{"from:", map[string]any{"from": "alice"}, []string{budget}},
		{"to:", map[string]any{"to": "team@northquay.co"}, []string{lunch}},
		{"subject:", map[string]any{"subject": "季度"}, []string{chinese}},
		{"has:attachment", map[string]any{"hasAttachment": true}, []string{budget}},
		{"is:unread", map[string]any{"notKeyword": "$seen"}, []string{lunch, chinese}},
		{"after/before", map[string]any{"after": "2026-11-01T00:00:00Z", "before": "2026-12-01T00:00:00Z"}, []string{chinese}},
		{"English words", map[string]any{"text": "budget numbers"}, []string{budget}},
		{"English prefix", map[string]any{"text": "quarter"}, []string{budget}},
		{"Chinese words", map[string]any{"text": "预算报告"}, []string{chinese}},
		{"Chinese one character", map[string]any{"text": "谢"}, []string{chinese}},
		{"combined", map[string]any{"operator": "AND", "conditions": []any{map[string]any{"text": "预算"}, map[string]any{"notKeyword": "$seen"}}}, []string{chinese}},
		{"OR", map[string]any{"operator": "OR", "conditions": []any{map[string]any{"from": "bob"}, map[string]any{"from": "wang"}}}, []string{lunch, chinese}},
		{"NOT", map[string]any{"operator": "NOT", "conditions": []any{map[string]any{"from": "bob"}}}, []string{chinese, budget}},
		{"no match", map[string]any{"text": "nonexistentword"}, nil},
	}
	for _, tc := range cases {
		res := c.call("Email/query", map[string]any{"accountId": acct, "filter": tc.filter, "sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}})
		var got []string
		if res["ids"] != nil {
			got = ids(res["ids"])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	// Sorting, paging and anchors.
	res := c.call("Email/query", map[string]any{"accountId": acct, "sort": []any{map[string]any{"property": "subject"}}, "position": 1, "limit": 1, "calculateTotal": true})
	if res["total"] != float64(3) || !slices.Equal(ids(res["ids"]), []string{budget}) {
		t.Errorf("%v", res)
	}
	res = c.call("Email/query", map[string]any{"accountId": acct, "anchor": chinese, "anchorOffset": -1, "limit": 2})
	if !slices.Equal(ids(res["ids"]), []string{lunch, chinese}) {
		t.Errorf("%v", res)
	}
	if typ := c.callErr("Email/query", map[string]any{"accountId": acct, "anchor": uuid.NewString()}); typ != "anchorNotFound" {
		t.Errorf("%s", typ)
	}
	if typ := c.callErr("Email/query", map[string]any{"accountId": acct, "sort": []any{map[string]any{"property": "color"}}}); typ != "unsupportedSort" {
		t.Errorf("%s", typ)
	}
	if typ := c.callErr("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"colour": "red"}}); typ != "unsupportedFilter" {
		t.Errorf("%s", typ)
	}
	// Collapsed threads: a reply in the same thread shows once.
	reply := map[string]any{"mailboxIds": map[string]any{roles["inbox"]: true}, "subject": "Re: Lunch on Friday?",
		"from": []any{map[string]any{"email": w.address}}, "receivedAt": "2026-12-02T10:00:00Z",
		"inReplyTo": nil, "textBody": []any{map[string]any{"partId": "1"}}, "bodyValues": map[string]any{"1": map[string]any{"value": "Yes"}}}
	lunchMsgID := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{lunch}, "properties": []string{"messageId"}})["list"].([]any)[0].(map[string]any)["messageId"].([]any)[0]
	reply["inReplyTo"] = []any{lunchMsgID}
	c.call("Email/set", map[string]any{"accountId": acct, "create": map[string]any{"r": reply}})
	res = c.call("Email/query", map[string]any{"accountId": acct, "collapseThreads": true, "calculateTotal": true})
	if res["total"] != float64(3) || len(ids(res["ids"])) != 3 {
		t.Errorf("collapsed: %v", res)
	}
	res = c.call("Email/query", map[string]any{"accountId": acct, "calculateTotal": true})
	if res["total"] != float64(4) {
		t.Errorf("not collapsed: %v", res)
	}
}

// M4 acceptance 6: HTML mail is cleaned, and remote images load only on
// request, through the proxy.
func TestJMAPRender(t *testing.T) {
	w := newJMAPWorld(t)
	raw := "From: a@example.org\r\nTo: harriet@northquay.co\r\nSubject: Fancy\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=R\r\n\r\n--R\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		`<html><head><style>p{color:red}</style><script>alert(1)</script></head><body>` +
		`<p onclick="steal()">Hi <a href="javascript:alert(2)">bad</a> <a href="https://example.org/ok">ok</a></p>` +
		`<img src="https://tracker.example/pixel.gif" onerror="alert(3)"><img src="cid:logo@x">` +
		`<iframe src="https://evil.example"></iframe><form action="https://evil.example"><input name=p></form></body></html>` +
		"\r\n--R\r\nContent-Type: image/png\r\nContent-ID: <logo@x>\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n--R--\r\n"
	w.e.deliver(raw, w.address)
	id := ids(w.owner.call("Email/query", map[string]any{"accountId": w.account})["ids"])[0]

	res := w.owner.get(fmt.Sprintf("!/jmap/render/%s/%s", w.account, id)).want(200)
	body := string(res.Body)
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "sandbox") || strings.Contains(csp, "script-src") {
		t.Errorf("CSP: %s", csp)
	}
	for _, bad := range []string{"<script", "alert(", "onclick", "onerror", "javascript:", "<iframe", "<form", "tracker.example"} {
		if strings.Contains(body, bad) {
			t.Errorf("rendered page contains %q:\n%s", bad, body)
		}
	}
	for _, good := range []string{`content="1"`, "p{color:red}", `href="https://example.org/ok"`, "/jmap/download/" + w.account} {
		if !strings.Contains(body, good) {
			t.Errorf("rendered page lacks %q:\n%s", good, body)
		}
	}
	// The cid image loads from the message itself.
	start := strings.Index(body, "/jmap/download/")
	cidURL := strings.ReplaceAll(body[start:start+strings.Index(body[start:], `"`)], "&amp;", "&")
	img := w.owner.get("!" + cidURL).want(200)
	if img.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(img.Header.Get("Content-Disposition"), "inline") {
		t.Errorf("%v", img.Header)
	}

	res = w.owner.get(fmt.Sprintf("!/jmap/render/%s/%s?images=1", w.account, id)).want(200)
	body = string(res.Body)
	i := strings.Index(body, "/jmap/image?u=")
	if i < 0 || !strings.Contains(body, `content="0"`) {
		t.Fatalf("no proxied image:\n%s", body)
	}
	proxied := strings.ReplaceAll(body[i:i+strings.Index(body[i:], `"`)], "&amp;", "&")
	if !strings.Contains(proxied, "tracker.example") {
		t.Errorf("%s", proxied)
	}
	// A forged signature, another user's signature and a private address
	// are all refused.
	w.owner.get("!" + strings.Replace(proxied, "&s=", "&s=x", 1)).want(403)
	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get("!" + proxied).want(403)
	// The page requests images itself; it must be same-origin.
	w.owner.get("!/jmap/image?u=x&s=y").want(403)
	w.e.client().get("!" + proxied).want(401)
}

// API keys (Bearer) and app passwords (Basic) for JMAP clients.
func TestJMAPCredentials(t *testing.T) {
	w := newJMAPWorld(t)
	var readKey, fullKey appPasswordCreated
	w.owner.post("/account/api-keys", map[string]string{"name": "reader", "scope": "mail:read"}).want(200).decode(&readKey)
	w.owner.post("/account/api-keys", map[string]string{"name": "sync", "scope": "mail"}).want(200).decode(&fullKey)
	w.owner.post("/account/api-keys", map[string]string{"name": "x", "scope": "admin"}).wantError(400, "invalid_scope")
	var keys []auth.CredentialInfo
	w.owner.get("/account/api-keys").want(200).decode(&keys)
	if len(keys) != 2 || keys[0].Scopes == nil {
		t.Errorf("%+v", keys)
	}
	if !strings.HasPrefix(readKey.Secret, "msak_") {
		t.Errorf("%s", readKey.Secret)
	}

	do := func(authz string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", w.e.srv.URL+"/jmap/api", strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", authz)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return res.StatusCode, out
	}
	create := map[string]any{"using": allCaps, "methodCalls": []any{[]any{"Mailbox/set", map[string]any{"accountId": w.account,
		"create": map[string]any{"a": map[string]any{"name": "From API"}}}, "0"}}}
	status, out := do("Bearer "+readKey.Secret, create)
	if status != 200 || !strings.Contains(fmt.Sprint(out), "accountReadOnly") {
		t.Errorf("read-only key: %d %v", status, out)
	}
	status, out = do("Bearer "+fullKey.Secret, create)
	if status != 200 || !strings.Contains(fmt.Sprint(out), "created") {
		t.Errorf("full key: %d %v", status, out)
	}
	var appPW appPasswordCreated
	w.owner.post("/account/app-passwords", map[string]string{"name": "thunderbird"}).want(200).decode(&appPW)
	req, _ := http.NewRequest("GET", w.e.srv.URL+"/.well-known/jmap", nil)
	req.SetBasicAuth("owner@northquay.co", appPW.Secret)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Errorf("basic auth: %v %v", res.StatusCode, err)
	}
	res.Body.Close()
	if status, _ := do("Bearer msak_wrong", create); status != 401 {
		t.Errorf("wrong key: %d", status)
	}
	if status, _ := do("Basic Zm9vOmJhcg==", create); status != 401 {
		t.Errorf("wrong password: %d", status)
	}
	w.owner.do("DELETE", "/account/api-keys/"+fullKey.ID.String(), nil).want(204)
	if status, _ := do("Bearer "+fullKey.Secret, create); status != 401 {
		t.Errorf("revoked key: %d", status)
	}
	// The session cookie only works from the app's own pages.
	evil := w.e.client()
	evil.cookies = w.owner.cookies
	evil.origin = "https://evil.example"
	evil.post("!/jmap/api", create).want(403)
}

// Rules and the auto-reply (VacationResponse), on incoming mail.
func TestRulesAndAutoReply(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	var rule map[string]any
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "Newsletters", "enabled": true, "match_all": true,
		"conditions": []any{map[string]any{"field": "from", "op": "contains", "value": "newsletter@"}},
		"actions": []any{map[string]any{"type": "move", "folder_id": roles["archive"]}, map[string]any{"type": "mark_read"},
			map[string]any{"type": "keyword", "keyword": "News"}}}).want(200).decode(&rule)
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "bad", "conditions": []any{}, "actions": []any{}}).wantError(400, "invalid_rule_conditions")
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "bad", "conditions": []any{map[string]any{"field": "from", "op": "contains", "value": "x"}},
		"actions": []any{map[string]any{"type": "move", "folder_id": uuid.New()}}}).wantError(400, "invalid_rule_actions")
	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get("/mail/mailboxes/"+acct+"/rules").wantError(404, "not_found")

	w.e.deliver("From: Weekly <newsletter@shop.example>\r\nTo: harriet@northquay.co\r\nSubject: Deals\r\n\r\nBuy now\r\n", w.address)
	q := c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["archive"]}})
	if len(ids(q["ids"])) != 1 {
		t.Fatalf("rule did not file the message: %v", q)
	}
	e := c.call("Email/get", map[string]any{"accountId": acct, "ids": q["ids"], "properties": []string{"keywords"}})["list"].([]any)[0].(map[string]any)
	if kw := e["keywords"].(map[string]any); kw["$seen"] != true || kw["news"] != true {
		t.Errorf("keywords %v", kw)
	}
	// Disabled rules do nothing.
	c.do("PUT", "/mail/mailboxes/"+acct+"/rules/"+rule["id"].(string), map[string]any{"name": rule["name"], "enabled": false,
		"match_all": true, "conditions": rule["conditions"], "actions": rule["actions"]}).want(200)
	w.e.deliver("From: newsletter@shop.example\r\nTo: harriet@northquay.co\r\nSubject: More deals\r\n\r\nx\r\n", w.address)
	if q := c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["inbox"]}}); len(ids(q["ids"])) != 1 {
		t.Errorf("disabled rule applied: %v", q)
	}

	// Auto-reply.
	c.call("VacationResponse/set", map[string]any{"accountId": acct, "update": map[string]any{"singleton": map[string]any{
		"isEnabled": true, "subject": "Away until Monday", "textBody": "I am away and will reply on Monday."}}})
	v := c.call("VacationResponse/get", map[string]any{"accountId": acct})["list"].([]any)[0].(map[string]any)
	if v["isEnabled"] != true || v["subject"] != "Away until Monday" {
		t.Errorf("%v", v)
	}
	before := len(w.e.relay.messages())
	msg := "From: Bob <bob@example.org>\r\nTo: harriet@northquay.co\r\nSubject: Question\r\nMessage-ID: <q1@example.org>\r\n\r\nAre you there?\r\n"
	w.e.deliverFrom(msg, "bob@example.org", w.address)
	waitFor(t, func() bool { return len(w.e.relay.messages()) > before })
	reply := w.e.relay.messages()[before]
	if !slices.Equal(reply.To, []string{"bob@example.org"}) || !strings.Contains(string(reply.Raw), "Auto-Submitted: auto-replied") ||
		!strings.Contains(string(reply.Raw), "Away until Monday") || !strings.Contains(string(reply.Raw), "q1@example.org") {
		t.Errorf("reply:\n%s", reply.Raw)
	}
	// Once per sender; never to lists or automatic mail.
	w.e.deliverFrom(strings.Replace(msg, "q1@", "q2@", 1), "bob@example.org", w.address)
	w.e.deliverFrom("From: list@lists.example\r\nTo: harriet@northquay.co\r\nList-Id: <dev.lists.example>\r\nSubject: digest\r\n\r\nx\r\n", "list@lists.example", w.address)
	w.e.deliverFrom("From: robot@example.org\r\nTo: harriet@northquay.co\r\nAuto-Submitted: auto-generated\r\nSubject: alert\r\n\r\nx\r\n", "robot@example.org", w.address)
	w.e.deliverFrom("From: carol@example.org\r\nTo: harriet@northquay.co\r\nSubject: hi\r\n\r\nx\r\n", "", w.address)
	time.Sleep(500 * time.Millisecond)
	if n := len(w.e.relay.messages()) - before; n != 1 {
		t.Errorf("%d auto-replies, want 1", n)
	}
	bad := c.call("VacationResponse/set", map[string]any{"accountId": acct, "update": map[string]any{"singleton": map[string]any{
		"fromDate": "2026-12-10T00:00:00Z", "toDate": "2026-12-01T00:00:00Z"}}})
	if bad["notUpdated"] == nil || len(bad["notUpdated"].(map[string]any)) != 1 {
		t.Errorf("%v", bad)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Personal settings.
func TestPreferences(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	var p auth.Preferences
	owner.get("/account/preferences").want(200).decode(&p)
	if p.Theme != "system" || p.UndoSendSeconds != 10 || !p.ConversationView {
		t.Errorf("%+v", p)
	}
	p.Theme, p.TimeZone, p.UndoSendSeconds = "dark", "Asia/Shanghai", 20
	owner.do("PUT", "/account/preferences", p).want(200)
	var got auth.Preferences
	owner.get("/account/preferences").want(200).decode(&got)
	if got != p {
		t.Errorf("%+v", got)
	}
	p.TimeZone = "Mars/Olympus"
	owner.do("PUT", "/account/preferences", p).wantError(400, "invalid_time_zone")
	p.TimeZone, p.UndoSendSeconds = "", 7
	owner.do("PUT", "/account/preferences", p).wantError(400, "invalid_undo_send")
	p.UndoSendSeconds, p.Theme = 5, "neon"
	owner.do("PUT", "/account/preferences", p).wantError(400, "invalid_theme")
}
