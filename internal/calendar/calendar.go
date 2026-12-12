// Package calendar stores users' calendars and their iCalendar objects,
// shared by CalDAV, the REST API and scheduling.
package calendar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/davsync"
	"github.com/mailsail-app/mailsail/internal/db"
)

// MaxObjectBytes is the largest calendar object accepted.
const MaxObjectBytes = 1 << 20

// Access levels to a calendar.
const (
	Owner = "owner"
	Write = "write"
	Read  = "read"
)

// Calendar is a calendar as one user sees it.
type Calendar struct {
	ID          uuid.UUID  `json:"id"`
	OwnerID     uuid.UUID  `json:"owner_id"`
	OwnerEmail  string     `json:"owner_email"`
	OwnerName   string     `json:"owner_name"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Color       string     `json:"color"`
	TimeZone    string     `json:"time_zone"`
	Components  []string   `json:"components"`
	SortOrder   int        `json:"sort_order"`
	IsDefault   bool       `json:"is_default"`
	SourceURL   string     `json:"source_url,omitempty"`
	FetchedAt   *time.Time `json:"fetched_at,omitempty"`
	FetchError  string     `json:"fetch_error,omitempty"`
	SyncSeq     int64      `json:"-"`
	// DeadProps are WebDAV properties clients stored, "{ns}name" to inner XML.
	DeadProps map[string]string `json:"-"`
	// Access is the caller's: owner, write or read.
	Access    string    `json:"access"`
	CreatedAt time.Time `json:"created_at"`
}

// Writable reports whether the caller may change the calendar's objects.
func (c *Calendar) Writable() bool { return c.Access != Read && c.SourceURL == "" }

// Location is the zone for the calendar's floating times and dates.
func (c *Calendar) Location(fallback *time.Location) *time.Location {
	if loc := ics.Location(c.TimeZone); loc != nil {
		return loc
	}
	if fallback != nil {
		return fallback
	}
	return time.UTC
}

// Object is one stored calendar resource.
type Object struct {
	ID         uuid.UUID
	CalendarID uuid.UUID
	Name       string
	UID        string
	ETag       string
	ICS        string
	Component  string
	Summary    string
	FirstStart *time.Time
	LastEnd    *time.Time
	Recurring  bool
	Organizer  string
	UpdatedAt  time.Time
}

// Change is what a write did, for scheduling: Old is nil for a new object
// and New nil for a deletion.
type Change struct {
	Identity *auth.Identity
	Calendar Calendar
	Old, New *ics.Object
	// Scheduling is false for writes that must not send mail: imports,
	// subscriptions, and changes made by scheduling itself.
	Scheduling bool
}

// Service stores calendars.
type Service struct {
	store  *db.Store
	logger *slog.Logger
	now    func() time.Time
	hooks  []func(context.Context, Change)
	http   *http.Client
}

func New(store *db.Store, logger *slog.Logger) *Service {
	return &Service{store: store, logger: logger, now: time.Now}
}

// OnChange registers a hook run after each committed object write.
func (s *Service) OnChange(fn func(context.Context, Change)) { s.hooks = append(s.hooks, fn) }

var (
	errReadOnly = apperr.New(http.StatusForbidden, "calendar_read_only", "This calendar is read-only.")
	// ErrPrecondition is an If-Match or If-None-Match that does not hold.
	ErrPrecondition = apperr.New(http.StatusPreconditionFailed, "precondition_failed", "The resource has changed.")
	slugPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

const selectCalendar = `
	SELECT c.id, c.owner_id, u.email, u.display_name, c.slug, c.name, c.description, c.color, c.time_zone, c.components,
	       c.sort_order, c.is_default, c.source_url, c.fetched_at, c.fetch_error, c.sync_seq, c.dead_props, c.created_at,
	       CASE WHEN c.owner_id = $1 THEN 'owner' ELSE coalesce(sh.access, '') END
	FROM calendars c JOIN users u ON u.id = c.owner_id
	LEFT JOIN calendar_shares sh ON sh.calendar_id = c.id AND sh.user_id = $1`

func scanCalendar(r pgx.CollectableRow) (Calendar, error) {
	var c Calendar
	err := r.Scan(&c.ID, &c.OwnerID, &c.OwnerEmail, &c.OwnerName, &c.Slug, &c.Name, &c.Description, &c.Color, &c.TimeZone, &c.Components,
		&c.SortOrder, &c.IsDefault, &c.SourceURL, &c.FetchedAt, &c.FetchError, &c.SyncSeq, &c.DeadProps, &c.CreatedAt, &c.Access)
	return c, err
}

// ensureDefault gives a user their first calendar.
func ensureDefault(ctx context.Context, tx pgx.Tx, id *auth.Identity) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO calendars (id, tenant_id, owner_id, slug, name, is_default, color)
		SELECT $1, $2, $3, 'default', 'Calendar', true, '#2563eb'
		WHERE NOT EXISTS (SELECT 1 FROM calendars WHERE owner_id = $3)
		ON CONFLICT DO NOTHING`, uuid.Must(uuid.NewV7()), id.TenantID, id.UserID)
	return err
}

