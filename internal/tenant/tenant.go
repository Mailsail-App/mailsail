// Package tenant manages workspaces (tenants) and their members.
package tenant

import (
	"context"
	"net/http"
	"net/mail"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
)

// Service manages tenants and members.
type Service struct {
	store *db.Store
	// setUp latches to true once a tenant exists; setup can never be needed
	// again after that, so the check stops hitting the database.
	setUp atomic.Bool
	// hosted is set in multi-tenant mode, where workspaces are created only
	// through the control plane and the install wizard never opens.
	hosted bool
	// billingURL and billingKey sign links to the hosted service's billing
	// page; empty when there is none.
	billingURL string
	billingKey []byte
	// hostedDomain is the domain whose subdomains are workspaces' web
	// addresses; empty off a hosted install.
	hostedDomain string
	// blockedWords may not be in a new workspace name, folded.
	blockedWords []string
	events       events.Sink
}

// SetEvents reports created and deleted users (webhooks).
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

func userEvent(typ string, u dbgen.User) events.Event {
	return events.Event{Type: typ, Data: map[string]any{"user_id": u.ID, "email": u.Email, "role": u.Role}}
}

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

// SetHosted marks a multi-tenant install: workspaces come only from the
// control plane, so the install wizard is closed even before the first one
// exists. Without it, whoever reached the server first could create a
// workspace outside sign-up and its limits.
func (s *Service) SetHosted() { s.hosted = true }

// IsHosted reports whether this server runs as a multi-tenant hosted (SaaS) service.
func (s *Service) IsHosted() bool { return s.hosted }

// ErrSetupClosed refuses the install wizard on a hosted install.
var ErrSetupClosed = apperr.New(404, "setup_closed", "Workspaces on this server are created through sign-up.")

// NeedsSetup reports whether this is a fresh install with no workspace yet.
// A hosted install never needs it.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	if s.hosted || s.setUp.Load() {
		return false, nil
	}
	var n int64
	err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		n, err = q.CountTenants(ctx)
		return err
	})
	if err != nil {
		return false, err
	}
	if n > 0 {
		s.setUp.Store(true)
	}
	return n == 0, nil
}

// SetupInput is what the install wizard collects.
type SetupInput struct {
	WorkspaceName string `json:"workspace_name"`
	Email         string `json:"email"`
	DisplayName   string `json:"display_name"`
	Password      string `json:"password"`
}

// ErrAlreadySetUp is returned when the install wizard is used a second time.
var ErrAlreadySetUp = apperr.Conflict("already_set_up", "This server is already set up.")

// Setup creates the first workspace and its owner. It works exactly once.
func (s *Service) Setup(ctx context.Context, in SetupInput, m auth.Meta) error {
	if s.hosted {
		return ErrSetupClosed
	}
	name := strings.TrimSpace(in.WorkspaceName)
	if name == "" || len(name) > 100 {
		return apperr.Invalid("invalid_workspace_name", "Enter a workspace name of up to 100 characters.")
	}
	email, err := cleanEmail(in.Email)
	if err != nil {
		return err
	}
	if err := auth.CheckPasswordPolicy(in.Password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		if err := q.LockSetup(ctx); err != nil {
			return err
		}
		n, err := q.CountTenants(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadySetUp
		}
		t, err := q.CreateTenant(ctx, dbgen.CreateTenantParams{ID: uuid.Must(uuid.NewV7()), Name: name})
		if err != nil {
			return err
		}
		u, err := q.CreateUser(ctx, dbgen.CreateUserParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: t.ID, Email: email,
			DisplayName: strings.TrimSpace(in.DisplayName), Role: auth.RoleOwner, PasswordHash: hash,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: t.ID, ActorID: &u.ID, Action: audit.TenantSetup, Target: name, IP: m.IP,
		})
	})
	if err == nil || err == ErrAlreadySetUp {
		s.setUp.Store(true)
	}
	return err
}

func cleanEmail(email string) (string, error) {
	email = auth.NormalizeEmail(email)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 || !strings.Contains(email[strings.LastIndex(email, "@")+1:], ".") {
		return "", apperr.Invalid("invalid_email", "Enter a valid email address.")
	}
	return email, nil
}

