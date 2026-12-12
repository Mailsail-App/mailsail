//go:build integration

package api

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type bookingWorld struct {
	*jmapWorld
	mu  sync.Mutex
	now time.Time
	cal string
}

func (b *bookingWorld) clock() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.now
}

func (b *bookingWorld) advance(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = b.now.Add(d)
}

// newBookingWorld is a workspace whose owner offers "intro": 30 minutes,
// weekdays 09:00–12:00 New York time, 15 minutes after each meeting, two
// hours' notice. Its clock is Monday 2 March 2026, 06:50 in New York.
func newBookingWorld(t *testing.T) *bookingWorld {
	b := &bookingWorld{jmapWorld: newJMAPWorld(t), now: time.Date(2026, 3, 2, 11, 50, 0, 0, time.UTC)}
	b.e.booking.SetClock(b.clock)
	b.cal = b.defaultCalendar()
	b.owner.do("PUT", "/booking/page", map[string]string{"slug": "harriet"}).want(200)
	var days []map[string]any
	for d := 1; d <= 5; d++ {
		days = append(days, map[string]any{"day": d, "start": "09:00", "end": "12:00"})
	}
	b.owner.post("/booking/types", map[string]any{"slug": "intro", "name": "Intro call", "duration": 30, "time_zone": "America/New_York",
		"availability": days, "buffer_after": 15, "min_notice": 120, "max_days_ahead": 30, "enabled": true, "calendar_id": b.cal,
		"questions": []map[string]any{{"id": "topic", "label": "What would you like to talk about?", "required": true}}}).want(200)
	return b
}

type slotsJSON struct {
	Slots []time.Time `json:"slots"`
}

func (b *bookingWorld) slots(c *client, from, to string) []string {
	b.e.t.Helper()
	var s slotsJSON
	c.get("/public/booking/harriet/intro/slots?from=" + from + "&to=" + to).want(200).decode(&s)
	out := make([]string, len(s.Slots))
	for i, t := range s.Slots {
		out[i] = t.UTC().Format("01-02T15:04")
	}
	return out
}

func onDay(list []string, day string) []string {
	var out []string
	for _, s := range list {
		if strings.HasPrefix(s, day) {
			out = append(out, s[6:])
		}
	}
	return out
}