// Calendars lists the caller's own calendars and those shared with them.
func (s *Service) Calendars(ctx context.Context, id *auth.Identity) ([]Calendar, error) {
	var list []Calendar
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := ensureDefault(ctx, tx, id); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectCalendar+` WHERE c.owner_id = $1 OR sh.user_id IS NOT NULL ORDER BY c.owner_id <> $1, c.sort_order, c.created_at`, id.UserID)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanCalendar)
		return err
	})
	return list, err
}

// get loads one calendar the caller can see, or not_found.
func get(ctx context.Context, tx pgx.Tx, id *auth.Identity, calID uuid.UUID) (Calendar, error) {
	rows, err := tx.Query(ctx, selectCalendar+` WHERE c.id = $2 AND (c.owner_id = $1 OR sh.user_id IS NOT NULL)`, id.UserID, calID)
	if err != nil {
		return Calendar{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanCalendar)
	if errors.Is(err, pgx.ErrNoRows) {
		return Calendar{}, apperr.ErrNotFound
	}
	return c, err
}

// Calendar returns one calendar the caller can see.
func (s *Service) Calendar(ctx context.Context, id *auth.Identity, calID uuid.UUID) (Calendar, error) {
	var c Calendar
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		c, err = get(ctx, tx, id, calID)
		return err
	})
	return c, err
}

// Input is a new calendar or changes to one; nil fields stay as they are.
type Input struct {
	Slug        string   `json:"-"`
	Name        *string  `json:"name"`
	Description *string  `json:"description"`
	Color       *string  `json:"color"`
	TimeZone    *string  `json:"time_zone"`
	SortOrder   *int     `json:"sort_order"`
	Components  []string `json:"components"`
	SourceURL   string   `json:"source_url"`
}

var colorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`)

func (in *Input) check() error {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 200 {
			return apperr.Invalid("invalid_calendar_name", "Give the calendar a name of up to 200 characters.")
		}
		in.Name = &n
	}
	if in.Description != nil && len(*in.Description) > 2000 {
		return apperr.Invalid("invalid_description", "The description is too long.")
	}
	if in.Color != nil && *in.Color != "" {
		// iOS writes "#RRGGBBAA"; keep the colour, drop the alpha.
		if !colorPattern.MatchString(*in.Color) {
			return apperr.Invalid("invalid_color", "Colours are written #RRGGBB.")
		}
		c := strings.ToLower((*in.Color)[:7])
		in.Color = &c
	}
	if in.TimeZone != nil && *in.TimeZone != "" && ics.Location(*in.TimeZone) == nil {
		return apperr.Invalid("invalid_time_zone", "Unknown time zone %q.", *in.TimeZone)
	}
	for _, c := range in.Components {
		if !slices.Contains(ics.Components, c) {
			return apperr.Invalid("invalid_components", "Calendars hold VEVENT, VTODO and VJOURNAL.")
		}
	}
	if in.Slug != "" && !slugPattern.MatchString(in.Slug) {
		return apperr.Invalid("invalid_slug", "The calendar's URL may use letters, digits, '.', '_' and '-'.")
	}
	return nil
}

// Create makes a calendar owned by the caller.
func (s *Service) Create(ctx context.Context, id *auth.Identity, in Input) (Calendar, error) {
	if in.Name == nil {
		name := "Calendar"
		in.Name = &name
	}
	if err := in.check(); err != nil {
		return Calendar{}, err
	}
	if in.Slug == "" {
		in.Slug = uuid.NewString()
	}
	comps := in.Components
	if len(comps) == 0 {
		comps = []string{"VEVENT", "VTODO"}
	}
	calID := uuid.Must(uuid.NewV7())
	var c Calendar
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := ensureDefault(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO calendars (id, tenant_id, owner_id, slug, name, description, color, time_zone, components, sort_order, source_url)
			VALUES ($1, $2, $3, $4, $5, coalesce($6, ''), coalesce($7, ''), coalesce($8, ''), $9, coalesce($10, 0), $11)`,
			calID, id.TenantID, id.UserID, in.Slug, *in.Name, in.Description, in.Color, in.TimeZone, comps, in.SortOrder, in.SourceURL)
		if apperr.IsUniqueViolation(err) {
			return apperr.Conflict("calendar_exists", "A calendar already exists at this address.")
		}
		if err != nil {
			return err
		}
		c, err = get(ctx, tx, id, calID)
		return err
	})
	return c, err
}

