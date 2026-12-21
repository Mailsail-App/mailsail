package drive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// EnsureFolder returns the folder called name in parentID (nil for the
// top), creating it when there is none. A file of that name is
// ErrNameTaken.
func (s *Service) EnsureFolder(ctx context.Context, id *auth.Identity, parentID *uuid.UUID, name string) (uuid.UUID, error) {
	name, err := cleanName(name)
	if err != nil {
		return uuid.Nil, err
	}
	var folderID uuid.UUID
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		owner, err := folder(ctx, tx, id, parentID)
		if err != nil {
			return err
		}
		var kind string
		err = tx.QueryRow(ctx, `
			SELECT id, kind FROM drive_items
			WHERE owner_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND lower(name) = lower($3) AND trashed_at IS NULL`,
			owner, parentID, name).Scan(&folderID, &kind)
		if err == nil && kind != KindFolder {
			return ErrNameTaken
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		folderID = uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO drive_items (id, tenant_id, owner_id, parent_id, kind, name) VALUES ($1, $2, $3, $4, 'folder', $5)`,
			folderID, id.TenantID, owner, parentID, name)
		return nameErr(err)
	})
	return folderID, err
}

// ImportFile copies size bytes from r into a new file in parentID, unless
// the folder already has something of that name: then it reports false
// and reads nothing. The quota is checked before anything is copied.
func (s *Service) ImportFile(ctx context.Context, id *auth.Identity, parentID *uuid.UUID, name string, size int64, r io.Reader) (bool, error) {
	name, err := cleanName(name)
	if err != nil {
		return false, err
	}
	if size < 0 || size > MaxFileSize {
		return false, apperr.New(http.StatusRequestEntityTooLarge, "file_too_large", "Files are at most 5 GB.")
	}
	var owner uuid.UUID
	taken := func(tx pgx.Tx) (bool, error) {
		var n int
		err := tx.QueryRow(ctx, `
			SELECT count(*) FROM drive_items
			WHERE owner_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND lower(name) = lower($3) AND trashed_at IS NULL`,
			owner, parentID, name).Scan(&n)
		return n > 0, err
	}
	var exists bool
	if err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if owner, err = folder(ctx, tx, id, parentID); err != nil {
			return err
		}
		if exists, err = taken(tx); err != nil || exists {
			return err
		}
		return s.reserve(ctx, tx, id.TenantID, size)
	}); err != nil || exists {
		return false, err
	}

	itemID := uuid.Must(uuid.NewV7())
	var keys []string
	var sizes []int64
	buf := make([]byte, PartSize)
	for left := size; left > 0; {
		n, err := io.ReadFull(r, buf[:min(left, PartSize)])
		if err != nil {
			s.deleteObjects(ctx, keys)
			return false, err
		}
		key := partKey(id.TenantID, itemID, len(keys))
		if err := s.blobs.Put(ctx, key, bytes.NewReader(buf[:n]), int64(n)); err != nil {
			s.deleteObjects(ctx, keys)
			return false, err
		}
		keys, sizes = append(keys, key), append(sizes, int64(n))
		left -= int64(n)
	}

	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if owner, err = folder(ctx, tx, id, parentID); err != nil {
			return err
		}
		if exists, err = taken(tx); err != nil || exists {
			return err
		}
		if err := s.reserve(ctx, tx, id.TenantID, size); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, tenant_id, owner_id, parent_id, kind, name, size, content_type)
			VALUES ($1, $2, $3, $4, 'file', $5, $6, $7)`,
			itemID, id.TenantID, owner, parentID, name, size, contentType("", name)); err != nil {
			return nameErr(err)
		}
		for i, k := range keys {
			if _, err := tx.Exec(ctx, `INSERT INTO drive_file_parts (item_id, n, tenant_id, storage_key, size) VALUES ($1, $2, $3, $4, $5)`,
				itemID, i, id.TenantID, k, sizes[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || exists {
		s.deleteObjects(ctx, keys)
		return false, err
	}
	return true, nil
}