// Member is a user as shown in the admin UI.
type Member struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	Status      string    `json:"status"`
	TOTPEnabled bool      `json:"totp_enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

func memberOf(u dbgen.User) Member {
	return Member{
		ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Role: u.Role,
		Status: u.Status, TOTPEnabled: u.TotpEnabledAt != nil, CreatedAt: u.CreatedAt,
	}
}

// ListMembers lists the workspace's users.
func (s *Service) ListMembers(ctx context.Context, id *auth.Identity) ([]Member, error) {
	out := []Member{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		rows, err := q.ListUsers(ctx)
		for _, u := range rows {
			out = append(out, memberOf(u))
		}
		return err
	})
	return out, err
}

// CreateMemberInput describes a new user.
type CreateMemberInput struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Password    string `json:"password"`
}

func validRole(role string) bool {
	return role == auth.RoleOwner || role == auth.RoleAdmin || role == auth.RoleMember
}

var errOwnerOnly = apperr.New(403, "owner_required", "Only an owner can manage owners.")

// CreateMember adds a user with an initial password chosen by the admin.
func (s *Service) CreateMember(ctx context.Context, id *auth.Identity, in CreateMemberInput, m auth.Meta) (Member, error) {
	var out Member
	email, err := cleanEmail(in.Email)
	if err != nil {
		return out, err
	}
	if in.Role == "" {
		in.Role = auth.RoleMember
	}
	if !validRole(in.Role) {
		return out, apperr.Invalid("invalid_role", "Role must be owner, admin or member.")
	}
	if in.Role == auth.RoleOwner && id.Role != auth.RoleOwner {
		return out, errOwnerOnly
	}
	if err := auth.CheckPasswordPolicy(in.Password); err != nil {
		return out, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return out, err
	}
	var limit *int32
	if err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id.TenantID)
		limit = t.QuotaUsers
		return err
	}); err != nil {
		return out, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if limit != nil {
			var n int32
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('users:' || $1::text, 0))`, id.TenantID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
				return err
			}
			if n >= *limit {
				return apperr.New(http.StatusForbidden, "user_limit_reached",
					"This workspace's plan allows %d users, and all are in use.", *limit)
			}
		}
		u, err := q.CreateUser(ctx, dbgen.CreateUserParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, Email: email,
			DisplayName: strings.TrimSpace(in.DisplayName), Role: in.Role, PasswordHash: hash,
		})
		if err != nil {
			return err
		}
		out = memberOf(u)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserCreate,
			Target: email, Detail: map[string]any{"role": in.Role}, IP: m.IP,
		})
	})
	if apperr.IsUniqueViolation(err, "users_email_key") {
		return out, apperr.Conflict("email_taken", "That email address is already in use.")
	}
	if err == nil {
		events.Emit(ctx, s.events, id.TenantID, userEvent(events.UserCreated, dbgen.User{ID: out.ID, Email: out.Email, Role: out.Role}))
	}
	return out, err
}

// UpdateMemberInput changes a user; nil fields are left alone.
type UpdateMemberInput struct {
	DisplayName *string `json:"display_name,omitempty"`
	Role        *string `json:"role,omitempty"`
	Status      *string `json:"status,omitempty"`
	// Email is the address the user signs in with. Their mailboxes stay.
	Email *string `json:"email,omitempty"`
	// Password is the caller's own, needed to change their own Email.
	Password string `json:"password,omitempty"`
}

// UpdateMember changes a user's name, sign-in email, role or status.
func (s *Service) UpdateMember(ctx context.Context, id *auth.Identity, userID uuid.UUID, in UpdateMemberInput, m auth.Meta) (Member, error) {
	var out Member
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		u, err := q.GetUserForUpdate(ctx, userID)
		if err != nil {
			return apperr.From(err)
		}
		next := dbgen.UpdateUserProfileParams{ID: u.ID, DisplayName: u.DisplayName, Role: u.Role, Status: u.Status, Email: u.Email}
		if in.DisplayName != nil {
			next.DisplayName = strings.TrimSpace(*in.DisplayName)
		}
		if in.Role != nil {
			if !validRole(*in.Role) {
				return apperr.Invalid("invalid_role", "Role must be owner, admin or member.")
			}
			next.Role = *in.Role
		}
		if in.Status != nil {
			if *in.Status != "active" && *in.Status != "suspended" {
				return apperr.Invalid("invalid_status", "Status must be active or suspended.")
			}
			next.Status = *in.Status
		}
		if in.Email != nil {
			if next.Email, err = cleanEmail(*in.Email); err != nil {
				return err
			}
		}
		roleChanged, statusChanged, emailChanged := next.Role != u.Role, next.Status != u.Status, next.Email != u.Email
		// Anything that touches an owner, or makes one, needs an owner.
		if (u.Role == auth.RoleOwner || next.Role == auth.RoleOwner) && (roleChanged || statusChanged || emailChanged) && id.Role != auth.RoleOwner {
			return errOwnerOnly
		}
		if u.ID == id.UserID && statusChanged {
			return apperr.Invalid("cannot_suspend_self", "You cannot suspend your own account.")
		}
		if u.ID == id.UserID && emailChanged {
			// A browser left open is not enough to lock its user out.
			ok, err := auth.VerifyPassword(u.PasswordHash, in.Password)
			if err != nil {
				return err
			}
			if !ok {
				return apperr.New(http.StatusForbidden, "wrong_password", "The password is wrong.")
			}
		}
		if u.Role == auth.RoleOwner && u.Status == "active" && (next.Role != auth.RoleOwner || next.Status != "active") {
			if err := requireAnotherOwner(ctx, q); err != nil {
				return err
			}
		}
		updated, err := q.UpdateUserProfile(ctx, next)
		if err != nil {
			return err
		}
		out = memberOf(updated)
		if next.Status == "suspended" && statusChanged {
			if err := q.DeleteUserSessions(ctx, u.ID); err != nil {
				return err
			}
		}
		if roleChanged {
			if err := audit.Record(ctx, q, audit.Entry{
				TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserRoleChange,
				Target: u.Email, Detail: map[string]any{"from": u.Role, "to": next.Role}, IP: m.IP,
			}); err != nil {
				return err
			}
		}
		if emailChanged {
			if err := audit.Record(ctx, q, audit.Entry{
				TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserEmailChange,
				Target: next.Email, Detail: map[string]any{"from": u.Email}, IP: m.IP,
			}); err != nil {
				return err
			}
		}
		if statusChanged || next.DisplayName != u.DisplayName {
			return audit.Record(ctx, q, audit.Entry{
				TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserUpdate,
				Target: next.Email, Detail: map[string]any{"status": next.Status}, IP: m.IP,
			})
		}
		return nil
	})
	if apperr.IsUniqueViolation(err, "users_email_key") {
		return out, apperr.Conflict("email_taken", "That email address is already in use.")
	}
	return out, err
}

