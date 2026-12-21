// Package directory manages the addresses a workspace receives mail at:
// mailboxes, who can use them, and aliases.
package directory

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
)

// Mailbox types and member permissions.
const (
	TypePersonal = "personal"
	TypeShared   = "shared"

	PermOwner = "owner" // the person a personal mailbox belongs to
	PermWrite = "write" // read, send and organise
	PermRead  = "read"
)

// Service manages mailboxes and aliases.
type Service struct {
	store      *db.Store
	events     events.Sink
	delegation DelegationAllowed
}

// SetEvents reports created and deleted mailboxes (webhooks).
func (s *Service) SetEvents(sink events.Sink) { s.events = sink }

func mailboxEvent(typ string, m dbgen.Mailbox) events.Event {
	return events.Event{Type: typ, MailboxID: &m.ID, Data: map[string]any{
		"mailbox_id": m.ID, "address": m.Address, "type": m.Type, "domain_id": m.DomainID,
	}}
}

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

// MemberView is a user's access to a mailbox.
type MemberView struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Permission  string    `json:"permission"`
}

// AliasView is an extra address that delivers to a mailbox.
type AliasView struct {
	ID         uuid.UUID `json:"id"`
	MailboxID  uuid.UUID `json:"mailbox_id"`
	Address    string    `json:"address"`
	IsCatchAll bool      `json:"is_catch_all"`
	CreatedAt  time.Time `json:"created_at"`
}

// MailboxView is a mailbox with its members and aliases.
type MailboxView struct {
	ID          uuid.UUID    `json:"id"`
	Address     string       `json:"address"`
	DomainID    uuid.UUID    `json:"domain_id"`
	DisplayName string       `json:"display_name"`
	Type        string       `json:"type"`
	QuotaBytes  *int64       `json:"quota_bytes"`
	CreatedAt   time.Time    `json:"created_at"`
	Members     []MemberView `json:"members"`
	Aliases     []AliasView  `json:"aliases"`
}

func mailboxView(m dbgen.Mailbox) MailboxView {
	return MailboxView{
		ID: m.ID, Address: m.Address, DomainID: m.DomainID, DisplayName: m.DisplayName,
		Type: m.Type, QuotaBytes: m.QuotaBytes, CreatedAt: m.CreatedAt,
		Members: []MemberView{}, Aliases: []AliasView{},
	}
}

func aliasView(a dbgen.Alias) AliasView {
	return AliasView{ID: a.ID, MailboxID: a.MailboxID, Address: a.Address, IsCatchAll: a.IsCatchAll, CreatedAt: a.CreatedAt}
}

// List returns every mailbox of the workspace.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]MailboxView, error) {
	out := []MailboxView{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		boxes, err := q.ListMailboxes(ctx)
		if err != nil {
			return err
		}
		index := map[uuid.UUID]int{}
		for i, b := range boxes {
			out = append(out, mailboxView(b))
			index[b.ID] = i
		}
		members, err := q.ListMailboxMembers(ctx)
		if err != nil {
			return err
		}
		for _, m := range members {
			if i, ok := index[m.MailboxID]; ok {
				out[i].Members = append(out[i].Members, MemberView{UserID: m.UserID, Email: m.Email, DisplayName: m.DisplayName, Permission: m.Permission})
			}
		}
		aliases, err := q.ListAliases(ctx)
		if err != nil {
			return err
		}
		for _, a := range aliases {
			if i, ok := index[a.MailboxID]; ok {
				out[i].Aliases = append(out[i].Aliases, aliasView(a))
			}
		}
		return nil
	})
	return out, err
}

