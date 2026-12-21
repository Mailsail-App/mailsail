package calendar

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar/ics"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Room is a meeting room or other bookable resource. Inviting its address
// to an event books it.
type Room struct {
	ID          uuid.UUID `json:"id"`
	Address     string    `json:"address"`
	Name        string    `json:"name"`
	Capacity    int       `json:"capacity"`
	Location    string    `json:"location"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

// RoomInput describes a room to add or change.
type RoomInput struct {
	Address     string `json:"address"`
	Name        string `json:"name"`
	Capacity    int    `json:"capacity"`
	Location    string `json:"location"`
	Description string `json:"description"`
}

// Limits on free/busy questions.
const (
	MaxFreeBusyPeople = 50
	MaxFreeBusySpan   = 62 * 24 * time.Hour
	// bookingHorizon is how far ahead a recurring booking is checked for
	// conflicts.
	bookingHorizon = 366 * 24 * time.Hour
)

var errNoRoom = apperr.New(http.StatusNotFound, "not_found", "No such room.")

func (in *RoomInput) check() (local, domain string, err error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Location = strings.TrimSpace(in.Location)
	in.Description = strings.TrimSpace(in.Description)
	in.Address = strings.ToLower(strings.TrimSpace(in.Address))
	if in.Name == "" || len(in.Name) > 200 {
		return "", "", apperr.Invalid("invalid_name", "Give the room a name of up to 200 characters.")
	}
	if len(in.Location) > 200 || len(in.Description) > 2000 {
		return "", "", apperr.Invalid("invalid_description", "The location or description is too long.")
	}
	if in.Capacity < 0 || in.Capacity > 100000 {
		return "", "", apperr.Invalid("invalid_capacity", "Enter how many people the room holds, or 0.")
	}
	local, domain, ok := strings.Cut(in.Address, "@")
	if !ok || local == "" || len(local) > 64 || domain == "" || strings.ContainsAny(domain, "@ ") ||
		strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", "", apperr.Invalid("invalid_address", "Enter an address such as name@example.com.")
	}
	for _, r := range local {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._+-", r)) {
			return "", "", apperr.Invalid("invalid_address", "Enter an address such as name@example.com.")
		}
	}
	return local, domain, nil
}

// claimRoomAddress finds the workspace's domain for the address, locks it
// and checks no mailbox, alias, group or other room uses the address.
func claimRoomAddress(ctx context.Context, tx pgx.Tx, address, domain string, except uuid.UUID) (uuid.UUID, error) {
	var domainID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM domains WHERE name = $1 FOR UPDATE`, domain).Scan(&domainID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, apperr.Invalid("unknown_domain", "Add the domain %s to this workspace first.", domain)
	}
	if err != nil {
		return uuid.Nil, err
	}
	var mine bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM rooms WHERE id = $1 AND address = $2)`, except, address).Scan(&mine); err != nil {
		return uuid.Nil, err
	}
	if mine {
		return domainID, nil // the room keeps its own address
	}
	taken, err := dbgen.New(tx).AddressTaken(ctx, dbgen.AddressTakenParams{DomainID: domainID, Address: address})
	if err != nil {
		return uuid.Nil, err
	}
	if taken {
		return uuid.Nil, apperr.Conflict("address_taken", "That address is already in use.")
	}
	return domainID, nil
}

const selectRoom = `SELECT id, address, name, capacity, location, description, created_at FROM rooms`

func scanRoom(r pgx.CollectableRow) (Room, error) {
	var x Room
	err := r.Scan(&x.ID, &x.Address, &x.Name, &x.Capacity, &x.Location, &x.Description, &x.CreatedAt)
	return x, err
}

// Rooms lists the workspace's rooms by name.
func (s *Service) Rooms(ctx context.Context, id *auth.Identity) ([]Room, error) {
	var list []Room
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectRoom+` ORDER BY lower(name), address`)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanRoom)
		return err
	})
	if list == nil {
		list = []Room{}
	}
	return list, err
}

// CreateRoom adds a room (admins).
func (s *Service) CreateRoom(ctx context.Context, id *auth.Identity, in RoomInput, m auth.Meta) (Room, error) {
	_, domain, err := in.check()
	if err != nil {
		return Room{}, err
	}
	var room Room
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		domainID, err := claimRoomAddress(ctx, tx, in.Address, domain, uuid.Nil)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO rooms (id, tenant_id, domain_id, address, name, capacity, location, description)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id, address, name, capacity, location, description, created_at`,
			uuid.Must(uuid.NewV7()), id.TenantID, domainID, in.Address, in.Name, in.Capacity, in.Location, in.Description)
		if err != nil {
			return err
		}
		if room, err = pgx.CollectExactlyOneRow(rows, scanRoom); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RoomCreate,
			Target: room.Address, Detail: map[string]any{"name": room.Name}, IP: m.IP})
	})
	return room, err
}