func requireAnotherOwner(ctx context.Context, q *dbgen.Queries) error {
	n, err := q.CountOwners(ctx)
	if err != nil {
		return err
	}
	if n <= 1 {
		return apperr.Conflict("last_owner", "A workspace needs at least one active owner.")
	}
	return nil
}

// DeleteMember removes a user and everything that belongs only to them.
func (s *Service) DeleteMember(ctx context.Context, id *auth.Identity, userID uuid.UUID, m auth.Meta) error {
	if userID == id.UserID {
		return apperr.Invalid("cannot_delete_self", "You cannot delete your own account.")
	}
	var u dbgen.User
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		u, err = q.GetUserForUpdate(ctx, userID)
		if err != nil {
			return apperr.From(err)
		}
		if u.Role == auth.RoleOwner {
			if id.Role != auth.RoleOwner {
				return errOwnerOnly
			}
			if u.Status == "active" {
				if err := requireAnotherOwner(ctx, q); err != nil {
					return err
				}
			}
		}
		if _, err := q.DeleteUser(ctx, u.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.UserDelete, Target: u.Email, IP: m.IP,
		})
	})
	if err == nil {
		events.Emit(ctx, s.events, id.TenantID, userEvent(events.UserDeleted, u))
	}
	return err
}

// DeleteOwnAccount deletes the caller's own user after checking their
// password, with the personal mailboxes nobody else can open. The last
// active owner of a workspace cannot leave it this way.
func (s *Service) DeleteOwnAccount(ctx context.Context, id *auth.Identity, password string, m auth.Meta) error {
	var (
		u     dbgen.User
		boxes []dbgen.Mailbox
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		q := dbgen.New(tx)
		u, err = q.GetUserForUpdate(ctx, id.UserID)
		if err != nil {
			return apperr.From(err)
		}
		ok, err := auth.VerifyPassword(u.PasswordHash, password)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(http.StatusForbidden, "wrong_password", "The password is wrong.")
		}
		if u.Role == auth.RoleOwner && u.Status == "active" {
			if err := requireAnotherOwner(ctx, q); err != nil {
				return apperr.Conflict("last_owner", "You are the workspace's only owner. Make someone else an owner, or delete the workspace, in the web app first.")
			}
		}
		rows, err := tx.Query(ctx, `
			DELETE FROM mailboxes mb
			WHERE mb.type = 'personal'
			  AND EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = mb.id AND mm.user_id = $1)
			  AND NOT EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = mb.id AND mm.user_id <> $1)
			RETURNING mb.id, mb.address, mb.type, mb.domain_id`, u.ID)
		if err != nil {
			return err
		}
		if boxes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (dbgen.Mailbox, error) {
			var b dbgen.Mailbox
			return b, r.Scan(&b.ID, &b.Address, &b.Type, &b.DomainID)
		}); err != nil {
			return err
		}
		if _, err := q.DeleteUser(ctx, u.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, Action: audit.AccountDelete, Target: u.Email, IP: m.IP,
		})
	})
	if err == nil {
		for _, b := range boxes {
			events.Emit(ctx, s.events, id.TenantID, events.Event{Type: events.MailboxDeleted, MailboxID: &b.ID, Data: map[string]any{
				"mailbox_id": b.ID, "address": b.Address, "type": b.Type, "domain_id": b.DomainID,
			}})
		}
		events.Emit(ctx, s.events, id.TenantID, userEvent(events.UserDeleted, u))
	}
	return err
}

// AuditEntry is one row of the audit log.
type AuditEntry struct {
	ID         uuid.UUID      `json:"id"`
	Action     string         `json:"action"`
	ActorEmail string         `json:"actor_email"`
	Target     string         `json:"target"`
	Detail     map[string]any `json:"detail"`
	IP         string         `json:"ip"`
	CreatedAt  time.Time      `json:"created_at"`
}
