package booking

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
)

// PublicType is what a booking page shows a visitor.
type PublicType struct {
	Page         string     `json:"page"`
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Location     string     `json:"location"`
	Duration     int        `json:"duration"`
	OwnerName    string     `json:"owner_name"`
	TimeZone     string     `json:"time_zone"`
	MaxDaysAhead int        `json:"max_days_ahead"`
	Questions    []Question `json:"questions"`
	// FormToken goes back with the booking: it proves the form was open
	// for a human's while (MinFillTime).
	FormToken string `json:"form_token"`
}

// Slots are the free start times in a range.
type Slots struct {
	Slots []time.Time `json:"slots"`
}

// BookInput is a visitor's booking.
type BookInput struct {
	Start     time.Time         `json:"start"`
	Name      string            `json:"name"`
	Email     string            `json:"email"`
	TimeZone  string            `json:"time_zone"`
	Answers   map[string]string `json:"answers"`
	FormToken string            `json:"form_token"`
	// Website is a field people never see; bots fill it in.
	Website string `json:"website"`
}

// Booked is a booking just made, with its private link.
type Booked struct {
	ID    uuid.UUID `json:"id"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Token opens the booking to cancel or reschedule it; ManageURL is the
	// page that does.
	Token     string `json:"token"`
	ManageURL string `json:"manage_url"`
}

// Manage is a booking as the visitor sees it from their link.
type Manage struct {
	Start     time.Time  `json:"start"`
	End       time.Time  `json:"end"`
	Status    string     `json:"status"`
	GuestName string     `json:"guest_name"`
	TimeZone  string     `json:"time_zone"`
	CanChange bool       `json:"can_change"`
	Type      PublicType `json:"type"`
}

// RescheduleInput moves a booking.
type RescheduleInput struct {
	Start time.Time `json:"start"`
}

// MaxSlotRange is the longest range one slot request covers.
const MaxSlotRange = 42 * 24 * time.Hour

var (
	errSlotTaken  = apperr.Conflict("slot_unavailable", "This time is no longer available. Pick another.")
	errCancelled  = apperr.Conflict("booking_cancelled", "This booking was canceled.")
	errPast       = apperr.Conflict("booking_past", "This booking has already started.")
	errBadForm    = apperr.Invalid("invalid_form", "Reload the page and try again.")
	errTooFast    = apperr.Invalid("too_fast", "That was quick. Wait a moment and try again.")
	errRejected   = apperr.Invalid("rejected", "This booking could not be made.")
	emailPattern  = regexp.MustCompile(`^[^\s@<>,;"]+@[^\s@<>,;"]+\.[^\s@<>,;"]+$`)
	reservedPages = []string{"manage"}
)

func (s *Service) limit(l *auth.Limiter, ip string) error {
	if l.Exceeded(ip) {
		return errTooMany
	}
	l.Add(ip)
	return nil
}

func (s *Service) sign(msg string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

func (s *Service) formToken(typeID uuid.UUID) string {
	ts := strconv.FormatInt(s.now().Unix(), 10)
	return ts + "." + s.sign("booking-form|"+typeID.String()+"|"+ts)
}

func (s *Service) checkForm(token string, typeID uuid.UUID) error {
	ts, sig, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign("booking-form|"+typeID.String()+"|"+ts))) {
		return errBadForm
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errBadForm
	}
	age := s.now().Sub(time.Unix(n, 0))
	if age < MinFillTime {
		return errTooFast
	}
	if age > FormTTL {
		return errBadForm
	}
	return nil
}

func (s *Service) publicView(t *target) PublicType {
	owner := t.Owner.DisplayName
	if owner == "" {
		owner = t.Owner.Email
	}
	return PublicType{
		Page: t.Page, Slug: t.Type.Slug, Name: t.Type.Name, Description: t.Type.Description, Location: t.Type.Location,
		Duration: t.Type.Duration, OwnerName: owner, TimeZone: t.Type.TimeZone, MaxDaysAhead: t.Type.MaxDaysAhead,
		Questions: t.Type.Questions, FormToken: s.formToken(t.Type.ID),
	}
}

