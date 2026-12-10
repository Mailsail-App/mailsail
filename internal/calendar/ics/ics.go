// Package ics reads iCalendar objects as CalDAV stores them: one UID per
// resource, a master component with its overridden instances, and works
// out when they occur across time zones and recurrences.
package ics

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// ErrInvalid wraps every reason an object is refused.
var ErrInvalid = errors.New("invalid calendar object")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Components a calendar object may hold.
var Components = []string{ical.CompEvent, ical.CompToDo, ical.CompJournal}

// Object is one parsed calendar resource.
type Object struct {
	Cal       *ical.Calendar
	UID       string
	Component string
	Summary   string
	// Organizer is the organizer's address, lowercased, without "mailto:".
	Organizer string
	Method    string
	// Master is the component without RECURRENCE-ID, nil when the object
	// holds only overridden instances (an invitation to one occurrence).
	Master    *ical.Component
	Overrides []*ical.Component

	zones *zones
}

// Parse reads one iCalendar object. Several components must share one UID
// and kind, with at most one master.
func Parse(data []byte) (*Object, error) {
	dec := ical.NewDecoder(bytes.NewReader(data))
	cal, err := dec.Decode()
	if err != nil {
		return nil, invalid("%v", err)
	}
	if _, err := dec.Decode(); !errors.Is(err, io.EOF) {
		return nil, invalid("more than one VCALENDAR")
	}
	return FromCalendar(cal)
}

// FromCalendar checks a decoded calendar as Parse does.
func FromCalendar(cal *ical.Calendar) (*Object, error) {
	o := &Object{Cal: cal, zones: newZones(cal)}
	if p := cal.Props.Get(ical.PropMethod); p != nil {
		o.Method = strings.ToUpper(p.Value)
	}
	for _, c := range cal.Children {
		if !slices.Contains(Components, c.Name) {
			continue
		}
		uid, _ := c.Props.Text(ical.PropUID)
		if uid == "" {
			return nil, invalid("%s without UID", c.Name)
		}
		if o.UID == "" {
			o.UID, o.Component = uid, c.Name
		} else if uid != o.UID || c.Name != o.Component {
			return nil, invalid("components with different UIDs or kinds")
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			if o.Master != nil {
				return nil, invalid("two components without RECURRENCE-ID")
			}
			o.Master = c
		} else {
			o.Overrides = append(o.Overrides, c)
		}
	}
	if o.UID == "" {
		return nil, invalid("no VEVENT, VTODO or VJOURNAL")
	}
	main := o.Master
	if main == nil {
		main = o.Overrides[0]
	}
	o.Summary, _ = main.Props.Text(ical.PropSummary)
	if p := main.Props.Get(ical.PropOrganizer); p != nil {
		o.Organizer = Address(p.Value)
	}
	return o, nil
}

// Address turns a "mailto:" URI into a lowercased address.
func Address(uri string) string {
	v := strings.TrimSpace(uri)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return strings.ToLower(v)
}

// Recurring reports whether the object has more than one instance.
func (o *Object) Recurring() bool {
	if len(o.Overrides) > 0 {
		return true
	}
	return o.Master != nil && (o.Master.Props.Get(ical.PropRecurrenceRule) != nil || o.Master.Props.Get(ical.PropRecurrenceDates) != nil)
}

// When is a parsed DATE or DATE-TIME.
type When struct {
	T      time.Time
	AllDay bool
	// Floating times have no zone and follow the viewer's.
	Floating bool
}