// UpdateRoom changes a room (admins). Bookings stay.
func (s *Service) UpdateRoom(ctx context.Context, id *auth.Identity, roomID uuid.UUID, in RoomInput, m auth.Meta) (Room, error) {
	var room Room
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		// Whether the room is there comes first, so another workspace's
		// room is only ever "not found".
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM rooms WHERE id = $1 FOR UPDATE`, roomID).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
			return errNoRoom
		} else if err != nil {
			return err
		}
		_, domain, err := in.check()
		if err != nil {
			return err
		}
		domainID, err := claimRoomAddress(ctx, tx, in.Address, domain, roomID)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE rooms SET domain_id = $2, address = $3, name = $4, capacity = $5, location = $6, description = $7
			WHERE id = $1 RETURNING id, address, name, capacity, location, description, created_at`,
			roomID, domainID, in.Address, in.Name, in.Capacity, in.Location, in.Description)
		if err != nil {
			return err
		}
		room, err = pgx.CollectExactlyOneRow(rows, scanRoom)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRoom
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RoomUpdate,
			Target: room.Address, Detail: map[string]any{"name": room.Name}, IP: m.IP})
	})
	return room, err
}

// DeleteRoom removes a room and its bookings (admins). Events that invited
// it keep it as a guest.
func (s *Service) DeleteRoom(ctx context.Context, id *auth.Identity, roomID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var address string
		err := tx.QueryRow(ctx, `DELETE FROM rooms WHERE id = $1 RETURNING address`, roomID).Scan(&address)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRoom
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RoomDelete,
			Target: address, IP: m.IP})
	})
}

// RoomsByAddress returns the workspace's rooms among addrs, by address.
func (s *Service) RoomsByAddress(ctx context.Context, tenantID uuid.UUID, addrs []string) (map[string]Room, error) {
	out := map[string]Room{}
	if len(addrs) == 0 {
		return out, nil
	}
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectRoom+` WHERE address = ANY($1)`, addrs)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, scanRoom)
		for _, r := range list {
			out[r.Address] = r
		}
		return err
	})
	return out, err
}