// Public returns the booking page of a type.
func (s *Service) Public(ctx context.Context, host, page, typeSlug, ip string) (PublicType, error) {
	if err := s.limit(s.readLimit, ip); err != nil {
		return PublicType{}, err
	}
	t, err := s.resolve(ctx, host, page, typeSlug)
	if err != nil {
		return PublicType{}, err
	}
	return s.publicView(t), nil
}

// rulesIn gathers what slot computation needs for [from, to), inside tx.
// skip is a booking to leave out (the one being moved).
func (s *Service) rulesIn(ctx context.Context, tx pgx.Tx, t *target, from, to time.Time, skip *row) (*slotRules, error) {
	now := s.now()
	ty := &t.Type
	r := &slotRules{
		Loc: t.Loc, Rules: ty.Availability,
		Duration: time.Duration(ty.Duration) * time.Minute, Interval: time.Duration(ty.Interval) * time.Minute,
		BufBefore: time.Duration(ty.BufferBefore) * time.Minute, BufAfter: time.Duration(ty.BufferAfter) * time.Minute,
		Earliest: now.Add(time.Duration(ty.MinNotice) * time.Minute), Latest: now.Add(time.Duration(ty.MaxDaysAhead) * 24 * time.Hour),
		DailyLimit: ty.DailyLimit, DayCounts: map[string]int{},
	}
	skipUID, skipID := "", uuid.Nil
	if skip != nil {
		skipUID, skipID = skip.UID, skip.ID
	}
	var err error
	r.Busy, err = calendar.BusyIn(ctx, tx, ty.CalendarID, t.Calendar.Location(t.Loc), from.Add(-r.BufBefore-r.Duration), to.Add(r.Duration+r.BufAfter), skipUID)
	if err != nil {
		return nil, err
	}
	if ty.DailyLimit > 0 {
		rows, err := tx.Query(ctx, `SELECT b.starts_at FROM bookings b WHERE b.type_id = $1 AND b.status = 'confirmed' AND b.id <> $2
			AND b.starts_at >= $3 AND b.starts_at < $4
			AND EXISTS (SELECT 1 FROM calendar_objects o WHERE o.calendar_id = b.calendar_id AND o.name = b.object_name)`,
			ty.ID, skipID, from.Add(-48*time.Hour), to.Add(48*time.Hour))
		if err != nil {
			return nil, err
		}
		starts, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
		if err != nil {
			return nil, err
		}
		for _, st := range starts {
			r.DayCounts[st.In(t.Loc).Format(time.DateOnly)]++
		}
	}
	return r, nil
}

// Slots lists the free start times of a type in [from, to). With token
// (a booking's link), that booking's own time counts as free.
func (s *Service) Slots(ctx context.Context, host, page, typeSlug string, from, to time.Time, token, ip string) (Slots, error) {
	if err := s.limit(s.readLimit, ip); err != nil {
		return Slots{}, err
	}
	t, err := s.resolve(ctx, host, page, typeSlug)
	if err != nil {
		return Slots{}, err
	}
	if from.IsZero() || !to.After(from) || to.Sub(from) > MaxSlotRange {
		return Slots{}, apperr.Invalid("invalid_range", "Give from and to as RFC 3339 times, at most 42 days apart.")
	}
	var skip *row
	if token != "" {
		if b, err := s.lookup(ctx, token); err == nil && b.TypeID == t.Type.ID {
			skip = b
		}
	}
	out := Slots{Slots: []time.Time{}}
	err = s.store.TenantTx(ctx, t.Owner.TenantID, func(tx pgx.Tx) error {
		r, err := s.rulesIn(ctx, tx, t, from, to, skip)
		if err != nil {
			return err
		}
		if list := r.slots(from, to); list != nil {
			out.Slots = list
		}
		return nil
	})
	return out, err
}

