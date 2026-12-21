//go:build integration

package api

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
)

// Labels name keywords: a conversation keeps its labels as replies come
// in, and renaming or deleting a label changes the mailbox's messages and
// rules with it.
func TestMailLabels(t *testing.T) {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	var team directory.MailboxView
	owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&team)
	acct := team.ID.String()
	var ownerID uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE role = 'owner'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	owner.do("PUT", "/admin/mailboxes/"+acct+"/members/"+ownerID.String(), map[string]string{"permission": "write"}).want(204)
	base := "/mail/mailboxes/" + acct + "/labels"

	var receipts, clients labels.Label
	owner.post(base, map[string]any{"name": "  Receipts ", "color": "green"}).want(200).decode(&receipts)
	owner.post(base, map[string]any{"name": "客户 A&B"}).want(200).decode(&clients)
	if receipts.Name != "Receipts" || receipts.Keyword != "receipts" || receipts.Color != "green" {
		t.Fatalf("receipts = %+v", receipts)
	}
	if clients.Color != "gray" || clients.Keyword != labels.Keyword("客户 A&B") || labels.Name(clients.Keyword) != "客户 a&b" {
		t.Fatalf("clients = %+v", clients)
	}
	owner.post(base, map[string]any{"name": "RECEIPTS"}).wantError(409, "label_exists")
	owner.post(base, map[string]any{"name": "x", "color": "chartreuse"}).wantError(400, "invalid_color")
	owner.post(base, map[string]any{"name": "$seen"}).wantError(400, "invalid_name")
	owner.post(base, map[string]any{"name": " "}).wantError(400, "invalid_name")

	list := func() map[string]labels.Label {
		t.Helper()
		var l []labels.Label
		owner.get(base).want(200).decode(&l)
		out := map[string]labels.Label{}
		for _, x := range l {
			out[x.Name] = x
		}
		return out
	}
	keywordsOf := func() map[string][]string {
		t.Helper()
		q := owner.call("Email/query", map[string]any{"accountId": acct})
		got := owner.call("Email/get", map[string]any{"accountId": acct, "ids": q["ids"], "properties": []string{"subject", "keywords"}})
		out := map[string][]string{}
		for _, x := range got["list"].([]any) {
			m := x.(map[string]any)
			var kws []string
			for k := range m["keywords"].(map[string]any) {
				kws = append(kws, k)
			}
			slices.Sort(kws)
			out[m["subject"].(string)] = kws
		}
		return out
	}

	// A label on the first message of a conversation; the reply takes it on.
	e.deliver("From: shop@example.org\r\nMessage-ID: <order-1@example.org>\r\nSubject: Order\r\n\r\nThanks\r\n", "team@northquay.co")
	q := owner.call("Email/query", map[string]any{"accountId": acct})
	first := q["ids"].([]any)[0].(string)
	owner.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{first: map[string]any{"keywords/receipts": true}}})
	if got := list()["Receipts"].Unread; got != 1 {
		t.Fatalf("unread = %d, want 1", got)
	}
	e.deliver("From: shop@example.org\r\nMessage-ID: <order-2@example.org>\r\nIn-Reply-To: <order-1@example.org>\r\nSubject: Re: Order\r\n\r\nShipped\r\n", "team@northquay.co")
	e.deliver("From: other@example.org\r\nSubject: Other\r\n\r\nHello\r\n", "team@northquay.co")
	kws := keywordsOf()
	if !slices.Contains(kws["Re: Order"], "receipts") || slices.Contains(kws["Other"], "receipts") {
		t.Fatalf("keywords = %v", kws)
	}
	if got := list()["Receipts"].Unread; got != 1 {
		t.Fatalf("unread conversations = %d, want 1", got)
	}
	found := owner.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"hasKeyword": "receipts"}})
	if n := len(found["ids"].([]any)); n != 2 {
		t.Fatalf("hasKeyword found %d, want 2", n)
	}

	// A rule that labels mail follows the label's renames.
	var rule rules.Rule
	owner.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "Shop", "enabled": true,
		"conditions": []any{map[string]any{"field": "from", "op": "contains", "value": "shop@"}},
		"actions":    []any{map[string]any{"type": "keyword", "keyword": "receipts"}, map[string]any{"type": "mark_read"}}}).want(200).decode(&rule)
	var bills labels.Label
	owner.do("PUT", base+"/"+receipts.ID.String(), map[string]any{"name": "Bills", "color": "red"}).want(200).decode(&bills)
	if bills.Keyword != "bills" || bills.Color != "red" || bills.Unread != 1 {
		t.Fatalf("renamed = %+v", bills)
	}
	kws = keywordsOf()
	if !slices.Contains(kws["Order"], "bills") || slices.Contains(kws["Order"], "receipts") || !slices.Contains(kws["Re: Order"], "bills") {
		t.Fatalf("after rename keywords = %v", kws)
	}
	var rs []rules.Rule
	owner.get("/mail/mailboxes/" + acct + "/rules").want(200).decode(&rs)
	if rs[0].Actions[0].Keyword != "bills" {
		t.Fatalf("rule actions = %+v", rs[0].Actions)
	}
	owner.do("PUT", base+"/"+clients.ID.String(), map[string]any{"name": "bills"}).wantError(409, "label_exists")

	// Deleting a label takes it off the messages and the rules.
	owner.do("DELETE", base+"/"+receipts.ID.String(), nil).want(204)
	if _, ok := list()["Bills"]; ok {
		t.Fatal("the label is still listed")
	}
	kws = keywordsOf()
	if slices.Contains(kws["Order"], "bills") || slices.Contains(kws["Re: Order"], "bills") {
		t.Fatalf("after delete keywords = %v", kws)
	}
	owner.get("/mail/mailboxes/" + acct + "/rules").want(200).decode(&rs)
	if len(rs[0].Actions) != 1 || rs[0].Actions[0].Type != "mark_read" {
		t.Fatalf("rule actions after delete = %+v", rs[0].Actions)
	}
	owner.do("DELETE", base+"/"+receipts.ID.String(), nil).wantError(404, "not_found")

	// Someone who may only read the mailbox sees its labels but cannot change them.
	reader, m := e.member(owner, "reader@northquay.co", "member")
	owner.do("PUT", "/admin/mailboxes/"+acct+"/members/"+m.ID.String(), map[string]string{"permission": "read"}).want(204)
	reader.get(base).want(200)
	reader.post(base, map[string]any{"name": "Mine"}).wantError(403, "forbidden")
	reader.do("DELETE", base+"/"+clients.ID.String(), nil).wantError(403, "forbidden")
	outsider, _ := e.member(owner, "outsider@northquay.co", "member")
	outsider.get(base).wantError(404, "not_found")
}

