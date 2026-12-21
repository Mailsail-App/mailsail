package itip

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// Sender sends scheduling mail; *outbound.Service is one.
type Sender interface {
	SendInvitation(ctx context.Context, inv outbound.Invitation) error
}

// Scheduler sends what calendar changes call for and applies scheduling
// messages that arrive by mail.
type Scheduler struct {
	cals     *calendar.Service
	send     Sender
	logger   *slog.Logger
	now      func() time.Time
	messages Messages
}

// New makes a scheduler and registers it for calendar changes.
func New(cals *calendar.Service, send Sender, logger *slog.Logger) *Scheduler {
	s := &Scheduler{cals: cals, send: send, logger: logger, now: time.Now}
	cals.OnChange(s.changed)
	return s
}

func (s *Scheduler) changed(ctx context.Context, ch calendar.Change) {
	if !ch.Scheduling || ch.Identity == nil || ch.Calendar.SourceURL != "" {
		return
	}
	self, err := s.cals.Addresses(ctx, ch.Identity.TenantID, ch.Calendar.OwnerID)
	if err != nil {
		s.logger.WarnContext(ctx, "scheduling: addresses", "error", err)
		return
	}
	rooms := s.bookRooms(ctx, ch, self)
	for _, m := range Outgoing(ch.Old, ch.New, self, s.now()) {
		if m.To = withoutRooms(m.To, rooms); len(m.To) == 0 {
			continue
		}
		s.deliver(ctx, ch.Identity.TenantID, m)
	}
}

func (s *Scheduler) deliver(ctx context.Context, tenantID uuid.UUID, m Message) {
	err := s.send.SendInvitation(ctx, outbound.Invitation{
		TenantID: tenantID, From: m.From, FromName: m.FromName, To: m.To,
		Subject: m.Subject, Text: m.Text, Method: m.Method, ICS: m.ICS,
	})
	switch {
	case errors.Is(err, outbound.ErrNotSent):
		s.logger.InfoContext(ctx, "scheduling message not sent", "tenant_id", tenantID, "method", m.Method,
			"reason", "no sending mailbox, relay or recipients")
	case err != nil:
		s.logger.WarnContext(ctx, "scheduling message failed", "tenant_id", tenantID, "method", m.Method, "error", err)
	}
}

// Find returns the first text/calendar part among a message's parts.
func Find(parts []Part) *ics.Object {
	for _, p := range parts {
		ct := strings.ToLower(p.ContentType)
		if ct != "text/calendar" && ct != "application/ics" && !strings.HasSuffix(strings.ToLower(p.Filename), ".ics") {
			continue
		}
		o, err := ics.Parse(p.Data)
		if err == nil && o.Method != "" && o.Component != ical.CompJournal {
			return o
		}
	}
	return nil
}

// Part is a body part of a received message.
type Part struct {
	ContentType string
	Filename    string
	Data        []byte
}

// Inbound applies a scheduling message received by the workspace for the
// recipient addresses rcpts: a reply updates the organizer's event; a
// request or cancellation updates (or adds to) each recipient's calendar.
func (s *Scheduler) Inbound(ctx context.Context, tenantID uuid.UUID, rcpts []string, from string, parts []Part) {
	o := Find(parts)
	if o == nil {
		return
	}
	from = strings.ToLower(strings.TrimSpace(from))
	for _, rcpt := range rcpts {
		rcpt = strings.ToLower(rcpt)
		var err error
		switch o.Method {
		case Reply:
			err = s.applyReply(ctx, tenantID, rcpt, from, o)
		case Request, Cancel:
			users, uerr := s.cals.UsersForAddress(ctx, tenantID, rcpt)
			if uerr != nil {
				err = uerr
				break
			}
			for i := range users {
				if _, e := s.place(ctx, &users[i], o, ""); e != nil && !errors.Is(e, errSkip) {
					err = e
				}
			}
		}
		if err != nil && !errors.Is(err, errSkip) {
			s.logger.WarnContext(ctx, "scheduling: inbound message not applied", "tenant_id", tenantID, "method", o.Method, "error", err)
		}
	}
}

var errSkip = errors.New("itip: nothing to do")

