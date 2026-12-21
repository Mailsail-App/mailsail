// Package vault keeps or removes a workspace's mail by policy: retention
// rules delete mail after a number of days, and legal holds keep a
// mailbox's mail, even what people delete, until the hold is released, so
// it can be exported for a lawsuit or an investigation.
package vault

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/store"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Service runs retention and legal holds.
type Service struct {
	store  *db.Store
	blobs  storage.Store
	logger *slog.Logger
	now    func() time.Time
}

// New creates the service.
func New(st *db.Store, blobs storage.Store, logger *slog.Logger) *Service {
	return &Service{store: st, blobs: blobs, logger: logger, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// MaxDays is the longest retention period, about a hundred years.
const MaxDays = 36500

// Rule deletes mail older than Days. With no mailbox it is the
// workspace's default.
type Rule struct {
	ID             uuid.UUID  `json:"id"`
	MailboxID      *uuid.UUID `json:"mailbox_id"`
	MailboxAddress string     `json:"mailbox_address,omitempty"`
	Days           int        `json:"days"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// RuleInput sets a rule.
type RuleInput struct {
	// MailboxID is the mailbox the rule is for; omit it for the default.
	MailboxID *uuid.UUID `json:"mailbox_id"`
	Days      int        `json:"days"`
}

// Hold keeps mail from being destroyed while it is active.
type Hold struct {
	ID uuid.UUID `json:"id"`
	// MailboxID is the mailbox held; null holds the whole workspace.
	MailboxID      *uuid.UUID `json:"mailbox_id"`
	MailboxAddress string     `json:"mailbox_address,omitempty"`
	Name           string     `json:"name"`
	CreatedAt      time.Time  `json:"created_at"`
	ReleasedAt     *time.Time `json:"released_at"`
	// Preserved counts messages deleted since the hold began and kept.
	Preserved int `json:"preserved"`
}

// HoldInput starts a hold.
type HoldInput struct {
	Name      string     `json:"name"`
	MailboxID *uuid.UUID `json:"mailbox_id"`
}

var (
	errInvalidDays = apperr.Invalid("invalid_days", fmt.Sprintf("Keep mail for 1 to %d days.", MaxDays))
	errNoMailbox   = apperr.Invalid("unknown_mailbox", "That mailbox is not in this workspace.")
	errName        = apperr.Invalid("invalid_name", "Give the hold a name of up to 200 characters.")
	errReleased    = apperr.Conflict("hold_released", "This hold was already released.")
)

func mailboxAddress(ctx context.Context, tx pgx.Tx, id *uuid.UUID) (string, error) {
	if id == nil {
		return "", nil
	}
	var addr string
	err := tx.QueryRow(ctx, `SELECT address FROM mailboxes WHERE id = $1`, *id).Scan(&addr)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoMailbox
	}
	return addr, err
}

// Rules lists the workspace's retention rules, the default first.
func (s *Service) Rules(ctx context.Context, id *auth.Identity) ([]Rule, error) {
	out := []Rule{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT r.id, r.mailbox_id, coalesce(m.address, ''), r.days, r.updated_at
			FROM retention_rules r LEFT JOIN mailboxes m ON m.id = r.mailbox_id
			ORDER BY r.mailbox_id IS NOT NULL, m.address`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Rule, error) {
			var x Rule
			return x, r.Scan(&x.ID, &x.MailboxID, &x.MailboxAddress, &x.Days, &x.UpdatedAt)
		})
		return err
	})
	if out == nil {
		out = []Rule{}
	}
	return out, err
}

// PutRule sets the default rule or a mailbox's own.
func (s *Service) PutRule(ctx context.Context, id *auth.Identity, in RuleInput, m auth.Meta) (Rule, error) {
	if in.Days < 1 || in.Days > MaxDays {
		return Rule{}, errInvalidDays
	}
	var out Rule
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		addr, err := mailboxAddress(ctx, tx, in.MailboxID)
		if err != nil {
			return err
		}
		conflict := `(tenant_id) WHERE mailbox_id IS NULL`
		if in.MailboxID != nil {
			conflict = `(mailbox_id) WHERE mailbox_id IS NOT NULL`
		}
		if err := tx.QueryRow(ctx, `INSERT INTO retention_rules (id, tenant_id, mailbox_id, days, created_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT `+conflict+` DO UPDATE SET days = EXCLUDED.days, updated_at = now()
			RETURNING id, mailbox_id, days, updated_at`, uuid.New(), id.TenantID, in.MailboxID, in.Days, id.UserID).
			Scan(&out.ID, &out.MailboxID, &out.Days, &out.UpdatedAt); err != nil {
			return err
		}
		out.MailboxAddress = addr
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RetentionSet,
			Target: orDefault(addr), Detail: map[string]any{"days": in.Days}, IP: m.IP})
	})
	return out, err
}

