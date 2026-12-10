// Package blocklist keeps each mailbox's blocked senders, whose mail is
// filed in Junk.
package blocklist

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
)

// Max is the most blocked senders a mailbox keeps.
const Max = 5000

// Entry is one blocked address or domain.
type Entry struct {
	ID        uuid.UUID `json:"id"`
	Address   string    `json:"address"`
	CreatedAt time.Time `json:"created_at"`
}

// Input names a sender to block: an address, or "@example.com" (or
// "example.com") for a domain.
type Input struct {
	Address string `json:"address"`
}

// Service keeps blocked senders.
type Service struct{ store *db.Store }

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

func access(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID, write bool) error {
	var perm string
	err := tx.QueryRow(ctx, `SELECT permission FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2`, mailboxID, id.UserID).Scan(&perm)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if write && perm == "read" {
		return apperr.ErrForbidden
	}
	return nil
}

// Normalize turns what a user typed into a stored entry.
func Normalize(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if a, err := mail.ParseAddress(s); err == nil && !strings.HasPrefix(s, "@") {
		s = strings.ToLower(a.Address)
	}
	if !strings.Contains(s, "@") {
		s = "@" + s
	}
	local, domain, _ := strings.Cut(s, "@")
	if domain == "" || !strings.Contains(domain, ".") || strings.ContainsAny(s, " \t\r\n<>,;\"") || len(s) > 254 ||
		strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(local, "@") {
		return "", apperr.Invalid("invalid_address", "Enter an address like name@example.com or a domain like example.com.")
	}
	return s, nil
}

// List returns a mailbox's blocked senders, newest first.
func (s *Service) List(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Entry, error) {
	list := []Entry{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, address, created_at FROM blocked_senders WHERE mailbox_id = $1 ORDER BY created_at DESC, address`, mailboxID)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Entry])
		return err
	})
	return list, err
}

// Add blocks a sender; blocking one already blocked returns the entry.
func (s *Service) Add(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in Input) (Entry, error) {
	addr, err := Normalize(in.Address)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM blocked_senders WHERE mailbox_id = $1`, mailboxID).Scan(&n); err != nil {
			return err
		}
		if n >= Max {
			return apperr.Conflict("too_many_blocked", "A mailbox can block at most %d senders.", Max)
		}
		return tx.QueryRow(ctx, `
			INSERT INTO blocked_senders (id, tenant_id, mailbox_id, address) VALUES ($1, $2, $3, $4)
			ON CONFLICT (mailbox_id, address) DO UPDATE SET address = excluded.address
			RETURNING id, address, created_at`, uuid.Must(uuid.NewV7()), id.TenantID, mailboxID, addr).Scan(&e.ID, &e.Address, &e.CreatedAt)
	})
	return e, err
}

// Remove unblocks a sender.
func (s *Service) Remove(ctx context.Context, id *auth.Identity, mailboxID, entryID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM blocked_senders WHERE id = $1 AND mailbox_id = $2`, entryID, mailboxID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return nil
	})
}

// Blocked reports whether a mailbox blocks the sender, inside the filing
// transaction.
func Blocked(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID, sender string) (bool, error) {
	sender = strings.ToLower(strings.TrimSpace(sender))
	at := strings.LastIndexByte(sender, '@')
	if at < 0 {
		return false, nil
	}
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blocked_senders WHERE mailbox_id = $1 AND address IN ($2, $3))`,
		mailboxID, sender, sender[at:]).Scan(&blocked)
	return blocked, err
}