// Update changes a calendar's settings; only its owner may.
func (s *Service) Update(ctx context.Context, id *auth.Identity, calID uuid.UUID, in Input) (Calendar, error) {
	if err := in.check(); err != nil {
		return Calendar{}, err
	}
	var c Calendar
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if cur.Access != Owner {
			return apperr.ErrForbidden
		}
		if len(in.Components) == 0 {
			in.Components = cur.Components
		}
		if _, err := tx.Exec(ctx, `
			UPDATE calendars SET name = coalesce($2, name), description = coalesce($3, description), color = coalesce($4, color),
			       time_zone = coalesce($5, time_zone), sort_order = coalesce($6, sort_order), components = $7,
			       sync_seq = sync_seq + 1
			WHERE id = $1`, calID, in.Name, in.Description, in.Color, in.TimeZone, in.SortOrder, in.Components); err != nil {
			return err
		}
		c, err = get(ctx, tx, id, calID)
		return err
	})
	return c, err
}

// Delete removes a calendar and everything in it. The default calendar
// stays; shared users stop seeing the calendar instead of deleting it.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, calID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if c.Access != Owner {
			_, err := tx.Exec(ctx, `DELETE FROM calendar_shares WHERE calendar_id = $1 AND user_id = $2`, calID, id.UserID)
			return err
		}
		if c.IsDefault {
			return apperr.Conflict("default_calendar", "The default calendar cannot be deleted.")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM dav_changes WHERE collection_id = $1`, calID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM calendars WHERE id = $1`, calID)
		return err
	})
}

// SetDeadProps stores and removes client properties; owner only.
func (s *Service) SetDeadProps(ctx context.Context, id *auth.Identity, calID uuid.UUID, set map[string]string, remove []string) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if c.Access != Owner {
			return apperr.ErrForbidden
		}
		return setDead(ctx, tx, "calendars", calID, set, remove)
	})
}

// setDead updates a dead_props column, keeping it to 64 KiB.
func setDead(ctx context.Context, tx pgx.Tx, table string, id uuid.UUID, set map[string]string, remove []string) error {
	if set == nil {
		set = map[string]string{}
	}
	if remove == nil {
		remove = []string{}
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET dead_props = (dead_props - $2::text[]) || $3::jsonb, sync_seq = sync_seq + 1
		WHERE id = $1 AND length(((dead_props - $2::text[]) || $3::jsonb)::text) <= 65536`, pgx.Identifier{table}.Sanitize()), id, remove, set)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.New(http.StatusInsufficientStorage, "too_many_properties", "Too many properties.")
	}
	return nil
}

// SetDead is setDead for other packages' collections ("addressbooks").
func SetDead(ctx context.Context, tx pgx.Tx, table string, id uuid.UUID, set map[string]string, remove []string) error {
	return setDead(ctx, tx, table, id, set, remove)
}

// Share is one user a calendar is shared with.
type Share struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Access      string    `json:"access"`
}

// ShareWith shares a calendar with the workspace member who signs in with
// email.
func (s *Service) ShareWith(ctx context.Context, id *auth.Identity, calID uuid.UUID, email, access string) error {
	if c, err := s.Calendar(ctx, id, calID); err != nil {
		return err
	} else if c.Access != Owner {
		return apperr.ErrForbidden
	}
	var userID uuid.UUID
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = lower($1) AND status = 'active'`, strings.TrimSpace(email)).Scan(&userID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.New(http.StatusNotFound, "unknown_member", "Nobody in this workspace signs in as %s.", strings.TrimSpace(email))
	}
	if err != nil {
		return err
	}
	if userID == id.UserID {
		return apperr.Invalid("share_with_self", "This is your own calendar.")
	}
	return s.SetShare(ctx, id, calID, userID, access)
}