// lock serializes bookings for one owner until the transaction ends.
func lock(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('booking:' || $1::text, 0))`, userID)
	return err
}

// available reports whether start is still a free slot, inside tx.
func (s *Service) available(ctx context.Context, tx pgx.Tx, t *target, start time.Time, skip *row) (bool, error) {
	r, err := s.rulesIn(ctx, tx, t, start, start.Add(time.Second), skip)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(r.slots(start, start.Add(time.Second)), start.Equal), nil
}

func (in *BookInput) check(t *target) (map[string]string, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.TrimSpace(in.Email)
	if in.Name == "" || len(in.Name) > 200 || strings.ContainsAny(in.Name, "\r\n") {
		return nil, apperr.Invalid("invalid_name", "Enter your name.")
	}
	if len(in.Email) > 254 || !emailPattern.MatchString(in.Email) {
		return nil, apperr.Invalid("invalid_email", "Enter a valid email address.")
	}
	at := strings.LastIndexByte(in.Email, '@')
	in.Email = in.Email[:at] + strings.ToLower(in.Email[at:])
	if in.TimeZone != "" && (in.TimeZone == "Local" || ics.Location(in.TimeZone) == nil) {
		in.TimeZone = ""
	}
	answers := map[string]string{}
	for _, q := range t.Type.Questions {
		v := strings.TrimSpace(in.Answers[q.ID])
		if len(v) > 2000 {
			return nil, apperr.Invalid("invalid_answers", "An answer is too long.")
		}
		if q.Required && v == "" {
			return nil, apperr.Invalid("invalid_answers", "Answer the required questions.")
		}
		if v != "" {
			answers[q.ID] = v
		}
	}
	return answers, nil
}

func newToken() (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	return tok, hashToken(tok)
}

func hashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

func utc(c *ical.Component, name string, t time.Time) {
	c.Props.Set(&ical.Prop{Name: name, Params: ical.Params{}, Value: t.UTC().Format("20060102T150405Z")})
}

// Book makes a booking: the event goes on the owner's calendar with the
// visitor as an attendee, the visitor gets an invitation with their link
// and the owner a notice.
func (s *Service) Book(ctx context.Context, host, page, typeSlug string, in BookInput, ip string) (Booked, error) {
	if err := s.limit(s.bookLimit, ip); err != nil {
		return Booked{}, err
	}
	t, err := s.resolve(ctx, host, page, typeSlug)
	if err != nil {
		return Booked{}, err
	}
	if in.Website != "" {
		return Booked{}, errRejected
	}
	if err := s.checkForm(in.FormToken, t.Type.ID); err != nil {
		return Booked{}, err
	}
	answers, err := in.check(t)
	if err != nil {
		return Booked{}, err
	}
	start := in.Start.UTC()
	end := start.Add(time.Duration(t.Type.Duration) * time.Minute)
	org, self, err := s.organizer(ctx, &t.Owner)
	if err != nil {
		return Booked{}, err
	}
	token, hash := newToken()
	id := uuid.Must(uuid.NewV7())
	uid := id.String() + "@booking"
	name := "booking-" + id.String() + ".ics"

	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//Mailsail//Booking//EN")
	ev := ical.NewComponent(ical.CompEvent)
	ev.Props.SetText(ical.PropUID, uid)
	now := s.now().UTC()
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now)
	ev.Props.SetDateTime(ical.PropCreated, now)
	ev.Props.Set(&ical.Prop{Name: ical.PropSequence, Params: ical.Params{}, Value: "0"})
	utc(ev, ical.PropDateTimeStart, start)
	utc(ev, ical.PropDateTimeEnd, end)
	ownerName := t.Owner.DisplayName
	if ownerName == "" {
		ownerName = t.Owner.Email
	}
	ev.Props.SetText(ical.PropSummary, fmt.Sprintf("%s: %s and %s", t.Type.Name, ownerName, in.Name))
	if t.Type.Location != "" {
		ev.Props.SetText(ical.PropLocation, t.Type.Location)
	}
	ev.Props.SetText(ical.PropDescription, description(t, &in, answers))
	ev.Props.SetText(ical.PropStatus, "CONFIRMED")
	o := ical.NewProp(ical.PropOrganizer)
	o.Value = "mailto:" + org
	o.Params.Set(ical.ParamCommonName, ownerName)
	ev.Props.Set(o)
	me := ical.NewProp(ical.PropAttendee)
	me.Value = "mailto:" + org
	me.Params.Set(ical.ParamCommonName, ownerName)
	me.Params.Set(ical.ParamParticipationStatus, "ACCEPTED")
	ev.Props.Add(me)
	guest := ical.NewProp(ical.PropAttendee)
	guest.Value = "mailto:" + in.Email
	guest.Params.Set(ical.ParamCommonName, in.Name)
	guest.Params.Set(ical.ParamParticipationStatus, "ACCEPTED")
	ev.Props.Add(guest)
	ev.Props.SetText("X-MAILSAIL-BOOKING", id.String())
	cal.Children = append(cal.Children, ev)
	data, err := ics.Encode(cal)
	if err != nil {
		return Booked{}, err
	}

	check := func(ctx context.Context, tx pgx.Tx) error {
		if err := lock(ctx, tx, t.Owner.UserID); err != nil {
			return err
		}
		ok, err := s.available(ctx, tx, t, start, nil)
		if err != nil {
			return err
		}
		if !ok {
			return errSlotTaken
		}
		_, err = tx.Exec(ctx, `INSERT INTO bookings (id, tenant_id, type_id, user_id, calendar_id, object_name, uid, starts_at, ends_at,
			guest_name, guest_email, guest_time_zone, answers, token_hash) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
			id, t.Owner.TenantID, t.Type.ID, t.Owner.UserID, t.Type.CalendarID, name, uid, start, end, in.Name, in.Email, in.TimeZone, answers, hash)
		return err
	}
	if _, _, err := s.cals.Put(ctx, &t.Owner, t.Type.CalendarID, name, data,
		calendar.PutOptions{Conditions: calendar.Conditions{IfNoneMatch: "*"}, NoScheduling: true, Check: check}); err != nil {
		return Booked{}, err
	}

	manage := s.base(ctx, t.Owner.TenantID) + "manage/" + token
	parsed, err := ics.Parse(data)
	if err == nil {
		s.sendAll(ctx, t.Owner.TenantID, itip.Outgoing(nil, parsed, self, s.now()),
			fmt.Sprintf("Your booking with %s is confirmed: %s.\n\nTo cancel or reschedule, open:\n%s\n\n", ownerName, when(start, end, in.TimeZone, t.Loc), manage))
	}
	s.notify(ctx, &t.Owner, "New booking: "+t.Type.Name+" with "+in.Name,
		fmt.Sprintf("%s <%s> booked %s.\n\nWhen: %s\n%s", in.Name, in.Email, t.Type.Name, when(start, end, t.Type.TimeZone, t.Loc), answerText(t, answers)))
	return Booked{ID: id, Start: start, End: end, Token: token, ManageURL: manage}, nil
}

