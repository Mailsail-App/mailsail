package booking

import (
	"slices"
	"time"

	"github.com/mailsail-app/mailsail/internal/calendar"
)

// Rule is one weekly stretch of availability, in the type's time zone:
// Day is 0 (Sunday) to 6, Start and End are "15:04"; End may be "24:00".
type Rule struct {
	Day   int    `json:"day"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// minutes parses "15:04" (or "24:00") into minutes after midnight.
func minutes(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, m := int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' || s[3] < '0' || s[3] > '5' || s[4] < '0' || s[4] > '9' {
		return 0, false
	}
	if h > 24 || h == 24 && m != 0 {
		return 0, false
	}
	return h*60 + m, true
}

// clock is the instant at the given minutes after midnight on a local
// date. Times that do not exist (skipped by a DST change) move forward.
func clock(y int, mo time.Month, d, mins int, loc *time.Location) time.Time {
	return time.Date(y, mo, d, mins/60, mins%60, 0, 0, loc)
}

// slotRules are the inputs of slot computation.
type slotRules struct {
	Loc       *time.Location
	Rules     []Rule
	Duration  time.Duration
	Interval  time.Duration
	BufBefore time.Duration
	BufAfter  time.Duration
	// Starts must be in [Earliest, Latest].
	Earliest, Latest time.Time
	// DailyLimit caps bookings per local day (0: none); DayCounts has the
	// bookings already made, by local date "2006-01-02".
	DailyLimit int
	DayCounts  map[string]int
	Busy       []calendar.Period
}

// slots lists the free start times in [from, to), sorted.
func (r *slotRules) slots(from, to time.Time) []time.Time {
	step := r.Interval
	if step <= 0 {
		step = r.Duration
	}
	if step <= 0 || !to.After(from) {
		return nil
	}
	seen := map[time.Time]bool{}
	var out []time.Time
	first := from.In(r.Loc)
	day := time.Date(first.Year(), first.Month(), first.Day()-1, 12, 0, 0, 0, r.Loc)
	for ; day.Before(to.Add(48 * time.Hour)); day = time.Date(day.Year(), day.Month(), day.Day()+1, 12, 0, 0, 0, r.Loc) {
		key := day.Format(time.DateOnly)
		if r.DailyLimit > 0 && r.DayCounts[key] >= r.DailyLimit {
			continue
		}
		for _, rule := range r.Rules {
			if rule.Day != int(day.Weekday()) {
				continue
			}
			a, ok1 := minutes(rule.Start)
			b, ok2 := minutes(rule.End)
			if !ok1 || !ok2 || b <= a {
				continue
			}
			ws := clock(day.Year(), day.Month(), day.Day(), a, r.Loc)
			we := clock(day.Year(), day.Month(), day.Day(), b, r.Loc)
			for s := ws; !s.Add(r.Duration).After(we); s = s.Add(step) {
				if s.Before(from) || !s.Before(to) || s.Before(r.Earliest) || s.After(r.Latest) || seen[s] {
					continue
				}
				if r.free(s, s.Add(r.Duration)) {
					seen[s] = true
					out = append(out, s.UTC())
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// free reports whether [start, end), with the buffers around it, clears
// every busy period. Other bookings keep their own buffers too, so two
// bookings are always at least a buffer apart.
func (r *slotRules) free(start, end time.Time) bool {
	lo, hi := start.Add(-r.BufBefore), end.Add(r.BufAfter)
	for _, b := range r.Busy {
		bs, be := b.Start, b.End
		if b.Booking {
			bs, be = bs.Add(-r.BufBefore), be.Add(r.BufAfter)
			lo, hi := start, end
			if lo.Before(be) && bs.Before(hi) {
				return false
			}
		}
		if lo.Before(b.End) && b.Start.Before(hi) {
			return false
		}
	}
	return true
}