// value parses one DATE or DATE-TIME value of prop; loc places floating
// times and dates.
func (o *Object) value(p *ical.Prop, v string, loc *time.Location) (When, error) {
	if i := strings.IndexByte(v, '/'); i >= 0 { // PERIOD: its start
		v = v[:i]
	}
	isDate := p.Params.Get(ical.ParamValue) == string(ical.ValueDate) || len(v) == 8
	switch {
	case isDate:
		t, err := time.ParseInLocation("20060102", v, loc)
		return When{T: t, AllDay: true, Floating: true}, err
	case strings.HasSuffix(v, "Z"):
		t, err := time.Parse("20060102T150405Z", v)
		return When{T: t}, err
	}
	if tzid := p.Params.Get(ical.PropTimezoneID); tzid != "" {
		t, err := time.ParseInLocation("20060102T150405", v, o.zones.location(tzid, loc))
		return When{T: t}, err
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	return When{T: t, Floating: true}, err
}

// Time parses a single-valued date property of c, or reports ok=false
// when it is absent.
func (o *Object) Time(c *ical.Component, name string, loc *time.Location) (When, bool, error) {
	p := c.Props.Get(name)
	if p == nil {
		return When{}, false, nil
	}
	w, err := o.value(p, p.Value, loc)
	if err != nil {
		return When{}, false, invalid("%s: %v", name, err)
	}
	return w, true, nil
}

func (o *Object) times(c *ical.Component, name string, loc *time.Location) ([]When, error) {
	var out []When
	for _, p := range c.Props.Values(name) {
		for _, v := range strings.Split(p.Value, ",") {
			w, err := o.value(&p, strings.TrimSpace(v), loc)
			if err != nil {
				return nil, invalid("%s: %v", name, err)
			}
			out = append(out, w)
		}
	}
	return out, nil
}

// Span is when one component starts and ends.
func (o *Object) Span(c *ical.Component, loc *time.Location) (start When, end time.Time, ok bool, err error) {
	start, ok, err = o.Time(c, ical.PropDateTimeStart, loc)
	if err != nil {
		return
	}
	if !ok && c.Name == ical.CompToDo {
		start, ok, err = o.Time(c, ical.PropDue, loc)
		if err != nil || !ok {
			return
		}
		return start, start.T, true, nil
	}
	if !ok {
		return
	}
	if e, has, err := o.Time(c, ical.PropDateTimeEnd, loc); err != nil {
		return start, time.Time{}, false, err
	} else if has {
		return start, e.T, true, nil
	}
	if e, has, err := o.Time(c, ical.PropDue, loc); err != nil {
		return start, time.Time{}, false, err
	} else if has {
		return start, e.T, true, nil
	}
	if p := c.Props.Get(ical.PropDuration); p != nil {
		d, err := p.Duration()
		if err != nil {
			return start, time.Time{}, false, invalid("DURATION: %v", err)
		}
		return start, addDuration(start, d), true, nil
	}
	if start.AllDay {
		return start, start.T.AddDate(0, 0, 1), true, nil
	}
	return start, start.T, true, nil
}

// addDuration adds whole days on the calendar (so a day stays a day across
// a DST change) and the rest as elapsed time.
func addDuration(start When, d time.Duration) time.Time {
	days := d / (24 * time.Hour)
	return start.T.AddDate(0, 0, int(days)).Add(d - days*24*time.Hour)
}

// Instance is one occurrence.
type Instance struct {
	Start, End time.Time
	AllDay     bool
	Floating   bool
	// RecurrenceID identifies the occurrence in a recurring object, as
	// iCalendar writes it ("20250301T090000Z" or "20250301"); empty for a
	// single event.
	RecurrenceID string
	Comp         *ical.Component
	Override     bool
}

// RecurrenceKey formats an occurrence's original start as RECURRENCE-ID.
func RecurrenceKey(t time.Time, allDay bool) string {
	if allDay {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

func overlaps(start, end, from, to time.Time) bool {
	if !start.Before(to) {
		return false
	}
	if end.After(start) {
		return end.After(from)
	}
	return !start.Before(from)
}

// MaxInstances caps how many occurrences one expansion returns.
const MaxInstances = 5000

// maxSteps caps how far a rule is walked looking for the range.
const maxSteps = 200_000

// Expand lists the occurrences that overlap [from, to); loc places floating
// times and all-day dates.
func (o *Object) Expand(from, to time.Time, loc *time.Location) ([]Instance, error) {
	overridden := map[string]bool{}
	var out []Instance
	for _, c := range o.Overrides {
		rid, _, err := o.Time(c, ical.PropRecurrenceID, loc)
		if err != nil {
			return nil, err
		}
		key := RecurrenceKey(rid.T, rid.AllDay)
		overridden[key] = true
		start, end, ok, err := o.Span(c, loc)
		if err != nil {
			return nil, err
		}
		if ok && overlaps(start.T, end, from, to) {
			out = append(out, Instance{Start: start.T, End: end, AllDay: start.AllDay, Floating: start.Floating, RecurrenceID: key, Comp: c, Override: true})
		}
	}
	if o.Master == nil {
		return out, nil
	}
	start, end, ok, err := o.Span(o.Master, loc)
	if err != nil || !ok {
		return out, err
	}
	if !o.Recurring() || len(o.Overrides) > 0 && o.Master.Props.Get(ical.PropRecurrenceRule) == nil && o.Master.Props.Get(ical.PropRecurrenceDates) == nil {
		if overlaps(start.T, end, from, to) {
			out = append(out, Instance{Start: start.T, End: end, AllDay: start.AllDay, Floating: start.Floating, Comp: o.Master})
		}
		return out, nil
	}
	next, err := o.occurrences(start, loc)
	if err != nil {
		return nil, err
	}
	for steps := 0; steps < maxSteps && len(out) < MaxInstances; steps++ {
		t, more := next()
		if !more || !t.Before(to) {
			break
		}
		e := shift(start, end, t)
		key := RecurrenceKey(t, start.AllDay)
		if overridden[key] || !overlaps(t, e, from, to) {
			continue
		}
		out = append(out, Instance{Start: t, End: e, AllDay: start.AllDay, Floating: start.Floating, RecurrenceID: key, Comp: o.Master})
	}
	slices.SortFunc(out, func(a, b Instance) int { return a.Start.Compare(b.Start) })
	return out, nil
}

// shift moves the master's end along with an occurrence's start: all-day
// events keep their length in days, timed ones in elapsed time.
func shift(start When, end, t time.Time) time.Time {
	if start.AllDay {
		y1, m1, d1 := start.T.Date()
		y2, m2, d2 := end.Date()
		days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, time.UTC)).Hours() / 24)
		return t.AddDate(0, 0, days)
	}
	return t.Add(end.Sub(start.T))
}

