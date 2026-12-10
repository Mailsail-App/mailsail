package calendar

import (
	"strings"
	"testing"
)

func TestFeedURL(t *testing.T) {
	for in, want := range map[string]string{
		"webcal://example.org/a.ics#x":  "https://example.org/a.ics",
		" https://example.org/b.ics ":   "https://example.org/b.ics",
		"http://example.org/c.ics?k=v":  "http://example.org/c.ics?k=v",
		"WEBCALS://Example.org/d.ics":   "https://Example.org/d.ics",
		"ftp://example.org/a.ics":       "",
		"https://user:pw@example.org/a": "",
		"example.org/a.ics":             "",
		"file:///etc/passwd":            "",
	} {
		got, err := FeedURL(in)
		if want == "" && err == nil || want != "" && got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func TestSplitFeed(t *testing.T) {
	feed := strings.ReplaceAll(`BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VTIMEZONE
TZID:Asia/Shanghai
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0800
TZOFFSETTO:+0800
END:STANDARD
END:VTIMEZONE
BEGIN:VTIMEZONE
TZID:Unused/Zone
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0100
TZOFFSETTO:+0100
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:a
DTSTART;VALUE=DATE:20250501
SUMMARY:All day
END:VEVENT
BEGIN:VEVENT
UID:b
DTSTART;TZID=Asia/Shanghai:20250505T093000
RRULE:FREQ=DAILY;COUNT=5
END:VEVENT
BEGIN:VEVENT
UID:b
RECURRENCE-ID;TZID=Asia/Shanghai:20250507T093000
DTSTART;TZID=Asia/Shanghai:20250507T110000
END:VEVENT
BEGIN:VEVENT
DTSTART:20250101T000000Z
SUMMARY:no UID
END:VEVENT
BEGIN:VEVENT
UID:c
DTSTART:not-a-date
END:VEVENT
END:VCALENDAR
`, "\n", "\r\n")
	objs, err := splitFeed([]byte(feed))
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("objects: %d", len(objs))
	}
	for _, o := range objs {
		s := string(o.data)
		if o.parsed.UID == "b" && (!strings.Contains(s, "TZID:Asia/Shanghai") || strings.Count(s, "BEGIN:VEVENT") != 2) {
			t.Errorf("b:\n%s", s)
		}
		if strings.Contains(s, "Unused/Zone") || o.parsed.UID == "a" && strings.Contains(s, "VTIMEZONE") {
			t.Errorf("unused zone copied:\n%s", s)
		}
	}
	if _, err := splitFeed([]byte("<html>")); err == nil {
		t.Error("html accepted")
	}
}