// description is the event's description: the type's own, then who booked
// it and their answers.
func description(t *target, in *BookInput, answers map[string]string) string {
	var b strings.Builder
	if t.Type.Description != "" {
		b.WriteString(t.Type.Description + "\n\n")
	}
	fmt.Fprintf(&b, "Booked by %s <%s>.\n", in.Name, in.Email)
	b.WriteString(answerText(t, answers))
	return strings.TrimSpace(b.String())
}

func answerText(t *target, answers map[string]string) string {
	var b strings.Builder
	for _, q := range t.Type.Questions {
		if v := answers[q.ID]; v != "" {
			fmt.Fprintf(&b, "\n%s\n%s\n", q.Label, v)
		}
	}
	return b.String()
}

// when formats a booking's time in zone (fallback when empty).
func when(start, end time.Time, zone string, fallback *time.Location) string {
	loc := ics.Location(zone)
	if loc == nil {
		loc = fallback
	}
	s, e := start.In(loc), end.In(loc)
	return s.Format("Mon, 2 Jan 2006, 15:04") + "–" + e.Format("15:04") + " (" + loc.String() + ")"
}

// row is a booking found by its link.
type row struct {
	ID, TenantID, TypeID, UserID, CalendarID uuid.UUID
	ObjectName, UID                          string
	Start, End                               time.Time
	GuestName, GuestEmail, GuestZone, Status string
}

