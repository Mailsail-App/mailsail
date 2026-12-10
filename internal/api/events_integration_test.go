//go:build integration

package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

type eventJSON struct {
	CalendarID   string    `json:"calendar_id"`
	Name         string    `json:"name"`
	UID          string    `json:"uid"`
	RecurrenceID string    `json:"recurrence_id"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	AllDay       bool      `json:"all_day"`
	TimeZone     string    `json:"time_zone"`
	Summary      string    `json:"summary"`
	Recurring    bool      `json:"recurring"`
	RRule        string    `json:"rrule"`
	Alarms       []int     `json:"alarms"`
	Organizer    *struct {
		Email string `json:"email"`
	} `json:"organizer"`
	Attendees []struct {
		Email  string `json:"email"`
		Status string `json:"status"`
	} `json:"attendees"`
}

func (w *jmapWorld) events(from, to string) []eventJSON {
	w.e.t.Helper()
	var list []eventJSON
	w.owner.get("/calendars/events?from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(to)).want(200).decode(&list)
	return list
}

func (w *jmapWorld) defaultCalendar() string {
	w.e.t.Helper()
	var cals []struct {
		ID        string `json:"id"`
		IsDefault bool   `json:"is_default"`
	}
	w.owner.get("/calendars").want(200).decode(&cals)
	for _, c := range cals {
		if c.IsDefault {
			return c.ID
		}
	}
	w.e.t.Fatal("no default calendar")
	return ""
}

func TestEventsAPI(t *testing.T) {
	w := newJMAPWorld(t)
	cal := w.defaultCalendar()
	d := w.e.davFor(w.owner, "owner@northquay.co", "Apple")

	// Sharing with a workspace member by the email they sign in with.
	ana, anaUser := w.e.member(w.owner, "ana@northquay.co", "member")
	w.owner.post("/calendars/"+cal+"/shares", map[string]any{"email": "Ana@northquay.co", "access": "read"}).want(204)
	var shares []struct {
		UserID string `json:"user_id"`
		Access string `json:"access"`
	}
	w.owner.get("/calendars/" + cal + "/shares").want(200).decode(&shares)
	if len(shares) != 1 || shares[0].UserID != anaUser.ID.String() || shares[0].Access != "read" {
		t.Fatalf("shares: %+v", shares)
	}
	w.owner.post("/calendars/"+cal+"/shares", map[string]any{"email": "nobody@northquay.co", "access": "read"}).wantError(404, "unknown_member")
	w.owner.post("/calendars/"+cal+"/shares", map[string]any{"email": "owner@northquay.co", "access": "read"}).wantError(400, "share_with_self")
	ana.post("/calendars/"+cal+"/shares", map[string]any{"email": "owner@northquay.co", "access": "write"}).wantError(403, "forbidden")

	// Weekly in New York across the start of daylight saving time.
	var ev eventJSON
	w.owner.post("/calendars/"+cal+"/events", map[string]any{
		"summary": "Sync", "start": "2025-03-03T09:00:00-05:00", "end": "2025-03-03T09:30:00-05:00",
		"time_zone": "America/New_York", "rrule": "FREQ=WEEKLY;COUNT=3", "alarms": []int{15},
	}).want(200).decode(&ev)
	if !ev.Recurring || ev.RRule != "FREQ=WEEKLY;COUNT=3" || ev.TimeZone != "America/New_York" || len(ev.Alarms) != 1 || ev.Alarms[0] != 15 {
		t.Fatalf("created: %+v", ev)
	}
	list := w.events("2025-03-01T00:00:00Z", "2025-04-01T00:00:00Z")
	want := []string{"2025-03-03T14:00:00Z", "2025-03-10T13:00:00Z", "2025-03-17T13:00:00Z"}
	if len(list) != 3 {
		t.Fatalf("occurrences: %+v", list)
	}
	for i, e := range list {
		if got := e.Start.UTC().Format(time.RFC3339); got != want[i] || e.End.Sub(e.Start) != 30*time.Minute {
			t.Errorf("occurrence %d: %s (%v)", i, got, e.End.Sub(e.Start))
		}
	}
	if list[1].RecurrenceID != "20250310T130000Z" {
		t.Fatalf("recurrence id %q", list[1].RecurrenceID)
	}

	// Move one occurrence; CalDAV clients see it as an override in the
	// event's own zone.
	path := "/calendars/" + cal + "/events/" + url.PathEscape(ev.Name)
	w.owner.do("PATCH", path+"?recurrence_id=20250310T130000Z", map[string]any{
		"summary": "Sync (moved)", "start": "2025-03-10T11:00:00-04:00", "end": "2025-03-10T11:30:00-04:00", "time_zone": "America/New_York",
	}).want(200).decode(&ev)
	if ev.Summary != "Sync (moved)" || ev.RecurrenceID != "20250310T130000Z" {
		t.Errorf("moved: %+v", ev)
	}
	list = w.events("2025-03-01T00:00:00Z", "2025-04-01T00:00:00Z")
	if len(list) != 3 || list[1].Start.UTC().Format(time.RFC3339) != "2025-03-10T15:00:00Z" || list[1].Summary != "Sync (moved)" || list[2].Summary != "Sync" {
		t.Fatalf("after moving one: %+v", list)
	}
	body := strings.ReplaceAll(d.do("GET", "/dav/calendars/"+d.id.String()+"/default/"+ev.Name, nil, "").want(200).Body, "\r\n", "\n")
	if !strings.Contains(body, "RECURRENCE-ID;TZID=America/New_York:20250310T090000") {
		t.Errorf("override:\n%s", body)
	}
	// Delete another; then the whole series.
	w.owner.do("DELETE", path+"?recurrence_id=20250317T130000Z", nil).want(204)
	if list = w.events("2025-03-01T00:00:00Z", "2025-04-01T00:00:00Z"); len(list) != 2 {
		t.Fatalf("after deleting one: %d", len(list))
	}
	w.owner.do("PATCH", path, map[string]any{
		"summary": "Sync", "start": "2025-03-03T09:00:00-05:00", "end": "2025-03-03T10:00:00-05:00", "time_zone": "America/New_York", "rrule": "FREQ=WEEKLY;COUNT=3",
	}).want(200)
	if list = w.events("2025-03-01T00:00:00Z", "2025-04-01T00:00:00Z"); len(list) != 2 || list[0].End.Sub(list[0].Start) != time.Hour || len(list[0].Alarms) != 1 {
		t.Fatalf("after changing the series: %+v", list)
	}
	w.owner.do("DELETE", path, nil).want(204)
	if list = w.events("2025-03-01T00:00:00Z", "2025-04-01T00:00:00Z"); len(list) != 0 {
		t.Fatalf("after deleting the series: %d", len(list))
	}

	// All day.
	w.owner.post("/calendars/"+cal+"/events", map[string]any{"summary": "Offsite", "start": "2025-03-20T00:00:00Z", "end": "2025-03-22T00:00:00Z", "all_day": true}).want(200)
	list = w.events("2025-03-19T00:00:00Z", "2025-03-25T00:00:00Z")
	if len(list) != 1 || !list[0].AllDay || list[0].Start.Format("2006-01-02") != "2025-03-20" || list[0].End.Format("2006-01-02") != "2025-03-22" {
		t.Fatalf("all day: %+v", list)
	}

	// With attendees: invitations from the user's mailbox.
	w.owner.post("/calendars/"+cal+"/events", map[string]any{
		"summary": "Review", "start": "2025-04-01T10:00:00Z", "end": "2025-04-01T11:00:00Z",
		"attendees": []map[string]string{{"email": "Guest@Example.org", "name": "Guest"}},
	}).want(200).decode(&ev)
	if ev.Organizer == nil || ev.Organizer.Email != "harriet@northquay.co" || len(ev.Attendees) != 2 || ev.Attendees[1].Status != "NEEDS-ACTION" {
		t.Fatalf("invitation event: %+v", ev)
	}
	eventually(t, "invitation", func() bool {
		return w.relayedTo("guest@example.org", "Subject: Invitation: Review", "METHOD:REQUEST") != nil
	})
	w.owner.post("/calendars/"+cal+"/events", map[string]any{"summary": "x", "start": "2025-04-01T10:00:00Z", "end": "2025-04-01T11:00:00Z",
		"attendees": []map[string]string{{"email": "g@example.org"}}, "organizer": "someone@else.example"}).wantError(400, "invalid_organizer")

	// Checks.
	w.owner.post("/calendars/"+cal+"/events", map[string]any{"start": "2025-04-01T10:00:00Z", "end": "2025-04-01T09:00:00Z"}).wantError(400, "invalid_time")
	w.owner.post("/calendars/"+cal+"/events", map[string]any{"start": "2025-04-01T10:00:00Z", "end": "2025-04-01T11:00:00Z", "rrule": "FREQ=SOMETIMES"}).wantError(400, "invalid_rrule")
	w.owner.post("/calendars/"+cal+"/events", map[string]any{"start": "2025-04-01T10:00:00Z", "end": "2025-04-01T11:00:00Z", "time_zone": "Mars/Base"}).wantError(400, "invalid_time_zone")
	w.owner.get("/calendars/events?from=2025-01-01T00:00:00Z&to=2027-01-01T00:00:00Z").wantError(400, "invalid_range")
	w.owner.do("PATCH", "/calendars/"+cal+"/events/missing.ics", map[string]any{"start": "2025-04-01T10:00:00Z", "end": "2025-04-01T11:00:00Z"}).want(404)
}

const googleICS = `BEGIN:VCALENDAR
PRODID:-//Google Inc//Google Calendar 70.9054//EN
VERSION:2.0
CALSCALE:GREGORIAN
METHOD:PUBLISH
X-WR-CALNAME:harriet@gmail.com
X-WR-TIMEZONE:Europe/Paris
BEGIN:VTIMEZONE
TZID:Europe/Paris
X-LIC-LOCATION:Europe/Paris
BEGIN:DAYLIGHT
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
TZNAME:CEST
DTSTART:19700329T020000
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU
END:DAYLIGHT
BEGIN:STANDARD
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
TZNAME:CET
DTSTART:19701025T030000
RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
DTSTART;TZID=Europe/Paris:20250602T090000
DTEND;TZID=Europe/Paris:20250602T100000
RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=4
DTSTAMP:20250501T000000Z
UID:5abc@google.com
CREATED:20250101T000000Z
LAST-MODIFIED:20250101T000000Z
SEQUENCE:0
STATUS:CONFIRMED
SUMMARY:Team meeting
TRANSP:OPAQUE
END:VEVENT
BEGIN:VEVENT
DTSTART;VALUE=DATE:20250614
DTEND;VALUE=DATE:20250615
DTSTAMP:20250501T000000Z
UID:6def@google.com
SUMMARY:Birthday
END:VEVENT
END:VCALENDAR`

const googleVCF = `BEGIN:VCARD
VERSION:3.0
FN:Ana Costa
N:Costa;Ana;;;
EMAIL;TYPE=INTERNET;TYPE=WORK:ana@costa.example
TEL;TYPE=CELL:+351 912 345 678
ORG:Costa & Filhos
NOTE:Met at the fair
END:VCARD
BEGIN:VCARD
VERSION:3.0
FN:Bo Li
N:Li;Bo;;;
EMAIL;TYPE=INTERNET;TYPE=HOME:bo@li.example
END:VCARD
`

func TestImportsAndContactsAPI(t *testing.T) {
	w := newJMAPWorld(t)
	cal := w.defaultCalendar()
	ics := []byte(strings.ReplaceAll(googleICS, "\n", "\r\n"))
	var res struct{ Created, Updated, Skipped int }
	w.owner.do("POST", "/calendars/"+cal+"/import", ics).want(200).decode(&res)
	if res.Created != 2 || res.Updated != 0 || res.Skipped != 0 {
		t.Fatalf("import: %+v", res)
	}
	w.owner.do("POST", "/calendars/"+cal+"/import", ics).want(200).decode(&res)
	if res.Created != 0 || res.Updated != 2 {
		t.Fatalf("second import: %+v", res)
	}
	list := w.events("2025-06-01T00:00:00Z", "2025-07-01T00:00:00Z")
	if len(list) != 5 || list[0].Start.UTC().Format(time.RFC3339) != "2025-06-02T07:00:00Z" {
		t.Fatalf("imported events: %+v", list)
	}
	w.owner.do("POST", "/calendars/"+cal+"/import", []byte("hello")).wantError(400, "invalid_calendar_data")
	if relayed := len(w.e.relay.messages()); relayed != 0 {
		t.Errorf("imports sent %d messages", relayed)
	}

	var books []struct {
		ID string `json:"id"`
	}
	w.owner.get("/addressbooks").want(200).decode(&books)
	book := "/addressbooks/" + books[0].ID
	vcf := []byte(strings.ReplaceAll(googleVCF, "\n", "\r\n"))
	w.owner.do("POST", book+"/import", vcf).want(200).decode(&res)
	if res.Created != 2 {
		t.Fatalf("vcf import: %+v", res)
	}
	w.owner.do("POST", book+"/import", vcf).want(200).decode(&res)
	if res.Created != 0 || res.Updated != 2 {
		t.Fatalf("vcf import again: %+v", res)
	}
	type personJSON struct {
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		Given    string `json:"given_name"`
		Family   string `json:"family_name"`
		Emails   []struct{ Value, Type string }
		Phones   []struct{ Value, Type string }
		Org      string `json:"org"`
		Note     string `json:"note"`
	}
	var people []personJSON
	w.owner.get(book + "/contacts").want(200).decode(&people)
	if len(people) != 2 || people[0].FullName != "Ana Costa" || people[0].Family != "Costa" || people[0].Emails[0].Value != "ana@costa.example" ||
		people[0].Emails[0].Type != "work" || people[0].Phones[0].Type != "cell" || people[0].Note != "Met at the fair" {
		t.Fatalf("people: %+v", people)
	}

	var p personJSON
	w.owner.post(book+"/contacts", map[string]any{"given_name": "Chen", "family_name": "Wei", "emails": []map[string]string{{"value": "chen@wei.example", "type": "work"}}}).
		want(200).decode(&p)
	if p.FullName != "Chen Wei" {
		t.Fatalf("created: %+v", p)
	}
	var sugg []struct{ Name, Email string }
	w.owner.get("/contacts/suggest?q=chen").want(200).decode(&sugg)
	if len(sugg) != 1 || sugg[0].Email != "chen@wei.example" {
		t.Fatalf("suggest: %+v", sugg)
	}
	w.owner.do("PATCH", book+"/contacts/"+url.PathEscape(p.Name), map[string]any{"full_name": "Wei Chen", "emails": []map[string]string{{"value": "wei@chen.example"}}, "org": "Wei Co"}).
		want(200).decode(&p)
	if p.FullName != "Wei Chen" || p.Org != "Wei Co" || len(p.Emails) != 1 {
		t.Fatalf("updated: %+v", p)
	}
	w.owner.post(book+"/contacts", map[string]any{"emails": []map[string]string{{"value": "not-an-address"}}}).wantError(400, "invalid_email")
	w.owner.post(book+"/contacts", map[string]any{}).wantError(400, "invalid_contact")
	w.owner.do("DELETE", book+"/contacts/"+url.PathEscape(p.Name), nil).want(204)
	w.owner.do("DELETE", book+"/contacts/"+url.PathEscape(p.Name), nil).want(404)

	// The imported contacts sync to CardDAV clients.
	d := w.e.davFor(w.owner, "owner@northquay.co", "DAVx5")
	ms := parseMS(t, d.propfind("/dav/addressbooks/"+d.id.String()+"/default/", "1", `<d:prop><d:getetag/></d:prop>`).want(207))
	if len(ms.Responses) != 3 { // the book and two contacts
		t.Errorf("CardDAV sees %d", len(ms.Responses))
	}
}
