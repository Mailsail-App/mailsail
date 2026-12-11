package export

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMergeCalendars(t *testing.T) {
	tz := "BEGIN:VTIMEZONE\r\nTZID:Europe/Paris\r\nBEGIN:STANDARD\r\nTZOFFSETTO:+0100\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n"
	a := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nMETHOD:PUBLISH\r\n" + tz + "BEGIN:VEVENT\r\nUID:a\r\nSUMMARY:Long line\r\n  continued\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	b := "BEGIN:VCALENDAR\nVERSION:2.0\n" + strings.ReplaceAll(tz, "\r\n", "\n") + "BEGIN:VTODO\nUID:b\nEND:VTODO\nEND:VCALENDAR\n"
	got := MergeCalendars("Work; team", []string{a, b})
	want := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Mailsail//Export//EN\r\nX-WR-CALNAME:Work\\; team\r\n" + tz +
		"BEGIN:VEVENT\r\nUID:a\r\nSUMMARY:Long line\r\n  continued\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
		"BEGIN:VTODO\r\nUID:b\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if got := MergeCalendars("", nil); got != "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Mailsail//Export//EN\r\nEND:VCALENDAR\r\n" {
		t.Errorf("empty: %q", got)
	}
}

func TestCleanAndPaths(t *testing.T) {
	for in, want := range map[string]string{"a/b": "a_b", "..": "_", "": "_", " Inbox ": "Inbox", "x\\y\n": "x_y"} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
	root, child := uuid.New(), uuid.New()
	nodes := map[uuid.UUID]node{root: {name: "Projects"}, child: {parent: &root, name: "2026/Q1"}}
	if got := pathOf(child, nodes); got != "Projects/2026_Q1" {
		t.Errorf("%q", got)
	}
}
