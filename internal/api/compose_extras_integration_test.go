//go:build integration

package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/templates"
)

func utc(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// emailState returns an email's one mailbox and its keywords.
func (c *client) emailState(acct, id string) (string, map[string]any, any) {
	c.e.t.Helper()
	got := c.call("Email/get", map[string]any{"accountId": acct, "ids": []string{id}, "properties": []string{"mailboxIds", "keywords", "snoozedUntil"}})
	list := got["list"].([]any)
	if len(list) != 1 {
		c.e.t.Fatalf("email %s: %v", id, got)
	}
	m := list[0].(map[string]any)
	var box string
	for k := range m["mailboxIds"].(map[string]any) {
		box = k
	}
	return box, m["keywords"].(map[string]any), m["snoozedUntil"]
}

// schedule saves a draft and submits it for sending at a time, the way
// the web client's "Send later" does: it waits in Scheduled meanwhile.
func (w *jmapWorld) schedule(subject string, at time.Time) (email, sub string) {
	w.e.t.Helper()
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	ident := c.call("Identity/get", map[string]any{"accountId": acct})["list"].([]any)[0].(map[string]any)["id"].(string)
	out := c.jmapDo(
		[]any{"Email/set", map[string]any{"accountId": acct, "create": map[string]any{"d": map[string]any{
			"mailboxIds": map[string]any{roles["drafts"]: true}, "keywords": map[string]any{"$draft": true, "$seen": true},
			"from": []any{map[string]any{"email": w.address}}, "to": []any{map[string]any{"email": "dana@example.org"}},
			"subject": subject, "sentAt": utc(at),
			"textBody": []any{map[string]any{"partId": "1"}}, "bodyValues": map[string]any{"1": map[string]any{"value": "see you"}}}}}, "0"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{
			"identityId": ident, "emailId": "#d", "envelope": map[string]any{
				"mailFrom": map[string]any{"email": w.address, "parameters": map[string]any{"HOLDUNTIL": utc(at)}},
				"rcptTo":   []any{map[string]any{"email": "dana@example.org"}}}}},
			"onSuccessUpdateEmail": map[string]any{"#s": map[string]any{
				"mailboxIds/" + roles["drafts"]: nil, "mailboxIds/" + roles["scheduled"]: true, "keywords/$draft": nil}}}, "1"},
	)
	created, ok := out[1].Args["created"].(map[string]any)
	if !ok || created["s"] == nil {
		w.e.t.Fatalf("schedule: %v", out[1].Args)
	}
	return out[0].Args["created"].(map[string]any)["d"].(map[string]any)["id"].(string), created["s"].(map[string]any)["id"].(string)
}

