package directory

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

// Who may send to a group's address, and group member roles.
const (
	PostAnyone    = "anyone"
	PostWorkspace = "workspace"
	PostMembers   = "members"

	GroupMember  = "member"
	GroupManager = "manager"
)

// MaxGroupMembers is how many people one group may have.
const MaxGroupMembers = 2000

// GroupMemberView is one person in a group.
type GroupMemberView struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
}

// GroupView is a group with its members.
type GroupView struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	// Address is the group's mailing-list address; nil for a group that
	// only names people for sharing.
	Address     *string           `json:"address"`
	WhoCanPost  string            `json:"who_can_post"`
	MembersSend bool              `json:"members_send"`
	CreatedAt   time.Time         `json:"created_at"`
	Members     []GroupMemberView `json:"members"`
	// MayManage is true when the caller may change the members.
	MayManage bool `json:"may_manage"`
}

// GroupInput describes a new group, or the whole of a changed one.
type GroupInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Address is empty for a group without one.
	Address     string `json:"address"`
	WhoCanPost  string `json:"who_can_post"`
	MembersSend bool   `json:"members_send"`
}

func (in *GroupInput) clean() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Address = strings.ToLower(strings.TrimSpace(in.Address))
	if in.Name == "" || len(in.Name) > 100 {
		return apperr.Invalid("invalid_name", "Give the group a name of up to 100 characters.")
	}
	if len(in.Description) > 500 {
		return apperr.Invalid("invalid_description", "The description can be at most 500 characters.")
	}
	if in.WhoCanPost == "" {
		in.WhoCanPost = PostWorkspace
	}
	if in.WhoCanPost != PostAnyone && in.WhoCanPost != PostWorkspace && in.WhoCanPost != PostMembers {
		return apperr.Invalid("invalid_who_can_post", "Who can post must be anyone, workspace or members.")
	}
	if in.Address == "" && in.MembersSend {
		in.MembersSend = false
	}
	return nil
}

const groupColumns = `g.id, g.name, g.description, g.address, g.who_can_post, g.members_send, g.created_at`

func scanGroup(r pgx.CollectableRow) (GroupView, error) {
	var g GroupView
	err := r.Scan(&g.ID, &g.Name, &g.Description, &g.Address, &g.WhoCanPost, &g.MembersSend, &g.CreatedAt)
	g.Members = []GroupMemberView{}
	return g, err
}

// groups loads groups matching where, with their members.
func groups(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]GroupView, error) {
	rows, err := tx.Query(ctx, `SELECT `+groupColumns+` FROM groups g WHERE `+where+` ORDER BY lower(g.name), g.id`, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanGroup)
	if err != nil || len(out) == 0 {
		return out, err
	}
	index := map[uuid.UUID]int{}
	ids := make([]uuid.UUID, len(out))
	for i, g := range out {
		index[g.ID] = i
		ids[i] = g.ID
	}
	rows, err = tx.Query(ctx, `SELECT gm.group_id, gm.user_id, u.email, u.display_name, gm.role
		FROM group_members gm JOIN users u ON u.id = gm.user_id
		WHERE gm.group_id = ANY($1) ORDER BY u.email`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid uuid.UUID
		var m GroupMemberView
		if err := rows.Scan(&gid, &m.UserID, &m.Email, &m.DisplayName, &m.Role); err != nil {
			return nil, err
		}
		out[index[gid]].Members = append(out[index[gid]].Members, m)
	}
	return out, rows.Err()
}

func (g *GroupView) setMayManage(id *auth.Identity) {
	g.MayManage = id.IsAdmin()
	for _, m := range g.Members {
		if m.UserID == id.UserID && m.Role == GroupManager {
			g.MayManage = true
		}
	}
}

// Groups returns every group of the workspace. Everyone may see them, to
// share with a group or write to it.
func (s *Service) Groups(ctx context.Context, id *auth.Identity) ([]GroupView, error) {
	var out []GroupView
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		out, err = groups(ctx, tx, `true`)
		return err
	})
	for i := range out {
		out[i].setMayManage(id)
	}
	return out, err
}

// Group returns one group.
func (s *Service) Group(ctx context.Context, id *auth.Identity, groupID uuid.UUID) (GroupView, error) {
	var out GroupView
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		out, err = oneGroup(ctx, tx, groupID)
		return err
	})
	out.setMayManage(id)
	return out, err
}

