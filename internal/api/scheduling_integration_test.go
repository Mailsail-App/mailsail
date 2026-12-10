//go:build integration

package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/calendar/itip"
)

// inviteMail is an iMIP message as calendar programs send it.
func inviteMail(from, to, subject, method, ics string) string {
	ics = strings.ReplaceAll(strings.TrimSpace(ics), "\n", "\r\n") + "\r\n"
	return fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: Mon, 03 Mar 2025 10:00:00 +0000\r\nMessage-ID: <%d@example.org>\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nYou have been invited.\r\n"+
		"--b\r\nContent-Type: text/calendar; charset=utf-8; method=%s\r\n\r\n%s--b--\r\n",
		from, to, subject, time.Now().UnixNano(), method, ics)
}

func vcal(method, body string) string {
	m := ""
	if method != "" {
		m = "METHOD:" + method + "\n"
	}
	return "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Google Inc//Google Calendar 70.9054//EN\n" + m + strings.TrimSpace(body) + "\nEND:VCALENDAR"
}

// decodeB64Parts returns every leaf part of a raw message, decoded.
func decodeB64Parts(raw string) string {
	e, err := message.Read(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	var b bytes.Buffer
	_ = e.Walk(func(_ []int, part *message.Entity, err error) error {
		if err != nil {
			return nil
		}
		if mr := part.MultipartReader(); mr == nil {
			body, _ := io.ReadAll(part.Body)
			b.Write(bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n")))
		}
		return nil
	})
	return b.String()
}

func (e *env) tenantOf(t *testing.T, userID uuid.UUID) uuid.UUID {
	var id uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT tenant_id FROM users WHERE id = $1`, userID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func calQuery(comp, start, end string) string {
	return `<cal:calendar-query xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/></d:prop>
		<cal:filter><cal:comp-filter name="VCALENDAR"><cal:comp-filter name="` + comp + `"><cal:time-range start="` + start + `" end="` + end + `"/></cal:comp-filter></cal:comp-filter></cal:filter></cal:calendar-query>`
}

// eventually polls cond (scheduling runs after a delivery is filed).
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// relayedTo returns the first relayed message to addr whose raw text has
// every one of want.
func (w *jmapWorld) relayedTo(addr string, want ...string) *relayed {
	for _, m := range w.e.relay.messages() {
		if !strings.EqualFold(strings.Join(m.To, ","), addr) {
			continue
		}
		raw := strings.ReplaceAll(string(m.Raw), "\r\n", "\n")
		ok := true
		for _, s := range want {
			if !strings.Contains(raw, s) && !strings.Contains(decodeB64Parts(raw), s) {
				ok = false
			}
		}
		if ok {
			return &m
		}
	}
	return nil
}

func (w *jmapWorld) messageID(folder, subject string) string {
	w.e.t.Helper()
	var id string
	eventually(w.e.t, "message "+subject, func() bool {
		var page struct {
			Messages []struct {
				ID      string `json:"id"`
				Subject string `json:"subject"`
			} `json:"messages"`
		}
		w.owner.get("/mail/mailboxes/" + w.account + "/messages?folder=" + folder).want(200).decode(&page)
		for _, m := range page.Messages {
			if m.Subject == subject {
				id = m.ID
				return true
			}
		}
		return false
	})
	return id
}

func TestSchedulingOrganizer(t *testing.T) {
	w := newJMAPWorld(t)
	d := w.e.davFor(w.owner, "owner@northquay.co", "Apple")
	path := "/dav/calendars/" + d.id.String() + "/default/kickoff.ics"
	event := `BEGIN:VEVENT
UID:kickoff-1
DTSTAMP:20250301T000000Z
DTSTART;TZID=America/New_York:20250312T090000
DTEND;TZID=America/New_York:20250312T100000
SUMMARY:Kickoff
SEQUENCE:0
ORGANIZER;CN=Harriet Chen:mailto:harriet@northquay.co
ATTENDEE;CN=Harriet Chen;PARTSTAT=ACCEPTED:mailto:harriet@northquay.co
ATTENDEE;CN=Guest;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:guest@example.org
BEGIN:VALARM
ACTION:DISPLAY
TRIGGER:-PT15M
END:VALARM
END:VEVENT`
	d.put(path, "text/calendar", vcal("", event), nil).want(201)
	eventually(t, "invitation relayed", func() bool {
		return w.relayedTo("guest@example.org", "Subject: Invitation: Kickoff", "method=REQUEST", "METHOD:REQUEST", "UID:kickoff-1") != nil
	})
	inv := w.relayedTo("guest@example.org", "Subject: Invitation: Kickoff")
	if inv.From != "harriet@northquay.co" || strings.Contains(decodeB64Parts(string(inv.Raw)), "VALARM") {
		t.Errorf("invitation: from %s", inv.From)
	}

	// The guest accepts from Google Calendar.
	reply := vcal("REPLY", `BEGIN:VEVENT
UID:kickoff-1
DTSTAMP:20250302T000000Z
DTSTART;TZID=America/New_York:20250312T090000
SEQUENCE:0
ORGANIZER;CN=Harriet Chen:mailto:harriet@northquay.co
ATTENDEE;CN=Guest;PARTSTAT=ACCEPTED:mailto:guest@example.org
END:VEVENT`)
	// A reply sent by someone else for the guest changes nothing.
	ctx := context.Background()
	w.e.sched.Inbound(ctx, w.e.tenantOf(t, w.ownerID), []string{"harriet@northquay.co"}, "mallory@example.org",
		[]itip.Part{{ContentType: "text/calendar", Data: []byte(strings.ReplaceAll(reply, "\n", "\r\n"))}})
	if body := d.do("GET", path, nil, "").want(200).Body; !strings.Contains(body, "PARTSTAT=NEEDS-ACTION") {
		t.Fatalf("spoofed reply applied:\n%s", body)
	}
	w.e.deliverFrom(inviteMail("Guest <guest@example.org>", "harriet@northquay.co", "Accepted: Kickoff", "REPLY", reply), "guest@example.org", "harriet@northquay.co")
	eventually(t, "reply applied", func() bool {
		body := d.do("GET", path, nil, "").want(200).Body
		return strings.Contains(strings.ReplaceAll(body, "\r\n ", ""), "PARTSTAT=ACCEPTED:mailto:guest@example.org")
	})
	sent := len(w.e.relay.messages())

	// Applying the reply sent nothing; moving the event sends an update.
	moved := strings.NewReplacer("T090000", "T140000", "T100000", "T150000", "SEQUENCE:0", "SEQUENCE:1").Replace(event)
	d.put(path, "text/calendar", vcal("", moved), nil).want(204)
	eventually(t, "update relayed", func() bool {
		return w.relayedTo("guest@example.org", "Subject: Updated invitation: Kickoff", "SEQUENCE:1") != nil
	})
	if got := len(w.e.relay.messages()); got != sent+1 {
		t.Errorf("relayed %d messages for one update", got-sent)
	}
	// Deleting it cancels.
	d.do("DELETE", path, nil, "").want(204)
	eventually(t, "cancellation relayed", func() bool {
		return w.relayedTo("guest@example.org", "Subject: Canceled: Kickoff", "METHOD:CANCEL", "STATUS:CANCELLED") != nil
	})
}

func TestSchedulingInvitee(t *testing.T) {
	w := newJMAPWorld(t)
	d := w.e.davFor(w.owner, "owner@northquay.co", "Apple")
	request := `BEGIN:VTIMEZONE
TZID:Europe/London
BEGIN:STANDARD
DTSTART:19701025T020000
TZOFFSETFROM:+0100
TZOFFSETTO:+0000
RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:19700329T010000
TZOFFSETFROM:+0000
TZOFFSETTO:+0100
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU
END:DAYLIGHT
END:VTIMEZONE
BEGIN:VEVENT
UID:abc123@google.com
DTSTAMP:20250301T000000Z
DTSTART;TZID=Europe/London:20250401T150000
DTEND;TZID=Europe/London:20250401T160000
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY:Supplier review
LOCATION:Video call
SEQUENCE:0
STATUS:CONFIRMED
ORGANIZER;CN=Boss:mailto:boss@example.org
ATTENDEE;CN=Boss;PARTSTAT=ACCEPTED;ROLE=CHAIR:mailto:boss@example.org
ATTENDEE;CN=harriet@northquay.co;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;ROLE=REQ-PARTICIPANT:mailto:harriet@northquay.co
END:VEVENT`
	w.e.deliverFrom(inviteMail("Boss <boss@example.org>", "harriet@northquay.co", "Invitation: Supplier review", "REQUEST", vcal("REQUEST", request)),
		"boss@example.org", "harriet@northquay.co")
	msg := w.messageID("inbox", "Invitation: Supplier review")

	ctx := context.Background()
	tenantID := w.e.tenantOf(t, w.ownerID)
	eventually(t, "invitation placed", func() bool {
		found, _ := w.e.cals.FindUID(ctx, tenantID, &w.ownerID, "abc123@google.com")
		return len(found) == 1
	})
	var view itip.View
	w.owner.get("/mail/messages/" + msg + "/invitation").want(200).decode(&view)
	if view.Method != "REQUEST" || view.Me != "harriet@northquay.co" || view.Status != "NEEDS-ACTION" || !view.InCalendar ||
		!view.Recurring || view.Organizer.Email != "boss@example.org" || view.TimeZone != "Europe/London" || view.Location != "Video call" {
		t.Fatalf("card: %+v", view)
	}
	if view.Start == nil || !view.Start.Equal(time.Date(2025, 4, 1, 14, 0, 0, 0, time.UTC)) { // BST
		t.Errorf("start: %v", view.Start)
	}
	// It shows in calendar queries across the zone change like any event.
	r := d.report("/dav/calendars/"+d.id.String()+"/default/", "1", calQuery("VEVENT", "20250401T000000Z", "20250501T000000Z"))
	if got := len(parseMS(t, r.want(207)).Responses); got != 1 {
		t.Errorf("query found %d", got)
	}

	w.owner.post("/mail/messages/"+msg+"/invitation", map[string]string{"status": "maybe"}).wantError(400, "invalid_status")
	w.owner.post("/mail/messages/"+msg+"/invitation", map[string]string{"status": "accepted"}).want(200).decode(&view)
	if view.Status != "ACCEPTED" {
		t.Fatalf("after accepting: %+v", view)
	}
	eventually(t, "reply relayed", func() bool {
		return w.relayedTo("boss@example.org", "Subject: Accepted: Supplier review", "METHOD:REPLY", "PARTSTAT=ACCEPTED", "UID:abc123@google.com") != nil
	})
	rep := w.relayedTo("boss@example.org", "METHOD:REPLY")
	if rep.From != "harriet@northquay.co" || strings.Count(decodeB64Parts(string(rep.Raw)), "BEGIN:ATTENDEE") > 0 {
		t.Errorf("reply from %s", rep.From)
	}

	// An updated invitation with the same sequence keeps the answer.
	updated := strings.Replace(request, "LOCATION:Video call", "LOCATION:Room 4", 1)
	w.e.deliverFrom(inviteMail("Boss <boss@example.org>", "harriet@northquay.co", "Updated invitation: Supplier review", "REQUEST", vcal("REQUEST", updated)),
		"boss@example.org", "harriet@northquay.co")
	eventually(t, "update applied", func() bool {
		found, _ := w.e.cals.FindUID(ctx, tenantID, &w.ownerID, "abc123@google.com")
		return len(found) == 1 && strings.Contains(found[0].Object.ICS, "Room 4")
	})
	found, _ := w.e.cals.FindUID(ctx, tenantID, &w.ownerID, "abc123@google.com")
	if !strings.Contains(strings.ReplaceAll(found[0].Object.ICS, "\r\n ", ""), "PARTSTAT=ACCEPTED") {
		t.Errorf("answer lost:\n%s", found[0].Object.ICS)
	}

	// The organizer cancels one occurrence, then the series.
	one := `BEGIN:VEVENT
UID:abc123@google.com
DTSTAMP:20250303T000000Z
RECURRENCE-ID;TZID=Europe/London:20250408T150000
DTSTART;TZID=Europe/London:20250408T150000
SEQUENCE:1
STATUS:CANCELLED
ORGANIZER:mailto:boss@example.org
ATTENDEE:mailto:harriet@northquay.co
END:VEVENT`
	w.e.deliverFrom(inviteMail("boss@example.org", "harriet@northquay.co", "Canceled: one", "CANCEL", vcal("CANCEL", one)), "boss@example.org", "harriet@northquay.co")
	eventually(t, "occurrence removed", func() bool {
		r := d.report("/dav/calendars/"+d.id.String()+"/default/", "1", calQuery("VEVENT", "20250408T000000Z", "20250409T000000Z"))
		return len(parseMS(t, r.want(207)).Responses) == 0
	})
	all := strings.Replace(one, "RECURRENCE-ID;TZID=Europe/London:20250408T150000\n", "", 1)
	w.e.deliverFrom(inviteMail("boss@example.org", "harriet@northquay.co", "Canceled: Supplier review", "CANCEL", vcal("CANCEL", all)), "boss@example.org", "harriet@northquay.co")
	cancelMsg := w.messageID("inbox", "Canceled: Supplier review")
	eventually(t, "series cancelled", func() bool {
		found, _ := w.e.cals.FindUID(ctx, tenantID, &w.ownerID, "abc123@google.com")
		return len(found) == 1 && strings.Contains(found[0].Object.ICS, "STATUS:CANCELLED")
	})
	w.owner.get("/mail/messages/" + cancelMsg + "/invitation").want(200).decode(&view)
	if !view.Cancelled || view.Method != "CANCEL" {
		t.Errorf("cancel card: %+v", view)
	}
	w.owner.post("/mail/messages/"+cancelMsg+"/invitation", map[string]string{"status": "ACCEPTED"}).wantError(409, "not_a_request")

	// A message without an invitation, and someone without access.
	w.e.deliverFrom("From: a@example.org\r\nTo: harriet@northquay.co\r\nSubject: Plain\r\n\r\nHello\r\n", "a@example.org", "harriet@northquay.co")
	plain := w.messageID("inbox", "Plain")
	w.owner.get("/mail/messages/"+plain+"/invitation").wantError(404, "no_invitation")
	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get("/mail/messages/" + msg + "/invitation").want(404)
	staff.post("/mail/messages/"+msg+"/invitation", map[string]string{"status": "ACCEPTED"}).want(404)
}

func TestBlockedSenders(t *testing.T) {
	w := newJMAPWorld(t)
	base := "/mail/mailboxes/" + w.account + "/blocked"
	w.owner.post(base, map[string]string{"address": "not an address"}).wantError(400, "invalid_address")
	var dom, one struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}
	w.owner.post(base, map[string]string{"address": "Example.NET"}).want(200).decode(&dom)
	w.owner.post(base, map[string]string{"address": "Pest <Pest@Example.com>"}).want(200).decode(&one)
	if dom.Address != "@example.net" || one.Address != "pest@example.com" {
		t.Fatalf("stored %q %q", dom.Address, one.Address)
	}
	var list []map[string]any
	w.owner.get(base).want(200).decode(&list)
	if len(list) != 2 {
		t.Fatalf("list: %v", list)
	}

	w.e.deliverFrom("From: x@example.net\r\nTo: harriet@northquay.co\r\nSubject: Blocked domain\r\n\r\nHi\r\n", "x@example.net", "harriet@northquay.co")
	w.e.deliverFrom("From: pest@example.com\r\nTo: harriet@northquay.co\r\nSubject: Blocked person\r\n\r\nHi\r\n", "pest@example.com", "harriet@northquay.co")
	w.e.deliverFrom("From: friend@example.com\r\nTo: harriet@northquay.co\r\nSubject: Friend\r\n\r\nHi\r\n", "friend@example.com", "harriet@northquay.co")
	w.messageID("junk", "Blocked domain")
	w.messageID("junk", "Blocked person")
	w.messageID("inbox", "Friend")

	staff, _ := w.e.member(w.owner, "staff@northquay.co", "member")
	staff.get(base).want(404)
	staff.do("DELETE", base+"/"+dom.ID, nil).want(404)
	w.owner.do("DELETE", base+"/"+dom.ID, nil).want(204)
	w.owner.do("DELETE", base+"/"+dom.ID, nil).want(404)
	w.e.deliverFrom("From: x@example.net\r\nTo: harriet@northquay.co\r\nSubject: Unblocked\r\n\r\nHi\r\n", "x@example.net", "harriet@northquay.co")
	w.messageID("inbox", "Unblocked")
}
