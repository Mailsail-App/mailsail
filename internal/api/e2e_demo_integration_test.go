//go:build integration

package api

import (
	"context"
	"fmt"
)

// demoMail is an everyday inbox for store screenshots (apps/android/play):
// TestE2EServer puts it in harriet@northquay.co when MAILSAIL_E2E_DEMO is
// set. Every name and domain is made up; the newest message is first.
var demoMail = []struct{ name, from, subject, body string }{
	{"Ana Souza", "ana@northquay.co", "Harbour walk on Saturday?", "The forecast looks clear. Shall we meet at the ferry terminal at ten and walk to the lighthouse? I'll bring coffee."},
	{"Marco Bellini", "marco@bellini-studio.example", "Revised floor plans attached", "Here are the plans with the larger kitchen window we talked about. Let me know what you think before Thursday."},
	{"Northquay Library", "events@northquay-library.example", "Your reserved book is ready", "\"The Sea Around Us\" is waiting for you at the front desk until 18 December."},
	{"Lee Wong", "lee@northquay.co", "Q4 budget: final numbers", "Final numbers are in the shared sheet. We came in 4% under, mostly thanks to the travel savings."},
	{"Yuki Tanaka", "yuki@tanaka-design.example", "Logo sketches, round two", "I kept the sail and tried three different waves. The second one feels the most like you."},
	{"Coastline Rail", "tickets@coastline-rail.example", "Your trip to Port Ellery", "Friday 19 December, 08:15 from Northquay Central, coach 4, seat 22. Have a good journey."},
	{"Sophie Martin", "sophie@martin-family.example", "Photos from the weekend", "A few favourites from the boat trip. The one of the seals is my new screen background."},
	{"Dr. Patel's Office", "appointments@harbourclinic.example", "Appointment reminder", "This is a reminder of your appointment on Tuesday at 2:30 pm. Reply to this message to change it."},
	{"Jonas Weber", "jonas@weber-consulting.example", "Notes from today's call", "Thanks for the time today. My notes and the three next steps are below; shout if I missed anything."},
	{"Northquay Rowing Club", "news@northquayrowing.example", "December newsletter", "Winter training starts next week. The boathouse will be open from 7 am on weekdays."},
}

func (e *env) seedDemo(address string) {
	e.t.Helper()
	for i := len(demoMail) - 1; i >= 0; i-- {
		m := demoMail[i]
		e.deliverFrom(fmt.Sprintf("From: %s <%s>\r\nTo: Harriet Chen <%s>\r\nSubject: %s\r\nMessage-ID: <demo-%d@northquay.example>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
			m.name, m.from, address, m.subject, i, m.body), m.from, address)
	}
	// Spread them over the last two days, newest first, and leave the
	// three newest unread.
	_, err := e.store.Pool().Exec(context.Background(), `
		UPDATE messages SET received_at = now() - make_interval(mins => n * 47), sent_at = now() - make_interval(mins => n * 47),
			keywords = CASE WHEN n < 3 THEN '{}'::text[] ELSE '{$seen}'::text[] END
		FROM (SELECT substring(message_id_hdr FROM 'demo-([0-9]+)')::int AS n, id FROM messages WHERE message_id_hdr LIKE 'demo-%') d
		WHERE messages.id = d.id`)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(context.Background(), `
		UPDATE threads t SET last_message_at = m.received_at FROM messages m WHERE m.thread_id = t.id AND m.message_id_hdr LIKE 'demo-%'`); err != nil {
		e.t.Fatal(err)
	}
}