func orDefault(addr string) string {
	if addr == "" {
		return "workspace default"
	}
	return addr
}

// DeleteRule removes a rule: mail there is then kept (or follows the
// default).
func (s *Service) DeleteRule(ctx context.Context, id *auth.Identity, ruleID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var addr string
		err := tx.QueryRow(ctx, `DELETE FROM retention_rules r WHERE r.id = $1
			RETURNING coalesce((SELECT address FROM mailboxes WHERE id = r.mailbox_id), '')`, ruleID).Scan(&addr)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.RetentionRemove,
			Target: orDefault(addr), IP: m.IP})
	})
}

const holdCols = `h.id, h.mailbox_id, h.mailbox_address, h.name, h.created_at, h.released_at,
	(SELECT count(*) FROM held_messages hm WHERE h.released_at IS NULL AND (h.mailbox_id IS NULL OR hm.mailbox_id = h.mailbox_id))::int`

func scanHold(r pgx.CollectableRow) (Hold, error) {
	var h Hold
	return h, r.Scan(&h.ID, &h.MailboxID, &h.MailboxAddress, &h.Name, &h.CreatedAt, &h.ReleasedAt, &h.Preserved)
}

// Holds lists the workspace's holds, active ones first.
func (s *Service) Holds(ctx context.Context, id *auth.Identity) ([]Hold, error) {
	var out []Hold
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+holdCols+` FROM legal_holds h ORDER BY h.released_at IS NOT NULL, h.created_at DESC`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, scanHold)
		return err
	})
	if out == nil {
		out = []Hold{}
	}
	return out, err
}

func oneHold(ctx context.Context, tx pgx.Tx, holdID uuid.UUID) (Hold, error) {
	rows, err := tx.Query(ctx, `SELECT `+holdCols+` FROM legal_holds h WHERE h.id = $1`, holdID)
	if err != nil {
		return Hold{}, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHold)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, apperr.ErrNotFound
	}
	return h, err
}

// CreateHold puts a mailbox, or with none the whole workspace, on hold.
func (s *Service) CreateHold(ctx context.Context, id *auth.Identity, in HoldInput, m auth.Meta) (Hold, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 200 {
		return Hold{}, errName
	}
	var out Hold
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		addr, err := mailboxAddress(ctx, tx, in.MailboxID)
		if err != nil {
			return err
		}
		hid := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO legal_holds (id, tenant_id, name, mailbox_id, mailbox_address, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, hid, id.TenantID, in.Name, in.MailboxID, addr, id.UserID); err != nil {
			return err
		}
		if out, err = oneHold(ctx, tx, hid); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.HoldCreate,
			Target: in.Name, Detail: map[string]any{"mailbox": orAll(addr)}, IP: m.IP})
	})
	return out, err
}

func orAll(addr string) string {
	if addr == "" {
		return "all mailboxes"
	}
	return addr
}

// ReleaseHold ends a hold. Mail it kept that no other hold covers is
// destroyed.
func (s *Service) ReleaseHold(ctx context.Context, id *auth.Identity, holdID uuid.UUID, m auth.Meta) (Hold, error) {
	var out Hold
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		h, err := oneHold(ctx, tx, holdID)
		if err != nil {
			return err
		}
		if h.ReleasedAt != nil {
			return errReleased
		}
		if _, err := tx.Exec(ctx, `UPDATE legal_holds SET released_at = now(), released_by = $2 WHERE id = $1`, holdID, id.UserID); err != nil {
			return err
		}
		n, err := purgeHeld(ctx, tx)
		if err != nil {
			return err
		}
		if out, err = oneHold(ctx, tx, holdID); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.HoldRelease,
			Target: h.Name, Detail: map[string]any{"mailbox": orAll(h.MailboxAddress), "destroyed": n}, IP: m.IP})
	})
	return out, err
}

// purgeHeld destroys kept messages no active hold covers any more.
func purgeHeld(ctx context.Context, tx pgx.Tx) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx, `WITH gone AS (
			DELETE FROM held_messages hm WHERE NOT EXISTS (
				SELECT 1 FROM legal_holds h WHERE h.tenant_id = hm.tenant_id AND h.released_at IS NULL
				AND (h.mailbox_id IS NULL OR h.mailbox_id = hm.mailbox_id))
			RETURNING raw_blob_id
		), released AS (
			UPDATE blobs b SET ref_count = greatest(b.ref_count - x.n, 0)
			FROM (SELECT raw_blob_id, count(*) AS n FROM gone GROUP BY raw_blob_id) x WHERE b.id = x.raw_blob_id
		)
		SELECT count(*) FROM gone`).Scan(&n)
	return n, err
}

