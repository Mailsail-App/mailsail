package tenant

import (
	"context"
	"time"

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
		}
		return nil
	})
	return out, err
}
