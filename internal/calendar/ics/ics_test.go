package ics

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func cal(body string) []byte {
	return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\r\n") + "\r\nEND:VCALENDAR\r\n")
}

func mustParse(t *testing.T, data []byte) *Object {
	t.Helper()
	o, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func starts(list []Instance) []string {
	var s []string
	for _, i := range list {
		s = append(s, i.Start.UTC().Format("2006-01-02T15:04Z"))
	}
	return s
}

func TestExpandAcrossDST(t *testing.T) {
	// Weekly at 09:00 New York, across the March DST change, with one
	// occurrence cancelled and one moved.
	o := mustParse(t, cal(`
BEGIN:VEVENT
UID:standup
DTSTAMP:20250101T000000Z
DTSTART;TZID=America/New_York:20250303T090000
DTEND;TZID=America/New_York:20250303T093000
RRULE:FREQ=WEEKLY;COUNT=4
EXDATE;TZID=America/New_York:20250317T090000
SUMMARY:Standup
END:VEVENT
BEGIN:VEVENT
UID:standup
DTSTAMP:20250101T000000Z
RECURRENCE-ID;TZID=America/New_York:20250324T090000
DTSTART;TZID=America/New_York:20250324T110000
DTEND;TZID=America/New_York:20250324T113000
SUMMARY:Standup (moved)
END:VEVENT`))
	got, err := o.Expand(time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2025-03-03T14:00Z", "2025-03-10T13:00Z", "2025-03-24T15:00Z"}
	if strings.Join(starts(got), " ") != strings.Join(want, " ") {
		t.Fatalf("%v", starts(got))
	}
	if !got[2].Override || got[2].RecurrenceID != "20250324T130000Z" || got[1].End.Sub(got[1].Start) != 30*time.Minute {
		t.Errorf("%+v", got[2])
	}
	first, last, err := o.Bounds(time.UTC)
	if err != nil || !first.Equal(time.Date(2025, 3, 3, 14, 0, 0, 0, time.UTC)) || !last.Equal(time.Date(2025, 3, 24, 15, 30, 0, 0, time.UTC)) {
		t.Errorf("bounds %v %v %v", first, last, err)
	}
}

func TestZones(t *testing.T) {
	for tzid, want := range map[string]string{
		"W. Europe Standard Time":               "2025-07-01T08:00Z",
		"/mozilla.org/20050126_1/Europe/Berlin": "2025-07-01T08:00Z",
		"Europe/Berlin":                         "2025-07-01T08:00Z",
		"Custom Zone":                           "2025-07-01T08:30Z", // from its VTIMEZONE
		"Nowhere/Unknown":                       "2025-07-01T10:00Z", // floating fallback: UTC
	} {
		o := mustParse(t, cal(`
BEGIN:VTIMEZONE
TZID:Custom Zone
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0130
TZOFFSETTO:+0130
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:z
DTSTART;TZID="`+tzid+`":20250701T100000
DURATION:PT1H
END:VEVENT`))
		got, err := o.Expand(time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 7, 2, 0, 0, 0, 0, time.UTC), time.UTC)
		if err != nil || len(got) != 1 || starts(got)[0] != want || got[0].End.Sub(got[0].Start) != time.Hour {
			t.Errorf("%s: %v %v", tzid, starts(got), err)
		}
	}
}

func TestAllDayAndEndless(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	o := mustParse(t, cal(`
BEGIN:VEVENT
UID:bday
DTSTART;VALUE=DATE:20200229
DTEND;VALUE=DATE:20200301
RRULE:FREQ=YEARLY
EXDATE;VALUE=DATE:20240229
SUMMARY:Leap day
END:VEVENT`))
	got, err := o.Expand(time.Date(2020, 1, 1, 0, 0, 0, 0, shanghai), time.Date(2029, 1, 1, 0, 0, 0, 0, shanghai), shanghai)
	// Years without Feb 29 are skipped and 2024 is excluded: 2020 and 2028.
	if err != nil || len(got) != 2 || got[0].Start.Year() != 2020 || got[1].Start.Year() != 2028 {
		t.Fatalf("%v %v", starts(got), err)
	}
	if !got[0].AllDay || got[0].End.Sub(got[0].Start) != 24*time.Hour || got[0].Start.Location() != shanghai {
		t.Errorf("%+v", got[0])
	}
	first, last, err := o.Bounds(time.UTC)
	if err != nil || first == nil || last != nil {
		t.Errorf("endless bounds: %v %v %v", first, last, err)
	}
	if !first.Equal(time.Date(2020, 2, 29, 0, 0, 0, 0, time.UTC).Add(-floatSlack)) {
		t.Errorf("first %v", first)
	}
}

func TestDateTimeExdateOnAllDay(t *testing.T) {
	o := mustParse(t, cal(`
BEGIN:VEVENT
UID:daily
DTSTART;VALUE=DATE:20250101
RRULE:FREQ=DAILY;UNTIL=20250105
EXDATE:20250103T000000Z
END:VEVENT`))
	got, _ := o.Expand(time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if len(got) != 4 || got[2].RecurrenceID != "20250104" {
		t.Errorf("%v", starts(got))
	}
}

func TestToDoAndOverridesOnly(t *testing.T) {
	o := mustParse(t, cal(`
BEGIN:VTODO
UID:t1
SUMMARY:File taxes
DUE:20250415T170000Z
END:VTODO`))
	if o.Component != "VTODO" || o.Summary != "File taxes" {
		t.Errorf("%+v", o)
	}
	if got, _ := o.Expand(time.Date(2025, 4, 15, 0, 0, 0, 0, time.UTC), time.Date(2025, 4, 16, 0, 0, 0, 0, time.UTC), time.UTC); len(got) != 1 {
		t.Errorf("due: %v", starts(got))
	}
	todo := mustParse(t, cal("BEGIN:VTODO\nUID:t2\nSUMMARY:Someday\nEND:VTODO"))
	if first, last, err := todo.Bounds(time.UTC); first != nil || last != nil || err != nil {
		t.Errorf("undated bounds %v %v", first, last)
	}

	// An invitation to one occurrence: no master.
	one := mustParse(t, cal(`
BEGIN:VEVENT
UID:series
RECURRENCE-ID:20250310T150000Z
DTSTART:20250310T160000Z
DTEND:20250310T170000Z
ORGANIZER;CN=Ana:mailto:Ana@Example.org
END:VEVENT`))
	if one.Master != nil || one.Organizer != "ana@example.org" {
		t.Errorf("%+v", one)
	}
	if got, _ := one.Expand(time.Date(2025, 3, 10, 0, 0, 0, 0, time.UTC), time.Date(2025, 3, 11, 0, 0, 0, 0, time.UTC), time.UTC); len(got) != 1 || got[0].RecurrenceID != "20250310T150000Z" {
		t.Errorf("%+v", got)
	}
}

func TestParseRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"no uid":       "BEGIN:VEVENT\nDTSTART:20250101T000000Z\nEND:VEVENT",
		"two uids":     "BEGIN:VEVENT\nUID:a\nEND:VEVENT\nBEGIN:VEVENT\nUID:b\nEND:VEVENT",
		"two masters":  "BEGIN:VEVENT\nUID:a\nEND:VEVENT\nBEGIN:VEVENT\nUID:a\nEND:VEVENT",
		"mixed kinds":  "BEGIN:VEVENT\nUID:a\nEND:VEVENT\nBEGIN:VTODO\nUID:a\nRECURRENCE-ID:20250101T000000Z\nEND:VTODO",
		"no component": "BEGIN:VTIMEZONE\nTZID:x\nEND:VTIMEZONE",
	} {
		if _, err := Parse(cal(body)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Parse([]byte("not a calendar")); !errors.Is(err, ErrInvalid) {
		t.Error("garbage accepted")
	}
	if _, err := Parse(append(cal("BEGIN:VEVENT\nUID:a\nEND:VEVENT"), cal("BEGIN:VEVENT\nUID:b\nEND:VEVENT")...)); !errors.Is(err, ErrInvalid) {
		t.Error("two calendars accepted")
	}
}

func TestParseOffset(t *testing.T) {
	for v, want := range map[string]int{"+0130": 5400, "-0500": -18000, "+013015": 5415, "0100": 0, "+01": 0} {
		if got, _ := parseOffset(v); got != want {
			t.Errorf("%s: %d", v, got)
		}
	}
}
