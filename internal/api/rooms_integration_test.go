//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/calendar"
)

func roomEvent(uid, summary string, start time.Time, attendees ...string) string {
	const f = "20060102T150405Z"
	var b strings.Builder
	b.WriteString("BEGIN:VEVENT\nUID:" + uid + "\nDTSTAMP:20250301T000000Z\nDTSTART:" + start.Format(f) +
		"\nDTEND:" + start.Add(time.Hour).Format(f) + "\nSUMMARY:" + summary + "\nSEQUENCE:0\nORGANIZER;CN=Harriet Chen:mailto:harriet@northquay.co\n" +
		"ATTENDEE;CN=Harriet Chen;PARTSTAT=ACCEPTED:mailto:harriet@northquay.co\n")
	for _, a := range attendees {
		b.WriteString("ATTENDEE;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:" + a + "\n")
	}
	b.WriteString("END:VEVENT")
	return b.String()
}

func TestRooms(t *testing.T) {
	w := newJMAPWorld(t)
	owner := w.owner

	// Adding rooms: the address must be free and on a workspace domain.
	var room calendar.Room
	owner.post("/admin/rooms", map[string]any{"name": "Boardroom", "address": "Boardroom@northquay.co", "capacity": 12, "location": "3rd floor"}).want(200).decode(&room)
	if room.Address != "boardroom@northquay.co" || room.Capacity != 12 {
		t.Fatalf("room: %+v", room)
	}
	owner.post("/admin/rooms", map[string]any{"name": "Elsewhere", "address": "x@nowhere.example"}).wantError(400, "unknown_domain")
	owner.post("/admin/rooms", map[string]any{"name": "Taken", "address": "harriet@northquay.co"}).wantError(409, "address_taken")
	owner.post("/admin/rooms", map[string]any{"name": "Twice", "address": "boardroom@northquay.co"}).wantError(409, "address_taken")
	owner.post("/admin/rooms", map[string]any{"name": "", "address": "a@northquay.co"}).wantError(400, "invalid_name")
	var list []calendar.Room
	owner.get("/calendar/rooms").want(200).decode(&list)
	if len(list) != 1 || list[0].Name != "Boardroom" {
		t.Fatalf("rooms: %+v", list)
	}

	d := w.e.davFor(owner, "owner@northquay.co", "Apple")
	base := "/dav/calendars/" + d.id.String() + "/default/"
	start := time.Now().UTC().Truncate(time.Hour).Add(48 * time.Hour)
	// roomSays is the room's PARTSTAT line in a stored event.
	roomSays := func(path, status string) bool {
		body := strings.ReplaceAll(d.do("GET", path, nil, "").want(200).Body, "\r\n ", "")
		for _, line := range strings.Split(body, "\r\n") {
			if strings.HasSuffix(line, "mailto:boardroom@northquay.co") {
				return strings.Contains(line, "PARTSTAT="+status)
			}
		}
		return false
	}

	// Inviting the room books it, and its answer lands on the event.
	d.put(base+"review.ics", "text/calendar", vcal("", roomEvent("review-1", "Review", start, "boardroom@northquay.co", "guest@example.org")), nil).want(201)
	eventually(t, "room accepted", func() bool {
		return roomSays(base+"review.ics", "ACCEPTED")
	})
	eventually(t, "guest invited", func() bool {
		return w.relayedTo("guest@example.org", "Subject: Invitation: Review") != nil
	})
	if m := w.relayedTo("boardroom@northquay.co"); m != nil {
		t.Errorf("an invitation was mailed to the room")
	}

	// Free/busy shows the room and the organizer busy, with times only.
	var fb []calendar.Availability
	resp := owner.post("/calendar/free-busy", map[string]any{"emails": []string{"boardroom@northquay.co", "harriet@northquay.co", "guest@example.org"},
		"from": start.Add(-24 * time.Hour), "to": start.Add(24 * time.Hour)}).want(200)
	if strings.Contains(string(resp.Body), "Review") {
		t.Errorf("free/busy leaks the event: %s", resp.Body)
	}
	resp.decode(&fb)
	if len(fb) != 3 || fb[0].Kind != "room" || fb[0].Name != "Boardroom" || fb[1].Kind != "person" || fb[2].Kind != "unknown" {
		t.Fatalf("free/busy: %+v", fb)
	}
	for _, a := range fb[:2] {
		if len(a.Busy) != 1 || !a.Busy[0].Start.Equal(start) || !a.Busy[0].End.Equal(start.Add(time.Hour)) {
			t.Errorf("%s busy %+v, want %s for an hour", a.Email, a.Busy, start)
		}
	}
	if len(fb[2].Busy) != 0 {
		t.Errorf("an outside address has busy times: %+v", fb[2].Busy)
	}
	owner.post("/calendar/free-busy", map[string]any{"emails": []string{"harriet@northquay.co"}, "from": start, "to": start.Add(90 * 24 * time.Hour)}).wantError(400, "invalid_time_range")

	// A clashing event is declined; one right after is fine.
	d.put(base+"clash.ics", "text/calendar", vcal("", roomEvent("clash-1", "Clash", start.Add(30*time.Minute), "boardroom@northquay.co")), nil).want(201)
	eventually(t, "room declined", func() bool {
		return roomSays(base+"clash.ics", "DECLINED")
	})
	d.put(base+"after.ics", "text/calendar", vcal("", roomEvent("after-1", "After", start.Add(time.Hour), "boardroom@northquay.co")), nil).want(201)
	eventually(t, "room accepted after", func() bool {
		return roomSays(base+"after.ics", "ACCEPTED")
	})

	// Cancelling frees the room: the declined clash never held it.
	d.do("DELETE", base+"review.ics", nil, "").want(204)
	eventually(t, "room freed", func() bool {
		var got []calendar.Availability
		owner.post("/calendar/free-busy", map[string]any{"emails": []string{"boardroom@northquay.co"}, "from": start, "to": start.Add(time.Hour)}).want(200).decode(&got)
		return len(got) == 1 && len(got[0].Busy) == 0
	})

	// Deleting the room drops it and its bookings.
	owner.do("DELETE", "/admin/rooms/"+room.ID.String(), nil).want(204)
	owner.get("/calendar/rooms").want(200).decode(&list)
	if len(list) != 0 {
		t.Errorf("room still listed after delete")
	}
}
