package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// AppRole is the unprivileged role tenant-scoped work runs as, so that
// row-level security applies whatever the connection user is.
const AppRole = "mailsail_app"

// Store runs queries in one of two scopes:
//
//   - Tenant: a transaction confined to one tenant by row-level security.
//     All ordinary data access goes through it.
//   - System: a transaction that sees every tenant. Only for work that is
//     cross-tenant by nature: resolving a login email or session token to its
//     tenant, first-run setup, and background scans.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore wraps a pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the underlying pool (readiness checks, the queue).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Tenant runs fn in a transaction that can only see and write rows of
// tenantID. The transaction commits if fn returns nil.
func (s *Store) Tenant(ctx context.Context, tenantID uuid.UUID, fn func(q *dbgen.Queries) error) error {
	return s.TenantTx(ctx, tenantID, func(tx pgx.Tx) error { return fn(dbgen.New(tx)) })
}

// TenantTx is Tenant with access to the raw transaction.
func (s *Store) TenantTx(ctx context.Context, tenantID uuid.UUID, fn func(tx pgx.Tx) error) error {
	if tenantID == uuid.Nil {
		return fmt.Errorf("db: tenant scope requires a tenant id")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Both settings are transaction-local and vanish at commit/rollback.
		if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
			return fmt.Errorf("db: set tenant: %w", err)
		}
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+AppRole); err != nil {
			return fmt.Errorf("db: switch to application role: %w", err)
		}
		return fn(tx)
	})
}

// System runs fn in a transaction that is not confined to a tenant.
func (s *Store) System(ctx context.Context, fn func(q *dbgen.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(dbgen.New(tx)) })
}
