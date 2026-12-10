//go:build integration

package api

import (
	"net/http"
	"strings"
	"testing"
)

// iOS and macOS Calendar: discovery from the bare host, the principal, the
// home, then a sync loop with conditional writes.
func TestCalDAVAppleCalendar(t *testing.T) {
	w := newJMAPWorld(t)
	ios := w.e.davFor(w.owner, "owner@northquay.co", "iOS/18.2 (22C152) dataaccessd/1.0")

	// Discovery: the well-known address redirects before asking for a
	// password, then the root names the principal.
	anon := &davClient{e: w.e, agent: ios.agent}
	r := anon.do("PROPFIND", "/.well-known/caldav", map[string]string{"Depth": "0"}, "")
	if r.Status != http.StatusMovedPermanently || r.Header.Get("Location") != "/dav/" {
		t.Fatalf("well-known: %d %v", r.Status, r.Header)
	}
	if r := anon.propfind("/dav/", "0", "<d:current-user-principal/>"); r.Status != 401 || !strings.Contains(r.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("anonymous: %d %v", r.Status, r.Header)
	}
	root := parseMS(t, ios.propfind("/dav/", "0", "<d:current-user-principal/><d:principal-URL/><d:resourcetype/>"))
	principal := hrefIn(t, root.Responses[0].Props["current-user-principal"])
	if principal != "/dav/principals/"+ios.id.String()+"/" {
		t.Fatalf("principal %q", principal)
	}
	// Some clients ask the site root.
	if r := ios.propfind("/", "0", "<d:current-user-principal/>"); r.Status != 207 {
		t.Fatalf("root PROPFIND: %d", r.Status)
	}

	opts := ios.do("OPTIONS", principal, nil, "")
	for _, cap := range []string{"calendar-access", "addressbook", "calendar-auto-schedule", "extended-mkcol"} {
		if !strings.Contains(opts.Header.Get("DAV"), cap) {
			t.Errorf("DAV header lacks %s: %q", cap, opts.Header.Get("DAV"))
		}
	}

	pr := parseMS(t, ios.propfind(principal, "0", `<d:displayname/><cal:calendar-home-set/><cal:calendar-user-address-set/>
		<cal:schedule-inbox-URL/><cal:schedule-outbox-URL/><cs:email-address-set/><card:addressbook-home-set/><cs:calendar-proxy-read-for/>`)).Responses[0]
	home := hrefIn(t, pr.Props["calendar-home-set"])
	if home != "/dav/calendars/"+ios.id.String()+"/" || !strings.Contains(pr.Props["calendar-user-address-set"], "mailto:harriet@northquay.co") ||
		!strings.Contains(pr.Props["calendar-user-address-set"], "mailto:owner@northquay.co") || hrefIn(t, pr.Props["schedule-outbox-URL"]) != home+"outbox/" {
		t.Fatalf("principal: %+v", pr)
	}
	if len(pr.Missing) != 1 || pr.Missing[0] != "calendar-proxy-read-for" {
		t.Errorf("missing: %v", pr.Missing)
	}

	homeProps := `<d:resourcetype/><d:displayname/><cs:getctag/><d:sync-token/><ical:calendar-color/><ical:calendar-order/>
		<cal:supported-calendar-component-set/><d:current-user-privilege-set/><cal:calendar-description/><cal:schedule-default-calendar-URL/>`
	h := parseMS(t, ios.propfind(home, "1", homeProps))
	def := h.find(t, "/default/")
	if !strings.Contains(def.Props["resourcetype"], "calendar") || def.Props["displayname"] != "Calendar" || def.Props["calendar-color"] != "#2563EBFF" ||
		!strings.Contains(def.Props["supported-calendar-component-set"], `name="VEVENT"`) || !strings.Contains(def.Props["current-user-privilege-set"], "write-content") {
		t.Fatalf("default calendar: %+v", def)
	}
	if inbox := h.find(t, "/inbox/"); !strings.HasSuffix(hrefIn(t, inbox.Props["schedule-default-calendar-URL"]), "/default/") {
		t.Errorf("inbox: %+v", inbox)
	}
	cal := home + "default/"

	// iOS sets colour and order, plus a property of its own.
	r = ios.do("PROPPATCH", cal, nil, `<?xml version="1.0"?><d:propertyupdate xmlns:d="DAV:" xmlns:ical="http://apple.com/ns/ical/" xmlns:x="urn:example:apple">
		<d:set><d:prop><ical:calendar-color>#FF2968FF</ical:calendar-color><ical:calendar-order>3</ical:calendar-order><x:refreshrate>P1D</x:refreshrate></d:prop></d:set></d:propertyupdate>`)
	if pp := parseMS(t, r).Responses[0]; len(pp.Props) != 3 {
		t.Fatalf("proppatch: %s", r.Body)
	}
	after := parseMS(t, ios.propfind(cal, "0", `<ical:calendar-color/><ical:calendar-order/><x:refreshrate xmlns:x="urn:example:apple"/><cs:getctag/>`)).Responses[0]
	if after.Props["calendar-color"] != "#FF2968FF" || after.Props["calendar-order"] != "3" || after.Props["refreshrate"] != "P1D" || after.Props["getctag"] == def.Props["getctag"] {
		t.Errorf("after proppatch: %+v", after)
	}
	r = ios.do("PROPPATCH", cal, nil, `<d:propertyupdate xmlns:d="DAV:"><d:set><d:prop><d:getetag>"x"</d:getetag><d:displayname>Ok</d:displayname></d:prop></d:set></d:propertyupdate>`)
	if pp := parseMS(t, r); !strings.Contains(r.Body, "403 Forbidden") || !strings.Contains(r.Body, "424 Failed Dependency") || len(pp.Responses[0].Props) != 0 {
		t.Errorf("protected property: %s", r.Body)
	}

	// A new calendar from the app.
	ios.do("MKCALENDAR", home+"work-ab12/", nil, `<?xml version="1.0"?><cal:mkcalendar xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav" xmlns:ical="http://apple.com/ns/ical/">
		<d:set><d:prop><d:displayname>Work</d:displayname><ical:calendar-color>#34AADCFF</ical:calendar-color>
		<cal:supported-calendar-component-set><cal:comp name="VEVENT"/></cal:supported-calendar-component-set>
		<cal:calendar-timezone>BEGIN:VCALENDAR&#13;
BEGIN:VTIMEZONE&#13;
TZID:Europe/Berlin&#13;
END:VTIMEZONE&#13;
END:VCALENDAR&#13;
</cal:calendar-timezone></d:prop></d:set></cal:mkcalendar>`).want(201)
	ios.do("MKCALENDAR", home+"work-ab12/", nil, "").want(405)
	work := parseMS(t, ios.propfind(home+"work-ab12/", "0", "<d:displayname/><cal:supported-calendar-component-set/><cal:calendar-timezone-id/>")).Responses[0]
	if work.Props["displayname"] != "Work" || strings.Contains(work.Props["supported-calendar-component-set"], "VTODO") || work.Props["calendar-timezone-id"] != "Europe/Berlin" {
		t.Errorf("work: %+v", work)
	}
	todo := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VTODO\r\nUID:t1\r\nSUMMARY:x\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"
	if r := ios.put(home+"work-ab12/t1.ics", "text/calendar", todo, nil); r.Status != 403 || !strings.Contains(r.Body, "supported-calendar-component") {
		t.Errorf("todo in an event calendar: %d %s", r.Status, r.Body)
	}

	// Write an event, sync, change it, sync again.
	ev := vevent(`
UID:3F2B-11EF@example.org
DTSTAMP:20250101T000000Z
DTSTART;TZID=Europe/London:20250610T090000
DTEND;TZID=Europe/London:20250610T100000
SUMMARY:Design review`)
	r = ios.put(cal+"3F2B-11EF.ics", "text/calendar; charset=utf-8", ev, map[string]string{"If-None-Match": "*"}).want(201)
	etag := r.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag after PUT")
	}
	ios.put(cal+"3F2B-11EF.ics", "text/calendar", ev, map[string]string{"If-None-Match": "*"}).want(412)

	sync := `<d:sync-collection xmlns:d="DAV:"><d:sync-token>%s</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/><d:getcontenttype/></d:prop></d:sync-collection>`
	first := parseMS(t, ios.report(cal, "1", strings.Replace(sync, "%s", "", 1)))
	if len(first.Responses) != 1 || first.Responses[0].Props["getetag"] != etag || !strings.HasPrefix(first.SyncToken, "urn:mailsail:sync:") {
		t.Fatalf("initial sync: %+v", first)
	}
	got := parseMS(t, ios.report(cal, "1", `<cal:calendar-multiget xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/><cal:calendar-data/></d:prop>
		<d:href>`+cal+`3F2B-11EF.ics</d:href><d:href>`+cal+`missing.ics</d:href></cal:calendar-multiget>`))
	if got.find(t, "3F2B-11EF.ics").Props["calendar-data"] != ev || got.find(t, "missing.ics").Status != 404 {
		t.Fatalf("multiget: %+v", got)
	}
	if r := ios.do("GET", cal+"3F2B-11EF.ics", nil, ""); r.Body != ev || r.Header.Get("ETag") != etag || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/calendar") {
		t.Errorf("GET: %+v", r)
	}

	changed := strings.Replace(ev, "Design review", "Design review (room 4)", 1)
	ios.put(cal+"3F2B-11EF.ics", "text/calendar", changed, map[string]string{"If-Match": `"stale"`}).want(412)
	r = ios.put(cal+"3F2B-11EF.ics", "text/calendar", changed, map[string]string{"If-Match": etag}).want(204)
	ios.put(cal+"other.ics", "text/calendar", vevent("UID:other\nDTSTART:20250611T090000Z\nSUMMARY:Other"), nil).want(201)
	second := parseMS(t, ios.report(cal, "1", strings.Replace(sync, "%s", first.SyncToken, 1)))
	if len(second.Responses) != 2 || second.find(t, "3F2B-11EF.ics").Props["getetag"] != r.Header.Get("ETag") || second.SyncToken == first.SyncToken {
		t.Fatalf("incremental sync: %+v", second)
	}
	ios.do("DELETE", cal+"other.ics", map[string]string{"If-Match": `"stale"`}, "").want(412)
	ios.do("DELETE", cal+"other.ics", nil, "").want(204)
	third := parseMS(t, ios.report(cal, "1", strings.Replace(sync, "%s", second.SyncToken, 1)))
	if len(third.Responses) != 1 || third.Responses[0].Status != 404 {
		t.Fatalf("deletion sync: %+v", third)
	}
	if r := ios.report(cal, "1", strings.Replace(sync, "%s", "urn:mailsail:sync:00000000-0000-0000-0000-000000000000:1", 1)); r.Status != 403 || !strings.Contains(r.Body, "valid-sync-token") {
		t.Errorf("foreign token: %d %s", r.Status, r.Body)
	}
	if r := ios.report(cal, "1", strings.Replace(sync, "%s", "urn:mailsail:sync:x", 1)); r.Status != 403 {
		t.Errorf("bad token: %d", r.Status)
	}

	// Refusals carry their CalDAV precondition.
	if r := ios.put(cal+"bad.ics", "text/calendar", "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n", nil); r.Status != 403 || !strings.Contains(r.Body, "valid-calendar-data") {
		t.Errorf("invalid data: %d %s", r.Status, r.Body)
	}
	if r := ios.put(cal+"dup.ics", "text/calendar", ev, nil); r.Status != 403 || !strings.Contains(r.Body, "no-uid-conflict") {
		t.Errorf("uid conflict: %d %s", r.Status, r.Body)
	}
	if r := ios.put(cal+"x.ics", "text/plain", ev, nil); r.Status != 415 {
		t.Errorf("content type: %d", r.Status)
	}
	if r := ios.put(cal+"big.ics", "text/calendar", vevent("UID:big\nDESCRIPTION:"+strings.Repeat("x", 1<<20)), nil); r.Status != 403 || !strings.Contains(r.Body, "max-resource-size") {
		t.Errorf("too large: %d %s", r.Status, r.Body[:min(len(r.Body), 200)])
	}
	ios.do("DELETE", cal, nil, "").want(403)
	ios.do("DELETE", home+"work-ab12/", nil, "").want(204)
	ios.propfind(home+"work-ab12/", "0", "<d:displayname/>").want(404)
	ios.do("PATCH", cal, nil, "").want(405)
	if r := ios.report(cal, "1", `<d:expand-property xmlns:d="DAV:"/>`); r.Status != 403 || !strings.Contains(r.Body, "supported-report") {
		t.Errorf("unsupported report: %d", r.Status)
	}
}