// occurrences iterates the master's start times in order: RRULE and RDATE
// less EXDATE.
func (o *Object) occurrences(start When, loc *time.Location) (func() (time.Time, bool), error) {
	set := &rrule.Set{}
	if p := o.Master.Props.Get(ical.PropRecurrenceRule); p != nil {
		opt, err := rrule.StrToROptionInLocation(p.Value, start.T.Location())
		if err != nil {
			return nil, invalid("RRULE: %v", err)
		}
		opt.Dtstart = start.T
		r, err := rrule.NewRRule(*opt)
		if err != nil {
			return nil, invalid("RRULE: %v", err)
		}
		set.RRule(r)
	} else {
		set.RDate(start.T)
	}
	rdates, err := o.times(o.Master, ical.PropRecurrenceDates, loc)
	if err != nil {
		return nil, err
	}
	for _, w := range rdates {
		set.RDate(w.T)
	}
	exdates, err := o.times(o.Master, ical.PropExceptionDates, loc)
	if err != nil {
		return nil, err
	}
	for _, w := range exdates {
		if start.AllDay && !w.AllDay {
			// A date-time EXDATE on an all-day event: match by day.
			y, m, d := w.T.In(start.T.Location()).Date()
			w.T = time.Date(y, m, d, 0, 0, 0, 0, start.T.Location())
		}
		set.ExDate(w.T)
	}
	return set.Iterator(), nil
}

// floatSlack widens stored spans of floating and all-day times, which
// happen at a different instant in every zone.
const floatSlack = 14 * time.Hour

// Bounds is the span the object covers for time-range queries: from its
// first start to its last end, with last nil for endless recurrences. ok
// is false for objects with no dates (most to-dos), which match any range.
func (o *Object) Bounds(loc *time.Location) (first, last *time.Time, err error) {
	var lo, hi time.Time
	endless, floating := false, false
	note := func(s, e time.Time, float bool) {
		if lo.IsZero() || s.Before(lo) {
			lo = s
		}
		if e.After(hi) {
			hi = e
		}
		if s.After(hi) {
			hi = s
		}
		floating = floating || float
	}
	for _, c := range o.Overrides {
		start, end, ok, err := o.Span(c, loc)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			note(start.T, end, start.Floating)
		}
	}
	if o.Master != nil {
		start, end, ok, err := o.Span(o.Master, loc)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			note(start.T, end, start.Floating)
			if rr := o.Master.Props.Get(ical.PropRecurrenceRule); rr != nil {
				up := strings.ToUpper(rr.Value)
				if !strings.Contains(up, "COUNT=") && !strings.Contains(up, "UNTIL=") {
					endless = true
				}
			}
			if o.Recurring() && !endless {
				next, err := o.occurrences(start, loc)
				if err != nil {
					return nil, nil, err
				}
				steps := 0
				for ; steps < maxSteps; steps++ {
					t, more := next()
					if !more {
						break
					}
					note(t, shift(start, end, t), start.Floating)
				}
				endless = steps == maxSteps
			}
		}
	}
	if lo.IsZero() {
		return nil, nil, nil
	}
	if floating {
		lo, hi = lo.Add(-floatSlack), hi.Add(floatSlack)
	}
	lo = lo.UTC()
	if endless {
		return &lo, nil, nil
	}
	hi = hi.UTC()
	return &lo, &hi, nil
}

// Encode writes a calendar as iCalendar text. A component without the
// DTSTAMP the format requires gets one from LAST-MODIFIED or CREATED, or
// a fixed date, so the same input always encodes the same.
func Encode(cal *ical.Calendar) ([]byte, error) {
	for _, c := range cal.Children {
		if !slices.Contains(Components, c.Name) || c.Props.Get(ical.PropDateTimeStamp) != nil {
			continue
		}
		v := "19700101T000000Z"
		for _, name := range []string{ical.PropLastModified, ical.PropCreated} {
			if p := c.Props.Get(name); p != nil && strings.HasSuffix(p.Value, "Z") {
				v = p.Value
				break
			}
		}
		c.Props.Set(&ical.Prop{Name: ical.PropDateTimeStamp, Params: ical.Params{}, Value: v})
	}
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
