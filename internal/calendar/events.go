package calendar

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
	"github.com/teambition/rrule-go"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

// Person is an organizer or attendee.
type Person struct {
	Email  string `json:"email"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"`
}

// Event is one occurrence of an event as the web client shows it.
// All-day events start and end at midnight UTC on their dates (the end
// exclusive).
type Event struct {
	CalendarID uuid.UUID `json:"calendar_id"`
	// Name identifies the event within its calendar.
	Name string `json:"name"`
	UID  string `json:"uid"`
	ETag string `json:"etag"`
	// RecurrenceID identifies the occurrence of a recurring event.
	RecurrenceID string    `json:"recurrence_id,omitempty"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	AllDay       bool      `json:"all_day"`
	// TimeZone is the zone the event was written in; empty for UTC or
	// floating times.
	TimeZone    string `json:"time_zone"`
	Summary     string `json:"summary"`
	Location    string `json:"location"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Recurring   bool   `json:"recurring"`
	RRule       string `json:"rrule,omitempty"`
	// SeriesStart is when a recurring series begins (its first
	// occurrence as written), for editing the whole series.
	SeriesStart *time.Time `json:"series_start,omitempty"`
	Organizer   *Person    `json:"organizer,omitempty"`
	Attendees   []Person   `json:"attendees"`
	// Alarms are reminders, in minutes before the start.
	Alarms   []int `json:"alarms"`
	ReadOnly bool  `json:"read_only"`
}