// Shares lists who a calendar is shared with; owner only.
func (s *Service) Shares(ctx context.Context, id *auth.Identity, calID uuid.UUID) ([]Share, error) {
	var list []Share
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if c.Access != Owner {
			return apperr.ErrForbidden
		}
		rows, err := tx.Query(ctx, `SELECT u.id, u.email, u.display_name, s.access FROM calendar_shares s JOIN users u ON u.id = s.user_id
			WHERE s.calendar_id = $1 ORDER BY u.email`, calID)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Share, error) {
			var v Share
			return v, r.Scan(&v.UserID, &v.Email, &v.DisplayName, &v.Access)
		})
		return err
	})
	return list, err
}

// SetShare shares a calendar with a user of the same workspace, or stops
// sharing when access is empty; owner only.
func (s *Service) SetShare(ctx context.Context, id *auth.Identity, calID, userID uuid.UUID, access string) error {
	if access != "" && access != Read && access != Write {
		return apperr.Invalid("invalid_access", "Share for reading or writing.")
	}
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if c.Access != Owner {
			return apperr.ErrForbidden
		}
		if userID == id.UserID {
			return apperr.Invalid("share_with_self", "The calendar is already yours.")
		}
		if access == "" {
			_, err := tx.Exec(ctx, `DELETE FROM calendar_shares WHERE calendar_id = $1 AND user_id = $2`, calID, userID)
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND status = 'active')`, userID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.ErrNotFound
		}
		if c.SourceURL != "" && access == Write {
			access = Read
		}
		_, err = tx.Exec(ctx, `INSERT INTO calendar_shares (calendar_id, user_id, tenant_id, access) VALUES ($1, $2, $3, $4)
			ON CONFLICT (calendar_id, user_id) DO UPDATE SET access = excluded.access`, calID, userID, id.TenantID, access)
		return err
	})
}

const selectObject = `SELECT id, calendar_id, name, uid, etag, ics, component, summary, first_start, last_end, recurring, organizer, updated_at FROM calendar_objects`

func scanObject(r pgx.CollectableRow) (Object, error) {
	var o Object
	err := r.Scan(&o.ID, &o.CalendarID, &o.Name, &o.UID, &o.ETag, &o.ICS, &o.Component, &o.Summary, &o.FirstStart, &o.LastEnd, &o.Recurring, &o.Organizer, &o.UpdatedAt)
	return o, err
}

// Objects lists a calendar's objects, all of them or those named.
func (s *Service) Objects(ctx context.Context, id *auth.Identity, calID uuid.UUID, names []string) ([]Object, error) {
	var list []Object
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := get(ctx, tx, id, calID); err != nil {
			return err
		}
		var rows pgx.Rows
		var err error
		if names == nil {
			rows, err = tx.Query(ctx, selectObject+` WHERE calendar_id = $1 ORDER BY name`, calID)
		} else {
			rows, err = tx.Query(ctx, selectObject+` WHERE calendar_id = $1 AND name = ANY($2) ORDER BY name`, calID, names)
		}
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanObject)
		return err
	})
	return list, err
}

// Object returns one object by resource name.
func (s *Service) Object(ctx context.Context, id *auth.Identity, calID uuid.UUID, name string) (Object, error) {
	list, err := s.Objects(ctx, id, calID, []string{name})
	if err != nil {
		return Object{}, err
	}
	if len(list) == 0 {
		return Object{}, apperr.ErrNotFound
	}
	return list[0], nil
}

// ObjectByUID finds an object by UID in a calendar.
func (s *Service) ObjectByUID(ctx context.Context, id *auth.Identity, calID uuid.UUID, uid string) (Object, error) {
	var o Object
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := get(ctx, tx, id, calID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectObject+` WHERE calendar_id = $1 AND uid = $2`, calID, uid)
		if err != nil {
			return err
		}
		o, err = pgx.CollectExactlyOneRow(rows, scanObject)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		return err
	})
	return o, err
}

// Conditions are a request's If-Match and If-None-Match, unquoted; "*"
// means any.
type Conditions struct {
	IfMatch     string
	IfNoneMatch string
}

func (c Conditions) check(cur *Object) error {
	switch {
	case c.IfMatch != "" && (cur == nil || (c.IfMatch != "*" && c.IfMatch != cur.ETag)):
		return ErrPrecondition
	case c.IfNoneMatch == "*" && cur != nil, c.IfNoneMatch != "" && c.IfNoneMatch != "*" && cur != nil && c.IfNoneMatch == cur.ETag:
		return ErrPrecondition
	}
	return nil
}

// ErrUIDConflict is a UID already used by another resource of the calendar
// (CalDAV no-uid-conflict precondition).
var ErrUIDConflict = apperr.Conflict("uid_conflict", "Another event in this calendar has the same UID.")

// PutOptions tune a write.
type PutOptions struct {
	Conditions
	// NoScheduling suppresses invitations (imports, scheduling's own writes).
	NoScheduling bool
	// Check, when set, runs in the write's transaction just before the
	// object is stored; an error aborts the write. Bookings use it to
	// check for double bookings under the same transaction.
	Check func(ctx context.Context, tx pgx.Tx) error
}

// Put stores an object under a resource name, creating or replacing it.
func (s *Service) Put(ctx context.Context, id *auth.Identity, calID uuid.UUID, name string, data []byte, opt PutOptions) (Object, bool, error) {
	if len(data) > MaxObjectBytes {
		return Object{}, false, apperr.New(http.StatusRequestEntityTooLarge, "object_too_large", "The event is larger than 1 MB.")
	}
	if !validName(name) {
		return Object{}, false, apperr.Invalid("invalid_name", "Invalid resource name.")
	}
	parsed, err := ics.Parse(data)
	if err != nil {
		return Object{}, false, apperr.Invalid("invalid_calendar_data", "%v", err)
	}
	if parsed.Method != "" {
		return Object{}, false, apperr.Invalid("invalid_calendar_data", "Calendar objects may not have a METHOD.")
	}
	var (
		saved   Object
		created bool
		cal     Calendar
		old     *ics.Object
	)
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		cal, err = get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if !cal.Writable() {
			return errReadOnly
		}
		if !slices.Contains(cal.Components, parsed.Component) {
			return apperr.Invalid("unsupported_component", "This calendar does not hold %s.", parsed.Component)
		}
		cur, err := lockObject(ctx, tx, calID, name)
		if err != nil {
			return err
		}
		if err := opt.check(cur); err != nil {
			return err
		}
		if cur != nil && cur.UID != parsed.UID {
			return apperr.Invalid("uid_changed", "An event's UID cannot change.")
		}
		var other string
		err = tx.QueryRow(ctx, `SELECT name FROM calendar_objects WHERE calendar_id = $1 AND uid = $2 AND name <> $3`, calID, parsed.UID, name).Scan(&other)
		if err == nil {
			return ErrUIDConflict
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if cur != nil {
			old, _ = ics.Parse([]byte(cur.ICS))
		}
		if opt.Check != nil {
			if err := opt.Check(ctx, tx); err != nil {
				return err
			}
		}
		saved, err = write(ctx, tx, id.TenantID, cal, cur, name, data, parsed)
		created = cur == nil
		return err
	})
	if err != nil {
		return Object{}, false, err
	}
	s.changed(ctx, Change{Identity: id, Calendar: cal, Old: old, New: parsed, Scheduling: !opt.NoScheduling})
	return saved, created, nil
}

func validName(name string) bool {
	return name != "" && len(name) <= 255 && !strings.ContainsAny(name, "/\\\x00") && name != "." && name != ".."
}

func lockObject(ctx context.Context, tx pgx.Tx, calID uuid.UUID, name string) (*Object, error) {
	rows, err := tx.Query(ctx, selectObject+` WHERE calendar_id = $1 AND name = $2 FOR UPDATE`, calID, name)
	if err != nil {
		return nil, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanObject)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &o, err
}

// write stores parsed data, replacing cur when set, and logs the change.
func write(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, cal Calendar, cur *Object, name string, data []byte, parsed *ics.Object) (Object, error) {
	first, last, err := parsed.Bounds(cal.Location(nil))
	if err != nil {
		return Object{}, fmt.Errorf("%w", apperr.Invalid("invalid_calendar_data", "%v", err))
	}
	etag := davsync.ETag(data)
	objID := uuid.Must(uuid.NewV7())
	if cur != nil {
		objID = cur.ID
	}
	summary := parsed.Summary
	if len(summary) > 1000 {
		summary = summary[:1000]
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO calendar_objects (id, tenant_id, calendar_id, name, uid, etag, ics, component, summary, first_start, last_end, recurring, organizer, size)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (calendar_id, name) DO UPDATE SET etag = excluded.etag, ics = excluded.ics, summary = excluded.summary,
		  first_start = excluded.first_start, last_end = excluded.last_end, recurring = excluded.recurring,
		  organizer = excluded.organizer, size = excluded.size, updated_at = now()
		RETURNING id, calendar_id, name, uid, etag, ics, component, summary, first_start, last_end, recurring, organizer, updated_at`,
		objID, tenant, cal.ID, name, parsed.UID, etag, string(data), parsed.Component, summary, first, last, parsed.Recurring(), parsed.Organizer, len(data))
	if err != nil {
		return Object{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanObject)
	if err != nil {
		return Object{}, err
	}
	_, err = davsync.Bump(ctx, tx, "calendars", cal.ID, tenant, name, false)
	return o, err
}