// applyReply records an attendee's answer in the organizer's event. Only
// the attendee who sent the message can answer.
func (s *Scheduler) applyReply(ctx context.Context, tenantID uuid.UUID, organizer, from string, reply *ics.Object) error {
	found, err := s.cals.FindUID(ctx, tenantID, nil, reply.UID)
	if err != nil {
		return err
	}
	for _, l := range found {
		if l.Object.Organizer != organizer {
			continue
		}
		owned, err := s.cals.Addresses(ctx, tenantID, l.Owner.UserID)
		if err != nil || !slices.Contains(owned, organizer) {
			continue
		}
		stored, err := ics.Parse([]byte(l.Object.ICS))
		if err != nil {
			return err
		}
		comps := byKey(stored)
		changed := false
		for _, rc := range components(reply) {
			target := comps[Key(reply, rc)]
			if target == nil {
				continue
			}
			for _, a := range attendeesOf(rc) {
				if a.Email != from {
					continue // only the sender's own answer
				}
				changed = setStatus(target, a.Email, a.Status, false) || changed
			}
		}
		if !changed {
			return errSkip
		}
		data, err := ics.Encode(stored.Cal)
		if err != nil {
			return err
		}
		owner := l.Owner
		_, _, err = s.cals.Put(ctx, &owner, l.Object.CalendarID, l.Object.Name, data,
			calendar.PutOptions{Conditions: calendar.Conditions{IfMatch: l.Object.ETag}, NoScheduling: true})
		return err
	}
	return errSkip
}

// setStatus sets addr's PARTSTAT in c; add adds addr as an attendee when it
// is missing. It reports whether anything changed.
func setStatus(c *ical.Component, addr, status string, add bool) bool {
	props := c.Props[ical.PropAttendee]
	for i := range props {
		if ics.Address(props[i].Value) != addr {
			continue
		}
		if strings.EqualFold(props[i].Params.Get(ical.ParamParticipationStatus), status) {
			return false
		}
		props[i].Params.Set(ical.ParamParticipationStatus, status)
		delete(props[i].Params, "RSVP")
		delete(props[i].Params, "SCHEDULE-STATUS")
		return true
	}
	if !add {
		return false
	}
	p := ical.NewProp(ical.PropAttendee)
	p.Value = "mailto:" + addr
	p.Params.Set(ical.ParamParticipationStatus, status)
	c.Props.Add(p)
	return true
}

// objectName is the resource name for an invitation's UID.
func objectName(uid string) string {
	sum := sha256.Sum256([]byte(uid))
	return hex.EncodeToString(sum[:12]) + ".ics"
}

// place puts a request or cancellation into user's calendar: it updates
// the copy they have or adds one to their default calendar. With answer
// set (an attendee's answer from the web), the user's PARTSTAT is set in
// every component and the write is scheduled, which sends the reply.
func (s *Scheduler) place(ctx context.Context, user *auth.Identity, in *ics.Object, answer string) (calendar.Object, error) {
	self, err := s.cals.Addresses(ctx, user.TenantID, user.UserID)
	if err != nil {
		return calendar.Object{}, err
	}
	if slices.Contains(self, in.Organizer) {
		return calendar.Object{}, errSkip // the user's own event
	}
	found, err := s.cals.FindUID(ctx, user.TenantID, &user.UserID, in.UID)
	if err != nil {
		return calendar.Object{}, err
	}
	var (
		existing *calendar.Located
		stored   *ics.Object
	)
	if len(found) > 0 {
		existing = &found[0]
		if stored, err = ics.Parse([]byte(existing.Object.ICS)); err != nil {
			return calendar.Object{}, err
		}
	}
	me, _ := Me(in, self)

	var out *ical.Calendar
	switch {
	case in.Method == Cancel && stored == nil:
		return calendar.Object{}, errSkip
	case in.Method == Cancel:
		out = cancelIn(stored, in)
	case stored == nil:
		out = fresh(in)
	case newer(stored, in):
		out = stored.Cal // an older copy of the invitation: answer the current one
	default:
		out = merge(stored, in, me.Email)
	}
	if answer != "" {
		o, err := ics.FromCalendar(out)
		if err != nil {
			return calendar.Object{}, err
		}
		for _, c := range components(o) {
			setStatus(c, me.Email, answer, true)
		}
	}
	data, err := ics.Encode(out)
	if err != nil {
		return calendar.Object{}, err
	}
	opts := calendar.PutOptions{NoScheduling: answer == ""}
	var calID uuid.UUID
	name := objectName(in.UID)
	if existing != nil {
		calID, name = existing.Object.CalendarID, existing.Object.Name
		opts.IfMatch = existing.Object.ETag
	} else {
		def, err := s.cals.DefaultCalendar(ctx, user)
		if err != nil {
			return calendar.Object{}, err
		}
		calID = def.ID
		opts.IfNoneMatch = "*"
	}
	obj, _, err := s.cals.Put(ctx, user, calID, name, data, opts)
	return obj, err
}