func same(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

// formToken opens the page and lets enough time pass to book.
func (b *bookingWorld) formToken(c *client) string {
	b.e.t.Helper()
	var pub struct {
		FormToken string `json:"form_token"`
		OwnerName string `json:"owner_name"`
	}
	c.get("/public/booking/harriet/intro").want(200).decode(&pub)
	b.advance(5 * time.Second)
	return pub.FormToken
}

type bookedJSON struct {
	ID        string    `json:"id"`
	Start     time.Time `json:"start"`
	Token     string    `json:"token"`
	ManageURL string    `json:"manage_url"`
}

func bookBody(start, token string) map[string]any {
	return map[string]any{"start": start, "name": "Ann Guest", "email": "ann@example.org", "time_zone": "Europe/London",
		"answers": map[string]string{"topic": "Pricing"}, "form_token": token}
}

func TestBookingSlots(t *testing.T) {
	b := newBookingWorld(t)
	v := b.e.client()

	// The visitor sees the page without signing in.
	var pub struct {
		Name      string `json:"name"`
		OwnerName string `json:"owner_name"`
		Duration  int    `json:"duration"`
		Questions []struct {
			ID string `json:"id"`
		} `json:"questions"`
	}
	v.get("/public/booking/harriet/intro").want(200).decode(&pub)
	if pub.Name != "Intro call" || pub.OwnerName != "Harriet Chen" || pub.Duration != 30 || len(pub.Questions) != 1 {
		t.Fatalf("page = %+v", pub)
	}
	v.get("/public/booking/harriet/nothing").wantError(404, "not_found")
	v.get("/public/booking/nobody/intro").wantError(404, "not_found")

	// Before DST (EST, UTC-5): 09:00 New York is 14:00 UTC; with two hours'
	// notice from 06:50 the whole Monday morning is open.
	week := b.slots(v, "2026-03-02T00:00:00Z", "2026-03-07T00:00:00Z")
	if got := onDay(week, "03-02"); !same(got, []string{"14:00", "14:30", "15:00", "15:30", "16:00", "16:30"}) {
		t.Fatalf("Monday = %v", got)
	}
	if len(week) != 30 {
		t.Fatalf("week has %d slots: %v", len(week), week)
	}
	// After the US switch to EDT (UTC-4) on 8 March, 09:00 is 13:00 UTC.
	next := b.slots(v, "2026-03-09T00:00:00Z", "2026-03-10T00:00:00Z")
	if !same(onDay(next, "03-09"), []string{"13:00", "13:30", "14:00", "14:30", "15:00", "15:30"}) {
		t.Fatalf("Monday after DST = %v", next)
	}
	// No weekend slots, and nothing past the 30 days people may book ahead.
	if got := b.slots(v, "2026-03-07T00:00:00Z", "2026-03-09T00:00:00Z"); len(got) != 0 {
		t.Fatalf("weekend = %v", got)
	}
	if got := b.slots(v, "2026-04-02T00:00:00Z", "2026-04-08T00:00:00Z"); len(got) != 0 {
		t.Fatalf("past the horizon = %v", got)
	}
	// Minimum notice: at 09:10 New York, the first slot is 11:30.
	b.advance(2*time.Hour + 20*time.Minute)
	if got := onDay(b.slots(v, "2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z"), "03-02"); !same(got, []string{"16:30"}) {
		t.Fatalf("Monday at 09:10 = %v", got)
	}

	// An event on Tuesday 10:00–10:30 New York (15:00–15:30 UTC) takes its
	// slot, and with 15 minutes after each meeting also the 09:30 one.
	b.owner.post("/calendars/"+b.cal+"/events", map[string]any{"summary": "Dentist", "start": "2026-03-03T15:00:00Z", "end": "2026-03-03T15:30:00Z",
		"time_zone": "America/New_York"}).want(200)
	if got := onDay(b.slots(v, "2026-03-03T00:00:00Z", "2026-03-04T00:00:00Z"), "03-03"); !same(got, []string{"14:00", "15:30", "16:00", "16:30"}) {
		t.Fatalf("Tuesday with an event = %v", got)
	}
	// A free (transparent) or canceled event does not block.
	b.owner.post("/calendars/"+b.cal+"/events", map[string]any{"summary": "Maybe", "start": "2026-03-04T14:00:00Z", "end": "2026-03-04T17:00:00Z",
		"status": "CANCELLED"}).want(200)
	if got := onDay(b.slots(v, "2026-03-04T00:00:00Z", "2026-03-05T00:00:00Z"), "03-04"); len(got) != 6 {
		t.Fatalf("Wednesday with a canceled event = %v", got)
	}
	// A weekly event blocks every week.
	b.owner.post("/calendars/"+b.cal+"/events", map[string]any{"summary": "Standup", "start": "2026-03-05T14:00:00Z", "end": "2026-03-05T15:00:00Z",
		"time_zone": "America/New_York", "rrule": "FREQ=WEEKLY"}).want(200)
	thursdays := b.slots(v, "2026-03-05T00:00:00Z", "2026-03-13T00:00:00Z")
	if got := onDay(thursdays, "03-05"); !same(got, []string{"15:00", "15:30", "16:00", "16:30"}) {
		t.Fatalf("Thursday with standup = %v", got)
	}
	// The next Thursday is in EDT: standup at 09:00 New York is 13:00 UTC.
	if got := onDay(thursdays, "03-12"); !same(got, []string{"14:00", "14:30", "15:00", "15:30"}) {
		t.Fatalf("Thursday after DST with standup = %v", got)
	}

	// The owner can change the type: in Berlin, with 45-minute steps.
	var page struct {
		Slug  string `json:"slug"`
		Base  string `json:"base"`
		Types []struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"types"`
	}
	b.owner.get("/booking").want(200).decode(&page)
	if page.Slug != "harriet" || len(page.Types) != 1 || page.Types[0].URL != testOrigin+"/book/harriet/intro" {
		t.Fatalf("booking page = %+v", page)
	}
	b.owner.do("PUT", "/booking/types/"+page.Types[0].ID, map[string]any{"slug": "intro", "name": "Intro call", "duration": 30, "interval": 45,
		"time_zone": "Europe/Berlin", "availability": []map[string]any{{"day": 5, "start": "09:00", "end": "11:00"}}, "enabled": true}).want(200)
	if got := b.slots(v, "2026-03-06T00:00:00Z", "2026-03-07T00:00:00Z"); !same(got, []string{"03-06T08:00", "03-06T08:45", "03-06T09:30"}) {
		t.Fatalf("Friday in Berlin = %v", got)
	}
	// Europe switches on 29 March: 09:00 Berlin is then 07:00 UTC.
	if got := b.slots(v, "2026-03-27T00:00:00Z", "2026-04-04T00:00:00Z"); !same(got, []string{"03-27T08:00", "03-27T08:45", "03-27T09:30", "04-03T07:00", "04-03T07:45", "04-03T08:30"}) {
		t.Fatalf("Fridays around European DST = %v", got)
	}
	b.owner.do("PUT", "/booking/types/"+page.Types[0].ID, map[string]any{"slug": "intro", "name": "Intro call", "duration": 30,
		"time_zone": "Europe/Berlin", "enabled": false}).want(200)
	v.get("/public/booking/harriet/intro").wantError(404, "not_found")

	// Bad settings are refused.
	b.owner.post("/booking/types", map[string]any{"slug": "Bad Slug", "name": "x", "duration": 30, "time_zone": "UTC"}).wantError(400, "invalid_slug")
	b.owner.post("/booking/types", map[string]any{"slug": "x", "name": "x", "duration": 30, "time_zone": "Mars/Base"}).wantError(400, "invalid_time_zone")
	b.owner.post("/booking/types", map[string]any{"slug": "x", "name": "x", "duration": 30, "time_zone": "UTC",
		"availability": []map[string]any{{"day": 1, "start": "12:00", "end": "09:00"}}}).wantError(400, "invalid_availability")
	b.owner.post("/booking/types", map[string]any{"slug": "intro", "name": "x", "duration": 30, "time_zone": "UTC"}).wantError(409, "slug_taken")
	b.owner.do("PUT", "/booking/page", map[string]string{"slug": "manage"}).wantError(409, "slug_taken")
}

func TestBookingFlow(t *testing.T) {
	b := newBookingWorld(t)
	v := b.e.client()
	token := b.formToken(v)

	// Bots: too fast, the hidden field, a forged token.
	fresh := b.e.client()
	fast := ""
	{
		var pub struct {
			FormToken string `json:"form_token"`
		}
		fresh.get("/public/booking/harriet/intro").want(200).decode(&pub)
		fast = pub.FormToken
	}
	fresh.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:00:00Z", fast)).wantError(400, "too_fast")
	// (From another address, to keep within the rate limit.)
	bad := b.e.client()
	bad.ip = "203.0.113.30"
	trap := bookBody("2026-03-02T14:00:00Z", token)
	trap["website"] = "http://spam.example"
	bad.post("/public/booking/harriet/intro", trap).wantError(400, "rejected")
	bad.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:00:00Z", "1700000000.forged")).wantError(400, "invalid_form")
	// Required answers and a real address.
	noAnswer := bookBody("2026-03-02T14:00:00Z", token)
	noAnswer["answers"] = map[string]string{}
	bad.post("/public/booking/harriet/intro", noAnswer).wantError(400, "invalid_answers")
	badMail := bookBody("2026-03-02T14:00:00Z", token)
	badMail["email"] = "not an address"
	bad.post("/public/booking/harriet/intro", badMail).wantError(400, "invalid_email")
	// Only offered times: not between slots, not outside the hours.
	bad.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:10:00Z", token)).wantError(409, "slot_unavailable")
	bad.post("/public/booking/harriet/intro", bookBody("2026-03-02T20:00:00Z", token)).wantError(409, "slot_unavailable")

	// Monday 09:00 New York.
	var bk bookedJSON
	v.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:00:00Z", token)).want(200).decode(&bk)
	if bk.Token == "" || bk.ManageURL != testOrigin+"/book/manage/"+bk.Token {
		t.Fatalf("booked = %+v", bk)
	}
	// It is on the owner's calendar with the visitor as an attendee.
	evs := b.events("2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z")
	if len(evs) != 1 || !evs[0].Start.Equal(time.Date(2026, 3, 2, 14, 0, 0, 0, time.UTC)) || !evs[0].End.Equal(time.Date(2026, 3, 2, 14, 30, 0, 0, time.UTC)) ||
		evs[0].Organizer == nil || evs[0].Organizer.Email != "harriet@northquay.co" || len(evs[0].Attendees) != 2 || evs[0].Attendees[1].Email != "ann@example.org" {
		t.Fatalf("events = %+v", evs)
	}
	if !strings.Contains(evs[0].Summary, "Intro call") {
		t.Fatalf("summary = %q", evs[0].Summary)
	}
	// The visitor gets the invitation with their link; the owner a notice.
	eventually(t, "invitation to the visitor", func() bool {
		return b.relayedTo("ann@example.org", "METHOD:REQUEST", "Ann Guest", bk.ManageURL) != nil
	})
	eventually(t, "notice to the owner", func() bool {
		return b.relayedTo("owner@northquay.co", "New booking: Intro call with Ann Guest", "Pricing") != nil
	})
	// The owner sees it in their list.
	var mine []struct {
		GuestEmail string            `json:"guest_email"`
		Answers    map[string]string `json:"answers"`
		Status     string            `json:"status"`
	}
	b.owner.get("/booking/bookings").want(200).decode(&mine)
	if len(mine) != 1 || mine[0].GuestEmail != "ann@example.org" || mine[0].Answers["topic"] != "Pricing" || mine[0].Status != "confirmed" {
		t.Fatalf("bookings = %+v", mine)
	}

	// The same time again is a conflict; the buffer keeps 09:30 free of
	// another meeting too.
	other := b.e.client()
	other.ip = "203.0.113.20"
	tok2 := b.formToken(other)
	other.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:00:00Z", tok2)).wantError(409, "slot_unavailable")
	other.post("/public/booking/harriet/intro", bookBody("2026-03-02T14:30:00Z", tok2)).wantError(409, "slot_unavailable")
	if got := onDay(b.slots(v, "2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z"), "03-02"); !same(got, []string{"15:00", "15:30", "16:00", "16:30"}) {
		t.Fatalf("Monday after a booking = %v", got)
	}

	// The visitor's link.
	var m struct {
		Start     time.Time `json:"start"`
		Status    string    `json:"status"`
		CanChange bool      `json:"can_change"`
		TimeZone  string    `json:"time_zone"`
		Type      struct {
			Page string `json:"page"`
			Slug string `json:"slug"`
		} `json:"type"`
	}
	v.get("/public/bookings/" + bk.Token).want(200).decode(&m)
	if m.Status != "confirmed" || !m.CanChange || m.TimeZone != "Europe/London" || m.Type.Page != "harriet" || m.Type.Slug != "intro" {
		t.Fatalf("manage = %+v", m)
	}
	v.get("/public/bookings/"+strings.Repeat("x", 43)).wantError(404, "not_found")
	// With the link, the booking's own time shows as free for moving it.
	var own slotsJSON
	v.get("/public/booking/harriet/intro/slots?from=2026-03-02T00:00:00Z&to=2026-03-03T00:00:00Z&token=" + bk.Token).want(200).decode(&own)
	if len(own.Slots) != 6 {
		t.Fatalf("slots for moving = %v", own.Slots)
	}

	// Reschedule to Tuesday 11:30 New York: the visitor gets the update.
	v.post("/public/bookings/"+bk.Token+"/reschedule", map[string]string{"start": "2026-03-02T20:00:00Z"}).wantError(409, "slot_unavailable")
	var moved bookedJSON
	v.post("/public/bookings/"+bk.Token+"/reschedule", map[string]string{"start": "2026-03-03T16:30:00Z"}).want(200).decode(&moved)
	evs = b.events("2026-03-02T00:00:00Z", "2026-03-04T00:00:00Z")
	if len(evs) != 1 || !evs[0].Start.Equal(time.Date(2026, 3, 3, 16, 30, 0, 0, time.UTC)) {
		t.Fatalf("after moving = %+v", evs)
	}
	eventually(t, "updated invitation", func() bool {
		return b.relayedTo("ann@example.org", "METHOD:REQUEST", "SEQUENCE:1", "moved") != nil
	})
	eventually(t, "notice of the move", func() bool { return b.relayedTo("owner@northquay.co", "Booking moved") != nil })
	if got := onDay(b.slots(v, "2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z"), "03-02"); len(got) != 6 {
		t.Fatalf("Monday after moving away = %v", got)
	}

	// Cancel: the event goes, the visitor gets a cancellation.
	v.post("/public/bookings/"+bk.Token+"/cancel", nil).want(204)
	if evs := b.events("2026-03-02T00:00:00Z", "2026-03-04T00:00:00Z"); len(evs) != 0 {
		t.Fatalf("after cancelling = %+v", evs)
	}
	eventually(t, "cancellation", func() bool { return b.relayedTo("ann@example.org", "METHOD:CANCEL") != nil })
	eventually(t, "notice of the cancellation", func() bool { return b.relayedTo("owner@northquay.co", "Booking canceled") != nil })
	v.get("/public/bookings/" + bk.Token).want(200).decode(&m)
	if m.Status != "cancelled" || m.CanChange {
		t.Fatalf("manage after cancelling = %+v", m)
	}
	v.post("/public/bookings/"+bk.Token+"/cancel", nil).wantError(409, "booking_cancelled")
	v.post("/public/bookings/"+bk.Token+"/reschedule", map[string]string{"start": "2026-03-03T14:00:00Z"}).wantError(409, "booking_cancelled")

	// A daily limit of one closes the day after one booking.
	var page struct {
		Types []struct {
			ID string `json:"id"`
		} `json:"types"`
	}
	b.owner.get("/booking").want(200).decode(&page)
	var days []map[string]any
	for d := 1; d <= 5; d++ {
		days = append(days, map[string]any{"day": d, "start": "09:00", "end": "12:00"})
	}
	b.owner.do("PUT", "/booking/types/"+page.Types[0].ID, map[string]any{"slug": "intro", "name": "Intro call", "duration": 30, "time_zone": "America/New_York",
		"availability": days, "daily_limit": 1, "enabled": true, "questions": []map[string]any{{"id": "topic", "label": "Topic"}}}).want(200)
	tok3 := b.formToken(other)
	other.post("/public/booking/harriet/intro", bookBody("2026-03-04T14:00:00Z", tok3)).want(200)
	if got := onDay(b.slots(v, "2026-03-04T00:00:00Z", "2026-03-06T00:00:00Z"), "03-04"); len(got) != 0 {
		t.Fatalf("Wednesday at its limit = %v", got)
	}
	if got := onDay(b.slots(v, "2026-03-04T00:00:00Z", "2026-03-06T00:00:00Z"), "03-05"); len(got) != 6 {
		t.Fatalf("Thursday = %v", got)
	}
	// If the owner deletes the event, the day opens again.
	evs = b.events("2026-03-04T00:00:00Z", "2026-03-05T00:00:00Z")
	b.owner.do("DELETE", "/calendars/"+b.cal+"/events/"+evs[0].Name, nil).want(204)
	if got := onDay(b.slots(v, "2026-03-04T00:00:00Z", "2026-03-05T00:00:00Z"), "03-04"); len(got) != 6 {
		t.Fatalf("Wednesday after the owner deleted the booking = %v", got)
	}

	// Rate limit: ten bookings an hour from one address.
	spam := b.e.client()
	spam.ip = "198.51.100.77"
	for i := 0; i < 10; i++ {
		spam.post("/public/booking/harriet/intro", trap).wantError(400, "rejected")
	}
	spam.post("/public/booking/harriet/intro", trap).wantError(429, "rate_limited")
}

// Two visitors book the same time at once: exactly one gets it.
func TestBookingConcurrentConflict(t *testing.T) {
	b := newBookingWorld(t)
	const n = 6
	clients := make([]*client, n)
	tokens := make([]string, n)
	for i := range clients {
		clients[i] = b.e.client()
		clients[i].ip = "192.0.2." + string(rune('1'+i))
		var pub struct {
			FormToken string `json:"form_token"`
		}
		clients[i].get("/public/booking/harriet/intro").want(200).decode(&pub)
		tokens[i] = pub.FormToken
	}
	b.advance(5 * time.Second)
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = clients[i].post("/public/booking/harriet/intro", bookBody("2026-03-03T15:00:00Z", tokens[i])).Status
		}()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		switch c {
		case 200:
			ok++
		case 409:
		default:
			t.Fatalf("codes = %v", codes)
		}
	}
	if ok != 1 {
		t.Fatalf("%d bookings of one slot (codes %v)", ok, codes)
	}
	if evs := b.events("2026-03-03T00:00:00Z", "2026-03-04T00:00:00Z"); len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
}
