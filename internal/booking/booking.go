// Package booking runs public booking pages: a user offers kinds of
// meetings with weekly availability, and people outside the workspace pick
// a free time, which lands on the user's calendar as an event with an
// invitation to the visitor.
package booking

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/calendar/itip"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// Mailer sends the invitations and the owner's notices; outbound.Service
// is one.
type Mailer interface {
	SendInvitation(ctx context.Context, inv outbound.Invitation) error
	SendSystem(ctx context.Context, m outbound.SystemMail) error
}

// Hosts maps between workspaces and their own web addresses;
// tenant.Service is one.
type Hosts interface {
	HostTenant(ctx context.Context, host string) (uuid.UUID, bool, error)
	WebHost(ctx context.Context, tenantID uuid.UUID) (string, error)
}

// Service keeps booking pages and takes bookings.
type Service struct {
	store     *db.Store
	cals      *calendar.Service
	mail      Mailer
	hosts     Hosts
	publicURL string
	key       []byte
	logger    *slog.Logger
	now       func() time.Time

	bookLimit *auth.Limiter
	readLimit *auth.Limiter
}

// Limits on public use, per client address.
const (
	BooksPerHour   = 10
	ReadsPerMinute = 120
	// MinFillTime is how long a person takes at least between opening the
	// page and booking; faster is a bot.
	MinFillTime = 3 * time.Second
	// FormTTL is how long a page's form token stays good.
	FormTTL = 12 * time.Hour
)

// New makes the service. key signs the form tokens of the timing check.
func New(store *db.Store, cals *calendar.Service, mail Mailer, hosts Hosts, publicURL string, key []byte, logger *slog.Logger) *Service {
	return &Service{
		store: store, cals: cals, mail: mail, hosts: hosts, publicURL: strings.TrimSuffix(publicURL, "/"), key: key, logger: logger, now: time.Now,
		bookLimit: auth.NewLimiter(BooksPerHour, time.Hour),
		readLimit: auth.NewLimiter(ReadsPerMinute, time.Minute),
	}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	errTooMany  = apperr.New(http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
)

// Question is something the visitor is asked when booking.
type Question struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Required  bool   `json:"required"`
	Multiline bool   `json:"multiline"`
}