func oneGroup(ctx context.Context, tx pgx.Tx, groupID uuid.UUID) (GroupView, error) {
	list, err := groups(ctx, tx, `g.id = $1`, groupID)
	if err != nil {
		return GroupView{}, err
	}
	if len(list) == 0 {
		return GroupView{}, apperr.ErrNotFound
	}
	return list[0], nil
}

// MyGroups returns the ids of the groups the user belongs to.
func MyGroups(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT group_id FROM group_members WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// setAddress claims in.Address for the group (or clears it) and returns
// the domain and address to store.
func setAddress(ctx context.Context, tx pgx.Tx, address string, current *string) (*uuid.UUID, *string, error) {
	if address == "" {
		return nil, nil, nil
	}
	if current != nil && *current == address {
		var domainID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT domain_id FROM groups WHERE address = $1`, address).Scan(&domainID)
		return &domainID, current, err
	}
	d, full, err := claimAddress(ctx, dbgen.New(tx), address, false)
	if err != nil {
		return nil, nil, err
	}
	return &d.ID, &full, nil
}

// CreateGroup adds a group. Actor is nil for a directory sync (SCIM).
func (s *Service) CreateGroup(ctx context.Context, tenantID uuid.UUID, actor *uuid.UUID, in GroupInput, m auth.Meta) (GroupView, error) {
	var out GroupView
	if err := in.clean(); err != nil {
		return out, err
	}
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		domainID, address, err := setAddress(ctx, tx, in.Address, nil)
		if err != nil {
			return err
		}
		gid := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO groups (id, tenant_id, name, description, domain_id, address, who_can_post, members_send)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, gid, tenantID, in.Name, in.Description, domainID, address, in.WhoCanPost, in.MembersSend); err != nil {
			return err
		}
		if out, err = oneGroup(ctx, tx, gid); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: actor, Action: audit.GroupCreate,
			Target: groupTarget(out), Detail: map[string]any{"who_can_post": in.WhoCanPost}, IP: m.IP})
	})
	return out, err
}

func groupTarget(g GroupView) string {
	if g.Address != nil {
		return *g.Address
	}
	return g.Name
}

// UpdateGroup replaces a group's name, description, address and settings.
func (s *Service) UpdateGroup(ctx context.Context, tenantID uuid.UUID, actor *uuid.UUID, groupID uuid.UUID, in GroupInput, m auth.Meta) (GroupView, error) {
	var out GroupView
	if err := in.clean(); err != nil {
		return out, err
	}
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		cur, err := oneGroup(ctx, tx, groupID)
		if err != nil {
			return err
		}
		domainID, address, err := setAddress(ctx, tx, in.Address, cur.Address)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE groups SET name = $2, description = $3, domain_id = $4, address = $5, who_can_post = $6,
			members_send = $7, updated_at = now() WHERE id = $1`, groupID, in.Name, in.Description, domainID, address, in.WhoCanPost, in.MembersSend); err != nil {
			return err
		}
		if out, err = oneGroup(ctx, tx, groupID); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: actor, Action: audit.GroupUpdate,
			Target: groupTarget(out), Detail: map[string]any{"who_can_post": in.WhoCanPost, "members_send": in.MembersSend}, IP: m.IP})
	})
	return out, err
}

// DeleteGroup removes a group. Files shared with it are no longer shared
// with its members.
func (s *Service) DeleteGroup(ctx context.Context, tenantID uuid.UUID, actor *uuid.UUID, groupID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		cur, err := oneGroup(ctx, tx, groupID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM groups WHERE id = $1`, groupID); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: actor, Action: audit.GroupDelete,
			Target: groupTarget(cur), IP: m.IP})
	})
}

// mayManage checks that the caller is an admin or one of the group's
// managers.
func mayManage(ctx context.Context, tx pgx.Tx, id *auth.Identity, groupID uuid.UUID) error {
	if id.IsAdmin() {
		return nil
	}
	var role string
	err := tx.QueryRow(ctx, `SELECT role FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, id.UserID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && role != GroupManager) {
		return apperr.ErrForbidden
	}
	return err
}

// SetGroupMember adds someone to a group or changes their role. Admins and
// the group's managers may.
func (s *Service) SetGroupMember(ctx context.Context, id *auth.Identity, groupID, userID uuid.UUID, role string, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := mayManage(ctx, tx, id, groupID); err != nil {
			return err
		}
		return setGroupMember(ctx, tx, id.TenantID, &id.UserID, groupID, userID, role, m)
	})
}

