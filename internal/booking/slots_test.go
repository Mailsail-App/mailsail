package booking

import (
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/calendar"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestSlotsAcrossDST(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	r := &slotRules{
		Loc: ny, Rules: []Rule{{Day: 0, Start: "00:00", End: "05:00"}},
		Duration: time.Hour, Earliest: time.Time{}, Latest: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	// 8 March 2026: clocks jump from 02:00 to 03:00 in New York, so the
	// window is four hours long and 02:00 does not exist.
	got := r.slots(time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC))
	want := []string{"2026-03-08T05:00:00Z", "2026-03-08T06:00:00Z", "2026-03-08T07:00:00Z", "2026-03-08T08:00:00Z"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i, w := range want {
		if got[i].Format(time.RFC3339) != w {
			t.Fatalf("slot %d = %s, want %s (all %v)", i, got[i].Format(time.RFC3339), w, got)
		}
	}
}

func TestSlotsBuffersAndLimits(t *testing.T) {
	r := &slotRules{
		Loc: time.UTC, Rules: []Rule{{Day: 1, Start: "09:00", End: "12:00"}},
		Duration: 30 * time.Minute, BufBefore: 10 * time.Minute, BufAfter: 15 * time.Minute,
		Earliest: time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC), Latest: time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC),
		Busy: []calendar.Period{{Start: time.Date(2026, 3, 2, 10, 30, 0, 0, time.UTC), End: time.Date(2026, 3, 2, 10, 45, 0, 0, time.UTC)}},
	}
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	got := r.slots(day, day.Add(24*time.Hour))
	// 09:00 is too soon; 10:00 ends 10:30 + 15 min buffer, into the event;
	// 11:00 starts 10 min before is 10:50, clear; 11:30 is past Latest.
	want := []string{"09:30", "11:00"}
	if len(got) != len(want) || got[0].Format("15:04") != want[0] || got[1].Format("15:04") != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}
	r.DailyLimit, r.DayCounts = 1, map[string]int{"2026-03-02": 1}
	if got := r.slots(day, day.Add(24*time.Hour)); len(got) != 0 {
		t.Fatalf("a full day still has slots: %v", got)
	}
}
