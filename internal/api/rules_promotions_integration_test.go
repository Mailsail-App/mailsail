//go:build integration

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	"github.com/mailsail-app/mailsail/internal/mail/msgauth"
	"github.com/mailsail-app/mailsail/internal/mail/rules"
	"github.com/mailsail-app/mailsail/internal/mail/subscriptions"
)

// deliverAuthed delivers a message whose SPF, DKIM and DMARC passed (as a
// relay reports them) and waits until it is processed.
func (e *env) deliverAuthed(raw, mailFrom string, to ...string) {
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
	var before int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&before)
	verdicts := &inbound.RelayVerdicts{Auth: msgauth.Result{SPF: msgauth.Pass, DKIM: msgauth.Pass, DMARC: msgauth.Pass, Source: "test"}}
	if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: mailFrom, Recipients: rcpts, Relay: verdicts}, []byte(raw)); err != nil {
		e.t.Fatal(err)
	}
	waitFor(e.t, func() bool {
		var n int
		_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&n)
		return n > before
	})
}

func (w *jmapWorld) ruleEvents() []rules.Event {
	var ev []rules.Event
	w.owner.get("/mail/mailboxes/" + w.account + "/rule-events").want(200).decode(&ev)
	return ev
}

func (w *jmapWorld) inFolder(folder string) []string {
	return ids(w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": folder}})["ids"])
}

func (w *jmapWorld) keywordsOf(id string) map[string]any {
	e := w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": []string{id}, "properties": []string{"keywords"}})["list"].([]any)[0].(map[string]any)
	return e["keywords"].(map[string]any)
}

func TestRuleForward(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	base := "/mail/mailboxes/" + acct + "/rules"
	cond := []any{map[string]any{"field": "from", "op": "contains", "value": "boss@partner.example"}}

	// Only one plain outside address.
	for _, to := range []string{"", "not an address", "a@b.example, c@d.example", "Name <a@b.example>", "harriet@northquay.co"} {
		c.post(base, map[string]any{"name": "fwd", "enabled": true, "match_all": true, "conditions": cond,
			"actions": []any{map[string]any{"type": "forward", "to": to}}}).wantError(400, "invalid_forward_address")
	}
	var rule rules.Rule
	c.post(base, map[string]any{"name": "To my phone", "enabled": true, "match_all": true, "conditions": cond,
		"actions": []any{map[string]any{"type": "forward", "to": " Me@Personal.example "}, map[string]any{"type": "keyword", "keyword": "fwd"}}}).want(200).decode(&rule)
	if rule.Actions[0].To != "me@personal.example" {
		t.Errorf("%+v", rule.Actions)
	}
	var audited int
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'mail.rule_forward' AND detail->'to' ? 'me@personal.example'`).Scan(&audited)
	if audited != 1 {
		t.Errorf("rule with a forward audited %d times", audited)
	}

	msg := "From: Boss <boss@partner.example>\r\nTo: harriet@northquay.co\r\nSubject: Quarterly plan\r\nMessage-ID: <plan1@partner.example>\r\n" +
		"Date: Mon, 07 Dec 2026 09:00:00 +0000\r\n\r\nPlease read the plan.\r\n"
	before := len(w.e.relay.messages())
	w.e.deliverAuthed(msg, "boss@partner.example", w.address)
	waitFor(t, func() bool { return len(w.e.relay.messages()) > before })
	got := w.e.relay.messages()[before]
	raw := string(got.Raw)
	if !slices.Equal(got.To, []string{"me@personal.example"}) || got.From != "harriet@northquay.co" ||
		!strings.Contains(raw, "Subject: Fwd: Quarterly plan") || !strings.Contains(raw, "Reply-To: boss@partner.example") ||
		!strings.Contains(raw, "X-Mailsail-Forwarded-For: harriet@northquay.co") || !strings.Contains(raw, "Please read the plan.") ||
		!strings.Contains(raw, "plan1@partner.example") {
		t.Errorf("forward from %s to %v:\n%s", got.From, got.To, raw)
	}
	// The mailbox keeps its own copy.
	inbox := w.inFolder(roles["inbox"])
	if len(inbox) != 1 || w.keywordsOf(inbox[0])["fwd"] != true {
		t.Errorf("inbox %v", inbox)
	}
	ev := w.ruleEvents()
	if len(ev) != 1 || ev[0].Kind != "forward" || ev[0].Status != "forwarded" || ev[0].Target != "me@personal.example" || ev[0].Rule != "To my phone" {
		t.Errorf("%+v", ev)
	}
	waitFor(t, func() bool {
		var n int
		_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'mail.forwarded'`).Scan(&n)
		return n == 1
	})

	// Not forwarded: unauthenticated mail, a loop, and past the daily cap.
	skipped := func(reason string) {
		t.Helper()
		ev := w.ruleEvents()
		if ev[0].Status != "skipped" || !strings.Contains(ev[0].Reason, reason) {
			t.Errorf("want skipped for %q, got %+v", reason, ev[0])
		}
	}
	w.e.deliverFrom(strings.Replace(msg, "plan1@", "plan2@", 1), "boss@partner.example", w.address)
	skipped("not authenticated")
	w.e.deliverAuthed("X-Mailsail-Forwarded-For: me@personal.example\r\n"+strings.Replace(msg, "plan1@", "plan3@", 1), "boss@partner.example", w.address)
	skipped("loop")
	w.e.deliverAuthed("X-Mailsail-Forwarded-For: a@x.example, b@y.example, c@z.example\r\n"+strings.Replace(msg, "plan1@", "plan4@", 1), "boss@partner.example", w.address)
	skipped("too many times")
	w.e.inbound.SetForwardLimit(2)
	t.Cleanup(func() { w.e.inbound.SetForwardLimit(inbound.DefaultForwardLimit) })
	w.e.deliverAuthed(strings.Replace(msg, "plan1@", "plan5@", 1), "boss@partner.example", w.address)
	if ev := w.ruleEvents(); ev[0].Status != "forwarded" {
		t.Errorf("%+v", ev[0])
	}
	w.e.deliverAuthed(strings.Replace(msg, "plan1@", "plan6@", 1), "boss@partner.example", w.address)
	skipped("daily forwarding limit")
	time.Sleep(300 * time.Millisecond)
	if n := len(w.e.relay.messages()) - before; n != 2 {
		t.Errorf("%d forwards sent, want 2", n)
	}
	// Every message still reached the inbox.
	if n := len(w.inFolder(roles["inbox"])); n != 6 {
		t.Errorf("%d in inbox, want 6", n)
	}
}