func (s *Service) lookup(ctx context.Context, token string) (*row, error) {
	if len(token) < 30 || len(token) > 100 {
		return nil, apperr.ErrNotFound
	}
	var b row
	err := s.system(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, tenant_id, type_id, user_id, calendar_id, object_name, uid, starts_at, ends_at,
			guest_name, guest_email, guest_time_zone, status FROM bookings WHERE token_hash = $1`, hashToken(token)).
			Scan(&b.ID, &b.TenantID, &b.TypeID, &b.UserID, &b.CalendarID, &b.ObjectName, &b.UID, &b.Start, &b.End,
				&b.GuestName, &b.GuestEmail, &b.GuestZone, &b.Status)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.ErrNotFound
	}
	return &b, err
}

// targetOf loads a booking's type and owner.
func (s *Service) targetOf(ctx context.Context, b *row) (*target, error) {
	t := &target{}
	t.Owner.TenantID = b.TenantID
	err := s.store.TenantTx(ctx, b.TenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT u.id, u.email, u.display_name, coalesce(p.slug, '') FROM users u LEFT JOIN booking_pages p ON p.user_id = u.id
			WHERE u.id = $1`, b.UserID).Scan(&t.Owner.UserID, &t.Owner.Email, &t.Owner.DisplayName, &t.Page)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectType+` WHERE id = $1`, b.TypeID)
		if err != nil {
			return err
		}
		t.Type, err = pgx.CollectExactlyOneRow(rows, scanType)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if t.Loc = ics.Location(t.Type.TimeZone); t.Loc == nil {
		t.Loc = time.UTC
	}
	if t.Calendar, err = s.cals.Calendar(ctx, &t.Owner, t.Type.CalendarID); err != nil {
		return nil, err
	}
	return t, nil
}