// EventInput is a new or changed event.
type EventInput struct {
	Summary     string    `json:"summary"`
	Location    string    `json:"location"`
	Description string    `json:"description"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllDay      bool      `json:"all_day"`
	TimeZone    string    `json:"time_zone"`
	// RRule is an RFC 5545 rule such as "FREQ=WEEKLY;BYDAY=MO", for the
	// whole series; empty for none.
	RRule     string   `json:"rrule"`
	Attendees []Person `json:"attendees"`
	// Organizer is the address invitations come from; by default the
	// user's first mailbox.
	Organizer string `json:"organizer"`
	Alarms    []int  `json:"alarms"`
	Status    string `json:"status"`
}

// MaxRange is the longest range Events expands.
const MaxRange = 400 * 24 * time.Hour

// Events lists the occurrences in [from, to) of the events in the given
// calendars (all the user can see when none are given).
func (s *Service) Events(ctx context.Context, id *auth.Identity, calIDs []uuid.UUID, from, to time.Time) ([]Event, error) {
	if !to.After(from) || to.Sub(from) > MaxRange {
		return nil, apperr.Invalid("invalid_range", "Ask for at most 400 days, with the end after the start.")
	}
	cals, err := s.Calendars(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []Event{}
	for _, c := range cals {
		if len(calIDs) > 0 && !slices.Contains(calIDs, c.ID) {
			continue
		}
		objs, err := s.Query(ctx, id, c.ID, ical.CompEvent, &from, &to)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			p, err := ics.Parse([]byte(o.ICS))
			if err != nil {
				continue
			}
			inst, err := p.Expand(from, to, c.Location(nil))
			if err != nil {
				continue
			}
			for _, in := range inst {
				out = append(out, toEvent(&c, &o, p, in))
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

func toEvent(c *Calendar, o *Object, p *ics.Object, in ics.Instance) Event {
	comp := in.Comp
	e := Event{
		CalendarID: c.ID, Name: o.Name, UID: o.UID, ETag: o.ETag, RecurrenceID: in.RecurrenceID,
		Start: in.Start, End: in.End, AllDay: in.AllDay, Recurring: p.Recurring(),
		Attendees: []Person{}, Alarms: []int{}, ReadOnly: !c.Writable(),
	}
	if in.AllDay {
		e.Start = time.Date(in.Start.Year(), in.Start.Month(), in.Start.Day(), 0, 0, 0, 0, time.UTC)
		e.End = time.Date(in.End.Year(), in.End.Month(), in.End.Day(), 0, 0, 0, 0, time.UTC)
	}
	if dt := comp.Props.Get(ical.PropDateTimeStart); dt != nil {
		e.TimeZone = dt.Params.Get(ical.PropTimezoneID)
	}
	e.Summary, _ = comp.Props.Text(ical.PropSummary)
	e.Location, _ = comp.Props.Text(ical.PropLocation)
	e.Description, _ = comp.Props.Text(ical.PropDescription)
	e.Status, _ = comp.Props.Text(ical.PropStatus)
	e.Status = strings.ToUpper(e.Status)
	if p.Master != nil {
		if r := p.Master.Props.Get(ical.PropRecurrenceRule); r != nil {
			e.RRule = r.Value
		}
		if e.Recurring {
			if st, _, ok, err := p.Span(p.Master, c.Location(nil)); ok && err == nil {
				t := st.T
				if st.AllDay {
					t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
				}
				e.SeriesStart = &t
			}
		}
	}
	if org := comp.Props.Get(ical.PropOrganizer); org != nil {
		e.Organizer = &Person{Email: ics.Address(org.Value), Name: org.Params.Get(ical.ParamCommonName)}
	}
	for _, a := range comp.Props.Values(ical.PropAttendee) {
		st := strings.ToUpper(a.Params.Get(ical.ParamParticipationStatus))
		if st == "" {
			st = "NEEDS-ACTION"
		}
		e.Attendees = append(e.Attendees, Person{Email: ics.Address(a.Value), Name: a.Params.Get(ical.ParamCommonName), Status: st})
	}
	e.Alarms = alarmsOf(comp)
	return e
}

// alarmsOf lists a component's reminders set relative to its start.
func alarmsOf(c *ical.Component) []int {
	out := []int{}
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			continue
		}
		t := a.Props.Get(ical.PropTrigger)
		if t == nil || strings.EqualFold(t.Params.Get("RELATED"), "END") || t.Params.Get(ical.ParamValue) == "DATE-TIME" {
			continue
		}
		d, err := t.Duration()
		if err != nil || d > 0 {
			continue
		}
		out = append(out, int(-d/time.Minute))
	}
	sort.Ints(out)
	return slices.Compact(out)
}

func (in *EventInput) check() error {
	in.Summary = strings.TrimSpace(in.Summary)
	if len(in.Summary) > 1000 || len(in.Location) > 1000 || len(in.Description) > 64<<10 {
		return apperr.Invalid("invalid_event", "The title, place or description is too long.")
	}
	if in.Start.IsZero() || in.End.Before(in.Start) {
		return apperr.Invalid("invalid_time", "The event must end after it starts.")
	}
	if in.AllDay {
		in.Start = time.Date(in.Start.Year(), in.Start.Month(), in.Start.Day(), 0, 0, 0, 0, time.UTC)
		in.End = time.Date(in.End.Year(), in.End.Month(), in.End.Day(), 0, 0, 0, 0, time.UTC)
		if !in.End.After(in.Start) {
			in.End = in.Start.AddDate(0, 0, 1)
		}
	}
	if in.TimeZone != "" {
		if _, err := time.LoadLocation(in.TimeZone); err != nil || in.TimeZone == "Local" {
			return apperr.Invalid("invalid_time_zone", "Unknown time zone %q.", in.TimeZone)
		}
	}
	if in.RRule != "" {
		in.RRule = strings.TrimPrefix(strings.TrimSpace(in.RRule), "RRULE:")
		if _, err := rrule.StrToROption(in.RRule); err != nil || len(in.RRule) > 500 {
			return apperr.Invalid("invalid_rrule", "The repeat rule is not valid.")
		}
	}
	if len(in.Attendees) > 200 || len(in.Alarms) > 10 {
		return apperr.Invalid("invalid_event", "Too many attendees or reminders.")
	}
	for i, a := range in.Attendees {
		a.Email = strings.ToLower(strings.TrimSpace(a.Email))
		if !strings.Contains(a.Email, "@") || strings.ContainsAny(a.Email, " <>,;\"") || len(a.Email) > 254 {
			return apperr.Invalid("invalid_attendee", "%q is not an email address.", a.Email)
		}
		in.Attendees[i] = a
	}
	for _, m := range in.Alarms {
		if m < 0 || m > 40320 {
			return apperr.Invalid("invalid_alarm", "Reminders can be up to four weeks before.")
		}
	}
	switch strings.ToUpper(in.Status) {
	case "", "CONFIRMED", "TENTATIVE", "CANCELLED":
		in.Status = strings.ToUpper(in.Status)
	default:
		return apperr.Invalid("invalid_status", "Unknown status.")
	}
	return nil
}

// setTime writes DTSTART/DTEND (or a RECURRENCE-ID) in the event's zone.
func setTime(c *ical.Component, name string, t time.Time, allDay bool, zone string) {
	p := &ical.Prop{Name: name, Params: ical.Params{}}
	switch {
	case allDay:
		p.Params.Set(ical.ParamValue, "DATE")
		p.Value = t.Format("20060102")
	case zone != "":
		loc, _ := time.LoadLocation(zone)
		p.Params.Set(ical.PropTimezoneID, zone)
		p.Value = t.In(loc).Format("20060102T150405")
	default:
		p.Value = t.UTC().Format("20060102T150405Z")
	}
	c.Props.Set(p)
}

func setText(c *ical.Component, name, v string) {
	if v == "" {
		c.Props.Del(name)
		return
	}
	c.Props.SetText(name, v)
}

// apply writes the input's fields into a component, keeping what it does
// not know about. Existing attendees keep their answers.
func apply(c *ical.Component, in *EventInput, organizer, organizerName string, series bool) {
	setText(c, ical.PropSummary, in.Summary)
	setText(c, ical.PropLocation, in.Location)
	setText(c, ical.PropDescription, in.Description)
	setText(c, ical.PropStatus, in.Status)
	setTime(c, ical.PropDateTimeStart, in.Start, in.AllDay, in.TimeZone)
	setTime(c, ical.PropDateTimeEnd, in.End, in.AllDay, in.TimeZone)
	c.Props.Del(ical.PropDuration)
	if series {
		if in.RRule == "" {
			c.Props.Del(ical.PropRecurrenceRule)
		} else {
			c.Props.Set(&ical.Prop{Name: ical.PropRecurrenceRule, Params: ical.Params{}, Value: in.RRule})
		}
	}
	prev := map[string]ical.Prop{}
	for _, a := range c.Props.Values(ical.PropAttendee) {
		prev[ics.Address(a.Value)] = a
	}
	c.Props.Del(ical.PropAttendee)
	if len(in.Attendees) == 0 {
		c.Props.Del(ical.PropOrganizer)
	} else {
		if c.Props.Get(ical.PropOrganizer) == nil {
			o := ical.NewProp(ical.PropOrganizer)
			o.Value = "mailto:" + organizer
			if organizerName != "" {
				o.Params.Set(ical.ParamCommonName, organizerName)
			}
			c.Props.Set(o)
		}
		org := ics.Address(c.Props.Get(ical.PropOrganizer).Value)
		list := append([]Person{{Email: org, Name: organizerName}}, in.Attendees...)
		seen := map[string]bool{}
		for i, a := range list {
			if seen[a.Email] {
				continue
			}
			seen[a.Email] = true
			if p, ok := prev[a.Email]; ok {
				c.Props.Add(&p)
				continue
			}
			p := ical.NewProp(ical.PropAttendee)
			p.Value = "mailto:" + a.Email
			if a.Name != "" {
				p.Params.Set(ical.ParamCommonName, a.Name)
			}
			if i == 0 {
				p.Params.Set(ical.ParamParticipationStatus, "ACCEPTED")
			} else {
				p.Params.Set(ical.ParamParticipationStatus, "NEEDS-ACTION")
				p.Params.Set("RSVP", "TRUE")
			}
			c.Props.Add(p)
		}
	}
	if in.Alarms != nil {
		kept := c.Children[:0]
		for _, ch := range c.Children {
			if ch.Name != ical.CompAlarm {
				kept = append(kept, ch)
			}
		}
		c.Children = kept
		for _, m := range in.Alarms {
			a := ical.NewComponent(ical.CompAlarm)
			a.Props.SetText(ical.PropAction, "DISPLAY")
			a.Props.SetText(ical.PropDescription, "Reminder")
			a.Props.Set(&ical.Prop{Name: ical.PropTrigger, Params: ical.Params{}, Value: "-PT" + strconv.Itoa(m) + "M"})
			c.Children = append(c.Children, a)
		}
	}
	c.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	c.Props.SetDateTime(ical.PropLastModified, time.Now().UTC())
}

func bumpSequence(c *ical.Component) {
	n := 0
	if p := c.Props.Get(ical.PropSequence); p != nil {
		n, _ = strconv.Atoi(strings.TrimSpace(p.Value))
	}
	c.Props.Set(&ical.Prop{Name: ical.PropSequence, Params: ical.Params{}, Value: strconv.Itoa(n + 1)})
}

func (s *Service) organizer(ctx context.Context, id *auth.Identity, want string) (string, string, error) {
	addrs, err := s.Addresses(ctx, id.TenantID, id.UserID)
	if err != nil {
		return "", "", err
	}
	want = strings.ToLower(strings.TrimSpace(want))
	if want != "" {
		if !slices.Contains(addrs, want) {
			return "", "", apperr.Invalid("invalid_organizer", "You can only invite from one of your own addresses.")
		}
		return want, id.DisplayName, nil
	}
	if len(addrs) > 1 {
		return addrs[1], id.DisplayName, nil // the first mailbox: one that can send
	}
	return "", "", apperr.Invalid("no_sending_address", "You need a mailbox to invite people.")
}

// CreateEvent adds an event; invitations go out when it has attendees.
func (s *Service) CreateEvent(ctx context.Context, id *auth.Identity, calID uuid.UUID, in EventInput) (Event, error) {
	if err := in.check(); err != nil {
		return Event{}, err
	}
	org, orgName := "", ""
	if len(in.Attendees) > 0 {
		var err error
		if org, orgName, err = s.organizer(ctx, id, in.Organizer); err != nil {
			return Event{}, err
		}
	}
	uid := uuid.NewString()
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//Mailsail//Calendar//EN")
	ev := ical.NewComponent(ical.CompEvent)
	ev.Props.SetText(ical.PropUID, uid)
	ev.Props.SetDateTime(ical.PropCreated, time.Now().UTC())
	ev.Props.Set(&ical.Prop{Name: ical.PropSequence, Params: ical.Params{}, Value: "0"})
	apply(ev, &in, org, orgName, true)
	cal.Children = append(cal.Children, ev)
	return s.putEvent(ctx, id, calID, uid+".ics", cal, PutOptions{Conditions: Conditions{IfNoneMatch: "*"}}, "")
}

func (s *Service) putEvent(ctx context.Context, id *auth.Identity, calID uuid.UUID, name string, cal *ical.Calendar, opt PutOptions, rid string) (Event, error) {
	data, err := ics.Encode(cal)
	if err != nil {
		return Event{}, apperr.Invalid("invalid_event", "%v", err)
	}
	obj, _, err := s.Put(ctx, id, calID, name, data, opt)
	if err != nil {
		return Event{}, err
	}
	c, err := s.Calendar(ctx, id, calID)
	if err != nil {
		return Event{}, err
	}
	p, err := ics.Parse(data)
	if err != nil {
		return Event{}, err
	}
	comp := p.Master
	for _, o := range p.Overrides {
		if rid != "" && ics.RecurrenceKey(recurrenceTime(p, o)) == rid {
			comp = o
		}
	}
	if comp == nil {
		comp = p.Overrides[0]
	}
	start, end, _, _ := p.Span(comp, c.Location(nil))
	return toEvent(&c, &obj, p, ics.Instance{Start: start.T, End: end, AllDay: start.AllDay, Floating: start.Floating, RecurrenceID: rid, Comp: comp}), nil
}

func recurrenceTime(p *ics.Object, c *ical.Component) (time.Time, bool) {
	w, _, _ := p.Time(c, ical.PropRecurrenceID, time.UTC)
	if w.AllDay {
		return w.T, true
	}
	return w.T.UTC(), false
}

// UpdateEvent changes an event: the whole series, or with recurrenceID
// one occurrence. Attendees hear about it when the change matters to them.
func (s *Service) UpdateEvent(ctx context.Context, id *auth.Identity, calID uuid.UUID, name, recurrenceID, ifMatch string, in EventInput) (Event, error) {
	if ifMatch != "" {
		return s.updateEvent(ctx, id, calID, name, recurrenceID, ifMatch, in)
	}
	// Without a condition from the client the change applies to the event
	// as it is: a write in between, such as a guest's answer, is read again.
	for try := 1; ; try++ {
		ev, err := s.updateEvent(ctx, id, calID, name, recurrenceID, "", in)
		if !errors.Is(err, ErrPrecondition) || try == 3 {
			return ev, err
		}
	}
}

func (s *Service) updateEvent(ctx context.Context, id *auth.Identity, calID uuid.UUID, name, recurrenceID, ifMatch string, in EventInput) (Event, error) {
	if err := in.check(); err != nil {
		return Event{}, err
	}
	obj, err := s.Object(ctx, id, calID, name)
	if err != nil {
		return Event{}, err
	}
	p, err := ics.Parse([]byte(obj.ICS))
	if err != nil {
		return Event{}, apperr.Invalid("invalid_calendar_data", "%v", err)
	}
	if p.Component != ical.CompEvent {
		return Event{}, apperr.Invalid("unsupported_component", "Only events can be edited here.")
	}
	org, orgName := "", ""
	if len(in.Attendees) > 0 {
		if cur := p.Organizer; cur != "" {
			org = cur
		} else if org, orgName, err = s.organizer(ctx, id, in.Organizer); err != nil {
			return Event{}, err
		}
	}
	target := p.Master
	if recurrenceID != "" {
		target = nil
		for _, o := range p.Overrides {
			if ics.RecurrenceKey(recurrenceTime(p, o)) == recurrenceID {
				target = o
			}
		}
		if target == nil {
			if p.Master == nil {
				return Event{}, apperr.ErrNotFound
			}
			target, err = newOverride(p, recurrenceID)
			if err != nil {
				return Event{}, err
			}
			p.Cal.Children = append(p.Cal.Children, target)
		}
	}
	if target == nil {
		target = p.Overrides[0]
	}
	before := fingerprintOf(target)
	apply(target, &in, org, orgName, recurrenceID == "")
	if before != fingerprintOf(target) {
		bumpSequence(target)
	}
	if ifMatch == "" {
		ifMatch = obj.ETag
	}
	return s.putEvent(ctx, id, calID, name, p.Cal, PutOptions{Conditions: Conditions{IfMatch: ifMatch}}, recurrenceID)
}

// newOverride copies the master as the occurrence recurrenceID.
func newOverride(p *ics.Object, recurrenceID string) (*ical.Component, error) {
	m := p.Master
	start, _, _, err := p.Span(m, time.UTC)
	if err != nil {
		return nil, err
	}
	var t time.Time
	if start.AllDay {
		t, err = time.Parse("20060102", recurrenceID)
	} else {
		t, err = time.Parse("20060102T150405Z", recurrenceID)
	}
	if err != nil {
		return nil, apperr.Invalid("invalid_recurrence_id", "Unknown occurrence.")
	}
	o := ical.NewComponent(m.Name)
	for name, props := range m.Props {
		switch name {
		case ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates:
			continue
		}
		o.Props[name] = slices.Clone(props)
	}
	o.Children = append(o.Children, m.Children...)
	zone := ""
	if dt := m.Props.Get(ical.PropDateTimeStart); dt != nil {
		zone = dt.Params.Get(ical.PropTimezoneID)
		if zone != "" {
			if _, err := time.LoadLocation(zone); err != nil {
				zone = "" // a zone only the client knows: name it in UTC
			}
		}
	}
	setTime(o, ical.PropRecurrenceID, t, start.AllDay, zone)
	return o, nil
}

var significantProps = []string{ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropRecurrenceRule, ical.PropSummary, ical.PropLocation, ical.PropDescription, ical.PropStatus}

func fingerprintOf(c *ical.Component) string {
	var b strings.Builder
	for _, n := range significantProps {
		for _, p := range c.Props.Values(n) {
			b.WriteString(n + p.Params.Get(ical.PropTimezoneID) + p.Value + "|")
		}
	}
	return b.String()
}

// DeleteEvent deletes an event, or with recurrenceID one occurrence.
func (s *Service) DeleteEvent(ctx context.Context, id *auth.Identity, calID uuid.UUID, name, recurrenceID, ifMatch string) error {
	if recurrenceID == "" {
		return s.DeleteObject(ctx, id, calID, name, DeleteOptions{IfMatch: ifMatch})
	}
	obj, err := s.Object(ctx, id, calID, name)
	if err != nil {
		return err
	}
	p, err := ics.Parse([]byte(obj.ICS))
	if err != nil {
		return apperr.Invalid("invalid_calendar_data", "%v", err)
	}
	if p.Master == nil {
		return s.DeleteObject(ctx, id, calID, name, DeleteOptions{IfMatch: ifMatch})
	}
	kept := p.Cal.Children[:0]
	for _, c := range p.Cal.Children {
		if c.Props.Get(ical.PropRecurrenceID) != nil && ics.RecurrenceKey(recurrenceTime(p, c)) == recurrenceID {
			continue
		}
		kept = append(kept, c)
	}
	p.Cal.Children = kept
	ov, err := newOverride(p, recurrenceID)
	if err != nil {
		return err
	}
	rid := ov.Props.Get(ical.PropRecurrenceID)
	ex := &ical.Prop{Name: ical.PropExceptionDates, Params: rid.Params, Value: rid.Value}
	p.Master.Props.Add(ex)
	bumpSequence(p.Master)
	data, err := ics.Encode(p.Cal)
	if err != nil {
		return err
	}
	if ifMatch == "" {
		ifMatch = obj.ETag
	}
	_, _, err = s.Put(ctx, id, calID, name, data, PutOptions{Conditions: Conditions{IfMatch: ifMatch}})
	return err
}

// ImportResult counts what an import did.
type ImportResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
	// Existing counts events ImportMissing found already there.
	Existing int `json:"existing,omitempty"`
}

// Import adds the events and tasks of an .ics file (such as a Google
// Calendar export) to a calendar. Events already there (same UID) are
// replaced; no invitations are sent.
func (s *Service) Import(ctx context.Context, id *auth.Identity, calID uuid.UUID, data []byte) (ImportResult, error) {
	return s.importFeed(ctx, id, calID, data, false)
}

// ImportMissing is Import that leaves events already there (same UID) as
// they are, counting them in Existing: importing the same file again
// changes nothing.
func (s *Service) ImportMissing(ctx context.Context, id *auth.Identity, calID uuid.UUID, data []byte) (ImportResult, error) {
	return s.importFeed(ctx, id, calID, data, true)
}

func (s *Service) importFeed(ctx context.Context, id *auth.Identity, calID uuid.UUID, data []byte, keep bool) (ImportResult, error) {
	var res ImportResult
	if len(data) > MaxFeedBytes {
		return res, apperr.New(http.StatusRequestEntityTooLarge, "file_too_large", "The file is larger than 20 MB.")
	}
	if c, err := s.Calendar(ctx, id, calID); err != nil {
		return res, err
	} else if !c.Writable() {
		return res, errReadOnly
	}
	objs, err := splitFeed(data)
	if err != nil {
		return res, apperr.Invalid("invalid_calendar_data", "This is not an iCalendar (.ics) file.")
	}
	if len(objs) == 0 {
		return res, apperr.Invalid("invalid_calendar_data", "The file has no events.")
	}
	for name, o := range objs {
		if existing, err := s.ObjectByUID(ctx, id, calID, o.parsed.UID); err == nil {
			if keep {
				res.Existing++
				continue
			}
			name = existing.Name
		}
		_, created, err := s.Put(ctx, id, calID, name, o.data, PutOptions{NoScheduling: true})
		switch {
		case err == nil && created:
			res.Created++
		case err == nil:
			res.Updated++
		case errors.Is(err, errReadOnly) || errors.Is(err, apperr.ErrNotFound):
			return res, err
		default:
			res.Skipped++
		}
	}
	return res, nil
}