// roomBusyIn lists when a room is booked in [from, to), except for the
// event skipUID, sorted. Like BusyIn, it reads inside tx.
func roomBusyIn(ctx context.Context, tx pgx.Tx, roomID uuid.UUID, loc *time.Location, from, to time.Time, skipUID string) ([]Period, error) {
	rows, err := tx.Query(ctx, `SELECT ics FROM room_bookings
		WHERE room_id = $1 AND uid <> $4 AND first_start < $3 AND (last_end IS NULL OR last_end > $2)`, roomID, from, to, skipUID)
	if err != nil {
		return nil, err
	}
	raw, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []Period
	for _, data := range raw {
		p, err := ics.Parse([]byte(data))
		if err != nil {
			continue
		}
		out = append(out, busyOf(p, loc, from, to)...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

// busyOf lists the opaque, not cancelled occurrences of p in [from, to).
func busyOf(p *ics.Object, loc *time.Location, from, to time.Time) []Period {
	inst, err := p.Expand(from, to, loc)
	if err != nil {
		return nil
	}
	var out []Period
	for _, in := range inst {
		if v, _ := in.Comp.Props.Text(ical.PropTransparency); strings.EqualFold(v, "TRANSPARENT") {
			continue
		}
		if v, _ := in.Comp.Props.Text(ical.PropStatus); strings.EqualFold(v, "CANCELLED") {
			continue
		}
		if in.End.After(in.Start) {
			out = append(out, Period{Start: in.Start.UTC(), End: in.End.UTC()})
		}
	}
	return out
}

// BookRoom books room for the event o, organised by organizerID, unless it
// clashes with another booking within the next year: then any booking it
// had is removed. It reports whether the room is booked. loc places
// floating times.
func (s *Service) BookRoom(ctx context.Context, tenantID uuid.UUID, room Room, organizerID uuid.UUID, o *ics.Object, loc *time.Location) (bool, error) {
	data, err := ics.Encode(o.Cal)
	if err != nil {
		return false, err
	}
	first, last, err := o.Bounds(loc)
	if err != nil || first == nil {
		return false, err
	}
	booked := false
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		// One booking at a time per room, so two events cannot both take
		// the same free slot.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM rooms WHERE id = $1 FOR UPDATE`, room.ID); err != nil {
			return err
		}
		from := *first
		if now := s.now().Add(-time.Hour); from.Before(now) {
			from = now // occurrences already over do not matter
		}
		to := from.Add(bookingHorizon)
		if last != nil && last.Before(to) {
			to = *last
		}
		if to.After(from) {
			want := busyOf(o, loc, from, to)
			taken, err := roomBusyIn(ctx, tx, room.ID, loc, from, to, o.UID)
			if err != nil {
				return err
			}
			if clashes(want, taken) {
				_, err := tx.Exec(ctx, `DELETE FROM room_bookings WHERE room_id = $1 AND uid = $2`, room.ID, o.UID)
				return err
			}
		}
		summary := o.Summary
		if len(summary) > 1000 {
			summary = summary[:1000]
		}
		_, err := tx.Exec(ctx, `INSERT INTO room_bookings (id, tenant_id, room_id, uid, organizer_id, summary, ics, first_start, last_end)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (room_id, uid) DO UPDATE SET organizer_id = excluded.organizer_id, summary = excluded.summary,
			  ics = excluded.ics, first_start = excluded.first_start, last_end = excluded.last_end, updated_at = now()`,
			uuid.Must(uuid.NewV7()), tenantID, room.ID, o.UID, organizerID, summary, string(data), *first, last)
		booked = err == nil
		return err
	})
	return booked, err
}

// clashes reports whether any period of a overlaps one of b; both sorted.
func clashes(a, b []Period) bool {
	sort.Slice(a, func(i, j int) bool { return a[i].Start.Before(a[j].Start) })
	j := 0
	for _, p := range a {
		for j < len(b) && !b[j].End.After(p.Start) {
			j++
		}
		for k := j; k < len(b) && b[k].Start.Before(p.End); k++ {
			if b[k].End.After(p.Start) {
				return true
			}
		}
	}
	return false
}

