package itip

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Messages reads stored mail; *reader.Service is one.
type Messages interface {
	Parsed(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (dbgen.Message, *mailmime.Message, error)
}

// View is an invitation in a message, as the reader shows it.
type View struct {
	Method      string     `json:"method"`
	UID         string     `json:"uid"`
	Summary     string     `json:"summary"`
	Location    string     `json:"location"`
	Description string     `json:"description"`
	Start       *time.Time `json:"start"`
	End         *time.Time `json:"end"`
	AllDay      bool       `json:"all_day"`
	TimeZone    string     `json:"time_zone"`
	Recurring   bool       `json:"recurring"`
	Organizer   Attendee   `json:"organizer"`
	Attendees   []Attendee `json:"attendees"`
	// Me is the reader's address among the attendees; empty when they are
	// not invited (or organize the event).
	Me string `json:"me"`
	// Status is the reader's answer, from their calendar when the event is
	// there.
	Status     string     `json:"status"`
	InCalendar bool       `json:"in_calendar"`
	CalendarID *uuid.UUID `json:"calendar_id"`
	Cancelled  bool       `json:"cancelled"`
	// Outdated: the calendar has a later version than this message.
	Outdated bool `json:"outdated"`
	// Reply is who answered and how, for a reply.
	Reply *Attendee `json:"reply,omitempty"`
}

// SetMessages lets the scheduler read invitations in stored mail.
func (s *Scheduler) SetMessages(m Messages) { s.messages = m }

func (s *Scheduler) load(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (*ics.Object, error) {
	if s.messages == nil {
		return nil, apperr.ErrNotFound
	}
	_, msg, err := s.messages.Parsed(ctx, id, messageID)
	if err != nil {
		return nil, err
	}
	parts := make([]Part, len(msg.Attachments))
	for i, a := range msg.Attachments {
		parts[i] = Part{ContentType: a.ContentType, Filename: a.Filename, Data: a.Data}
	}
	o := Find(parts)
	if o == nil {
		return nil, apperr.New(http.StatusNotFound, "no_invitation", "This message has no invitation.")
	}
	return o, nil
}

// Invitation describes the invitation in a message the user can read.
func (s *Scheduler) Invitation(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (View, error) {
	o, err := s.load(ctx, id, messageID)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, id, o)
}

func (s *Scheduler) view(ctx context.Context, id *auth.Identity, o *ics.Object) (View, error) {
	self, err := s.cals.Addresses(ctx, id.TenantID, id.UserID)
	if err != nil {
		return View{}, err
	}
	v := View{Method: o.Method, UID: o.UID, Summary: o.Summary, Recurring: o.Recurring(), Attendees: []Attendee{}}
	c := o.Master
	if c == nil {
		c = o.Overrides[0]
	}
	v.Location, _ = c.Props.Text(ical.PropLocation)
	v.Description, _ = c.Props.Text(ical.PropDescription)
	if p := c.Props.Get(ical.PropDateTimeStart); p != nil {
		v.TimeZone = p.Params.Get(ical.PropTimezoneID)
	}
	if start, end, ok, err := o.Span(c, time.UTC); ok && err == nil {
		st, en := start.T, end
		v.Start, v.End, v.AllDay = &st, &en, start.AllDay
	}
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		v.Organizer = Attendee{Email: ics.Address(p.Value), Name: p.Params.Get(ical.ParamCommonName)}
	}
	v.Cancelled = o.Method == Cancel || cancelled(o)
	v.Attendees = append(v.Attendees, attendeesOf(c)...)
	if o.Method == Reply {
		if len(v.Attendees) > 0 {
			r := v.Attendees[0]
			v.Reply = &r
		}
	} else if me, ok := Me(o, self); ok && !slices.Contains(self, v.Organizer.Email) {
		v.Me, v.Status = me.Email, me.Status
	}
	found, err := s.cals.FindUID(ctx, id.TenantID, &id.UserID, o.UID)
	if err != nil {
		return View{}, err
	}
	if len(found) > 0 {
		v.InCalendar = true
		calID := found[0].Object.CalendarID
		v.CalendarID = &calID
		if stored, err := ics.Parse([]byte(found[0].Object.ICS)); err == nil {
			if v.Me != "" {
				if st, ok := statusFor(stored, v.Me)[""]; ok {
					v.Status = st
				}
			}
			v.Outdated = newer(stored, o)
			if cancelled(stored) {
				v.Cancelled = true
			}
		}
	}
	return v, nil
}

// Respond answers the invitation in a message: the event goes into (or is
// updated in) the user's calendar with their answer, and the organizer is
// sent a reply.
func (s *Scheduler) Respond(ctx context.Context, id *auth.Identity, messageID uuid.UUID, status string) (View, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != Accepted && status != Declined && status != Tentative {
		return View{}, apperr.Invalid("invalid_status", "Answer with ACCEPTED, DECLINED or TENTATIVE.")
	}
	o, err := s.load(ctx, id, messageID)
	if err != nil {
		return View{}, err
	}
	if o.Method != Request {
		return View{}, apperr.Conflict("not_a_request", "Only an invitation can be answered.")
	}
	v, err := s.view(ctx, id, o)
	if err != nil {
		return View{}, err
	}
	if v.Me == "" {
		return View{}, apperr.Conflict("not_invited", "You are not among this invitation's attendees.")
	}
	if v.Cancelled {
		return View{}, apperr.Conflict("invitation_cancelled", "This event was canceled.")
	}
	if _, err := s.place(ctx, id, o, status); err != nil {
		return View{}, err
	}
	return s.view(ctx, id, o)
}