func (e *env) jobStatus(sub string) string {
	var status string
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT status FROM outbound_jobs WHERE id = $1`, sub).Scan(&status)
	return status
}

// Scheduled send: a message waits in Scheduled until its time, goes out
// then and moves to Sent; cancelling puts it back in Drafts.
func TestScheduledSend(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	roles := c.roles(acct)
	if roles["scheduled"] == "" || roles["snoozed"] == "" {
		t.Fatalf("roles: %v", roles)
	}

	// A month ahead is allowed (undo send was capped at a week).
	email, sub := w.schedule("next month", time.Now().Add(30*24*time.Hour))
	if box, kw, _ := c.emailState(acct, email); box != roles["scheduled"] || kw["$draft"] != nil {
		t.Fatalf("scheduled email is in %s with %v", box, kw)
	}
	got := c.call("EmailSubmission/get", map[string]any{"accountId": acct, "ids": []string{sub}})["list"].([]any)[0].(map[string]any)
	if got["undoStatus"] != "pending" {
		t.Fatalf("%v", got)
	}
	if q := ids(c.call("EmailSubmission/query", map[string]any{"accountId": acct, "filter": map[string]any{"undoStatus": "pending"}})["ids"]); !slices.Equal(q, []string{sub}) {
		t.Fatalf("pending submissions: %v", q)
	}
	// More than a year is not.
	out := c.jmapDo([]any{"EmailSubmission/set", map[string]any{"accountId": acct, "create": map[string]any{"s": map[string]any{
		"identityId": got["identityId"], "emailId": email, "envelope": map[string]any{
			"mailFrom": map[string]any{"email": w.address, "parameters": map[string]any{"HOLDUNTIL": utc(time.Now().Add(400 * 24 * time.Hour))}},
			"rcptTo":   []any{map[string]any{"email": "dana@example.org"}}}}}}, "0"})
	if out[0].Args["notCreated"].(map[string]any)["s"] == nil {
		t.Fatalf("held for 400 days: %v", out[0].Args)
	}

	// Cancel: the job is cancelled and the message is a draft again.
	c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{sub: map[string]any{"undoStatus": "canceled"}}})
	if s := w.e.jobStatus(sub); s != "cancelled" {
		t.Fatalf("job is %q", s)
	}
	if box, kw, _ := c.emailState(acct, email); box != roles["drafts"] || kw["$draft"] != true {
		t.Fatalf("cancelled email is in %s with %v", box, kw)
	}
	// Cancelling twice is harmless.
	c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{sub: map[string]any{"undoStatus": "canceled"}}})

	// Timing: nothing goes out before the time, and it goes out after.
	before := w.e.relay.count()
	at := time.Now().Add(3 * time.Second).Truncate(time.Second)
	email, sub = w.schedule("in a moment", at)
	time.Sleep(time.Second)
	if s := w.e.jobStatus(sub); s != "queued" || w.e.relay.count() != before {
		t.Fatalf("sent early: job %q, relay got %d", s, w.e.relay.count()-before)
	}
	if box, _, _ := c.emailState(acct, email); box != roles["scheduled"] {
		t.Fatalf("waiting email is in %s", box)
	}
	w.e.waitSent(uuid.MustParse(sub))
	var sentAt time.Time
	_ = w.e.store.Pool().QueryRow(context.Background(), `SELECT sent_at FROM outbound_jobs WHERE id = $1`, sub).Scan(&sentAt)
	if sentAt.Before(at) || w.e.relay.count() != before+1 {
		t.Fatalf("sent at %v, scheduled for %v; relay got %d", sentAt, at, w.e.relay.count()-before)
	}
	if box, _, _ := c.emailState(acct, email); box != roles["sent"] {
		t.Fatalf("sent email is in %s, want Sent", box)
	}
	// Too late to cancel now.
	upd := c.call("EmailSubmission/set", map[string]any{"accountId": acct, "update": map[string]any{sub: map[string]any{"undoStatus": "canceled"}}})
	if upd["notUpdated"].(map[string]any)[sub].(map[string]any)["type"] != "cannotUnsend" {
		t.Fatalf("%v", upd)
	}
}

// Snooze: a message leaves the Inbox for Snoozed, and comes back unread
// and on top when its time comes.
func TestSnoozeWakesUp(t *testing.T) {
	w := newJMAPWorld(t)
	e, c, acct := w.e, w.owner, w.account
	roles := c.roles(acct)
	e.deliver("From: a@example.org\r\nTo: harriet@northquay.co\r\nSubject: later please\r\nMessage-ID: <s1@example.org>\r\n\r\nbody\r\n", w.address)
	e.deliver("From: b@example.org\r\nTo: harriet@northquay.co\r\nSubject: newer\r\nMessage-ID: <s2@example.org>\r\n\r\nbody\r\n", w.address)
	inbox := func() []string {
		return ids(c.call("Email/query", map[string]any{"accountId": acct, "filter": map[string]any{"inMailbox": roles["inbox"]},
			"sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}})["ids"])
	}
	list := inbox()
	if len(list) != 2 {
		t.Fatalf("inbox %v", list)
	}
	older, newer := list[1], list[0]
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{older: map[string]any{"keywords/$seen": true}}})

	// Times in the past, and non-dates, are refused.
	for _, bad := range []any{utc(e.clock().Add(-time.Minute)), "tomorrow", 5} {
		res := c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{older: map[string]any{"snoozedUntil": bad}}})
		if res["notUpdated"].(map[string]any)[older] == nil {
			t.Fatalf("snoozed until %v: %v", bad, res)
		}
	}

	state := c.state(acct, "Email/get")
	until := e.clock().Add(time.Hour).Truncate(time.Second)
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{older: map[string]any{"snoozedUntil": utc(until)}}})
	box, kw, got := c.emailState(acct, older)
	if box != roles["snoozed"] || kw["$snoozed"] != true || got != utc(until) {
		t.Fatalf("snoozed email: %s %v %v", box, kw, got)
	}
	if l := inbox(); !slices.Equal(l, []string{newer}) {
		t.Fatalf("inbox while snoozed: %v", l)
	}
	if ch := c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": state}); !slices.Contains(ids(ch["updated"]), older) {
		t.Fatalf("%v", ch)
	}
	// Changing only the time is still a change.
	state = c.state(acct, "Email/get")
	until = until.Add(30 * time.Minute)
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{older: map[string]any{"snoozedUntil": utc(until)}}})
	if ch := c.call("Email/changes", map[string]any{"accountId": acct, "sinceState": state}); !slices.Contains(ids(ch["updated"]), older) {
		t.Fatalf("time change not reported: %v", ch)
	}

	// Not yet.
	if n, err := e.snoozes.WakeDue(context.Background()); err != nil || n != 0 {
		t.Fatalf("woke %d early (%v)", n, err)
	}
	e.advance(2 * time.Hour)
	if n, err := e.snoozes.WakeDue(context.Background()); err != nil || n != 1 {
		t.Fatalf("woke %d (%v)", n, err)
	}
	box, kw, got = c.emailState(acct, older)
	if box != roles["inbox"] || kw["$seen"] != nil || kw["$snoozed"] != nil || got != nil {
		t.Fatalf("woken email: %s %v %v", box, kw, got)
	}
	if l := inbox(); !slices.Equal(l, []string{older, newer}) {
		t.Fatalf("woken email is not on top: %v", l)
	}
	if n, _ := e.snoozes.WakeDue(context.Background()); n != 0 {
		t.Fatalf("woke %d twice", n)
	}

	// Unsnoozing early brings it back too.
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{newer: map[string]any{"snoozedUntil": utc(e.clock().Add(time.Hour))}}})
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{newer: map[string]any{"snoozedUntil": nil}}})
	if box, kw, got := c.emailState(acct, newer); box != roles["inbox"] || kw["$snoozed"] != nil || got != nil {
		t.Fatalf("unsnoozed email: %s %v %v", box, kw, got)
	}
	// Moving a snoozed message elsewhere by hand ends the snooze; it does
	// not come back.
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{newer: map[string]any{"snoozedUntil": utc(e.clock().Add(time.Hour))}}})
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{newer: map[string]any{"mailboxIds": map[string]any{roles["archive"]: true}}}})
	if box, kw, got := c.emailState(acct, newer); box != roles["archive"] || kw["$snoozed"] != nil || got != nil {
		t.Fatalf("moved email: %s %v %v", box, kw, got)
	}
	e.advance(2 * time.Hour)
	if n, _ := e.snoozes.WakeDue(context.Background()); n != 0 {
		t.Fatalf("woke a message moved out of Snoozed")
	}
	// A message deleted while snoozed simply goes.
	c.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{older: map[string]any{"snoozedUntil": utc(e.clock().Add(time.Hour))}}})
	c.call("Email/set", map[string]any{"accountId": acct, "destroy": []string{older}})
	var left int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM snoozes`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d snoozes left", left)
	}
}