// splitAddress validates "local@domain" and returns its parts, lower-cased.
// A local part of "*" is accepted only when catchAll is set.
func splitAddress(address string, catchAll bool) (local, domain string, err error) {
	invalid := apperr.Invalid("invalid_address", "Enter an address such as name@example.com.")
	address = strings.ToLower(strings.TrimSpace(address))
	local, domain, ok := strings.Cut(address, "@")
	if !ok || domain == "" || strings.Contains(domain, "@") {
		return "", "", invalid
	}
	if catchAll {
		if local != "*" {
			return "", "", invalid
		}
		return local, domain, nil
	}
	if local == "" || len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", "", invalid
	}
	for _, r := range local {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._+-", r)) {
			return "", "", invalid
		}
	}
	return local, domain, nil
}

// claimAddress finds the workspace's domain for address, locks it and
// makes sure no mailbox or alias already uses the address. Locking the
// domain row serialises concurrent claims on the same domain.
func claimAddress(ctx context.Context, q *dbgen.Queries, address string, catchAll bool) (dbgen.Domain, string, error) {
	local, domainName, err := splitAddress(address, catchAll)
	if err != nil {
		return dbgen.Domain{}, "", err
	}
	domains, err := q.ListDomains(ctx)
	if err != nil {
		return dbgen.Domain{}, "", err
	}
	for _, d := range domains {
		if d.Name != domainName {
			continue
		}
		d, err := q.GetDomainForUpdate(ctx, d.ID)
		if err != nil {
			return dbgen.Domain{}, "", apperr.From(err)
		}
		full := local + "@" + d.Name
		taken, err := q.AddressTaken(ctx, dbgen.AddressTakenParams{DomainID: d.ID, Address: full})
		if err != nil {
			return dbgen.Domain{}, "", err
		}
		if taken {
			return dbgen.Domain{}, "", apperr.Conflict("address_taken", "That address is already in use.")
		}
		return d, full, nil
	}
	return dbgen.Domain{}, "", apperr.Invalid("unknown_domain", "Add the domain %s to this workspace first.", domainName)
}

func validPermission(p string) bool { return p == PermOwner || p == PermWrite || p == PermRead }

// CreateMailboxInput describes a new mailbox.
type CreateMailboxInput struct {
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
	Type        string `json:"type"`
	// UserID is the owner of a personal mailbox; required for that type.
	UserID     *uuid.UUID `json:"user_id,omitempty"`
	QuotaBytes *int64     `json:"quota_bytes,omitempty"`
}

// CreateMailbox creates a personal or shared mailbox on one of the
// workspace's domains.
func (s *Service) CreateMailbox(ctx context.Context, id *auth.Identity, in CreateMailboxInput, m auth.Meta) (MailboxView, error) {
	var out MailboxView
	if in.Type != TypePersonal && in.Type != TypeShared {
		return out, apperr.Invalid("invalid_type", "Type must be personal or shared.")
	}
	if in.Type == TypePersonal && in.UserID == nil {
		return out, apperr.Invalid("user_required", "Choose who the personal mailbox belongs to.")
	}
	if in.QuotaBytes != nil && *in.QuotaBytes <= 0 {
		return out, apperr.Invalid("invalid_quota", "Quota must be positive.")
	}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		d, address, err := claimAddress(ctx, q, in.Address, false)
		if err != nil {
			return err
		}
		box, err := q.CreateMailbox(ctx, dbgen.CreateMailboxParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, DomainID: d.ID, Address: address,
			DisplayName: strings.TrimSpace(in.DisplayName), Type: in.Type, QuotaBytes: in.QuotaBytes,
		})
		if err != nil {
			return err
		}
		if err := folders.Ensure(ctx, q, id.TenantID, box.ID); err != nil {
			return err
		}
		out = mailboxView(box)
		if in.UserID != nil {
			perm := PermWrite
			if in.Type == TypePersonal {
				perm = PermOwner
			}
			u, err := q.GetUser(ctx, *in.UserID)
			if err != nil {
				return apperr.From(err)
			}
			if err := q.UpsertMailboxMember(ctx, dbgen.UpsertMailboxMemberParams{
				MailboxID: box.ID, UserID: u.ID, TenantID: id.TenantID, Permission: perm,
			}); err != nil {
				return err
			}
			out.Members = append(out.Members, MemberView{UserID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Permission: perm})
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxCreate,
			Target: address, Detail: map[string]any{"type": in.Type}, IP: m.IP,
		})
	})
	if err == nil {
		events.Emit(ctx, s.events, id.TenantID, mailboxEvent(events.MailboxCreated, dbgen.Mailbox{ID: out.ID, Address: out.Address, Type: out.Type, DomainID: out.DomainID}))
	}
	return out, err
}