// The apps read and make labels with their device key, under the mobile
// API; the web API refuses that key.
func TestMobileLabels(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	_, ana := e.member(w.owner, "ana@northquay.co", "member")
	var box directory.MailboxView
	w.owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": ana.ID}).want(200).decode(&box)
	d := e.signInDevice("ana@northquay.co", "Ana's phone")
	base := MobilePrefix + "/mailboxes/" + box.ID.String() + "/labels"

	var made labels.Label
	d.post(base, map[string]any{"name": "Travel", "color": "blue"}).want(200).decode(&made)
	if made.Keyword != "travel" || made.Color != "blue" {
		t.Fatalf("made = %+v", made)
	}
	var list []labels.Label
	d.get(base).want(200).decode(&list)
	if len(list) != 1 || list[0].ID != made.ID {
		t.Fatalf("list = %+v", list)
	}
	d.do("PUT", base+"/"+made.ID.String(), map[string]any{"name": "Trips", "color": "teal"}).want(200)
	d.do("DELETE", base+"/"+made.ID.String(), nil).want(204)

	// Someone else's mailbox stays out of reach, and the web API does not
	// take a device key.
	o := e.signInDevice("owner@northquay.co", "phone")
	o.get(base).wantError(404, "not_found")
	d.get("/mail/mailboxes/" + box.ID.String() + "/labels").want(401)
}

// Completing recipients, unsubscribing and answering invitations work with
// a device key too, and only for what its user may see.
func TestMobileWebRoutes(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	anaWeb, ana := e.member(w.owner, "ana@northquay.co", "member")
	var box directory.MailboxView
	w.owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": ana.ID}).want(200).decode(&box)
	var books []struct {
		ID string `json:"id"`
	}
	anaWeb.get("/addressbooks").want(200).decode(&books)
	if len(books) == 0 {
		t.Fatal("no address book")
	}
	anaWeb.post("/addressbooks/"+books[0].ID+"/contacts", map[string]any{"full_name": "Pat Lee", "emails": []map[string]any{{"value": "pat@example.org", "type": "work"}}}).want(200)

	d := e.signInDevice("ana@northquay.co", "Ana's phone")
	var found []struct{ Name, Email string }
	d.get(MobilePrefix + "/contacts/suggest?q=pat").want(200).decode(&found)
	if len(found) != 1 || found[0].Email != "pat@example.org" {
		t.Fatalf("found = %+v", found)
	}
	d.get(MobilePrefix + "/mailboxes/" + box.ID.String() + "/subscriptions").want(200)
	d.get(MobilePrefix + "/messages/00000000-0000-7000-8000-000000000001/invitation").want(404)

	o := e.signInDevice("owner@northquay.co", "phone")
	o.get(MobilePrefix + "/contacts/suggest?q=pat").want(200).decode(&found)
	if len(found) != 0 {
		t.Errorf("another user's contacts: %+v", found)
	}
	o.get(MobilePrefix + "/mailboxes/" + box.ID.String() + "/subscriptions").want(404)
	d.get("/contacts/suggest?q=pat").want(401)
}
