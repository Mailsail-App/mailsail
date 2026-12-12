// Package templates keeps saved messages to start from in the composer:
// each user's own, and a set the workspace shares, kept by its admins.
package templates

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
)

// Limits.
const (
	MaxPerOwner = 200
	MaxName     = 100
	MaxSubject  = 998
	MaxBody     = 100000
)

// Template is a saved subject and body.
type Template struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Subject string    `json:"subject"`
	Body    string    `json:"body"`
	// Shared marks one of the workspace's templates, which everyone can
	// use and only admins change.
	Shared    bool      `json:"shared"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Input creates or replaces a template.
type Input struct {
	Name    string `json:"name"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// Shared creates a workspace template (admins only). It is ignored
	// when a template is changed.
	Shared bool `json:"shared"`
}

// Service keeps templates.
type Service struct{ store *db.Store }

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

func (in *Input) check() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Subject = strings.TrimSpace(in.Subject)
	switch {
	case in.Name == "":
		return apperr.Invalid("invalid_name", "Give the template a name.")
	case utf8.RuneCountInString(in.Name) > MaxName:
		return apperr.Invalid("invalid_name", "A template name can be at most %d characters.", MaxName)
	case len(in.Subject) > MaxSubject || strings.ContainsAny(in.Subject, "\r\n"):
		return apperr.Invalid("invalid_subject", "The subject is too long or has line breaks.")
	case utf8.RuneCountInString(in.Body) > MaxBody:
		return apperr.Invalid("invalid_body", "A template can be at most %d characters long.", MaxBody)
	case !utf8.ValidString(in.Name+in.Subject+in.Body) || strings.ContainsRune(in.Name+in.Subject+in.Body, 0):
		return apperr.Invalid("invalid_body", "The template has characters that cannot be stored.")
	}
	return nil
}

const columns = `id, name, subject, body, user_id IS NULL, updated_at`

func scan(r pgx.CollectableRow) (Template, error) {
	var t Template
	return t, r.Scan(&t.ID, &t.Name, &t.Subject, &t.Body, &t.Shared, &t.UpdatedAt)
}

// List returns the caller's own templates and the workspace's, by name.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]Template, error) {
	list := []Template{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM mail_templates WHERE user_id = $1 OR user_id IS NULL
			ORDER BY user_id IS NULL, lower(name), id`, id.UserID)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scan)
		return err
	})
	return list, err
}

// Create saves a new template: the caller's own, or a shared one.
func (s *Service) Create(ctx context.Context, id *auth.Identity, in Input) (Template, error) {
	var t Template
	if err := in.check(); err != nil {
		return t, err
	}
	var owner *uuid.UUID
	if !in.Shared {
		owner = &id.UserID
	} else if !id.IsAdmin() {
		return t, apperr.New(http.StatusForbidden, "forbidden", "Only admins can add templates for the whole workspace.")
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_templates WHERE user_id IS NOT DISTINCT FROM $1`, owner).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPerOwner {
			return apperr.Invalid("too_many_templates", "You can keep at most %d templates.", MaxPerOwner)
		}
		row, err := tx.Query(ctx, `INSERT INTO mail_templates (id, tenant_id, user_id, name, subject, body)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+columns,
			uuid.Must(uuid.NewV7()), id.TenantID, owner, in.Name, in.Subject, in.Body)
		if err != nil {
			return err
		}
		t, err = pgx.CollectExactlyOneRow(row, scan)
		return err
	})
	return t, err
}

// lock finds a template the caller may change: their own, or a shared one
// when they are an admin. Others' templates do not exist for them.
func lock(ctx context.Context, tx pgx.Tx, id *auth.Identity, templateID uuid.UUID) error {
	var owner *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT user_id FROM mail_templates WHERE id = $1 FOR UPDATE`, templateID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != nil && *owner != id.UserID) {
		return apperr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner == nil && !id.IsAdmin() {
		return apperr.New(http.StatusForbidden, "forbidden", "Only admins can change the workspace's templates.")
	}
	return nil
}

// Update replaces a template's name, subject and body.
func (s *Service) Update(ctx context.Context, id *auth.Identity, templateID uuid.UUID, in Input) (Template, error) {
	var t Template
	if err := in.check(); err != nil {
		return t, err
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, id, templateID); err != nil {
			return err
		}
		row, err := tx.Query(ctx, `UPDATE mail_templates SET name = $2, subject = $3, body = $4, updated_at = now()
			WHERE id = $1 RETURNING `+columns, templateID, in.Name, in.Subject, in.Body)
		if err != nil {
			return err
		}
		t, err = pgx.CollectExactlyOneRow(row, scan)
		return err
	})
	return t, err
}

// Delete removes a template.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, templateID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, id, templateID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM mail_templates WHERE id = $1`, templateID)
		return err
	})
}