// UpdateMailboxInput changes a mailbox; nil fields are left alone.
type UpdateMailboxInput struct {
	DisplayName *string `json:"display_name,omitempty"`
	QuotaBytes  *int64  `json:"quota_bytes,omitempty"`
}

// UpdateMailbox changes a mailbox's display name or quota.
func (s *Service) UpdateMailbox(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in UpdateMailboxInput, m auth.Meta) (MailboxView, error) {
	var out MailboxView
	if in.QuotaBytes != nil && *in.QuotaBytes <= 0 {
		return out, apperr.Invalid("invalid_quota", "Quota must be positive.")
	}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		box, err := q.GetMailbox(ctx, mailboxID)
		if err != nil {
			return apperr.From(err)
		}
		next := dbgen.UpdateMailboxParams{ID: box.ID, DisplayName: box.DisplayName, QuotaBytes: box.QuotaBytes}
		if in.DisplayName != nil {
			next.DisplayName = strings.TrimSpace(*in.DisplayName)
		}
		if in.QuotaBytes != nil {
			next.QuotaBytes = in.QuotaBytes
		}
		box, err = q.UpdateMailbox(ctx, next)
		if err != nil {
			return err
		}
		out = mailboxView(box)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxUpdate, Target: box.Address, IP: m.IP,
		})
	})
	return out, err
}

// DeleteMailbox removes a mailbox with its memberships and aliases.
func (s *Service) DeleteMailbox(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, m auth.Meta) error {
	var box dbgen.Mailbox
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		box, err = q.GetMailbox(ctx, mailboxID)
		if err != nil {
			return apperr.From(err)
		}
		if _, err := q.DeleteMailbox(ctx, box.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxDelete, Target: box.Address, IP: m.IP,
		})
	})
	if err == nil {
		events.Emit(ctx, s.events, id.TenantID, mailboxEvent(events.MailboxDeleted, box))
	}
	return err
}

// SetMember grants a user access to a mailbox, or changes their permission.
func (s *Service) SetMember(ctx context.Context, id *auth.Identity, mailboxID, userID uuid.UUID, permission string, m auth.Meta) error {
	if !validPermission(permission) {
		return apperr.Invalid("invalid_permission", "Permission must be owner, write or read.")
	}
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		box, err := q.GetMailbox(ctx, mailboxID)
		if err != nil {
			return apperr.From(err)
		}
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return apperr.From(err)
		}
		if err := q.UpsertMailboxMember(ctx, dbgen.UpsertMailboxMemberParams{
			MailboxID: box.ID, UserID: u.ID, TenantID: id.TenantID, Permission: permission,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxMemberSet,
			Target: box.Address, Detail: map[string]any{"user": u.Email, "permission": permission}, IP: m.IP,
		})
	})
}

// RemoveMember revokes a user's access to a mailbox.
func (s *Service) RemoveMember(ctx context.Context, id *auth.Identity, mailboxID, userID uuid.UUID, m auth.Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		box, err := q.GetMailbox(ctx, mailboxID)
		if err != nil {
			return apperr.From(err)
		}
		n, err := q.DeleteMailboxMember(ctx, dbgen.DeleteMailboxMemberParams{MailboxID: box.ID, UserID: userID})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxMemberDel,
			Target: box.Address, Detail: map[string]any{"user_id": userID.String()}, IP: m.IP,
		})
	})
}