func TestRuleReject(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "No lottery", "enabled": true, "match_all": true,
		"conditions": []any{map[string]any{"field": "subject", "op": "contains", "value": "lottery"}},
		"actions":    []any{map[string]any{"type": "reject", "reason": strings.Repeat("x", 201)}}}).wantError(400, "invalid_rule_actions")
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "No lottery", "enabled": true, "match_all": true,
		"conditions": []any{map[string]any{"field": "subject", "op": "contains", "value": "lottery"}},
		"actions":    []any{map[string]any{"type": "reject", "reason": "scam"}}}).want(200)

	w.e.deliverFrom("From: luck@prize.example\r\nTo: harriet@northquay.co\r\nSubject: You won the LOTTERY\r\n\r\nclaim now\r\n", "luck@prize.example", w.address)
	w.e.deliverFrom("From: friend@example.org\r\nTo: harriet@northquay.co\r\nSubject: lunch\r\n\r\nnoon?\r\n", "friend@example.org", w.address)
	var stored int
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM messages WHERE subject ILIKE '%lottery%'`).Scan(&stored)
	if stored != 0 {
		t.Errorf("rejected message was stored")
	}
	if n := len(w.inFolder(roles["inbox"])); n != 1 {
		t.Errorf("%d in inbox, want 1", n)
	}
	ev := w.ruleEvents()
	if len(ev) != 1 || ev[0].Kind != "reject" || ev[0].Status != "rejected" || ev[0].Reason != "scam" ||
		ev[0].Sender != "luck@prize.example" || ev[0].Subject != "You won the LOTTERY" || ev[0].Rule != "No lottery" {
		t.Errorf("%+v", ev)
	}
	// Another workspace's member cannot read them.
	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get("/mail/mailboxes/" + acct + "/rule-events").wantError(404, "not_found")
}

const newsletter = "From: Shop News <news@shop.example>\r\nTo: harriet@northquay.co\r\nSubject: %s\r\nMessage-ID: <%s@shop.example>\r\n" +
	"List-Unsubscribe: <https://shop.example/u/1>, <mailto:leave@shop.example?subject=unsubscribe>\r\n" +
	"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n\r\nSale!\r\n"

func TestPromotionsClassification(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	var sorting subscriptions.Sorting
	c.get("/mail/mailboxes/" + acct + "/sorting").want(200).decode(&sorting)
	if !sorting.Promotions || sorting.FolderID != nil {
		t.Errorf("%+v", sorting)
	}

	nl := func(subject, id string) string {
		return strings.Replace(strings.Replace(newsletter, "%s", subject, 1), "%s", id, 1)
	}
	w.e.deliverAuthed(nl("Weekly deals", "n1"), "bounce@shop.example", w.address)
	w.e.deliverFrom("From: Promo <promo@brand.example>\r\nTo: harriet@northquay.co\r\nSubject: 50% off\r\nPrecedence: bulk\r\n\r\nx\r\n", "promo@brand.example", w.address)
	w.e.deliverFrom("From: Mailer <hi@esp.example>\r\nTo: harriet@northquay.co\r\nSubject: hello\r\nX-SG-EID: abc\r\n\r\nx\r\n", "hi@esp.example", w.address)
	// A discussion list and a person stay in the inbox.
	w.e.deliverFrom("From: dev@example.org\r\nTo: harriet@northquay.co\r\nSubject: [dev] patch\r\nList-Id: <dev.lists.example.org>\r\n"+
		"List-Post: <mailto:dev@lists.example.org>\r\nList-Unsubscribe: <mailto:dev-leave@lists.example.org>\r\nPrecedence: list\r\n\r\nx\r\n", "dev@example.org", w.address)
	w.e.deliverFrom("From: friend@example.org\r\nTo: harriet@northquay.co\r\nSubject: lunch\r\n\r\nnoon?\r\n", "friend@example.org", w.address)

	c.get("/mail/mailboxes/" + acct + "/sorting").want(200).decode(&sorting)
	if sorting.FolderID == nil {
		t.Fatalf("no Promotions folder: %+v", sorting)
	}
	promos := w.inFolder(sorting.FolderID.String())
	if len(promos) != 3 {
		t.Fatalf("%d in Promotions, want 3", len(promos))
	}
	for _, id := range promos {
		if w.keywordsOf(id)["$promotion"] != true {
			t.Errorf("%s has no $promotion", id)
		}
	}
	if n := len(w.inFolder(roles["inbox"])); n != 2 {
		t.Errorf("%d in inbox, want 2", n)
	}
	mbs := c.call("Mailbox/get", map[string]any{"accountId": acct, "ids": []string{sorting.FolderID.String()}})["list"].([]any)
	if len(mbs) != 1 || mbs[0].(map[string]any)["name"] != "Promotions" {
		t.Errorf("%v", mbs)
	}

	// A user rule's folder wins over the built-in one.
	c.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "Shop", "enabled": true, "match_all": true,
		"conditions": []any{map[string]any{"field": "subject", "op": "contains", "value": "receipt"}},
		"actions":    []any{map[string]any{"type": "move", "folder_id": roles["archive"]}}}).want(200)
	w.e.deliverAuthed(nl("Your receipt", "n2"), "bounce@shop.example", w.address)
	arch := w.inFolder(roles["archive"])
	if len(arch) != 1 || w.keywordsOf(arch[0])["$promotion"] != true {
		t.Errorf("archive %v", arch)
	}

	// Turned off: newsletters stay in the inbox, still labelled.
	c.do("PUT", "/mail/mailboxes/"+acct+"/sorting", map[string]any{"promotions": false}).want(200).decode(&sorting)
	if sorting.Promotions {
		t.Errorf("%+v", sorting)
	}
	w.e.deliverAuthed(nl("More deals", "n3"), "bounce@shop.example", w.address)
	inbox := w.inFolder(roles["inbox"])
	if len(inbox) != 3 || len(w.inFolder(sorting.FolderID.String())) != 3 {
		t.Errorf("inbox %v", inbox)
	}
	found := false
	for _, id := range inbox {
		found = found || w.keywordsOf(id)["$promotion"] == true
	}
	if !found {
		t.Error("newsletter in inbox lost its label")
	}
	// Turned back on, a deleted folder is made again.
	c.call("Mailbox/set", map[string]any{"accountId": acct, "destroy": []string{sorting.FolderID.String()}, "onDestroyRemoveEmails": true})
	c.do("PUT", "/mail/mailboxes/"+acct+"/sorting", map[string]any{"promotions": true}).want(200).decode(&sorting)
	if sorting.FolderID == nil {
		t.Errorf("%+v", sorting)
	}
	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.do("PUT", "/mail/mailboxes/"+acct+"/sorting", map[string]any{"promotions": false}).wantError(404, "not_found")
}

// unsubscribeServer records one-click requests.
type unsubscribeServer struct {
	*httptest.Server
	mu  sync.Mutex
	got []string
}

func (u *unsubscribeServer) requests() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.got...)
}

func TestSubscriptionsUnsubscribe(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	srv := &unsubscribeServer{}
	srv.Server = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		srv.mu.Lock()
		srv.got = append(srv.got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body))
		srv.mu.Unlock()
		if r.URL.Path == "/broken" {
			rw.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	w.e.subs.SetHTTPClient(srv.Client())

	oneClick := "From: Shop News <News@Shop.example>\r\nTo: harriet@northquay.co\r\nSubject: Deals %d\r\nList-Id: Shop news <news.shop.example>\r\n" +
		"List-Unsubscribe: <" + srv.URL + "/u/shop>, <mailto:leave@shop.example?subject=stop>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n\r\nSale!\r\n"
	w.e.deliverAuthed(strings.Replace(oneClick, "%d", "1", 1), "b@shop.example", w.address)
	w.e.deliverAuthed(strings.Replace(oneClick, "%d", "2", 1), "b@shop.example", w.address)
	// Mailto only.
	w.e.deliverAuthed("From: digest@weekly.example\r\nTo: harriet@northquay.co\r\nSubject: Digest\r\n"+
		"List-Unsubscribe: <mailto:unsub@weekly.example?subject=Remove%20me&body=please>\r\n\r\nx\r\n", "digest@weekly.example", w.address)
	// One-click asked for, but no valid DKIM signature: only the page.
	w.e.deliverFrom("From: offers@unsigned.example\r\nTo: harriet@northquay.co\r\nSubject: Offer\r\n"+
		"List-Unsubscribe: <"+srv.URL+"/u/unsigned>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n\r\nx\r\n", "offers@unsigned.example", w.address)
	// A one-click address that fails falls back to mail.
	w.e.deliverAuthed("From: flaky@broken.example\r\nTo: harriet@northquay.co\r\nSubject: Flaky\r\n"+
		"List-Unsubscribe: <"+srv.URL+"/broken>, <mailto:out@broken.example>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n\r\nx\r\n", "flaky@broken.example", w.address)

	var subs []subscriptions.Subscription
	c.get("/mail/mailboxes/" + acct + "/subscriptions").want(200).decode(&subs)
	by := map[string]subscriptions.Subscription{}
	for _, s := range subs {
		by[s.Sender] = s
	}
	shop := by["news@shop.example"]
	if len(subs) != 4 || shop.Messages != 2 || shop.SenderName != "Shop News" || shop.LastSubject != "Deals 2" ||
		!slices.Equal(shop.Methods, []string{"post", "mail", "browser"}) || shop.ListID != "Shop news <news.shop.example>" {
		t.Fatalf("%+v", subs)
	}
	if m := by["offers@unsigned.example"].Methods; !slices.Equal(m, []string{"browser"}) {
		t.Errorf("unsigned: %v", m)
	}
	if m := by["digest@weekly.example"].Methods; !slices.Equal(m, []string{"mail"}) {
		t.Errorf("digest: %v", m)
	}

	unsub := func(s subscriptions.Subscription, body map[string]any) subscriptions.Result {
		var r subscriptions.Result
		c.post("/mail/mailboxes/"+acct+"/subscriptions/"+s.ID.String()+"/unsubscribe", body).want(200).decode(&r)
		return r
	}
	// One-click, then archive and block.
	promos := w.inFolder(promotionsFolder(t, w))
	r := unsub(shop, map[string]any{"archive": true, "block": true})
	if r.Method != "post" || r.Archived != 2 || !r.Blocked {
		t.Errorf("%+v", r)
	}
	if got := srv.requests(); len(got) != 1 || got[0] != "POST /u/shop application/x-www-form-urlencoded List-Unsubscribe=One-Click" {
		t.Errorf("%v", got)
	}
	if len(promos) < 2 || len(w.inFolder(roles["archive"])) != 2 {
		t.Errorf("promotions %v, archive %v", promos, w.inFolder(roles["archive"]))
	}
	var blocked []struct{ Address string }
	c.get("/mail/mailboxes/" + acct + "/blocked").want(200).decode(&blocked)
	if len(blocked) != 1 || blocked[0].Address != "news@shop.example" {
		t.Errorf("%+v", blocked)
	}

	// By mail, through the relay, from the mailbox.
	before := len(w.e.relay.messages())
	if r := unsub(by["digest@weekly.example"], map[string]any{}); r.Method != "mail" || r.Archived != 0 || r.Blocked {
		t.Errorf("%+v", r)
	}
	waitFor(t, func() bool { return len(w.e.relay.messages()) > before })
	m := w.e.relay.messages()[before]
	if !slices.Equal(m.To, []string{"unsub@weekly.example"}) || m.From != "harriet@northquay.co" || !strings.Contains(string(m.Raw), "Subject: Remove me") ||
		!strings.Contains(string(m.Raw), "please") {
		t.Errorf("%v\n%s", m.To, m.Raw)
	}

	// The page, for the user to open: no request is made.
	if r := unsub(by["offers@unsigned.example"], map[string]any{}); r.Method != "browser" || r.URL != srv.URL+"/u/unsigned" {
		t.Errorf("%+v", r)
	}
	// A failing one-click request falls back to mail.
	before = len(w.e.relay.messages())
	if r := unsub(by["flaky@broken.example"], map[string]any{}); r.Method != "mail" {
		t.Errorf("%+v", r)
	}
	waitFor(t, func() bool { return len(w.e.relay.messages()) > before })
	if got := srv.requests(); len(got) != 2 || !strings.HasPrefix(got[1], "POST /broken") {
		t.Errorf("%v", got)
	}

	c.get("/mail/mailboxes/" + acct + "/subscriptions").want(200).decode(&subs)
	for _, s := range subs {
		if s.UnsubscribedAt == nil || s.UnsubscribeMethod == "" {
			t.Errorf("%+v", s)
		}
	}
	// Read-only members may look but not unsubscribe; others see nothing.
	staff, member := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get("/mail/mailboxes/" + acct + "/subscriptions").wantError(404, "not_found")
	c.do("PUT", "/admin/mailboxes/"+acct+"/members/"+member.ID.String(), map[string]string{"permission": "read"}).want(204)
	staff.get("/mail/mailboxes/" + acct + "/subscriptions").want(200)
	staff.post("/mail/mailboxes/"+acct+"/subscriptions/"+shop.ID.String()+"/unsubscribe", map[string]any{}).wantError(403, "forbidden")
}

func promotionsFolder(t *testing.T, w *jmapWorld) string {
	t.Helper()
	var s subscriptions.Sorting
	w.owner.get("/mail/mailboxes/" + w.account + "/sorting").want(200).decode(&s)
	if s.FolderID == nil {
		t.Fatal("no Promotions folder")
	}
	return s.FolderID.String()
}
