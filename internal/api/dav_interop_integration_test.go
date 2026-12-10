//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"
)

// go-webdav's CalDAV and CardDAV clients, an independent implementation of
// the protocols, against the server.
func TestDAVInteropGoWebDAV(t *testing.T) {
	w := newJMAPWorld(t)
	d := w.e.davFor(w.owner, "owner@northquay.co", "go-webdav")
	ctx := t.Context()
	hc := webdav.HTTPClientWithBasicAuth(nil, d.user, d.pass)

	base, err := webdav.NewClient(hc, w.e.srv.URL+"/dav/")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := base.FindCurrentUserPrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}

	cal, err := caldav.NewClient(hc, w.e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	home, err := cal.FindCalendarHomeSet(ctx, principal)
	if err != nil {
		t.Fatal(err)
	}
	cals, err := cal.FindCalendars(ctx, home)
	if err != nil || len(cals) != 1 || cals[0].Name != "Calendar" || !strings.HasSuffix(cals[0].Path, "/default/") {
		t.Fatalf("calendars: %+v %v", cals, err)
	}

	berlin, _ := time.LoadLocation("Europe/Berlin")
	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, "interop-1")
	ev.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	ev.Props.SetDateTime(ical.PropDateTimeStart, time.Date(2025, 9, 1, 9, 0, 0, 0, berlin))
	ev.Props.SetDateTime(ical.PropDateTimeEnd, time.Date(2025, 9, 1, 10, 0, 0, 0, berlin))
	ev.Props.SetText(ical.PropSummary, "Interop")
	ev.Props.Set(&ical.Prop{Name: ical.PropRecurrenceRule, Params: ical.Params{}, Value: "FREQ=DAILY;COUNT=3"})
	c := ical.NewCalendar()
	c.Props.SetText(ical.PropVersion, "2.0")
	c.Props.SetText(ical.PropProductID, "-//go-webdav//test//EN")
	c.Children = append(c.Children, ev.Component)
	put, err := cal.PutCalendarObject(ctx, cals[0].Path+"interop-1.ics", c, nil)
	if err != nil || put.ETag == "" {
		t.Fatalf("put: %+v %v", put, err)
	}
	got, err := cal.GetCalendarObject(ctx, cals[0].Path+"interop-1.ics")
	if err != nil || got.Data.Events()[0].Props.Get(ical.PropSummary).Value != "Interop" {
		t.Fatalf("get: %v", err)
	}
	found, err := cal.QueryCalendar(ctx, cals[0].Path, &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter: caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{
			Name: "VEVENT", Start: time.Date(2025, 9, 3, 6, 0, 0, 0, time.UTC), End: time.Date(2025, 9, 3, 8, 0, 0, 0, time.UTC),
		}}},
	})
	if err != nil || len(found) != 1 {
		t.Fatalf("query, third day: %d %v", len(found), err)
	}
	none, err := cal.QueryCalendar(ctx, cals[0].Path, &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR"},
		CompFilter: caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{
			Name: "VEVENT", Start: time.Date(2025, 9, 4, 0, 0, 0, 0, time.UTC), End: time.Date(2025, 9, 5, 0, 0, 0, 0, time.UTC),
		}}},
	})
	if err != nil || len(none) != 0 {
		t.Fatalf("query, fourth day: %d %v", len(none), err)
	}
	sync, err := cal.SyncCollection(ctx, cals[0].Path, &caldav.SyncQuery{CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR"}})
	if err != nil || len(sync.Updated) != 1 || sync.SyncToken == "" {
		t.Fatalf("sync: %+v %v", sync, err)
	}
	again, err := cal.SyncCollection(ctx, cals[0].Path, &caldav.SyncQuery{CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR"}, SyncToken: sync.SyncToken})
	if err != nil || len(again.Updated)+len(again.Deleted) != 0 {
		t.Fatalf("resync: %+v %v", again, err)
	}

	card, err := carddav.NewClient(hc, w.e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := card.HasSupport(ctx); err != nil {
		t.Fatal(err)
	}
	bookHome, err := card.FindAddressBookHomeSet(ctx, principal)
	if err != nil {
		t.Fatal(err)
	}
	books, err := card.FindAddressBooks(ctx, bookHome)
	if err != nil || len(books) != 1 {
		t.Fatalf("books: %+v %v", books, err)
	}
	vc := vcard.Card{}
	vc.SetValue(vcard.FieldVersion, "4.0")
	vc.SetValue(vcard.FieldUID, "urn:uuid:interop-card")
	vc.SetValue(vcard.FieldFormattedName, "Interop Person")
	vc.AddValue(vcard.FieldEmail, "interop@example.org")
	if _, err := card.PutAddressObject(ctx, books[0].Path+"interop.vcf", vc, nil); err != nil {
		t.Fatal(err)
	}
	objs, err := card.QueryAddressBook(ctx, books[0].Path, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
		PropFilters: []carddav.PropFilter{{Name: vcard.FieldEmail, TextMatches: []carddav.TextMatch{{Text: "interop@", MatchType: carddav.MatchStartsWith}}}},
	})
	if err != nil || len(objs) != 1 || objs[0].Card.Value(vcard.FieldFormattedName) != "Interop Person" {
		t.Fatalf("address query: %+v %v", objs, err)
	}
}
