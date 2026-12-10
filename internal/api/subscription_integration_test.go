//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestCalendarSubscriptions(t *testing.T) {
	w := newJMAPWorld(t)
	var mu sync.Mutex
	feed := vcal("", `BEGIN:VTIMEZONE
TZID:Asia/Shanghai
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0800
TZOFFSETTO:+0800
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:holiday-1
DTSTART;VALUE=DATE:20250501
DTEND;VALUE=DATE:20250506
SUMMARY:Labour Day
END:VEVENT
BEGIN:VEVENT
UID:standup
DTSTART;TZID=Asia/Shanghai:20250505T093000
DTEND;TZID=Asia/Shanghai:20250505T094500
RRULE:FREQ=DAILY;COUNT=5
SUMMARY:Standup
END:VEVENT
BEGIN:VEVENT
UID:standup
RECURRENCE-ID;TZID=Asia/Shanghai:20250507T093000
DTSTART;TZID=Asia/Shanghai:20250507T110000
DTEND;TZID=Asia/Shanghai:20250507T111500
SUMMARY:Standup (late)
END:VEVENT`)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		rw.Header().Set("Content-Type", "text/calendar")
		_, _ = rw.Write([]byte(strings.ReplaceAll(feed, "\n", "\r\n")))
	}))
	t.Cleanup(srv.Close)

	w.owner.post("/calendars/subscriptions", map[string]string{"url": "ftp://example.org/x.ics"}).wantError(400, "invalid_url")

	// The real fetcher only reaches public addresses.
	var cal struct {
		ID         string `json:"id"`
		Slug       string `json:"slug"`
		Name       string `json:"name"`
		Access     string `json:"access"`
		SourceURL  string `json:"source_url"`
		FetchError string `json:"fetch_error"`
		FetchedAt  string `json:"fetched_at"`
	}
	w.owner.post("/calendars/subscriptions", map[string]string{"url": strings.Replace(srv.URL, "http://", "webcal://", 1) + "/holidays.ics", "name": "Holidays"}).
		want(200).decode(&cal)
	if !strings.Contains(cal.FetchError, "public internet") || !strings.HasPrefix(cal.SourceURL, "https://") || cal.Name != "Holidays" {
		t.Fatalf("guarded fetch: %+v", cal)
	}
	w.owner.post("/calendars/subscriptions", map[string]string{"url": srv.URL + "/holidays.ics", "name": "Holidays"}).want(200).decode(&cal)

	w.e.cals.SetHTTPClient(srv.Client())
	cal.FetchError = ""
	w.owner.post("/calendars/"+cal.ID+"/refresh", nil).want(200).decode(&cal)
	if cal.FetchError != "" || cal.FetchedAt == "" {
		t.Fatalf("refresh: %+v", cal)
	}
	d := w.e.davFor(w.owner, "owner@northquay.co", "Thunderbird")
	home := "/dav/calendars/" + d.id.String() + "/" + cal.Slug + "/"
	sync1 := parseMS(t, d.report(home, "1", `<d:sync-collection xmlns:d="DAV:"><d:sync-token/><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`).want(207))
	if len(sync1.Responses) != 2 {
		t.Fatalf("objects: %d", len(sync1.Responses))
	}
	r := parseMS(t, d.report(home, "1", calQuery("VEVENT", "20250507T000000Z", "20250507T020000Z")).want(207))
	if len(r.Responses) != 0 {
		t.Errorf("the moved standup is not at 09:30 Shanghai")
	}
	r = parseMS(t, d.report(home, "1", calQuery("VEVENT", "20250507T020000Z", "20250507T040000Z")).want(207))
	if len(r.Responses) != 1 {
		t.Errorf("the moved standup is at 11:00 Shanghai")
	}
	// Read-only for everyone, owner included.
	d.put(home+"mine.ics", "text/calendar", vevent("UID:mine", "DTSTART:20250101T100000Z"), nil).want(403)

	// The feed changes: one event goes, one changes.
	mu.Lock()
	i := strings.Index(feed, "BEGIN:VEVENT\nUID:holiday-1")
	j := strings.Index(feed[i:], "END:VEVENT\n") + i + len("END:VEVENT\n")
	feed = strings.Replace(feed[:i]+feed[j:], "COUNT=5", "COUNT=10", 1)
	mu.Unlock()
	w.owner.post("/calendars/"+cal.ID+"/refresh", nil).want(200)
	sync2 := parseMS(t, d.report(home, "1", `<d:sync-collection xmlns:d="DAV:"><d:sync-token>`+sync1.SyncToken+`</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`).want(207))
	var gone, changed int
	for _, x := range sync2.Responses {
		if x.Status == 404 {
			gone++
		} else {
			changed++
		}
	}
	if gone != 1 || changed != 1 {
		t.Fatalf("after the feed changed: %d gone, %d changed", gone, changed)
	}
	// Refreshing an unchanged feed changes nothing.
	w.owner.post("/calendars/"+cal.ID+"/refresh", nil).want(200)
	sync3 := parseMS(t, d.report(home, "1", `<d:sync-collection xmlns:d="DAV:"><d:sync-token>`+sync2.SyncToken+`</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`).want(207))
	if len(sync3.Responses) != 0 {
		t.Errorf("unchanged feed reported %d changes", len(sync3.Responses))
	}
	// A broken feed keeps what was there and says why.
	mu.Lock()
	feed = "<html>gone</html>"
	mu.Unlock()
	cal.FetchError = ""
	w.owner.post("/calendars/"+cal.ID+"/refresh", nil).want(200).decode(&cal)
	if cal.FetchError == "" {
		t.Error("no error for a broken feed")
	}
	// Ordinary calendars cannot be refreshed; subscribed ones can be renamed.
	var cals []struct {
		ID        string `json:"id"`
		IsDefault bool   `json:"is_default"`
	}
	w.owner.get("/calendars").want(200).decode(&cals)
	for _, c := range cals {
		if c.IsDefault {
			w.owner.post("/calendars/"+c.ID+"/refresh", nil).wantError(409, "not_a_subscription")
		}
	}
	w.owner.do("PATCH", "/calendars/"+cal.ID, map[string]string{"name": "China holidays"}).want(200)

	// The periodic job picks up subscriptions not fetched for an hour.
	if n, err := w.e.cals.RefreshDue(t.Context()); err != nil || n != 0 {
		t.Fatalf("nothing is due yet: %d %v", n, err)
	}
	if _, err := w.e.store.Pool().Exec(t.Context(), `UPDATE calendars SET fetched_at = now() - interval '2 hours' WHERE source_url <> ''`); err != nil {
		t.Fatal(err)
	}
	if n, err := w.e.cals.RefreshDue(t.Context()); err != nil || n != 2 {
		t.Fatalf("due: %d %v", n, err)
	}
}