// Templates: personal ones are private to their owner; shared ones are
// everyone's to use and only admins' to change.
func TestTemplates(t *testing.T) {
	w := newJMAPWorld(t)
	owner := w.owner
	staff, _ := w.e.member(owner, "staff@northquay.co", "member")

	var mine, ownerOwn, shared templates.Template
	staff.post("/mail/templates", map[string]any{"name": "Follow-up", "subject": "Following up", "body": "Hi,\n\njust checking in."}).want(200).decode(&mine)
	owner.post("/mail/templates", map[string]any{"name": "Owner only", "body": "private"}).want(200).decode(&ownerOwn)
	owner.post("/mail/templates", map[string]any{"name": "Welcome", "subject": "Welcome aboard", "body": "Glad to have you.", "shared": true}).want(200).decode(&shared)
	if mine.Shared || !shared.Shared || mine.Subject != "Following up" {
		t.Fatalf("%+v %+v", mine, shared)
	}
	staff.post("/mail/templates", map[string]any{"name": "Mine for all", "shared": true}).wantError(403, "forbidden")
	staff.post("/mail/templates", map[string]any{"name": "  "}).wantError(400, "invalid_name")
	staff.post("/mail/templates", map[string]any{"name": "x", "subject": "a\r\nBcc: x@example.org"}).wantError(400, "invalid_subject")

	var list []templates.Template
	staff.get("/mail/templates").want(200).decode(&list)
	if len(list) != 2 || list[0].ID != mine.ID || list[1].ID != shared.ID {
		t.Fatalf("staff sees %+v", list)
	}
	owner.get("/mail/templates").want(200).decode(&list)
	if len(list) != 2 || list[0].ID != ownerOwn.ID || list[1].ID != shared.ID {
		t.Fatalf("owner sees %+v", list)
	}

	// Others' personal templates do not exist for you; shared ones are
	// read-only to members.
	staff.do("PUT", "/mail/templates/"+ownerOwn.ID.String(), map[string]any{"name": "pwned"}).wantError(404, "not_found")
	staff.do("DELETE", "/mail/templates/"+ownerOwn.ID.String(), nil).wantError(404, "not_found")
	staff.do("PUT", "/mail/templates/"+shared.ID.String(), map[string]any{"name": "pwned"}).wantError(403, "forbidden")
	staff.do("DELETE", "/mail/templates/"+shared.ID.String(), nil).wantError(403, "forbidden")
	owner.do("PUT", "/mail/templates/"+mine.ID.String(), map[string]any{"name": "pwned"}).wantError(404, "not_found")

	var changed templates.Template
	staff.do("PUT", "/mail/templates/"+mine.ID.String(), map[string]any{"name": "Follow-up 2", "subject": "Again", "body": "Hello again"}).want(200).decode(&changed)
	if changed.Name != "Follow-up 2" || changed.Body != "Hello again" || changed.Shared {
		t.Fatalf("%+v", changed)
	}
	owner.do("PUT", "/mail/templates/"+shared.ID.String(), map[string]any{"name": "Welcome!", "subject": "Welcome", "body": "Hi"}).want(200).decode(&changed)
	if changed.Name != "Welcome!" || !changed.Shared {
		t.Fatalf("%+v", changed)
	}
	staff.do("DELETE", "/mail/templates/"+mine.ID.String(), nil).want(204)
	staff.get("/mail/templates").want(200).decode(&list)
	if len(list) != 1 || list[0].Name != "Welcome!" {
		t.Fatalf("after delete: %+v", list)
	}
	owner.do("DELETE", "/mail/templates/"+shared.ID.String(), nil).want(204)
	staff.get("/mail/templates").want(200).decode(&list)
	if len(list) != 0 {
		t.Fatalf("after deleting the shared one: %+v", list)
	}
}
