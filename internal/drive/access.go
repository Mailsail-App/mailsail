package drive

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Grant gives a person or a group a role on an item and what it holds.
type Grant struct {
	ID   uuid.UUID `json:"id"`
	Role string    `json:"role"`
	// One of these is set.
	User  *Person    `json:"user,omitempty"`
	Group *GroupRef  `json:"group,omitempty"`
	At    time.Time  `json:"created_at"`
	By    *uuid.UUID `json:"created_by,omitempty"`
}

// GroupRef names a group.
type GroupRef struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Address *string   `json:"address"`
}

// GrantInput shares an item with the person who signs in with Email, or
// with a group.
type GrantInput struct {
	Email   string     `json:"email,omitempty"`
	UserID  *uuid.UUID `json:"user_id,omitempty"`
	GroupID *uuid.UUID `json:"group_id,omitempty"`
	// Role is viewer or editor.
	Role string `json:"role"`
}

// MaxGrants is how many people and groups one item may be shared with.
const MaxGrants = 200

// manageable returns a live item whose sharing the user may change: its
// owner and its editors may.
func manageable(ctx context.Context, tx pgx.Tx, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	v, err := live(ctx, tx, id, itemID)
	if err != nil {
		return Item{}, err
	}
	return v, editable(v)
}

func grants(ctx context.Context, tx pgx.Tx, itemID uuid.UUID) ([]Grant, error) {
	rows, err := tx.Query(ctx, `
		SELECT g.id, g.role, g.created_at, g.created_by, u.id, u.email, u.display_name, gr.id, gr.name, gr.address
		FROM drive_grants g
		LEFT JOIN users u ON u.id = g.user_id
		LEFT JOIN groups gr ON gr.id = g.group_id
		WHERE g.item_id = $1
		ORDER BY g.created_at, g.id`, itemID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Grant, error) {
		var g Grant
		var uid, gid *uuid.UUID
		var email, name, gname *string
		var gaddr *string
		if err := r.Scan(&g.ID, &g.Role, &g.At, &g.By, &uid, &email, &name, &gid, &gname, &gaddr); err != nil {
			return g, err
		}
		if uid != nil {
			g.User = &Person{ID: *uid, Email: *email, DisplayName: *name}
		}
		if gid != nil {
			g.Group = &GroupRef{ID: *gid, Name: *gname, Address: gaddr}
		}
		return g, nil
	})
}

// Access lists who an item is shared with inside the workspace. Its owner
// and editors may see it.
func (s *Service) Access(ctx context.Context, id *auth.Identity, itemID uuid.UUID) ([]Grant, error) {
	var out []Grant
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := manageable(ctx, tx, id, itemID); err != nil {
			return err
		}
		var err error
		out, err = grants(ctx, tx, itemID)
		return err
	})
	return out, err
}

// ShareWith shares an item with a person or a group, or changes their
// role. Owners and editors may.
func (s *Service) ShareWith(ctx context.Context, id *auth.Identity, itemID uuid.UUID, in GrantInput, m auth.Meta) (Grant, error) {
	var out Grant
	if in.Role != RoleViewer && in.Role != RoleEditor {
		return out, apperr.Invalid("invalid_role", "Share for viewing or editing.")
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	targets := 0
	for _, set := range []bool{in.Email != "", in.UserID != nil, in.GroupID != nil} {
		if set {
			targets++
		}
	}
	if targets != 1 {
		return out, apperr.Invalid("invalid_grantee", "Choose one person or one group to share with.")
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		v, err := manageable(ctx, tx, id, itemID)
		if err != nil {
			return err
		}
		if in.GroupID != nil {
			var gid uuid.UUID
			if err := tx.QueryRow(ctx, `SELECT id FROM groups WHERE id = $1`, *in.GroupID).Scan(&gid); err != nil {
				return apperr.From(err)
			}
		} else {
			var uid uuid.UUID
			var err error
			if in.UserID != nil {
				err = tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 AND status = 'active'`, *in.UserID).Scan(&uid)
			} else {
				err = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1 AND status = 'active'`, in.Email).Scan(&uid)
			}
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.Invalid("unknown_person", "No one in this workspace signs in with that address.")
			}
			if err != nil {
				return err
			}
			if uid == v.ownerID {
				return apperr.Invalid("owner_has_access", "The owner can already open it.")
			}
			in.UserID = &uid
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM drive_grants WHERE item_id = $1`, itemID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxGrants {
			return apperr.Invalid("too_many_grants", "An item can be shared with at most %d people and groups.", MaxGrants)
		}
		var gid uuid.UUID
		conflict := "(item_id, user_id) WHERE user_id IS NOT NULL"
		if in.GroupID != nil {
			conflict = "(item_id, group_id) WHERE group_id IS NOT NULL"
		}
		if err := tx.QueryRow(ctx, `INSERT INTO drive_grants (id, tenant_id, item_id, user_id, group_id, role, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT `+conflict+` DO UPDATE SET role = EXCLUDED.role
			RETURNING id`, uuid.Must(uuid.NewV7()), id.TenantID, itemID, in.UserID, in.GroupID, in.Role, id.UserID).Scan(&gid); err != nil {
			return err
		}
		list, err := grants(ctx, tx, itemID)
		if err != nil {
			return err
		}
		for _, g := range list {
			if g.ID == gid {
				out = g
			}
		}
		detail := map[string]any{"item": v.Name, "role": in.Role}
		if out.User != nil {
			detail["user"] = out.User.Email
		}
		if out.Group != nil {
			detail["group"] = out.Group.Name
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DriveShare,
			Target: itemID.String(), Detail: detail, IP: m.IP})
	})
	return out, err
}

// Unshare takes away a grant. Owners and editors may; anyone may take
// away their own.
func (s *Service) Unshare(ctx context.Context, id *auth.Identity, itemID, grantID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var own bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM drive_grants WHERE id = $1 AND item_id = $2 AND user_id = $3)`,
			grantID, itemID, id.UserID).Scan(&own); err != nil {
			return err
		}
		if own {
			if _, err := get(ctx, tx, id, itemID); err != nil {
				return err
			}
		} else if _, err := manageable(ctx, tx, id, itemID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM drive_grants WHERE id = $1 AND item_id = $2`, grantID, itemID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DriveUnshare,
			Target: itemID.String(), Detail: map[string]any{"grant_id": grantID.String()}, IP: m.IP})
	})
}

// SharedWithMe lists what others shared with the user or a group of
// theirs, newest first; items in their owner's trash are left out.
func (s *Service) SharedWithMe(ctx context.Context, id *auth.Identity) ([]Item, error) {
	out := []Item{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+itemColumns+` FROM drive_items i
			WHERE i.owner_id <> $1 AND i.trashed_at IS NULL AND i.id IN (
				SELECT g.item_id FROM drive_grants g
				WHERE g.user_id = $1 OR g.group_id IN (SELECT group_id FROM group_members WHERE user_id = $1))
			ORDER BY (SELECT max(created_at) FROM drive_grants g WHERE g.item_id = i.id) DESC, i.id
			LIMIT 500`, id.UserID)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, scanItem)
		if err != nil {
			return err
		}
		for _, v := range found {
			full, err := get(ctx, tx, id, v.ID)
			if errors.Is(err, apperr.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, full)
		}
		return nil
	})
	return out, err
}