// Export writes, as an mbox file, the mail a hold covers: what is in the
// mailboxes now and what was deleted while the hold was on.
func (s *Service) Export(ctx context.Context, id *auth.Identity, holdID uuid.UUID, w io.Writer, m auth.Meta) error {
	type item struct {
		key  string
		from string
		at   time.Time
	}
	var items []item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		h, err := oneHold(ctx, tx, holdID)
		if err != nil {
			return err
		}
		if h.ReleasedAt != nil {
			return errReleased
		}
		rows, err := tx.Query(ctx, `SELECT b.storage_key, x.from_addr, x.received_at FROM (
				SELECT raw_blob_id, from_addr, received_at FROM messages WHERE $1::uuid IS NULL OR mailbox_id = $1
				UNION ALL
				SELECT raw_blob_id, from_addr, received_at FROM held_messages WHERE $1::uuid IS NULL OR mailbox_id = $1
			) x JOIN blobs b ON b.id = x.raw_blob_id ORDER BY x.received_at`, h.MailboxID)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (item, error) {
			var it item
			return it, r.Scan(&it.key, &it.from, &it.at)
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.HoldExport,
			Target: h.Name, Detail: map[string]any{"mailbox": orAll(h.MailboxAddress), "messages": len(items)}, IP: m.IP})
	})
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	for _, it := range items {
		if err := s.writeMbox(ctx, bw, it.key, it.from, it.at); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// writeMbox appends one message in mboxrd form: a From_ line, the message
// with lines starting ">*From " quoted with one more ">", a blank line.
func (s *Service) writeMbox(ctx context.Context, w *bufio.Writer, key, from string, at time.Time) error {
	rc, err := s.blobs.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("vault export: %w", err)
	}
	defer rc.Close()
	if from == "" || strings.ContainsAny(from, " \t\r\n") {
		from = "MAILER-DAEMON"
	}
	fmt.Fprintf(w, "From %s %s\n", from, at.UTC().Format("Mon Jan _2 15:04:05 2006"))
	r := bufio.NewReaderSize(rc, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
			if bytes.HasPrefix(bytes.TrimLeft(line, ">"), []byte("From ")) {
				w.WriteByte('>')
			}
			w.Write(line)
			w.WriteByte('\n')
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	_, err = w.WriteString("\n")
	return err
}

// batch is how many messages retention deletes per transaction.
const batch = 500

// Apply deletes mail past its retention period in every workspace with a
// rule, except where a hold is active, and destroys kept mail that no
// hold covers. It returns the number of messages deleted.
func (s *Service) Apply(ctx context.Context) (int64, error) {
	rows, err := s.store.Pool().Query(ctx, `SELECT DISTINCT r.tenant_id FROM retention_rules r JOIN tenants t ON t.id = r.tenant_id
		WHERE t.status = 'active'`)
	if err != nil {
		return 0, err
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	var total int64
	for _, t := range tenants {
		n, err := s.applyTenant(ctx, t)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Service) applyTenant(ctx context.Context, tenantID uuid.UUID) (int64, error) {
	type target struct {
		mailbox uuid.UUID
		days    int
	}
	var targets []target
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id, coalesce(own.days, def.days) FROM mailboxes m
			LEFT JOIN retention_rules own ON own.mailbox_id = m.id
			LEFT JOIN retention_rules def ON def.mailbox_id IS NULL
			WHERE coalesce(own.days, def.days) IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM legal_holds h WHERE h.released_at IS NULL AND (h.mailbox_id IS NULL OR h.mailbox_id = m.id))`)
		if err != nil {
			return err
		}
		targets, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (target, error) {
			var t target
			return t, r.Scan(&t.mailbox, &t.days)
		})
		return err
	})
	if err != nil {
		return 0, err
	}
	var total int64
	for _, t := range targets {
		cutoff := s.now().AddDate(0, 0, -t.days)
		for {
			var n int
			err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
				// A hold placed since the list was made wins.
				var held bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM legal_holds WHERE released_at IS NULL AND (mailbox_id IS NULL OR mailbox_id = $1))`,
					t.mailbox).Scan(&held); err != nil || held {
					return err
				}
				rows, err := tx.Query(ctx, `SELECT id FROM messages WHERE mailbox_id = $1 AND received_at < $2 ORDER BY received_at LIMIT $3`,
					t.mailbox, cutoff, batch)
				if err != nil {
					return err
				}
				ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				if err != nil {
					return err
				}
				gone, err := store.Delete(ctx, tx, t.mailbox, ids)
				n = len(gone)
				return err
			})
			if err != nil {
				return total, err
			}
			total += int64(n)
			if n < batch {
				break
			}
		}
	}
	if total > 0 {
		err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
			return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: tenantID, Action: audit.RetentionApplied,
				Detail: map[string]any{"deleted": total}})
		})
	}
	return total, err
}

// Maintain applies retention every hour until ctx ends.
func (s *Service) Maintain(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := s.Apply(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "vault: apply retention", "error", err)
		} else if n > 0 {
			s.logger.InfoContext(ctx, "vault: retention deleted mail", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