// Type is a kind of meeting people can book.
type Type struct {
	ID         uuid.UUID `json:"id"`
	CalendarID uuid.UUID `json:"calendar_id"`
	TypeInput
	// URL is the public page of the type; empty until the user has a
	// booking page.
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

// TypeInput is a new or changed booking type.
type TypeInput struct {
	CalendarID   *uuid.UUID `json:"calendar_id,omitempty"`
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Location     string     `json:"location"`
	Duration     int        `json:"duration"`
	Interval     int        `json:"interval"`
	TimeZone     string     `json:"time_zone"`
	Availability []Rule     `json:"availability"`
	BufferBefore int        `json:"buffer_before"`
	BufferAfter  int        `json:"buffer_after"`
	MinNotice    int        `json:"min_notice"`
	MaxDaysAhead int        `json:"max_days_ahead"`
	DailyLimit   int        `json:"daily_limit"`
	Questions    []Question `json:"questions"`
	Enabled      bool       `json:"enabled"`
}

func (in *TypeInput) check() error {
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Name = strings.TrimSpace(in.Name)
	if !slugPattern.MatchString(in.Slug) {
		return apperr.Invalid("invalid_slug", "Links use lower-case letters, digits and '-', up to 63 characters.")
	}
	if in.Name == "" || len(in.Name) > 200 || len(in.Description) > 4000 || len(in.Location) > 1000 {
		return apperr.Invalid("invalid_booking_type", "Give the meeting a name of up to 200 characters; keep the description and place short.")
	}
	if in.Duration < 5 || in.Duration > 720 || in.Interval < 0 || in.Interval > 720 || in.Interval > 0 && in.Interval < 5 {
		return apperr.Invalid("invalid_duration", "Meetings last 5 minutes to 12 hours.")
	}
	if in.TimeZone == "" || in.TimeZone == "Local" || ics.Location(in.TimeZone) == nil {
		return apperr.Invalid("invalid_time_zone", "Unknown time zone %q.", in.TimeZone)
	}
	if len(in.Availability) > 50 {
		return apperr.Invalid("invalid_availability", "Too many availability rules.")
	}
	for _, r := range in.Availability {
		a, ok1 := minutes(r.Start)
		b, ok2 := minutes(r.End)
		if r.Day < 0 || r.Day > 6 || !ok1 || !ok2 || b <= a {
			return apperr.Invalid("invalid_availability", "Each available time needs a day and a start before its end.")
		}
	}
	if in.Availability == nil {
		in.Availability = []Rule{}
	}
	if in.BufferBefore < 0 || in.BufferBefore > 720 || in.BufferAfter < 0 || in.BufferAfter > 720 {
		return apperr.Invalid("invalid_buffer", "Buffers are up to 12 hours.")
	}
	if in.MinNotice < 0 || in.MinNotice > 525600 {
		return apperr.Invalid("invalid_notice", "The minimum notice is up to a year.")
	}
	if in.MaxDaysAhead == 0 {
		in.MaxDaysAhead = 60
	}
	if in.MaxDaysAhead < 1 || in.MaxDaysAhead > 365 {
		return apperr.Invalid("invalid_horizon", "People can book 1 to 365 days ahead.")
	}
	if in.DailyLimit < 0 || in.DailyLimit > 100 {
		return apperr.Invalid("invalid_daily_limit", "The daily limit is up to 100.")
	}
	if len(in.Questions) > 10 {
		return apperr.Invalid("invalid_questions", "Ask at most 10 questions.")
	}
	if in.Questions == nil {
		in.Questions = []Question{}
	}
	seen := map[string]bool{}
	for i := range in.Questions {
		q := &in.Questions[i]
		q.Label = strings.TrimSpace(q.Label)
		q.ID = strings.TrimSpace(q.ID)
		if q.ID == "" {
			q.ID = uuid.NewString()[:8]
		}
		if q.Label == "" || len(q.Label) > 200 || len(q.ID) > 40 || seen[q.ID] {
			return apperr.Invalid("invalid_questions", "Each question needs a text of up to 200 characters.")
		}
		seen[q.ID] = true
	}
	return nil
}

// Page is a user's booking page: their handle in the links, and the
// address the links start with.
type Page struct {
	Slug string `json:"slug"`
	// Base is the start of every link, such as https://acme.example/book/.
	Base  string `json:"base"`
	Types []Type `json:"types"`
}

const selectType = `SELECT id, calendar_id, slug, name, description, location, duration_minutes, interval_minutes, time_zone, availability,
	buffer_before, buffer_after, min_notice, max_days_ahead, daily_limit, questions, enabled, created_at FROM booking_types`

func scanType(r pgx.CollectableRow) (Type, error) {
	var t Type
	err := r.Scan(&t.ID, &t.CalendarID, &t.Slug, &t.Name, &t.Description, &t.Location, &t.Duration, &t.Interval, &t.TimeZone, &t.Availability,
		&t.BufferBefore, &t.BufferAfter, &t.MinNotice, &t.MaxDaysAhead, &t.DailyLimit, &t.Questions, &t.Enabled, &t.CreatedAt)
	return t, err
}

// base is where a workspace's booking links start.
func (s *Service) base(ctx context.Context, tenantID uuid.UUID) string {
	if host, err := s.hosts.WebHost(ctx, tenantID); err == nil && host != "" {
		scheme := "https"
		if strings.HasPrefix(s.publicURL, "http://") {
			scheme = "http"
		}
		return scheme + "://" + host + "/book/"
	}
	return s.publicURL + "/book/"
}

// Page returns the caller's booking page and types.
func (s *Service) Page(ctx context.Context, id *auth.Identity) (Page, error) {
	p := Page{Base: s.base(ctx, id.TenantID), Types: []Type{}}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT slug FROM booking_pages WHERE user_id = $1`, id.UserID).Scan(&p.Slug)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := tx.Query(ctx, selectType+` WHERE user_id = $1 ORDER BY created_at`, id.UserID)
		if err != nil {
			return err
		}
		p.Types, err = pgx.CollectRows(rows, scanType)
		return err
	})
	for i := range p.Types {
		s.withURL(&p.Types[i], p.Base, p.Slug)
	}
	return p, err
}

func (s *Service) withURL(t *Type, base, page string) {
	if page != "" {
		t.URL = base + page + "/" + t.Slug
	}
	t.TypeInput.CalendarID = nil
}

// SetPage sets the caller's handle in their booking links.
func (s *Service) SetPage(ctx context.Context, id *auth.Identity, slug string) (Page, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if !slugPattern.MatchString(slug) {
		return Page{}, apperr.Invalid("invalid_slug", "Links use lower-case letters, digits and '-', up to 63 characters.")
	}
	if slicesContains(reservedPages, slug) {
		return Page{}, apperr.Conflict("slug_taken", "This link is reserved. Pick another.")
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO booking_pages (user_id, tenant_id, slug) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET slug = excluded.slug, updated_at = now()`, id.UserID, id.TenantID, slug)
		if apperr.IsUniqueViolation(err) {
			return apperr.Conflict("slug_taken", "Someone in this workspace already uses this link.")
		}
		return err
	})
	if err != nil {
		return Page{}, err
	}
	return s.Page(ctx, id)
}