// current loads a booking's event; nil when the owner deleted it.
func (s *Service) current(ctx context.Context, t *target, b *row) (*calendar.Object, error) {
	o, err := s.cals.Object(ctx, &t.Owner, b.CalendarID, b.ObjectName)
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// Manage returns a booking by its link.
func (s *Service) Manage(ctx context.Context, token, ip string) (Manage, error) {
	if err := s.limit(s.readLimit, ip); err != nil {
		return Manage{}, err
	}
	b, err := s.lookup(ctx, token)
	if err != nil {
		return Manage{}, err
	}
	t, err := s.targetOf(ctx, b)
	if err != nil {
		return Manage{}, err
	}
	obj, err := s.current(ctx, t, b)
	if err != nil {
		return Manage{}, err
	}
	m := Manage{Start: b.Start, End: b.End, Status: b.Status, GuestName: b.GuestName, TimeZone: b.GuestZone, Type: s.publicView(t)}
	if obj == nil {
		m.Status = "cancelled"
	}
	m.CanChange = m.Status == "confirmed" && b.Start.After(s.now())
	return m, nil
}

// changeable loads a booking that may still be canceled or moved.
func (s *Service) changeable(ctx context.Context, token string) (*row, *target, *calendar.Object, error) {
	b, err := s.lookup(ctx, token)
	if err != nil {
		return nil, nil, nil, err
	}
	t, err := s.targetOf(ctx, b)
	if err != nil {
		return nil, nil, nil, err
	}
	obj, err := s.current(ctx, t, b)
	if err != nil {
		return nil, nil, nil, err
	}
	if b.Status != "confirmed" || obj == nil {
		return nil, nil, nil, errCancelled
	}
	if !b.Start.After(s.now()) {
		return nil, nil, nil, errPast
	}
	return b, t, obj, nil
}

// Cancel cancels a booking from its link: the event is removed and both
// sides are told.
func (s *Service) Cancel(ctx context.Context, token, ip string) error {
	if err := s.limit(s.bookLimit, ip); err != nil {
		return err
	}
	b, t, obj, err := s.changeable(ctx, token)
	if err != nil {
		return err
	}
	old, _ := ics.Parse([]byte(obj.ICS))
	if err := s.cals.DeleteObject(ctx, &t.Owner, b.CalendarID, b.ObjectName, calendar.DeleteOptions{IfMatch: obj.ETag, NoScheduling: true}); err != nil {
		return err
	}
	if err := s.store.TenantTx(ctx, b.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE bookings SET status = 'cancelled', cancelled_at = now() WHERE id = $1`, b.ID)
		return err
	}); err != nil {
		return err
	}
	if _, self, err := s.organizer(ctx, &t.Owner); err == nil && old != nil {
		s.sendAll(ctx, b.TenantID, itip.Outgoing(old, nil, self, s.now()), "Your booking was canceled.\n\n")
	}
	s.notify(ctx, &t.Owner, "Booking canceled: "+t.Type.Name+" with "+b.GuestName,
		fmt.Sprintf("%s <%s> canceled %s.\n\nIt was: %s\n", b.GuestName, b.GuestEmail, t.Type.Name, when(b.Start, b.End, t.Type.TimeZone, t.Loc)))
	return nil
}

// Reschedule moves a booking to another free time; the visitor gets the
// updated invitation and the owner a notice.
func (s *Service) Reschedule(ctx context.Context, token string, in RescheduleInput, ip string) (Booked, error) {
	if err := s.limit(s.bookLimit, ip); err != nil {
		return Booked{}, err
	}
	b, t, obj, err := s.changeable(ctx, token)
	if err != nil {
		return Booked{}, err
	}
	old, err := ics.Parse([]byte(obj.ICS))
	if err != nil {
		return Booked{}, err
	}
	p, err := ics.Parse([]byte(obj.ICS))
	if err != nil {
		return Booked{}, err
	}
	start := in.Start.UTC()
	end := start.Add(time.Duration(t.Type.Duration) * time.Minute)
	comp := p.Master
	if comp == nil {
		return Booked{}, errCancelled
	}
	utc(comp, ical.PropDateTimeStart, start)
	utc(comp, ical.PropDateTimeEnd, end)
	comp.Props.Del(ical.PropDuration)
	seq, _ := strconv.Atoi(strings.TrimSpace(propValue(comp, ical.PropSequence)))
	comp.Props.Set(&ical.Prop{Name: ical.PropSequence, Params: ical.Params{}, Value: strconv.Itoa(seq + 1)})
	comp.Props.SetDateTime(ical.PropDateTimeStamp, s.now().UTC())
	comp.Props.SetDateTime(ical.PropLastModified, s.now().UTC())
	data, err := ics.Encode(p.Cal)
	if err != nil {
		return Booked{}, err
	}
	check := func(ctx context.Context, tx pgx.Tx) error {
		if err := lock(ctx, tx, t.Owner.UserID); err != nil {
			return err
		}
		ok, err := s.available(ctx, tx, t, start, b)
		if err != nil {
			return err
		}
		if !ok {
			return errSlotTaken
		}
		_, err = tx.Exec(ctx, `UPDATE bookings SET starts_at = $2, ends_at = $3 WHERE id = $1`, b.ID, start, end)
		return err
	}
	if _, _, err := s.cals.Put(ctx, &t.Owner, b.CalendarID, b.ObjectName, data,
		calendar.PutOptions{Conditions: calendar.Conditions{IfMatch: obj.ETag}, NoScheduling: true, Check: check}); err != nil {
		if errors.Is(err, calendar.ErrPrecondition) {
			return Booked{}, errSlotTaken
		}
		return Booked{}, err
	}
	manage := s.base(ctx, b.TenantID) + "manage/" + token
	if _, self, err := s.organizer(ctx, &t.Owner); err == nil {
		if parsed, err := ics.Parse(data); err == nil {
			s.sendAll(ctx, b.TenantID, itip.Outgoing(old, parsed, self, s.now()),
				fmt.Sprintf("Your booking was moved to %s.\n\nTo cancel or reschedule, open:\n%s\n\n", when(start, end, b.GuestZone, t.Loc), manage))
		}
	}
	s.notify(ctx, &t.Owner, "Booking moved: "+t.Type.Name+" with "+b.GuestName,
		fmt.Sprintf("%s <%s> moved %s.\n\nNow: %s\nWas: %s\n", b.GuestName, b.GuestEmail, t.Type.Name,
			when(start, end, t.Type.TimeZone, t.Loc), when(b.Start, b.End, t.Type.TimeZone, t.Loc)))
	return Booked{ID: b.ID, Start: start, End: end, Token: token, ManageURL: manage}, nil
}

func propValue(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return p.Value
	}
	return ""
}