// DeleteOptions tune a deletion.
type DeleteOptions struct {
	IfMatch      string
	NoScheduling bool
}

// DeleteObject removes an object by resource name.
func (s *Service) DeleteObject(ctx context.Context, id *auth.Identity, calID uuid.UUID, name string, opt DeleteOptions) error {
	var (
		cal Calendar
		old *ics.Object
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		cal, err = get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		if !cal.Writable() {
			return errReadOnly
		}
		cur, err := lockObject(ctx, tx, calID, name)
		if err != nil {
			return err
		}
		if cur == nil {
			return apperr.ErrNotFound
		}
		if (Conditions{IfMatch: opt.IfMatch}).check(cur) != nil {
			return ErrPrecondition
		}
		old, _ = ics.Parse([]byte(cur.ICS))
		if _, err := tx.Exec(ctx, `DELETE FROM calendar_objects WHERE id = $1`, cur.ID); err != nil {
			return err
		}
		_, err = davsync.Bump(ctx, tx, "calendars", calID, id.TenantID, name, true)
		return err
	})
	if err != nil {
		return err
	}
	s.changed(ctx, Change{Identity: id, Calendar: cal, Old: old, Scheduling: !opt.NoScheduling})
	return nil
}

func (s *Service) changed(ctx context.Context, c Change) {
	for _, fn := range s.hooks {
		fn(ctx, c)
	}
}