// calendarFor checks that the caller owns calendar calID and can write it.
func (s *Service) calendarFor(ctx context.Context, id *auth.Identity, calID *uuid.UUID) (uuid.UUID, error) {
	if calID == nil {
		c, err := s.cals.DefaultCalendar(ctx, id)
		return c.ID, err
	}
	c, err := s.cals.Calendar(ctx, id, *calID)
	if err != nil {
		return uuid.Nil, err
	}
	if c.Access != calendar.Owner || !c.Writable() || !slicesContains(c.Components, "VEVENT") {
		return uuid.Nil, apperr.Invalid("invalid_calendar", "Bookings go to one of your own calendars of events.")
	}
	return c.ID, nil
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// CreateType adds a booking type.
func (s *Service) CreateType(ctx context.Context, id *auth.Identity, in TypeInput) (Type, error) {
	if err := in.check(); err != nil {
		return Type{}, err
	}
	calID, err := s.calendarFor(ctx, id, in.CalendarID)
	if err != nil {
		return Type{}, err
	}
	typeID := uuid.Must(uuid.NewV7())
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO booking_types (id, tenant_id, user_id, calendar_id, slug, name, description, location, duration_minutes,
			interval_minutes, time_zone, availability, buffer_before, buffer_after, min_notice, max_days_ahead, daily_limit, questions, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
			typeID, id.TenantID, id.UserID, calID, in.Slug, in.Name, in.Description, in.Location, in.Duration, in.Interval, in.TimeZone,
			in.Availability, in.BufferBefore, in.BufferAfter, in.MinNotice, in.MaxDaysAhead, in.DailyLimit, in.Questions, in.Enabled)
		if apperr.IsUniqueViolation(err) {
			return apperr.Conflict("slug_taken", "Another of your meeting types already uses this link.")
		}
		return err
	})
	if err != nil {
		return Type{}, err
	}
	return s.Type(ctx, id, typeID)
}

