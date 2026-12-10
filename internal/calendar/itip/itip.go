// Package itip implements calendar scheduling over email (iTIP, RFC 5546,
// carried as RFC 6047 iMIP): working out the invitations, updates,
// cancellations and replies a change calls for, and applying those that
// arrive.
package itip

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

// iTIP methods.
const (
	Request = "REQUEST"
	Reply   = "REPLY"
	Cancel  = "CANCEL"
)

// Participation statuses an attendee can answer with.
const (
	NeedsAction = "NEEDS-ACTION"
	Accepted    = "ACCEPTED"
	Declined    = "DECLINED"
	Tentative   = "TENTATIVE"
)

// Message is one scheduling message to send.
type Message struct {
	Method string
	// From is the sender's calendar-user address.
	From     string
	FromName string
	To       []string
	Subject  string
	Text     string
	ICS      []byte
}

// Attendee is an ATTENDEE of a component.
type Attendee struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Role     string `json:"role"`
	external bool   // SCHEDULE-AGENT other than SERVER
}

func attendeesOf(c *ical.Component) []Attendee {
	var out []Attendee
	for _, p := range c.Props.Values(ical.PropAttendee) {
		a := Attendee{
			Email: ics.Address(p.Value), Name: p.Params.Get(ical.ParamCommonName),
			Status: strings.ToUpper(p.Params.Get(ical.ParamParticipationStatus)), Role: strings.ToUpper(p.Params.Get(ical.ParamRole)),
		}
		if a.Status == "" {
			a.Status = NeedsAction
		}
		if ag := strings.ToUpper(p.Params.Get("SCHEDULE-AGENT")); ag != "" && ag != "SERVER" {
			a.external = true
		}
		if a.Email != "" && strings.Contains(a.Email, "@") {
			out = append(out, a)
		}
	}
	return out
}

// components returns the master (if any) then the overrides.
func components(o *ics.Object) []*ical.Component {
	if o == nil {
		return nil
	}
	var out []*ical.Component
	if o.Master != nil {
		out = append(out, o.Master)
	}
	return append(out, o.Overrides...)
}

// Key identifies a component within its object: "" for the master, the
// recurrence key for an override.
func Key(o *ics.Object, c *ical.Component) string {
	if c.Props.Get(ical.PropRecurrenceID) == nil {
		return ""
	}
	w, ok, err := o.Time(c, ical.PropRecurrenceID, time.UTC)
	if err != nil || !ok {
		v := c.Props.Get(ical.PropRecurrenceID).Value
		return v
	}
	if w.AllDay {
		return ics.RecurrenceKey(w.T, true)
	}
	return ics.RecurrenceKey(w.T.UTC(), false)
}

func byKey(o *ics.Object) map[string]*ical.Component {
	m := map[string]*ical.Component{}
	for _, c := range components(o) {
		m[Key(o, c)] = c
	}
	return m
}

// organizerOf returns the object's organizer and whether the server should
// schedule for them.
func organizerOf(o *ics.Object) (string, string, bool) {
	for _, c := range components(o) {
		if p := c.Props.Get(ical.PropOrganizer); p != nil {
			ag := strings.ToUpper(p.Params.Get("SCHEDULE-AGENT"))
			return ics.Address(p.Value), p.Params.Get(ical.ParamCommonName), ag == "" || ag == "SERVER"
		}
	}
	return "", "", false
}

func sequence(c *ical.Component) int {
	if p := c.Props.Get(ical.PropSequence); p != nil {
		n, _ := strconv.Atoi(strings.TrimSpace(p.Value))
		return n
	}
	return 0
}

func setSequence(c *ical.Component, n int) {
	c.Props.Set(&ical.Prop{Name: ical.PropSequence, Params: ical.Params{}, Value: strconv.Itoa(n)})
}

// significant are the properties whose change attendees must hear about.
var significant = []string{
	ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDuration, ical.PropDue, ical.PropRecurrenceRule,
	ical.PropRecurrenceDates, ical.PropExceptionDates, ical.PropSummary, ical.PropLocation, ical.PropDescription,
	ical.PropStatus, ical.PropURL,
}

