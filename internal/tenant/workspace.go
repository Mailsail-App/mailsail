package tenant

import (
	"context"
	"strings"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// UnpaidGrace is how long a workspace may stay unpaid, or past the end of
// its trial, before it becomes read-only.
const UnpaidGrace = 14 * 24 * time.Hour

// ReadOnlyAt is when an active workspace becomes read-only unless it is
// paid for, or nil.
func ReadOnlyAt(t dbgen.Tenant) *time.Time {
	var from *time.Time
	switch {
	case t.Status != auth.TenantActive:
		return nil
	case t.UnpaidSince != nil:
		from = t.UnpaidSince
	case t.BillingStatus == "trialing" && t.TrialEndsAt != nil:
		from = t.TrialEndsAt
	default:
		return nil
	}
	at := from.Add(UnpaidGrace)
	return &at
}

// Workspace is the workspace's plan and what it uses, for its admins.
type Workspace struct {
	Name          string     `json:"name"`
	Hosted        bool       `json:"hosted"`
	Plan          string     `json:"plan"`
	Status        string     `json:"status"`
	StatusReason  string     `json:"status_reason,omitempty"`
	BillingStatus string     `json:"billing_status"`
	TrialEndsAt   *time.Time `json:"trial_ends_at"`
	ReadOnlyAt    *time.Time `json:"read_only_at"`
	CreatedAt     time.Time  `json:"created_at"`
	// CanDelete is true for owners, who may delete the workspace.
	CanDelete bool `json:"can_delete"`
	// Billing is true when the caller, an owner, can open the hosted
	// service's billing page (POST /admin/workspace/billing).
	Billing bool `json:"billing"`
	// Limits; null means none.
	QuotaUsers        *int32 `json:"quota_users"`
	QuotaStorageBytes *int64 `json:"quota_storage_bytes"`
	Users             int64  `json:"users"`
	StorageBytes      int64  `json:"storage_bytes"`
}

// Workspace returns the caller's workspace.
func (s *Service) Workspace(ctx context.Context, id *auth.Identity) (Workspace, error) {
	var out Workspace
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id.TenantID)
		if err != nil {
			return err
		}
		u, err := q.TenantUsage(ctx, id.TenantID)
		if err != nil {
			return err
		}
		out = Workspace{
			Name: t.Name, Hosted: t.HostedSubdomain != nil, Plan: t.Plan, Status: t.Status, StatusReason: t.StatusReason,
			BillingStatus: t.BillingStatus, TrialEndsAt: t.TrialEndsAt, ReadOnlyAt: ReadOnlyAt(t), CreatedAt: t.CreatedAt,
			QuotaUsers: t.QuotaUsers, QuotaStorageBytes: t.QuotaStorageBytes, Users: u.Users, StorageBytes: u.StorageBytes,
			CanDelete: id.Role == auth.RoleOwner, Billing: id.Role == auth.RoleOwner && s.billingURL != "",
		}
		return nil
	})
	return out, err
}

// PurgeAfter is how long a deleted workspace can be restored before
// everything in it is purged.
const PurgeAfter = 30 * 24 * time.Hour

// DeleteInput confirms deleting the workspace.
type DeleteInput struct {
	// Name must match the workspace's name.
	Name     string `json:"name"`
	Password string `json:"password"`
}

// Deleted says when a deleted workspace will be purged.
type Deleted struct {
	PurgeAt time.Time `json:"purge_at"`
}

// DeleteWorkspace deletes the caller's workspace. Everyone is signed out
// and mail to it is refused at once; its data is purged after PurgeAfter,
// until when the service operator can restore it.
func (s *Service) DeleteWorkspace(ctx context.Context, id *auth.Identity, in DeleteInput, m auth.Meta) (Deleted, error) {
	if id.Role != auth.RoleOwner {
		return Deleted{}, errOwnerOnly
	}
	var out Deleted
	err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, id.TenantID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(in.Name) != t.Name {
			return apperr.Invalid("name_mismatch", "Type the workspace's name exactly to confirm.")
		}
		u, err := q.GetUser(ctx, id.UserID)
		if err != nil {
			return err
		}
		if ok, err := auth.VerifyPassword(u.PasswordHash, in.Password); err != nil || !ok {
			return apperr.Invalid("wrong_password", "The password is not correct.")
		}
		t, err = q.MarkTenantDeleted(ctx, dbgen.MarkTenantDeletedParams{ID: id.TenantID, Reason: "owner"})
		if err != nil {
			return err
		}
		if err := q.DeleteTenantSessions(ctx, id.TenantID); err != nil {
			return err
		}
		out.PurgeAt = t.DeletedAt.Add(PurgeAfter)
		return audit.Record(ctx, q, audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.WorkspaceDelete, Target: t.Name, IP: m.IP})
	})
	return out, err
}
