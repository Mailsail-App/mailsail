package directory

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Delegate is someone the owner of a personal mailbox lets read it
// (PermRead) or read, organise and send from it on their behalf
// (PermWrite).
type Delegate struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Permission  string    `json:"permission"`
}

// DelegateInput names a delegate by sign-in address or id.
type DelegateInput struct {
	Email      string     `json:"email,omitempty"`
	UserID     *uuid.UUID `json:"user_id,omitempty"`
	Permission string     `json:"permission"`
}

// ErrDelegationOff refuses delegation where the workspace turned it off.
var ErrDelegationOff = apperr.New(http.StatusForbidden, "delegation_off", "Your workspace does not allow giving others access to your mailbox.")

// DelegationAllowed tells whether a workspace lets people delegate their
// mailboxes; nil allows it.
type DelegationAllowed func(ctx context.Context, tenantID uuid.UUID) (bool, error)

// SetDelegationPolicy makes delegation follow the workspace's policy.
func (s *Service) SetDelegationPolicy(f DelegationAllowed) { s.delegation = f }

// ownPersonal checks that the caller owns mailboxID and that it is a
// personal mailbox.
func ownPersonal(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID) (string, error) {
	var address string
	err := tx.QueryRow(ctx, `SELECT m.address FROM mailboxes m JOIN mailbox_members mm ON mm.mailbox_id = m.id
		WHERE m.id = $1 AND m.type = 'personal' AND mm.user_id = $2 AND mm.permission = 'owner'`, mailboxID, id.UserID).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", apperr.ErrNotFound
	}
	return address, err
}

// Delegates lists who may use one of the caller's personal mailboxes.
func (s *Service) Delegates(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Delegate, error) {
	out := []Delegate{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := ownPersonal(ctx, tx, id, mailboxID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT u.id, u.email, u.display_name, mm.permission FROM mailbox_members mm JOIN users u ON u.id = mm.user_id
			WHERE mm.mailbox_id = $1 AND mm.permission <> 'owner' ORDER BY u.email`, mailboxID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Delegate, error) {
			var d Delegate
			return d, r.Scan(&d.UserID, &d.Email, &d.DisplayName, &d.Permission)
		})
		return err
	})
	return out, err
}

// SetDelegate lets someone in the workspace read, or read and send from,
// one of the caller's personal mailboxes.
func (s *Service) SetDelegate(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in DelegateInput, m auth.Meta) (Delegate, error) {
	var out Delegate
	if in.Permission != PermRead && in.Permission != PermWrite {
		return out, apperr.Invalid("invalid_permission", "Permission must be read or write.")
	}
	if s.delegation != nil {
		ok, err := s.delegation(ctx, id.TenantID)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, ErrDelegationOff
		}
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		address, err := ownPersonal(ctx, tx, id, mailboxID)
		if err != nil {
			return err
		}
		q := `SELECT id, email, display_name FROM users WHERE status = 'active' AND `
		var arg any
		if in.UserID != nil {
			q, arg = q+`id = $1`, *in.UserID
		} else {
			q, arg = q+`email = $1`, strings.ToLower(strings.TrimSpace(in.Email))
		}
		err = tx.QueryRow(ctx, q, arg).Scan(&out.UserID, &out.Email, &out.DisplayName)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Invalid("unknown_person", "No one in this workspace signs in with that address.")
		}
		if err != nil {
			return err
		}
		if out.UserID == id.UserID {
			return apperr.Invalid("delegate_self", "This is your own mailbox.")
		}
		out.Permission = in.Permission
		if err := dbgen.New(tx).UpsertMailboxMember(ctx, dbgen.UpsertMailboxMemberParams{
			MailboxID: mailboxID, UserID: out.UserID, TenantID: id.TenantID, Permission: in.Permission,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxDelegate,
			Target: address, Detail: map[string]any{"user": out.Email, "permission": in.Permission}, IP: m.IP})
	})
	return out, err
}

// RemoveDelegate takes a delegate's access away. The owner may, and so may
// the delegate, to give it up.
func (s *Service) RemoveDelegate(ctx context.Context, id *auth.Identity, mailboxID, userID uuid.UUID, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var address string
		var err error
		if userID == id.UserID {
			err = tx.QueryRow(ctx, `SELECT m.address FROM mailboxes m WHERE m.id = $1 AND m.type = 'personal'`, mailboxID).Scan(&address)
			if errors.Is(err, pgx.ErrNoRows) {
				err = apperr.ErrNotFound
			}
		} else {
			address, err = ownPersonal(ctx, tx, id, mailboxID)
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2 AND permission <> 'owner'`, mailboxID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.MailboxUndelegate,
			Target: address, Detail: map[string]any{"user_id": userID.String()}, IP: m.IP})
	})
}