func fingerprint(o *ics.Object) string {
	var parts []string
	for _, c := range components(o) {
		var b strings.Builder
		b.WriteString(Key(o, c))
		for _, name := range significant {
			for _, p := range c.Props.Values(name) {
				b.WriteString("|" + name + ";" + p.Params.Get(ical.PropTimezoneID) + ":" + p.Value)
			}
		}
		parts = append(parts, b.String())
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}

// attendeeSet is every attendee of the object the server schedules for.
func attendeeSet(o *ics.Object, organizer string) []string {
	var out []string
	for _, c := range components(o) {
		for _, a := range attendeesOf(c) {
			if a.Email != organizer && !a.external && !slices.Contains(out, a.Email) {
				out = append(out, a.Email)
			}
		}
	}
	return out
}

func cancelled(o *ics.Object) bool {
	if o == nil || o.Master == nil {
		return false
	}
	s, _ := o.Master.Props.Text(ical.PropStatus)
	return strings.EqualFold(s, "CANCELLED")
}

// Outgoing works out the messages a change by the owner of a calendar
// (whose addresses are self) calls for: as organizer, requests and
// cancellations; as attendee, replies. old is nil for a new object, new
// nil for a deleted one.
func Outgoing(old, new *ics.Object, self []string, now time.Time) []Message {
	ref := new
	if ref == nil {
		ref = old
	}
	if ref == nil || ref.Component == ical.CompJournal {
		return nil
	}
	organizer, orgName, serverScheduled := organizerOf(ref)
	if organizer == "" || !serverScheduled {
		return nil
	}
	if slices.Contains(self, organizer) {
		return organizerMessages(old, new, organizer, orgName, now)
	}
	return attendeeReply(old, new, self, organizer, now)
}

func organizerMessages(old, new *ics.Object, organizer, orgName string, now time.Time) []Message {
	var msgs []Message
	if new == nil || cancelled(new) && !cancelled(old) {
		src := old
		if src == nil {
			src = new
		}
		if to := attendeeSet(src, organizer); len(to) > 0 && (old == nil || !cancelled(old)) {
			msgs = append(msgs, build(Cancel, src, organizer, orgName, to, nil, now))
		}
		return msgs
	}
	if cancelled(new) {
		return nil
	}
	current := attendeeSet(new, organizer)
	var before []string
	if old != nil {
		before = attendeeSet(old, organizer)
	}
	var removed, added []string
	for _, a := range before {
		if !slices.Contains(current, a) {
			removed = append(removed, a)
		}
	}
	for _, a := range current {
		if !slices.Contains(before, a) {
			added = append(added, a)
		}
	}
	if len(removed) > 0 {
		msgs = append(msgs, build(Cancel, old, organizer, orgName, removed, nil, now))
	}
	switch {
	case old == nil || cancelled(old):
		if len(current) > 0 {
			msgs = append(msgs, build(Request, new, organizer, orgName, current, nil, now))
		}
	case fingerprint(old) != fingerprint(new):
		if len(current) > 0 {
			m := build(Request, new, organizer, orgName, current, nil, now)
			m.Subject = "Updated invitation: " + summaryOf(new)
			msgs = append(msgs, m)
		}
	case len(added) > 0:
		msgs = append(msgs, build(Request, new, organizer, orgName, added, nil, now))
	}
	return msgs
}

// statusFor is me's participation in each component, by key.
func statusFor(o *ics.Object, me string) map[string]string {
	out := map[string]string{}
	if o == nil {
		return out
	}
	for _, c := range components(o) {
		for _, a := range attendeesOf(c) {
			if a.Email == me {
				out[Key(o, c)] = a.Status
			}
		}
	}
	return out
}

// Me returns the first of self that is an attendee of o.
func Me(o *ics.Object, self []string) (Attendee, bool) {
	for _, c := range components(o) {
		for _, a := range attendeesOf(c) {
			if slices.Contains(self, a.Email) {
				return a, true
			}
		}
	}
	return Attendee{}, false
}

func attendeeReply(old, new *ics.Object, self []string, organizer string, now time.Time) []Message {
	ref := new
	if ref == nil {
		ref = old
	}
	me, ok := Me(ref, self)
	if !ok || me.external {
		return nil
	}
	if new == nil {
		// Deleting an invitation declines it, unless it was already
		// declined or cancelled.
		st := statusFor(old, me.Email)
		if cancelled(old) || st[""] == Declined || old.Master == nil {
			return nil
		}
		return []Message{build(Reply, old, me.Email, me.Name, []string{organizer}, map[string]string{"": Declined}, now)}
	}
	if cancelled(new) {
		return nil
	}
	before, after := statusFor(old, me.Email), statusFor(new, me.Email)
	changed := map[string]string{}
	for k, st := range after {
		prev, had := before[k]
		if !had {
			prev = NeedsAction
			if m, ok := before[""]; ok && k != "" {
				prev = m
			}
		}
		if st != prev {
			changed[k] = st
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return []Message{build(Reply, new, me.Email, me.Name, []string{organizer}, changed, now)}
}

func summaryOf(o *ics.Object) string {
	if o.Summary != "" {
		return o.Summary
	}
	return "(no title)"
}

// build makes the message. For a reply, statuses holds the answered
// components by key; the sender is the attendee.
func build(method string, o *ics.Object, from, fromName string, to []string, statuses map[string]string, now time.Time) Message {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//Mailsail//Calendar//EN")
	cal.Props.SetText(ical.PropMethod, method)
	for _, c := range o.Cal.Children {
		if c.Name == ical.CompTimezone {
			cal.Children = append(cal.Children, c)
		}
	}
	m := Message{Method: method, From: from, FromName: fromName, To: to}
	switch method {
	case Request:
		for _, c := range components(o) {
			cal.Children = append(cal.Children, forRequest(c, now))
		}
		m.Subject = "Invitation: " + summaryOf(o)
	case Cancel:
		for _, c := range components(o) {
			if c.Props.Get(ical.PropRecurrenceID) != nil && o.Master != nil {
				continue // the whole series goes
			}
			x := forRequest(c, now)
			x.Props.SetText(ical.PropStatus, "CANCELLED")
			setSequence(x, sequence(c)+1)
			keepAttendees(x, to)
			cal.Children = append(cal.Children, x)
		}
		m.Subject = "Canceled: " + summaryOf(o)
	case Reply:
		status := ""
		for _, c := range components(o) {
			st, ok := statuses[Key(o, c)]
			if !ok {
				continue
			}
			if status == "" || Key(o, c) == "" {
				status = st
			}
			cal.Children = append(cal.Children, forReply(c, from, st, now))
		}
		m.Subject = replyWord(status) + ": " + summaryOf(o)
	}
	m.Text = describe(method, o, from, fromName, statuses)
	m.ICS, _ = ics.Encode(cal)
	return m
}

func replyWord(st string) string {
	switch st {
	case Accepted:
		return "Accepted"
	case Declined:
		return "Declined"
	case Tentative:
		return "Tentatively accepted"
	}
	return "Reply"
}

// clone copies a component without its alarms and private properties.
func clone(c *ical.Component) *ical.Component {
	x := ical.NewComponent(c.Name)
	for name, props := range c.Props {
		if strings.HasPrefix(name, "X-MOZ-") || strings.HasPrefix(name, "X-APPLE-") {
			continue
		}
		for _, p := range props {
			cp := ical.Prop{Name: p.Name, Value: p.Value, Params: ical.Params{}}
			for k, v := range p.Params {
				if k == "SCHEDULE-STATUS" || k == "SCHEDULE-AGENT" || k == "SCHEDULE-FORCE-SEND" {
					continue
				}
				cp.Params[k] = slices.Clone(v)
			}
			x.Props.Add(&cp)
		}
	}
	for _, ch := range c.Children {
		if ch.Name != ical.CompAlarm {
			x.Children = append(x.Children, clone(ch))
		}
	}
	return x
}

func forRequest(c *ical.Component, now time.Time) *ical.Component {
	x := clone(c)
	x.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	return x
}

func keepAttendees(c *ical.Component, to []string) {
	var keep []ical.Prop
	for _, p := range c.Props.Values(ical.PropAttendee) {
		if slices.Contains(to, ics.Address(p.Value)) {
			keep = append(keep, p)
		}
	}
	delete(c.Props, ical.PropAttendee)
	for i := range keep {
		c.Props.Add(&keep[i])
	}
}

func forReply(c *ical.Component, me, status string, now time.Time) *ical.Component {
	x := ical.NewComponent(c.Name)
	for _, name := range []string{ical.PropUID, ical.PropSequence, ical.PropRecurrenceID, ical.PropDateTimeStart,
		ical.PropDateTimeEnd, ical.PropDuration, ical.PropDue, ical.PropSummary, ical.PropOrganizer} {
		for _, p := range c.Props.Values(name) {
			cp := p
			x.Props.Add(&cp)
		}
	}
	x.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	var name string
	for _, p := range c.Props.Values(ical.PropAttendee) {
		if ics.Address(p.Value) == me {
			name = p.Params.Get(ical.ParamCommonName)
		}
	}
	a := ical.NewProp(ical.PropAttendee)
	a.Value = "mailto:" + me
	a.Params.Set(ical.ParamParticipationStatus, status)
	if name != "" {
		a.Params.Set(ical.ParamCommonName, name)
	}
	x.Props.Add(a)
	return x
}

// describe is the plain-text part of the message.
func describe(method string, o *ics.Object, from, fromName string, statuses map[string]string) string {
	var b strings.Builder
	who := from
	if fromName != "" {
		who = fmt.Sprintf("%s <%s>", fromName, from)
	}
	switch method {
	case Request:
		fmt.Fprintf(&b, "%s invited you.\n\n", who)
	case Cancel:
		fmt.Fprintf(&b, "%s canceled this event.\n\n", who)
	case Reply:
		fmt.Fprintf(&b, "%s: %s.\n\n", who, strings.ToLower(replyWord(statuses[""])))
	}
	b.WriteString(summaryOf(o) + "\n")
	c := o.Master
	if c == nil && len(o.Overrides) > 0 {
		c = o.Overrides[0]
	}
	if c != nil {
		if start, end, ok, err := o.Span(c, time.UTC); ok && err == nil {
			b.WriteString("When: " + When(start, end) + "\n")
		}
		if o.Recurring() {
			b.WriteString("Repeats\n")
		}
		if loc, _ := c.Props.Text(ical.PropLocation); loc != "" {
			b.WriteString("Where: " + loc + "\n")
		}
	}
	b.WriteString("\nYour calendar program can add this event from the attached invitation.\n")
	return b.String()
}

// When formats an event's time for a message.
func When(start ics.When, end time.Time) string {
	if start.AllDay {
		last := end.AddDate(0, 0, -1)
		if !last.After(start.T) {
			return start.T.Format("Mon, 2 Jan 2006") + " (all day)"
		}
		return start.T.Format("Mon, 2 Jan 2006") + " – " + last.Format("Mon, 2 Jan 2006")
	}
	s := start.T.Format("Mon, 2 Jan 2006 15:04")
	zone := start.T.Location().String()
	if start.Floating {
		zone = ""
	}
	if end.After(start.T) {
		if end.Format("20060102") == start.T.Format("20060102") {
			s += " – " + end.In(start.T.Location()).Format("15:04")
		} else {
			s += " – " + end.In(start.T.Location()).Format("Mon, 2 Jan 2006 15:04")
		}
	}
	if zone != "" && zone != "Local" {
		s += " (" + zone + ")"
	}
	return s
}