// CreateAliasInput describes a new alias. For a catch-all, Address is
// "*@domain".
type CreateAliasInput struct {
	MailboxID  uuid.UUID `json:"mailbox_id"`
	Address    string    `json:"address"`
	IsCatchAll bool      `json:"is_catch_all"`
}

// MaxAliasesPerMailbox is how many addresses (catch-alls aside) one
// mailbox may have as aliases.
const MaxAliasesPerMailbox = 30

// CreateAlias adds an address, or a domain's catch-all, that delivers to a
// mailbox. The address may be on any of the workspace's domains; one other
// than the mailbox's own must be verified first.
func (s *Service) CreateAlias(ctx context.Context, id *auth.Identity, in CreateAliasInput, m auth.Meta) (AliasView, error) {
	var out AliasView
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		box, err := q.GetMailbox(ctx, in.MailboxID)
		if err != nil {
			return apperr.From(err)
		}
		if !in.IsCatchAll {
			n, err := q.CountMailboxAliases(ctx, box.ID)
			if err != nil {
				return err
			}
			if n >= MaxAliasesPerMailbox {
				return apperr.Invalid("too_many_aliases", "A mailbox can have at most %d aliases.", MaxAliasesPerMailbox)
			}
		}
		d, address, err := claimAddress(ctx, q, in.Address, in.IsCatchAll)
		if err != nil {
			return err
		}
		if d.ID != box.DomainID && d.VerifiedAt == nil {
			return apperr.Invalid("domain_not_verified", "Verify %s before adding addresses on it to another domain's mailbox.", d.Name)
		}
		a, err := q.CreateAlias(ctx, dbgen.CreateAliasParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, MailboxID: box.ID,
			DomainID: d.ID, Address: address, IsCatchAll: in.IsCatchAll,
		})
		if err != nil {
			return err
		}
		out = aliasView(a)
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.AliasCreate,
			Target: address, Detail: map[string]any{"mailbox": box.Address}, IP: m.IP,
		})
	})
	return out, err
}

// DeleteAlias removes an alias.
func (s *Service) DeleteAlias(ctx context.Context, id *auth.Identity, aliasID uuid.UUID, m auth.Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		n, err := q.DeleteAlias(ctx, aliasID)
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.AliasDelete, Target: aliasID.String(), IP: m.IP,
		})
	})
}

// ProvisionPersonalMailbox gives a user provisioned by the identity
// provider a personal mailbox at address, when the address is on one of
// the workspace's verified domains and free. It reports whether it made
// one; an address it cannot have is not an error.
func ProvisionPersonalMailbox(ctx context.Context, q *dbgen.Queries, tenantID, userID uuid.UUID, address, displayName string) (bool, error) {
	local, domainName, err := splitAddress(address, false)
	if err != nil {
		return false, nil
	}
	domains, err := q.ListDomains(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range domains {
		if d.Name != domainName || d.VerifiedAt == nil {
			continue
		}
		d, err := q.GetDomainForUpdate(ctx, d.ID)
		if err != nil {
			return false, err
		}
		full := local + "@" + d.Name
		taken, err := q.AddressTaken(ctx, dbgen.AddressTakenParams{DomainID: d.ID, Address: full})
		if err != nil || taken {
			return false, err
		}
		box, err := q.CreateMailbox(ctx, dbgen.CreateMailboxParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, DomainID: d.ID, Address: full,
			DisplayName: strings.TrimSpace(displayName), Type: TypePersonal,
		})
		if err != nil {
			return false, err
		}
		if err := folders.Ensure(ctx, q, tenantID, box.ID); err != nil {
			return false, err
		}
		return true, q.UpsertMailboxMember(ctx, dbgen.UpsertMailboxMemberParams{MailboxID: box.ID, UserID: userID, TenantID: tenantID, Permission: PermOwner})
	}
	return false, nil
}