// Type returns one of the caller's booking types.
func (s *Service) Type(ctx context.Context, id *auth.Identity, typeID uuid.UUID) (Type, error) {
	var (
		t    Type
		page string
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectType+` WHERE id = $1 AND user_id = $2`, typeID, id.UserID)
		if err != nil {
			return err
		}
		t, err = pgx.CollectExactlyOneRow(rows, scanType)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT slug FROM booking_pages WHERE user_id = $1`, id.UserID).Scan(&page)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return Type{}, err
	}
	s.withURL(&t, s.base(ctx, id.TenantID), page)
	return t, nil
}

// UpdateType replaces a booking type's settings.
func (s *Service) UpdateType(ctx context.Context, id *auth.Identity, typeID uuid.UUID, in TypeInput) (Type, error) {
	cur, err := s.Type(ctx, id, typeID)
	if err != nil {
		return Type{}, err
	}
	if err := in.check(); err != nil {
		return Type{}, err
	}
	calID := cur.CalendarID
	if in.CalendarID != nil && *in.CalendarID != calID {
		if calID, err = s.calendarFor(ctx, id, in.CalendarID); err != nil {
			return Type{}, err
		}
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE booking_types SET calendar_id = $3, slug = $4, name = $5, description = $6, location = $7, duration_minutes = $8,
			interval_minutes = $9, time_zone = $10, availability = $11, buffer_before = $12, buffer_after = $13, min_notice = $14,
			max_days_ahead = $15, daily_limit = $16, questions = $17, enabled = $18, updated_at = now()
			WHERE id = $1 AND user_id = $2`,
			typeID, id.UserID, calID, in.Slug, in.Name, in.Description, in.Location, in.Duration, in.Interval, in.TimeZone,
			in.Availability, in.BufferBefore, in.BufferAfter, in.MinNotice, in.MaxDaysAhead, in.DailyLimit, in.Questions, in.Enabled)
		if apperr.IsUniqueViolation(err) {
			return apperr.Conflict("slug_taken", "Another of your meeting types already uses this link.")
		}
		return err
	})
	if err != nil {
		return Type{}, err
	}
	return s.Type(ctx, id, typeID)
}

// DeleteType removes a booking type. Events already booked stay in the
// calendar.
func (s *Service) DeleteType(ctx context.Context, id *auth.Identity, typeID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM booking_types WHERE id = $1 AND user_id = $2`, typeID, id.UserID)
		if err == nil && tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return err
	})
}

// Booking is a booking as its owner sees it.
type Booking struct {
	ID         uuid.UUID         `json:"id"`
	TypeID     uuid.UUID         `json:"type_id"`
	TypeName   string            `json:"type_name"`
	Start      time.Time         `json:"start"`
	End        time.Time         `json:"end"`
	GuestName  string            `json:"guest_name"`
	GuestEmail string            `json:"guest_email"`
	Answers    map[string]string `json:"answers"`
	Status     string            `json:"status"`
	CreatedAt  time.Time         `json:"created_at"`
}

// Bookings lists the caller's bookings that have not ended yet, soonest
// first.
func (s *Service) Bookings(ctx context.Context, id *auth.Identity) ([]Booking, error) {
	list := []Booking{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT b.id, b.type_id, t.name, b.starts_at, b.ends_at, b.guest_name, b.guest_email, b.answers, b.status, b.created_at
			FROM bookings b JOIN booking_types t ON t.id = b.type_id
			WHERE b.user_id = $1 AND b.ends_at > $2 ORDER BY b.starts_at LIMIT 500`, id.UserID, s.now())
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Booking, error) {
			var b Booking
			err := r.Scan(&b.ID, &b.TypeID, &b.TypeName, &b.Start, &b.End, &b.GuestName, &b.GuestEmail, &b.Answers, &b.Status, &b.CreatedAt)
			return b, err
		})
		return err
	})
	return list, err
}

// target is a booking type found from its public link, with its owner.
type target struct {
	Owner    auth.Identity
	Page     string
	Type     Type
	Loc      *time.Location
	Calendar calendar.Calendar
}

var errNoPage = apperr.ErrNotFound