// Changes lists what changed in a calendar after sync position since, and
// the current position.
func (s *Service) Changes(ctx context.Context, id *auth.Identity, calID uuid.UUID, since int64) ([]davsync.Change, int64, error) {
	var (
		list []davsync.Change
		now  int64
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		c, err := get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		now = c.SyncSeq
		list, err = davsync.Since(ctx, tx, calID, since, now)
		return err
	})
	return list, now, err
}

// Query lists the objects of one component kind that occur in [from, to),
// either bound may be nil. Recurring objects are checked occurrence by
// occurrence.
func (s *Service) Query(ctx context.Context, id *auth.Identity, calID uuid.UUID, component string, from, to *time.Time) ([]Object, error) {
	var (
		list []Object
		cal  Calendar
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		cal, err = get(ctx, tx, id, calID)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectObject+`
			WHERE calendar_id = $1 AND ($2 = '' OR component = $2)
			  AND ($3::timestamptz IS NULL OR first_start IS NULL OR last_end IS NULL OR last_end >= $3)
			  AND ($4::timestamptz IS NULL OR first_start IS NULL OR first_start < $4)
			ORDER BY name`, calID, component, from, to)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanObject)
		return err
	})
	if err != nil || (from == nil && to == nil) {
		return list, err
	}
	lo, hi := time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	if from != nil {
		lo = *from
	}
	if to != nil {
		hi = *to
	}
	out := list[:0]
	for _, o := range list {
		if o.FirstStart == nil {
			out = append(out, o)
			continue
		}
		p, err := ics.Parse([]byte(o.ICS))
		if err != nil {
			continue
		}
		if inst, err := p.Expand(lo, hi, cal.Location(nil)); err == nil && len(inst) > 0 {
			out = append(out, o)
		}
	}
	return out, nil
}