// UnbookRoom frees a room from an event.
func (s *Service) UnbookRoom(ctx context.Context, tenantID, roomID uuid.UUID, uid string) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM room_bookings WHERE room_id = $1 AND uid = $2`, roomID, uid)
		return err
	})
}

// BusyTime is a busy stretch in a free/busy answer.
type BusyTime struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Availability is when one person or room is busy.
type Availability struct {
	Email string `json:"email"`
	// Kind is person, room, or unknown for an address outside the
	// workspace (whose time cannot be seen).
	Kind string     `json:"kind"`
	Name string     `json:"name,omitempty"`
	Busy []BusyTime `json:"busy"`
}

// FreeBusy tells when people and rooms of the workspace are busy in
// [from, to): only the times, never what the events are. People's own
// calendars count (not subscriptions or calendars shared with them).
// skipUID leaves out the event being rescheduled, so it does not clash
// with itself.
func (s *Service) FreeBusy(ctx context.Context, id *auth.Identity, emails []string, from, to time.Time, skipUID string) ([]Availability, error) {
	if !to.After(from) || to.Sub(from) > MaxFreeBusySpan {
		return nil, apperr.Invalid("invalid_time_range", "Ask for a time range of up to 62 days.")
	}
	var list []string
	for _, e := range emails {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" && !slices.Contains(list, e) {
			list = append(list, e)
		}
	}
	if len(list) > MaxFreeBusyPeople {
		return nil, apperr.Invalid("too_many_people", "Ask about at most %d people and rooms at once.", MaxFreeBusyPeople)
	}
	rooms, err := s.RoomsByAddress(ctx, id.TenantID, list)
	if err != nil {
		return nil, err
	}
	out := make([]Availability, 0, len(list))
	for _, email := range list {
		a := Availability{Email: email, Kind: "unknown", Busy: []BusyTime{}}
		var periods []Period
		if r, ok := rooms[email]; ok {
			a.Kind, a.Name = "room", r.Name
			err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
				periods, err = roomBusyIn(ctx, tx, r.ID, time.UTC, from, to, skipUID)
				return err
			})
		} else {
			var users []auth.Identity
			if users, err = s.UsersForAddress(ctx, id.TenantID, email); err == nil && len(users) > 0 {
				a.Kind, a.Name = "person", users[0].DisplayName
				periods, err = s.personBusy(ctx, users[0], from, to, skipUID)
			}
		}
		if err != nil {
			return nil, err
		}
		for _, p := range mergePeriods(periods, from, to) {
			a.Busy = append(a.Busy, BusyTime{Start: p.Start, End: p.End})
		}
		out = append(out, a)
	}
	return out, nil
}

// personBusy lists when user's own calendars are busy.
func (s *Service) personBusy(ctx context.Context, user auth.Identity, from, to time.Time, skipUID string) ([]Period, error) {
	var out []Period
	err := s.store.TenantTx(ctx, user.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, time_zone FROM calendars
			WHERE owner_id = $1 AND source_url = '' AND 'VEVENT' = ANY(components)`, user.UserID)
		if err != nil {
			return err
		}
		type cal struct {
			id   uuid.UUID
			zone string
		}
		cals, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cal, error) {
			var c cal
			err := r.Scan(&c.id, &c.zone)
			return c, err
		})
		if err != nil {
			return err
		}
		for _, c := range cals {
			loc := time.UTC
			if c.zone != "" {
				if l := ics.Location(c.zone); l != nil {
					loc = l
				}
			}
			busy, err := BusyIn(ctx, tx, c.id, loc, from, to, skipUID)
			if err != nil {
				return err
			}
			out = append(out, busy...)
		}
		return nil
	})
	return out, err
}

// mergePeriods clips periods to [from, to) and joins overlapping ones.
func mergePeriods(list []Period, from, to time.Time) []Period {
	sort.Slice(list, func(i, j int) bool { return list[i].Start.Before(list[j].Start) })
	var out []Period
	for _, p := range list {
		if p.Start.Before(from) {
			p.Start = from
		}
		if p.End.After(to) {
			p.End = to
		}
		if !p.End.After(p.Start) {
			continue
		}
		if n := len(out); n > 0 && !p.Start.After(out[n-1].End) {
			if p.End.After(out[n-1].End) {
				out[n-1].End = p.End
			}
			continue
		}
		out = append(out, Period{Start: p.Start, End: p.End})
	}
	return out
}