func setGroupMember(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, actor *uuid.UUID, groupID, userID uuid.UUID, role string, m auth.Meta) error {
	if role == "" {
		role = GroupMember
	}
	if role != GroupMember && role != GroupManager {
		return apperr.Invalid("invalid_role", "Role must be member or manager.")
	}
	cur, err := oneGroup(ctx, tx, groupID)
	if err != nil {
		return err
	}
	var email string
	if err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, userID).Scan(&email); err != nil {
		return apperr.From(err)
	}
	if len(cur.Members) >= MaxGroupMembers {
		return apperr.Invalid("too_many_members", "A group can have at most %d members.", MaxGroupMembers)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO group_members (group_id, user_id, tenant_id, role) VALUES ($1, $2, $3, $4)
		ON CONFLICT (group_id, user_id) DO UPDATE SET role = EXCLUDED.role`, groupID, userID, tenantID, role); err != nil {
		return err
	}
	return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: actor, Action: audit.GroupMemberSet,
		Target: groupTarget(cur), Detail: map[string]any{"user": email, "role": role}, IP: m.IP})
}

// RemoveGroupMember takes someone out of a group. Admins, the group's
// managers and the person themselves may.
func (s *Service) RemoveGroupMember(ctx context.Context, id *auth.Identity, groupID, userID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if userID != id.UserID {
			if err := mayManage(ctx, tx, id, groupID); err != nil {
				return err
			}
		}
		return removeGroupMember(ctx, tx, id.TenantID, &id.UserID, groupID, userID, m)
	})
}

func removeGroupMember(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, actor *uuid.UUID, groupID, userID uuid.UUID, m auth.Meta) error {
	cur, err := oneGroup(ctx, tx, groupID)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.ErrNotFound
	}
	return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, ActorID: actor, Action: audit.GroupMemberDel,
		Target: groupTarget(cur), Detail: map[string]any{"user_id": userID.String()}, IP: m.IP})
}

// ReplaceGroupMembers makes the group's members exactly userIDs, keeping
// the roles of those who stay (directory sync).
func (s *Service) ReplaceGroupMembers(ctx context.Context, tenantID uuid.UUID, groupID uuid.UUID, userIDs []uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		cur, err := oneGroup(ctx, tx, groupID)
		if err != nil {
			return err
		}
		want := map[uuid.UUID]bool{}
		for _, u := range userIDs {
			want[u] = true
		}
		for _, mem := range cur.Members {
			if !want[mem.UserID] {
				if err := removeGroupMember(ctx, tx, tenantID, nil, groupID, mem.UserID, m); err != nil {
					return err
				}
			}
			delete(want, mem.UserID)
		}
		for u := range want {
			if err := setGroupMember(ctx, tx, tenantID, nil, groupID, u, GroupMember, m); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddGroupMembers and RemoveGroupMembers change some members at once
// (directory sync); members already in, or already out, are left alone.
func (s *Service) AddGroupMembers(ctx context.Context, tenantID, groupID uuid.UUID, userIDs []uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		for _, u := range userIDs {
			var in bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM group_members WHERE group_id = $1 AND user_id = $2)`, groupID, u).Scan(&in); err != nil {
				return err
			}
			if in {
				continue
			}
			if err := setGroupMember(ctx, tx, tenantID, nil, groupID, u, GroupMember, m); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveGroupMembers takes several people out of a group (directory sync).
func (s *Service) RemoveGroupMembers(ctx context.Context, tenantID, groupID uuid.UUID, userIDs []uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		for _, u := range userIDs {
			err := removeGroupMember(ctx, tx, tenantID, nil, groupID, u, m)
			if err != nil && !errors.Is(err, apperr.ErrNotFound) {
				return err
			}
		}
		return nil
	})
}

// Person is someone in the workspace, as others see them.
type Person struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
}

// People lists the workspace's active people, for choosing whom to share
// with or add to a group.
func (s *Service) People(ctx context.Context, id *auth.Identity) ([]Person, error) {
	var out []Person
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, email, display_name FROM users WHERE status = 'active' ORDER BY lower(display_name), email`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Person, error) {
			var p Person
			return p, r.Scan(&p.ID, &p.Email, &p.DisplayName)
		})
		return err
	})
	return out, err
}