// resolve finds the type at /book/<page>/<typeSlug>. On a workspace's own
// address the page is that workspace's; elsewhere the page must be unique
// among all workspaces.
func (s *Service) resolve(ctx context.Context, host, page, typeSlug string) (*target, error) {
	page, typeSlug = strings.ToLower(page), strings.ToLower(typeSlug)
	if !slugPattern.MatchString(page) || !slugPattern.MatchString(typeSlug) {
		return nil, errNoPage
	}
	only, onHost, err := s.hosts.HostTenant(ctx, host)
	if err != nil {
		return nil, err
	}
	var tenants []uuid.UUID
	err = s.system(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.tenant_id FROM booking_pages p JOIN tenants t ON t.id = p.tenant_id
			WHERE p.slug = $1 AND ($2::uuid IS NULL OR p.tenant_id = $2) AND t.deleted_at IS NULL AND t.status = 'active' LIMIT 2`,
			page, nilIf(only, !onHost))
		if err != nil {
			return err
		}
		tenants, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(tenants) != 1 {
		return nil, errNoPage
	}
	t := &target{Page: page}
	t.Owner.TenantID = tenants[0]
	err = s.store.TenantTx(ctx, tenants[0], func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT u.id, u.email, u.display_name FROM booking_pages p JOIN users u ON u.id = p.user_id
			WHERE p.slug = $1 AND u.status = 'active'`, page).Scan(&t.Owner.UserID, &t.Owner.Email, &t.Owner.DisplayName)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectType+` WHERE user_id = $1 AND slug = $2 AND enabled`, t.Owner.UserID, typeSlug)
		if err != nil {
			return err
		}
		t.Type, err = pgx.CollectExactlyOneRow(rows, scanType)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoPage
	}
	if err != nil {
		return nil, err
	}
	t.Loc = ics.Location(t.Type.TimeZone)
	if t.Loc == nil {
		t.Loc = time.UTC
	}
	if t.Calendar, err = s.cals.Calendar(ctx, &t.Owner, t.Type.CalendarID); err != nil {
		return nil, err
	}
	return t, nil
}

func nilIf(id uuid.UUID, none bool) *uuid.UUID {
	if none {
		return nil
	}
	return &id
}

// system runs fn in a transaction across workspaces.
func (s *Service) system(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.store.Pool(), fn)
}

// ownerAddresses are the owner's calendar-user addresses and the one
// invitations come from.
func (s *Service) organizer(ctx context.Context, owner *auth.Identity) (string, []string, error) {
	addrs, err := s.cals.Addresses(ctx, owner.TenantID, owner.UserID)
	if err != nil || len(addrs) == 0 {
		return "", nil, err
	}
	if len(addrs) > 1 {
		return addrs[1], addrs, nil // the first mailbox: one that can send
	}
	return addrs[0], addrs, nil
}

// sendAll sends the scheduling messages a change calls for, with extra
// text first.
func (s *Service) sendAll(ctx context.Context, tenantID uuid.UUID, msgs []itip.Message, extra string) {
	for _, m := range msgs {
		err := s.mail.SendInvitation(ctx, outbound.Invitation{
			TenantID: tenantID, From: m.From, FromName: m.FromName, To: m.To,
			Subject: m.Subject, Text: extra + m.Text, Method: m.Method, ICS: m.ICS,
		})
		switch {
		case errors.Is(err, outbound.ErrNotSent):
			s.logger.InfoContext(ctx, "booking: invitation not sent", "tenant_id", tenantID, "method", m.Method, "reason", "no sending mailbox, relay or recipients")
		case err != nil:
			s.logger.WarnContext(ctx, "booking: invitation not sent", "tenant_id", tenantID, "method", m.Method, "error", err)
		}
	}
}

// notify tells the owner about a booking, at their sign-in address.
func (s *Service) notify(ctx context.Context, owner *auth.Identity, subject, text string) {
	err := s.mail.SendSystem(ctx, outbound.SystemMail{TenantID: owner.TenantID, UserID: owner.UserID, To: owner.Email, Subject: subject, Text: text})
	if err != nil {
		s.logger.InfoContext(ctx, "booking: owner not notified", "tenant_id", owner.TenantID, "error", err)
	}
}