// newer reports whether the stored copy is a later version than in.
func newer(stored, in *ics.Object) bool {
	ref := in.Master
	if ref == nil {
		ref = in.Overrides[0]
	}
	cur := stored.Master
	if cur == nil {
		cur = stored.Overrides[0]
	}
	return sequence(cur) > sequence(ref)
}

// fresh is a new calendar copy of an invitation.
func fresh(in *ics.Object) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//Mailsail//Calendar//EN")
	for _, c := range in.Cal.Children {
		if c.Name == ical.CompTimezone {
			cal.Children = append(cal.Children, c)
		}
	}
	for _, c := range components(in) {
		cal.Children = append(cal.Children, clone(c))
	}
	return cal
}

// merge applies an update to a stored copy: components in the update
// replace those with the same key. The user's answer is kept unless the
// organizer changed the event (a higher SEQUENCE).
func merge(stored, in *ics.Object, me string) *ical.Calendar {
	prev := statusFor(stored, me)
	old := byKey(stored)
	cal := fresh(in)
	have := map[string]bool{}
	for _, c := range cal.Children {
		if c.Name != in.Component {
			continue
		}
		k := Key(in, c)
		have[k] = true
		if o := old[k]; o != nil && sequence(c) <= sequence(o) && prev[k] != "" && me != "" {
			setStatus(c, me, prev[k], false)
		}
		if o := old[k]; o != nil {
			for _, a := range o.Children {
				if a.Name == ical.CompAlarm {
					c.Children = append(c.Children, a) // keep the user's reminders
				}
			}
		}
	}
	if in.Master == nil {
		// An update to some occurrences: keep the rest.
		for k, c := range old {
			if !have[k] {
				cal.Children = append(cal.Children, c)
			}
		}
		tz := map[string]bool{}
		for _, c := range cal.Children {
			if c.Name == ical.CompTimezone {
				id, _ := c.Props.Text(ical.PropTimezoneID)
				tz[id] = true
			}
		}
		for _, c := range stored.Cal.Children {
			if c.Name == ical.CompTimezone {
				if id, _ := c.Props.Text(ical.PropTimezoneID); !tz[id] {
					cal.Children = append(cal.Children, c)
				}
			}
		}
	}
	return cal
}

// cancelIn marks the stored copy (or the cancelled occurrences) cancelled.
func cancelIn(stored, in *ics.Object) *ical.Calendar {
	cal := stored.Cal
	if in.Master != nil {
		for _, c := range components(stored) {
			c.Props.SetText(ical.PropStatus, "CANCELLED")
		}
		return cal
	}
	comps := byKey(stored)
	for _, c := range in.Overrides {
		k := Key(in, c)
		if o := comps[k]; o != nil {
			o.Props.SetText(ical.PropStatus, "CANCELLED")
			continue
		}
		if stored.Master != nil {
			rid := c.Props.Get(ical.PropRecurrenceID)
			ex := ical.Prop{Name: ical.PropExceptionDates, Value: rid.Value, Params: ical.Params{}}
			for k, v := range rid.Params {
				if k != "RANGE" {
					ex.Params[k] = slices.Clone(v)
				}
			}
			stored.Master.Props.Add(&ex)
			if seq := sequence(c); seq > sequence(stored.Master) {
				setSequence(stored.Master, seq)
			}
		}
	}
	return cal
}

// Received is Inbound for a parsed message (it satisfies
// inbound.Scheduling).
func (s *Scheduler) Received(ctx context.Context, tenantID uuid.UUID, rcpts []string, from string, msg *mailmime.Message) {
	parts := make([]Part, len(msg.Attachments))
	for i, a := range msg.Attachments {
		parts[i] = Part{ContentType: a.ContentType, Filename: a.Filename, Data: a.Data}
	}
	s.Inbound(ctx, tenantID, rcpts, from, parts)
}