// Recurring events with an exception and a moved instance: what clients
// see through calendar-query and free-busy.
func TestCalDAVRecurrenceQueries(t *testing.T) {
	w := newJMAPWorld(t)
	tb := w.e.davFor(w.owner, "owner@northquay.co", "Mozilla/5.0 Thunderbird/128.5.0")
	cal := "/dav/calendars/" + tb.id.String() + "/default/"
	// Weekly Monday 09:00 New York from 3 March 2025, 6 times; 17 March
	// cancelled, 24 March moved to Tuesday 14:00.
	series := vevent(`
UID:weekly@example.org
DTSTAMP:20250101T000000Z
DTSTART;TZID=America/New_York:20250303T090000
DTEND;TZID=America/New_York:20250303T100000
RRULE:FREQ=WEEKLY;COUNT=6
EXDATE;TZID=America/New_York:20250317T090000
SUMMARY:Weekly sync`, `
UID:weekly@example.org
DTSTAMP:20250101T000000Z
RECURRENCE-ID;TZID=America/New_York:20250324T090000
DTSTART;TZID=America/New_York:20250325T140000
DTEND;TZID=America/New_York:20250325T150000
SUMMARY:Weekly sync (moved)`)
	tb.put(cal+"weekly.ics", "text/calendar", series, map[string]string{"If-None-Match": "*"}).want(201)
	tb.put(cal+"lunch.ics", "text/calendar", vevent("UID:lunch\nDTSTART:20250318T170000Z\nDTEND:20250318T180000Z\nSUMMARY:Lunch\nTRANSP:TRANSPARENT"), nil).want(201)
	tb.put(cal+"task.ics", "text/calendar", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VTODO\r\nUID:task\r\nSUMMARY:Someday\r\nEND:VTODO\r\nEND:VCALENDAR\r\n", nil).want(201)

	query := func(start, end string) []string {
		t.Helper()
		m := parseMS(t, tb.report(cal, "1", `<cal:calendar-query xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/></d:prop>
			<cal:filter><cal:comp-filter name="VCALENDAR"><cal:comp-filter name="VEVENT"><cal:time-range start="`+start+`" end="`+end+`"/></cal:comp-filter></cal:comp-filter></cal:filter></cal:calendar-query>`))
		var names []string
		for _, r := range m.Responses {
			names = append(names, r.Href[strings.LastIndexByte(r.Href, '/')+1:])
		}
		return names
	}
	for _, c := range []struct{ start, end, want string }{
		{"20250310T130000Z", "20250310T133000Z", "weekly.ics"},           // inside the 10 March instance (EDT: 13:00Z)
		{"20250303T150000Z", "20250303T160000Z", ""},                     // after the 3 March instance (EST: 14:00Z-15:00Z)
		{"20250317T000000Z", "20250318T000000Z", ""},                     // the cancelled Monday
		{"20250324T000000Z", "20250325T000000Z", ""},                     // the moved instance's original day
		{"20250325T180000Z", "20250325T183000Z", "weekly.ics"},           // its new time
		{"20250414T000000Z", "20250501T000000Z", ""},                     // after the sixth
		{"20250318T000000Z", "20250319T000000Z", "lunch.ics"},            // a single event
		{"20250301T000000Z", "20250401T000000Z", "lunch.ics weekly.ics"}, // both
	} {
		if got := strings.Join(query(c.start, c.end), " "); got != c.want {
			t.Errorf("%s..%s: %q, want %q", c.start, c.end, got, c.want)
		}
	}
	// Without a time range, everything of the kind; to-dos by themselves.
	all := parseMS(t, tb.report(cal, "1", `<cal:calendar-query xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/></d:prop>
		<cal:filter><cal:comp-filter name="VCALENDAR"><cal:comp-filter name="VTODO"/></cal:comp-filter></cal:filter></cal:calendar-query>`))
	if len(all.Responses) != 1 || !strings.HasSuffix(all.Responses[0].Href, "task.ics") {
		t.Errorf("todos: %+v", all)
	}
	byUID := parseMS(t, tb.report(cal, "1", `<cal:calendar-query xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/></d:prop>
		<cal:filter><cal:comp-filter name="VCALENDAR"><cal:comp-filter name="VEVENT"><cal:prop-filter name="UID"><cal:text-match collation="i;octet" match-type="equals">lunch</cal:text-match></cal:prop-filter></cal:comp-filter></cal:comp-filter></cal:filter></cal:calendar-query>`))
	if len(byUID.Responses) != 1 || !strings.HasSuffix(byUID.Responses[0].Href, "lunch.ics") {
		t.Errorf("by UID: %+v", byUID)
	}

	// Free-busy: transparent lunch is free, the moved instance counts.
	r := tb.report(cal, "1", `<cal:free-busy-query xmlns:cal="urn:ietf:params:xml:ns:caldav"><cal:time-range start="20250317T000000Z" end="20250326T000000Z"/></cal:free-busy-query>`).want(200)
	if !strings.Contains(r.Body, "FREEBUSY:20250325T180000Z/20250325T190000Z") || strings.Count(r.Body, "\nFREEBUSY") != 1 {
		t.Errorf("free-busy: %s", r.Body)
	}
}

// DAVx⁵ (Android) and iOS Contacts over CardDAV.
func TestCardDAVSync(t *testing.T) {
	w := newJMAPWorld(t)
	dx := w.e.davFor(w.owner, "owner@northquay.co", "DAVx5/4.4.5-ose (2024/12/01; dav4jvm; okhttp/4.12.0) Android/14")
	if r := (&davClient{e: w.e}).do("PROPFIND", "/.well-known/carddav", nil, ""); r.Status != 301 || r.Header.Get("Location") != "/dav/" {
		t.Fatalf("well-known: %d", r.Status)
	}
	principal := hrefIn(t, parseMS(t, dx.propfind("/dav/", "0", "<d:current-user-principal/>")).Responses[0].Props["current-user-principal"])
	home := hrefIn(t, parseMS(t, dx.propfind(principal, "0", "<card:addressbook-home-set/>")).Responses[0].Props["addressbook-home-set"])
	books := parseMS(t, dx.propfind(home, "1", "<d:resourcetype/><d:displayname/><cs:getctag/><d:sync-token/><card:supported-address-data/><d:current-user-privilege-set/>"))
	def := books.find(t, "/default/")
	if !strings.Contains(def.Props["resourcetype"], "addressbook") || def.Props["displayname"] != "Contacts" || !strings.Contains(def.Props["supported-address-data"], `version="4.0"`) {
		t.Fatalf("address book: %+v", def)
	}
	book := home + "default/"

	ana := vcardText("ana-1", "Ana Lima", "Ana@Example.org")
	r := dx.put(book+"ana-1.vcf", "text/vcard; charset=utf-8", ana, map[string]string{"If-None-Match": "*"}).want(201)
	etag := r.Header.Get("ETag")
	dx.put(book+"lee.vcf", "text/vcard", vcardText("lee", "Lee Park", "lee@example.org"), nil).want(201)
	sync := `<d:sync-collection xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:sync-token>%s</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`
	first := parseMS(t, dx.report(book, "1", strings.Replace(sync, "%s", "", 1)))
	if len(first.Responses) != 2 || first.find(t, "ana-1.vcf").Props["getetag"] != etag {
		t.Fatalf("sync: %+v", first)
	}
	got := parseMS(t, dx.report(book, "1", `<card:addressbook-multiget xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:prop><d:getetag/><card:address-data/></d:prop><d:href>`+book+`ana-1.vcf</d:href></card:addressbook-multiget>`))
	if got.Responses[0].Props["address-data"] != ana {
		t.Fatalf("multiget: %+v", got)
	}
	dx.put(book+"ana-1.vcf", "text/vcard", strings.Replace(ana, "Ana Lima", "Ana Lima Costa", 1), map[string]string{"If-Match": etag}).want(204)
	dx.do("DELETE", book+"lee.vcf", nil, "").want(204)
	next := parseMS(t, dx.report(book, "1", strings.Replace(sync, "%s", first.SyncToken, 1)))
	if len(next.Responses) != 2 || next.find(t, "lee.vcf").Status != 404 || !next.find(t, "ana-1.vcf").has("getetag") {
		t.Fatalf("incremental: %+v", next)
	}
	// Address completion and address-book queries see the new name.
	q := parseMS(t, dx.report(book, "1", `<card:addressbook-query xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:prop><d:getetag/></d:prop>
		<card:filter><card:prop-filter name="EMAIL"><card:text-match match-type="starts-with">ana@</card:text-match></card:prop-filter></card:filter></card:addressbook-query>`))
	if len(q.Responses) != 1 {
		t.Errorf("addressbook-query: %+v", q)
	}
	var sugg []struct{ Name, Email string }
	w.owner.get("/contacts/suggest?q=costa").want(200).decode(&sugg)
	if len(sugg) != 1 || sugg[0].Email != "ana@example.org" || sugg[0].Name != "Ana Lima Costa" {
		t.Errorf("suggest: %+v", sugg)
	}

	if r := dx.put(book+"x.vcf", "text/vcard", "not a card", nil); r.Status != 403 || !strings.Contains(r.Body, "valid-address-data") {
		t.Errorf("invalid card: %d %s", r.Status, r.Body)
	}
	if r := dx.put(book+"dup.vcf", "text/vcard", ana, nil); r.Status != 403 || !strings.Contains(r.Body, "card:no-uid-conflict") {
		t.Errorf("uid conflict: %d %s", r.Status, r.Body)
	}

	// Extended MKCOL, rename, delete.
	dx.do("MKCOL", home+"family/", nil, `<?xml version="1.0"?><d:mkcol xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:set><d:prop>
		<d:resourcetype><d:collection/><card:addressbook/></d:resourcetype><d:displayname>Family</d:displayname></d:prop></d:set></d:mkcol>`).want(201)
	dx.do("MKCOL", home+"plain/", nil, "").want(403)
	parseMS(t, dx.do("PROPPATCH", home+"family/", nil, `<d:propertyupdate xmlns:d="DAV:"><d:set><d:prop><d:displayname>Family &amp; friends</d:displayname></d:prop></d:set></d:propertyupdate>`))
	if f := parseMS(t, dx.propfind(home+"family/", "0", "<d:displayname/>")).Responses[0]; f.Props["displayname"] != "Family & friends" {
		t.Errorf("renamed: %+v", f)
	}
	dx.do("DELETE", book, nil, "").want(403)
	dx.do("DELETE", home+"family/", nil, "").want(204)
}

// Only app passwords and full-access API keys reach DAV; nobody reaches
// another user's homes; shared calendars appear with their access.
func TestDAVAccessAndSharing(t *testing.T) {
	w := newJMAPWorld(t)
	owner := w.e.davFor(w.owner, "owner@northquay.co", "test")
	anaWeb, ana := w.e.member(w.owner, "ana@northquay.co", "member")
	anaDAV := w.e.davFor(anaWeb, "ana@northquay.co", "test")

	ownerHome := "/dav/calendars/" + owner.id.String() + "/"
	anaDAV.propfind(ownerHome, "1", "<d:displayname/>").want(404)
	anaDAV.do("GET", ownerHome+"default/x.ics", nil, "").want(404)
	anaDAV.propfind("/dav/addressbooks/"+owner.id.String()+"/", "1", "<d:displayname/>").want(404)
	// Principals of the same workspace are visible, without their homes.
	p := parseMS(t, anaDAV.propfind("/dav/principals/"+owner.id.String()+"/", "0", "<d:displayname/><cal:calendar-home-set/>")).Responses[0]
	if !strings.Contains(p.Props["displayname"], "owner") && p.Props["displayname"] == "" || p.has("calendar-home-set") {
		t.Errorf("other principal: %+v", p)
	}
	other, _ := w.e.otherTenant("Rival", "boss@rival.example")
	rival := w.e.davFor(other, "boss@rival.example", "test")
	rival.propfind("/dav/principals/"+owner.id.String()+"/", "0", "<d:displayname/>").want(404)

	bad := &davClient{e: w.e, user: "owner@northquay.co", pass: "msp_wrong", agent: "test"}
	bad.propfind("/dav/", "0", "<d:current-user-principal/>").want(401)
	var key struct {
		Secret string `json:"secret"`
	}
	w.owner.post("/account/api-keys", map[string]string{"name": "mail only", "scope": "mail"}).want(200).decode(&key)
	req, _ := http.NewRequest("PROPFIND", w.e.srv.URL+"/dav/", nil)
	req.Header.Set("Authorization", "Bearer "+key.Secret)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("mail-scoped key: %v %v", res.StatusCode, err)
	}

	// Share the owner's calendar for reading, then writing.
	owner.put(ownerHome+"default/e1.ics", "text/calendar", vevent("UID:e1\nDTSTART:20250601T100000Z\nSUMMARY:Board"), nil).want(201)
	var cals []struct {
		ID string `json:"id"`
	}
	w.owner.get("/calendars").want(200).decode(&cals)
	w.owner.do("PUT", "/calendars/"+cals[0].ID+"/shares/"+ana.ID.String(), map[string]string{"access": "read"}).want(204)
	anaHome := "/dav/calendars/" + anaDAV.id.String() + "/"
	list := parseMS(t, anaDAV.propfind(anaHome, "1", "<d:displayname/><d:current-user-privilege-set/><d:resourcetype/>"))
	shared := list.find(t, "/shared."+cals[0].ID+"/")
	if !strings.Contains(shared.Props["displayname"], "Calendar (") || strings.Contains(shared.Props["current-user-privilege-set"], "write-content") || !strings.Contains(shared.Props["resourcetype"], "shared") {
		t.Fatalf("shared calendar: %+v", shared)
	}
	sharedHref := anaHome + "shared." + cals[0].ID + "/"
	if r := anaDAV.do("GET", sharedHref+"e1.ics", nil, "").want(200); !strings.Contains(r.Body, "Board") {
		t.Error("shared event not readable")
	}
	if r := anaDAV.put(sharedHref+"e2.ics", "text/calendar", vevent("UID:e2\nDTSTART:20250602T100000Z"), nil); r.Status != 403 || !strings.Contains(r.Body, "need-privileges") {
		t.Errorf("read-only share written: %d", r.Status)
	}
	anaDAV.do("PROPPATCH", sharedHref, nil, `<d:propertyupdate xmlns:d="DAV:"><d:set><d:prop><d:displayname>Mine</d:displayname></d:prop></d:set></d:propertyupdate>`).want(403)
	w.owner.do("PUT", "/calendars/"+cals[0].ID+"/shares/"+ana.ID.String(), map[string]string{"access": "write"}).want(204)
	anaDAV.put(sharedHref+"e2.ics", "text/calendar", vevent("UID:e2\nDTSTART:20250602T100000Z"), nil).want(201)
	if r := owner.do("GET", ownerHome+"default/e2.ics", nil, ""); r.Status != 200 {
		t.Error("the owner does not see the sharee's event")
	}
	// A sharee removing the calendar only unsubscribes.
	anaDAV.do("DELETE", sharedHref, nil, "").want(204)
	anaDAV.propfind(sharedHref, "0", "<d:displayname/>").want(404)
	owner.propfind(ownerHome+"default/", "0", "<d:displayname/>").want(207)
	// Another workspace's member cannot be shared with.
	var rivalID string
	_ = w.e.store.Pool().QueryRow(t.Context(), `SELECT id FROM users WHERE email = 'boss@rival.example'`).Scan(&rivalID)
	w.owner.do("PUT", "/calendars/"+cals[0].ID+"/shares/"+rivalID, map[string]string{"access": "read"}).wantError(404, "not_found")
}
