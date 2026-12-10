// Package davsync keeps the change log behind WebDAV sync tokens
// (RFC 6578) and CalDAV/CardDAV ctags, shared by calendars and address
// books.
package davsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mailsail-app/mailsail/internal/apperr"
)

// Retention is how long changes are kept; older sync tokens must resync.
const Retention = 90 * 24 * time.Hour

// ErrTokenExpired means a sync token is older than the log: the client
// starts over (RFC 6578 valid-sync-token precondition).
var ErrTokenExpired = apperr.New(http.StatusForbidden, "sync_token_expired", "The sync token has expired.")

// Bump records a change to one resource of a collection and returns the
// collection's new sequence number. table is "calendars" or "addressbooks".
func Bump(ctx context.Context, tx pgx.Tx, table string, collection, tenant uuid.UUID, name string, deleted bool) (int64, error) {
	var seq int64
	if err := tx.QueryRow(ctx, fmt.Sprintf(`UPDATE %s SET sync_seq = sync_seq + 1 WHERE id = $1 RETURNING sync_seq`, pgx.Identifier{table}.Sanitize()), collection).Scan(&seq); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO dav_changes (collection_id, seq, tenant_id, name, deleted) VALUES ($1, $2, $3, $4, $5)`, collection, seq, tenant, name, deleted)
	return seq, err
}

// Change is one resource changed since a token.
type Change struct {
	Name    string
	Deleted bool
}

// Since lists the resources changed after seq since, each once with its
// latest state, given the collection's current sequence now.
func Since(ctx context.Context, tx pgx.Tx, collection uuid.UUID, since, now int64) ([]Change, error) {
	if since > now || since < 0 {
		return nil, ErrTokenExpired
	}
	if since == now {
		return nil, nil
	}
	var oldest int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(min(seq), 0) FROM dav_changes WHERE collection_id = $1`, collection).Scan(&oldest); err != nil {
		return nil, err
	}
	// The log must still hold every change after since.
	if oldest == 0 || oldest > since+1 {
		return nil, ErrTokenExpired
	}
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (name) name, deleted FROM dav_changes
		WHERE collection_id = $1 AND seq > $2 ORDER BY name, seq DESC`, collection, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Change, error) {
		var c Change
		return c, r.Scan(&c.Name, &c.Deleted)
	})
}

// Prune drops changes older than Retention, across all workspaces.
func Prune(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `DELETE FROM dav_changes WHERE changed_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(Retention.Seconds())))
	return err
}

// ETag is the entity tag of a resource's content, unquoted.
func ETag(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:12])
}
