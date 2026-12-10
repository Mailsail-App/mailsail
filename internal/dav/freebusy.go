package dav

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

var (
	errorsIs = errors.Is
	errorsAs = errors.As
)

// Period is a busy stretch of time.
type Period struct {
	Start, End time.Time
	Tentative  bool
}

// Busy lists when the given calendars are busy in [from, to): opaque,
// non-cancelled events, merged.
func Busy(ctx context.Context, svc *calendar.Service, id *auth.Identity, cals []calendar.Calendar, from, to time.Time) ([]Period, error) {
	var list []Period
	for i := range cals {
		objs, err := svc.Query(ctx, id, cals[i].ID, ical.CompEvent, &from, &to)
		if err != nil {
			return nil, err
		}
		loc := cals[i].Location(nil)
		for _, o := range objs {
			p, err := ics.Parse([]byte(o.ICS))
			if err != nil {
				continue
			}
			inst, err := p.Expand(from, to, loc)
			if err != nil {
				continue
			}
			for _, in := range inst {
				if v, _ := in.Comp.Props.Text(ical.PropTransparency); strings.EqualFold(v, "TRANSPARENT") {
					continue
				}
				status, _ := in.Comp.Props.Text(ical.PropStatus)
				if strings.EqualFold(status, "CANCELLED") {
					continue
				}
				s, e := in.Start, in.End
				if !e.After(s) {
					continue
				}
				if s.Before(from) {
					s = from
				}
				if e.After(to) {
					e = to
				}
				list = append(list, Period{Start: s.UTC(), End: e.UTC(), Tentative: strings.EqualFold(status, "TENTATIVE")})
			}
		}
	}
	return merge(list), nil
}

// merge joins overlapping periods; a stretch is tentative only if every
// event covering it is.
func merge(list []Period) []Period {
	slices.SortFunc(list, func(a, b Period) int { return a.Start.Compare(b.Start) })
	var out []Period
	for _, p := range list {
		if n := len(out); n > 0 && !p.Start.After(out[n-1].End) && p.Tentative == out[n-1].Tentative {
			if p.End.After(out[n-1].End) {
				out[n-1].End = p.End
			}
			continue
		}
		out = append(out, p)
	}
	return out
}

// FreeBusy builds a VCALENDAR with one VFREEBUSY.
func FreeBusy(from, to time.Time, organizer, attendee string, busy []Period) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//Mailsail//Calendar//EN")
	fb := ical.NewComponent(ical.CompFreeBusy)
	fb.Props.SetText(ical.PropUID, uuid.NewString())
	fb.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	fb.Props.SetDateTime(ical.PropDateTimeStart, from.UTC())
	fb.Props.SetDateTime(ical.PropDateTimeEnd, to.UTC())
	if organizer != "" {
		p := ical.NewProp(ical.PropOrganizer)
		p.Value = "mailto:" + organizer
		fb.Props.Add(p)
	}
	if attendee != "" {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + attendee
		fb.Props.Add(p)
	}
	for _, b := range busy {
		p := ical.NewProp(ical.PropFreeBusy)
		p.Value = b.Start.UTC().Format("20060102T150405Z") + "/" + b.End.UTC().Format("20060102T150405Z")
		p.SetValueType(ical.ValuePeriod)
		if b.Tentative {
			p.Params.Set(ical.ParamFreeBusyType, "BUSY-TENTATIVE")
		}
		fb.Props.Add(p)
	}
	cal.Children = append(cal.Children, fb)
	return cal
}
