package calendar

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
)

// Addresses are a user's calendar-user addresses: their login address and
// the personal mailboxes they may send from, also at domain aliases.
func (s *Service) Addresses(ctx context.Context, tenantID, userID uuid.UUID) ([]string, error) {
	var list []string
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		list, err = addresses(ctx, tx, userID)
		return err
	})
	return list, err
}

func addresses(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT lower(email) FROM users WHERE id = $1
		UNION ALL
		SELECT lower(b.address) FROM mailboxes b JOIN mailbox_members m ON m.mailbox_id = b.id
		WHERE m.user_id = $1 AND b.type = 'personal' AND m.permission <> 'read'
		UNION ALL
		SELECT split_part(lower(b.address), '@', 1) || '@' || d.name
		FROM mailboxes b JOIN mailbox_members m ON m.mailbox_id = b.id
		JOIN domains d ON d.alias_of = b.domain_id AND d.verified_at IS NOT NULL
		WHERE m.user_id = $1 AND b.type = 'personal' AND m.permission <> 'read'`, userID)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range all {
		if !contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// UsersForAddress lists the active users for whom address is one of their
// calendar-user addresses.
func (s *Service) UsersForAddress(ctx context.Context, tenantID uuid.UUID, address string) ([]auth.Identity, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	var list []auth.Identity
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT u.id, u.email, u.display_name FROM users u
			WHERE u.status = 'active' AND (lower(u.email) = $1 OR EXISTS (
				SELECT 1 FROM mailboxes b JOIN mailbox_members m ON m.mailbox_id = b.id
				LEFT JOIN domains d ON d.alias_of = b.domain_id AND d.verified_at IS NOT NULL
				WHERE m.user_id = u.id AND b.type = 'personal' AND m.permission <> 'read'
				  AND (lower(b.address) = $1 OR split_part(lower(b.address), '@', 1) || '@' || d.name = $1)))
			ORDER BY u.created_at`, address)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (auth.Identity, error) {
			i := auth.Identity{TenantID: tenantID}
			err := r.Scan(&i.UserID, &i.Email, &i.DisplayName)
			return i, err
		})
		return err
	})
	return list, err
}

// Located is an object found by UID, with its calendar's owner.
type Located struct {
	Owner  auth.Identity
	Object Object
}

// FindUID finds the objects with uid in the calendars owned by user (or,
// with user nil, in the whole workspace) that are not subscriptions.
func (s *Service) FindUID(ctx context.Context, tenantID uuid.UUID, user *uuid.UUID, uid string) ([]Located, error) {
	var list []Located
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT o.id, o.calendar_id, o.name, o.uid, o.etag, o.ics, o.component, o.summary, o.first_start, o.last_end,
			       o.recurring, o.organizer, o.updated_at, u.id, u.email, u.display_name
			FROM calendar_objects o JOIN calendars c ON c.id = o.calendar_id JOIN users u ON u.id = c.owner_id
			WHERE o.uid = $1 AND c.source_url = '' AND ($2::uuid IS NULL OR c.owner_id = $2)
			ORDER BY c.is_default DESC, c.created_at`, uid, user)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Located, error) {
			l := Located{Owner: auth.Identity{TenantID: tenantID}}
			o := &l.Object
			err := r.Scan(&o.ID, &o.CalendarID, &o.Name, &o.UID, &o.ETag, &o.ICS, &o.Component, &o.Summary, &o.FirstStart, &o.LastEnd,
				&o.Recurring, &o.Organizer, &o.UpdatedAt, &l.Owner.UserID, &l.Owner.Email, &l.Owner.DisplayName)
			return l, err
		})
		return err
	})
	return list, err
}

// DefaultCalendar returns the user's default calendar, creating it if needed.
func (s *Service) DefaultCalendar(ctx context.Context, id *auth.Identity) (Calendar, error) {
	list, err := s.Calendars(ctx, id)
	if err != nil {
		return Calendar{}, err
	}
	for _, c := range list {
		if c.IsDefault && c.OwnerID == id.UserID {
			return c, nil
		}
	}
	return list[0], nil
}

// Period is a busy stretch of time.
type Period struct {
	Start, End time.Time
	// Booking is set for events made from a booking page
	// (X-MAILSAIL-BOOKING), which keep their buffers around them.
	Booking bool
}

// BusyIn lists when calendar calID is busy in [from, to) as seen inside
// tx: opaque events that are not cancelled, except those with UID skipUID.
// loc places floating times. The periods are sorted but not merged.
func BusyIn(ctx context.Context, tx pgx.Tx, calID uuid.UUID, loc *time.Location, from, to time.Time, skipUID string) ([]Period, error) {
	rows, err := tx.Query(ctx, selectObject+`
		WHERE calendar_id = $1 AND component = 'VEVENT' AND uid <> $4
		  AND (first_start IS NULL OR last_end IS NULL OR last_end >= $2)
		  AND (first_start IS NULL OR first_start < $3)`, calID, from, to, skipUID)
	if err != nil {
		return nil, err
	}
	objs, err := pgx.CollectRows(rows, scanObject)
	if err != nil {
		return nil, err
	}
	var out []Period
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
			if v, _ := in.Comp.Props.Text(ical.PropStatus); strings.EqualFold(v, "CANCELLED") {
				continue
			}
			if in.End.After(in.Start) {
				out = append(out, Period{Start: in.Start.UTC(), End: in.End.UTC(), Booking: in.Comp.Props.Get("X-MAILSAIL-BOOKING") != nil})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}
