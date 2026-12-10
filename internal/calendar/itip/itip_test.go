package itip

import (
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

var now = time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)

func obj(t *testing.T, body string) *ics.Object {
	t.Helper()
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\r\n") + "\r\nEND:VCALENDAR\r\n"
	o, err := ics.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

const meeting = `BEGIN:VEVENT
UID:m1
DTSTAMP:20250301T000000Z
DTSTART;TZID=Europe/Berlin:20250310T090000
DTEND;TZID=Europe/Berlin:20250310T100000
SUMMARY:Planning
SEQUENCE:0
ORGANIZER;CN=Harriet:mailto:harriet@northquay.co
ATTENDEE;CN=Harriet;PARTSTAT=ACCEPTED:mailto:harriet@northquay.co
ATTENDEE;CN=Guest;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:guest@example.org
ATTENDEE;SCHEDULE-AGENT=CLIENT:mailto:self-managed@example.org
%EXTRA%
BEGIN:VALARM
ACTION:DISPLAY
TRIGGER:-PT10M
END:VALARM
END:VEVENT`

func meetingWith(t *testing.T, extra string, repl ...string) *ics.Object {
	s := strings.Replace(meeting, "%EXTRA%", extra, 1)
	if extra == "" {
		s = strings.Replace(meeting, "%EXTRA%\n", "", 1)
	}
	for i := 0; i+1 < len(repl); i += 2 {
		s = strings.Replace(s, repl[i], repl[i+1], 1)
	}
	return obj(t, s)
}

var organizer = []string{"owner@northquay.co", "harriet@northquay.co"}

func TestOrganizerRequestAndUpdates(t *testing.T) {
	created := meetingWith(t, "")
	msgs := Outgoing(nil, created, organizer, now)
	if len(msgs) != 1 || msgs[0].Method != Request || strings.Join(msgs[0].To, ",") != "guest@example.org" {
		t.Fatalf("create: %+v", msgs)
	}
	m := msgs[0]
	if m.From != "harriet@northquay.co" || m.FromName != "Harriet" || m.Subject != "Invitation: Planning" {
		t.Errorf("headers: %+v", m)
	}
	body := string(m.ICS)
	for _, want := range []string{"METHOD:REQUEST", "UID:m1", "DTSTAMP:20250301T120000Z"} {
		if !strings.Contains(body, want) {
			t.Errorf("request lacks %q:\n%s", want, body)
		}
	}
	for _, not := range []string{"VALARM", "SCHEDULE-AGENT"} {
		if strings.Contains(body, not) {
			t.Errorf("request has %q", not)
		}
	}
	if !strings.Contains(m.Text, "Mon, 10 Mar 2025 09:00 – 10:00 (Europe/Berlin)") {
		t.Errorf("text: %s", m.Text)
	}

	// Only the alarm changed: nothing to tell.
	if got := Outgoing(created, meetingWith(t, "", "TRIGGER:-PT10M", "TRIGGER:-PT30M"), organizer, now); len(got) != 0 {
		t.Errorf("alarm change sent %+v", got)
	}
	// Moved: everyone hears.
	moved := meetingWith(t, "", "T090000", "T110000", "T100000", "T120000", "SEQUENCE:0", "SEQUENCE:1")
	got := Outgoing(created, moved, organizer, now)
	if len(got) != 1 || got[0].Subject != "Updated invitation: Planning" || len(got[0].To) != 1 {
		t.Fatalf("move: %+v", got)
	}
	// An attendee added: only they get the invitation.
	added := meetingWith(t, "ATTENDEE:mailto:new@example.org")
	got = Outgoing(created, added, organizer, now)
	if len(got) != 1 || got[0].Method != Request || strings.Join(got[0].To, ",") != "new@example.org" {
		t.Fatalf("add: %+v", got)
	}
	// Removed: they get a cancellation addressed to them only.
	got = Outgoing(added, created, organizer, now)
	if len(got) != 1 || got[0].Method != Cancel || strings.Join(got[0].To, ",") != "new@example.org" {
		t.Fatalf("remove: %+v", got)
	}
	if c := string(got[0].ICS); strings.Contains(c, "guest@example.org") || !strings.Contains(c, "STATUS:CANCELLED") {
		t.Errorf("cancel to the removed attendee:\n%s", c)
	}
	// Deleted: a cancellation with a higher sequence.
	got = Outgoing(moved, nil, organizer, now)
	if len(got) != 1 || got[0].Method != Cancel || !strings.Contains(string(got[0].ICS), "SEQUENCE:2") {
		t.Fatalf("delete: %+v", got)
	}
	// Cancelled by status, then deleted: one cancellation only.
	off := meetingWith(t, "STATUS:CANCELLED")
	if got := Outgoing(created, off, organizer, now); len(got) != 1 || got[0].Method != Cancel {
		t.Fatalf("status cancel: %+v", got)
	}
	if got := Outgoing(off, nil, organizer, now); len(got) != 0 {
		t.Fatalf("delete after cancel: %+v", got)
	}
}

func TestAttendeeReplies(t *testing.T) {
	guest := []string{"guest@example.org"}
	invited := meetingWith(t, "")
	if got := Outgoing(nil, invited, guest, now); len(got) != 0 {
		t.Fatalf("storing an unanswered invitation sent %+v", got)
	}
	accepted := meetingWith(t, "", "PARTSTAT=NEEDS-ACTION;RSVP=TRUE", "PARTSTAT=ACCEPTED")
	got := Outgoing(invited, accepted, guest, now)
	if len(got) != 1 || got[0].Method != Reply || strings.Join(got[0].To, ",") != "harriet@northquay.co" || got[0].Subject != "Accepted: Planning" {
		t.Fatalf("accept: %+v", got)
	}
	r := string(got[0].ICS)
	if strings.Count(r, "ATTENDEE") != 1 || !strings.Contains(r, "PARTSTAT=ACCEPTED") || !strings.Contains(r, "METHOD:REPLY") || strings.Contains(r, "VALARM") {
		t.Errorf("reply:\n%s", r)
	}
	if got := Outgoing(accepted, accepted, guest, now); len(got) != 0 {
		t.Errorf("no change sent %+v", got)
	}
	got = Outgoing(accepted, nil, guest, now)
	if len(got) != 1 || !strings.Contains(string(got[0].ICS), "PARTSTAT=DECLINED") {
		t.Fatalf("delete declines: %+v", got)
	}
	// Someone else's event without an organizer, or one the client
	// schedules itself: nothing.
	if got := Outgoing(nil, obj(t, "BEGIN:VEVENT\nUID:x\nDTSTART:20250101T100000Z\nEND:VEVENT"), guest, now); got != nil {
		t.Errorf("no organizer: %+v", got)
	}
	client := meetingWith(t, "", "ORGANIZER;CN=Harriet:", "ORGANIZER;CN=Harriet;SCHEDULE-AGENT=CLIENT:")
	if got := Outgoing(nil, client, organizer, now); got != nil {
		t.Errorf("client scheduling: %+v", got)
	}
}

func TestOccurrenceReply(t *testing.T) {
	series := `BEGIN:VEVENT
UID:s1
DTSTART:20250310T090000Z
RRULE:FREQ=WEEKLY;COUNT=4
SUMMARY:Weekly
ORGANIZER:mailto:boss@example.org
ATTENDEE;PARTSTAT=ACCEPTED:mailto:harriet@northquay.co
END:VEVENT
BEGIN:VEVENT
UID:s1
RECURRENCE-ID:20250317T090000Z
DTSTART:20250317T100000Z
SUMMARY:Weekly
ORGANIZER:mailto:boss@example.org
ATTENDEE;PARTSTAT=%S%:mailto:harriet@northquay.co
END:VEVENT`
	before := obj(t, strings.Replace(series, "%S%", "ACCEPTED", 1))
	after := obj(t, strings.Replace(series, "%S%", "DECLINED", 1))
	got := Outgoing(before, after, organizer, now)
	if len(got) != 1 || got[0].Subject != "Declined: Weekly" {
		t.Fatalf("%+v", got)
	}
	r := string(got[0].ICS)
	if strings.Count(r, "BEGIN:VEVENT") != 1 || !strings.Contains(r, "RECURRENCE-ID:20250317T090000Z") {
		t.Errorf("only the occurrence answers:\n%s", r)
	}
}

func TestMergeAndCancel(t *testing.T) {
	stored := meetingWith(t, "", "PARTSTAT=NEEDS-ACTION;RSVP=TRUE", "PARTSTAT=TENTATIVE")
	again := meetingWith(t, "", "SUMMARY:Planning", "SUMMARY:Planning (room 2)")
	merged, err := ics.FromCalendar(merge(stored, again, "guest@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if statusFor(merged, "guest@example.org")[""] != Tentative || merged.Summary != "Planning (room 2)" {
		t.Errorf("same sequence keeps the answer: %v %q", statusFor(merged, "guest@example.org"), merged.Summary)
	}
	bumped := meetingWith(t, "", "SEQUENCE:0", "SEQUENCE:3")
	merged, _ = ics.FromCalendar(merge(stored, bumped, "guest@example.org"))
	if statusFor(merged, "guest@example.org")[""] != NeedsAction {
		t.Errorf("a new version asks again: %v", statusFor(merged, "guest@example.org"))
	}
	if !newer(bumped, stored) || newer(stored, bumped) {
		t.Error("newer")
	}

	series := obj(t, "BEGIN:VEVENT\nUID:s2\nDTSTART;TZID=Europe/Berlin:20250310T090000\nRRULE:FREQ=DAILY;COUNT=3\nSUMMARY:Daily\nEND:VEVENT")
	one := obj(t, "BEGIN:VEVENT\nUID:s2\nRECURRENCE-ID;TZID=Europe/Berlin:20250311T090000\nDTSTART;TZID=Europe/Berlin:20250311T090000\nSEQUENCE:2\nSTATUS:CANCELLED\nEND:VEVENT")
	out, _ := ics.FromCalendar(cancelIn(series, one))
	inst, err := out.Expand(time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil || len(inst) != 2 {
		t.Fatalf("one occurrence cancelled: %d %v", len(inst), err)
	}
	whole := obj(t, "BEGIN:VEVENT\nUID:s2\nDTSTART;TZID=Europe/Berlin:20250310T090000\nSTATUS:CANCELLED\nEND:VEVENT")
	out, _ = ics.FromCalendar(cancelIn(series, whole))
	if !cancelled(out) {
		t.Error("whole series cancelled")
	}
}

func TestFind(t *testing.T) {
	inv := []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:f\r\nDTSTART:20250101T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	plain := []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:f\r\nDTSTART:20250101T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if Find([]Part{{ContentType: "text/calendar", Data: plain}}) != nil {
		t.Error("a calendar without METHOD is not scheduling")
	}
	if o := Find([]Part{{ContentType: "image/png"}, {ContentType: "application/octet-stream", Filename: "invite.ICS", Data: inv}}); o == nil || o.Method != Request {
		t.Error("found by file name")
	}
	if objectName("a/b@c") == objectName("a/b@d") || !strings.HasSuffix(objectName("x"), ".ics") {
		t.Error("objectName")
	}
}

func TestWhenFormat(t *testing.T) {
	d := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)
	if got := When(ics.When{T: d, AllDay: true}, d.AddDate(0, 0, 1)); got != "Thu, 1 May 2025 (all day)" {
		t.Error(got)
	}
	if got := When(ics.When{T: d, AllDay: true}, d.AddDate(0, 0, 3)); got != "Thu, 1 May 2025 – Sat, 3 May 2025" {
		t.Error(got)
	}
	ny, _ := time.LoadLocation("America/New_York")
	s := time.Date(2025, 5, 1, 22, 0, 0, 0, ny)
	if got := When(ics.When{T: s}, s.Add(4*time.Hour)); got != "Thu, 1 May 2025 22:00 – Fri, 2 May 2025 02:00 (America/New_York)" {
		t.Error(got)
	}
}
