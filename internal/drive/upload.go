package drive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// Upload is a file being uploaded in parts.
type Upload struct {
	ID          uuid.UUID  `json:"id"`
	ParentID    *uuid.UUID `json:"parent_id"`
	Name        string     `json:"name"`
	Size        int64      `json:"size"`
	ContentType string     `json:"content_type"`
	PartSize    int64      `json:"part_size"`
	Parts       int        `json:"parts"`
	// NextPart is the first part not uploaded yet; Parts when all are.
	NextPart  int       `json:"next_part"`
	Uploaded  int64     `json:"uploaded"`
	CreatedAt time.Time `json:"created_at"`
}

// UploadInput announces a file.
type UploadInput struct {
	ParentID    *uuid.UUID `json:"parent_id"`
	Name        string     `json:"name"`
	Size        int64      `json:"size"`
	ContentType string     `json:"content_type"`
}

var errNoUpload = apperr.ErrNotFound

func getUpload(ctx context.Context, tx pgx.Tx, id *auth.Identity, uploadID uuid.UUID) (Upload, error) {
	var u Upload
	err := tx.QueryRow(ctx, `
		SELECT u.id, u.parent_id, u.name, u.size, u.content_type, u.created_at, COALESCE(sum(p.size), 0)::bigint,
		       COALESCE((SELECT min(g) FROM generate_series(0, ((u.size + $3 - 1) / $3)::int) g
		                 WHERE NOT EXISTS (SELECT 1 FROM drive_upload_parts q WHERE q.upload_id = u.id AND q.n = g)), 0)
		FROM drive_uploads u LEFT JOIN drive_upload_parts p ON p.upload_id = u.id
		WHERE u.id = $1 AND u.owner_id = $2
		GROUP BY u.id`, uploadID, id.UserID, int64(PartSize)).
		Scan(&u.ID, &u.ParentID, &u.Name, &u.Size, &u.ContentType, &u.CreatedAt, &u.Uploaded, &u.NextPart)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, errNoUpload
	}
	u.PartSize, u.Parts = PartSize, partCount(u.Size)
	return u, err
}

// StartUpload announces a file to upload in parts. The workspace must
// have room for all of it.
func (s *Service) StartUpload(ctx context.Context, id *auth.Identity, in UploadInput) (Upload, error) {
	name, err := cleanName(in.Name)
	if err != nil {
		return Upload{}, err
	}
	if in.Size < 1 || in.Size > MaxFileSize {
		return Upload{}, apperr.Invalid("invalid_size", "Files can be from 1 byte to 5 GB.")
	}
	var u Upload
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := folder(ctx, tx, id, in.ParentID); err != nil {
			return err
		}
		if err := s.reserve(ctx, tx, id.TenantID, in.Size); err != nil {
			return err
		}
		uploadID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_uploads (id, tenant_id, owner_id, parent_id, name, size, content_type) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			uploadID, id.TenantID, id.UserID, in.ParentID, name, in.Size, contentType(in.ContentType, name)); err != nil {
			return err
		}
		u, err = getUpload(ctx, tx, id, uploadID)
		return err
	})
	return u, err
}

// GetUpload returns an upload's progress, to resume it.
func (s *Service) GetUpload(ctx context.Context, id *auth.Identity, uploadID uuid.UUID) (Upload, error) {
	var u Upload
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		u, err = getUpload(ctx, tx, id, uploadID)
		return err
	})
	return u, err
}

// UploadPart stores part n. Every part but the last is PartSize bytes;
// sending a part again replaces it.
func (s *Service) UploadPart(ctx context.Context, id *auth.Identity, uploadID uuid.UUID, n int, body io.Reader) (Upload, error) {
	u, err := s.GetUpload(ctx, id, uploadID)
	if err != nil {
		return Upload{}, err
	}
	if n < 0 || n >= u.Parts {
		return Upload{}, apperr.Invalid("invalid_part", "The file has parts 0 to %d.", u.Parts-1)
	}
	want := int64(PartSize)
	if n == u.Parts-1 {
		want = u.Size - int64(n)*PartSize
	}
	data, err := io.ReadAll(io.LimitReader(body, want+1))
	if err != nil {
		return Upload{}, apperr.Invalid("invalid_part", "The upload was cut off. Send the part again.")
	}
	if int64(len(data)) != want {
		return Upload{}, apperr.Invalid("invalid_part", "Part %d must be %d bytes.", n, want)
	}
	key := partKey(id.TenantID, uploadID, n)
	if err := s.blobs.Put(ctx, key, bytes.NewReader(data), want); err != nil {
		return Upload{}, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO drive_upload_parts (upload_id, n, tenant_id, storage_key, size)
			SELECT $1, $2, $3, $4, $5 FROM drive_uploads WHERE id = $1
			ON CONFLICT (upload_id, n) DO UPDATE SET storage_key = EXCLUDED.storage_key, size = EXCLUDED.size`,
			uploadID, n, id.TenantID, key, want)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNoUpload
		}
		u, err = getUpload(ctx, tx, id, uploadID)
		return err
	})
	return u, err
}

// FinishUpload turns a fully uploaded file into a drive item.
func (s *Service) FinishUpload(ctx context.Context, id *auth.Identity, uploadID uuid.UUID) (Item, error) {
	var v Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		u, err := getUpload(ctx, tx, id, uploadID)
		if err != nil {
			return err
		}
		if u.Uploaded != u.Size || u.NextPart != u.Parts {
			return apperr.Conflict("upload_incomplete", "Part %d has not been uploaded yet.", u.NextPart)
		}
		owner, err := folder(ctx, tx, id, u.ParentID)
		if err != nil {
			return err
		}
		itemID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, tenant_id, owner_id, parent_id, kind, name, size, content_type)
			VALUES ($1, $2, $3, $4, 'file', $5, $6, $7)`,
			itemID, id.TenantID, owner, u.ParentID, u.Name, u.Size, u.ContentType); err != nil {
			return nameErr(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_file_parts (item_id, n, tenant_id, storage_key, size)
			SELECT $1, n, tenant_id, storage_key, size FROM drive_upload_parts WHERE upload_id = $2`, itemID, uploadID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM drive_uploads WHERE id = $1`, uploadID); err != nil {
			return err
		}
		v, err = get(ctx, tx, id, itemID)
		return err
	})
	return v, err
}

// CancelUpload drops an unfinished upload.
func (s *Service) CancelUpload(ctx context.Context, id *auth.Identity, uploadID uuid.UUID) error {
	var keys []string
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getUpload(ctx, tx, id, uploadID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM drive_upload_parts WHERE upload_id = $1 RETURNING storage_key`, uploadID)
		if err != nil {
			return err
		}
		if keys, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM drive_uploads WHERE id = $1`, uploadID)
		return err
	})
	if err == nil {
		s.deleteObjects(ctx, keys)
	}
	return err
}

// Attachments opens mail attachments for a user who can read them.
type Attachments interface {
	OpenAttachment(ctx context.Context, id *auth.Identity, in SaveAttachmentInput) (name, contentType string, size int64, rc io.ReadCloser, err error)
}

// SaveAttachmentInput saves a mail attachment to the drive, named by its
// id, or by its email and blob as JMAP gives them.
type SaveAttachmentInput struct {
	AttachmentID uuid.UUID  `json:"attachment_id,omitempty"`
	EmailID      uuid.UUID  `json:"email_id,omitempty"`
	BlobID       uuid.UUID  `json:"blob_id,omitempty"`
	ParentID     *uuid.UUID `json:"parent_id"`
	// Name defaults to the attachment's file name.
	Name string `json:"name,omitempty"`
}

// SaveAttachment copies a mail attachment into the drive.
func (s *Service) SaveAttachment(ctx context.Context, id *auth.Identity, from Attachments, in SaveAttachmentInput) (Item, error) {
	name, ctype, size, rc, err := from.OpenAttachment(ctx, id, in)
	if err != nil {
		return Item{}, err
	}
	defer rc.Close()
	if in.Name != "" {
		name = in.Name
	}
	if name == "" {
		name = "attachment"
	}
	if name, err = cleanName(name); err != nil {
		return Item{}, err
	}
	if size < 1 {
		return Item{}, apperr.Invalid("empty_attachment", "The attachment is empty.")
	}
	itemID := uuid.Must(uuid.NewV7())
	key := partKey(id.TenantID, itemID, 0)
	// Check the folder and the quota before copying.
	if err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := folder(ctx, tx, id, in.ParentID); err != nil {
			return err
		}
		return s.reserve(ctx, tx, id.TenantID, size)
	}); err != nil {
		return Item{}, err
	}
	if err := s.blobs.Put(ctx, key, io.LimitReader(rc, size), size); err != nil {
		return Item{}, err
	}
	var v Item
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		owner, err := folder(ctx, tx, id, in.ParentID)
		if err != nil {
			return err
		}
		if err := s.reserve(ctx, tx, id.TenantID, size); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, tenant_id, owner_id, parent_id, kind, name, size, content_type)
			VALUES ($1, $2, $3, $4, 'file', $5, $6, $7)`,
			itemID, id.TenantID, owner, in.ParentID, name, size, contentType(ctype, name)); err != nil {
			return nameErr(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO drive_file_parts (item_id, n, tenant_id, storage_key, size) VALUES ($1, 0, $2, $3, $4)`,
			itemID, id.TenantID, key, size); err != nil {
			return err
		}
		v, err = get(ctx, tx, id, itemID)
		return err
	})
	if err != nil {
		s.deleteObjects(ctx, []string{key})
	}
	return v, err
}

// cleanupArgs is the periodic job that purges old trash and abandoned
// uploads.
type cleanupArgs struct{}

func (cleanupArgs) Kind() string { return "drive.cleanup" }

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	svc *Service
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[cleanupArgs]) error {
	return w.svc.Cleanup(ctx)
}

// Register adds the drive's workers.
func (s *Service) Register(w *river.Workers) { river.AddWorker(w, &cleanupWorker{svc: s}) }

// Periodic is the hourly clean-up.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Cleanup deletes items in the trash for TrashFor and uploads left
// unfinished for AbandonAfter, in every workspace.
func (s *Service) Cleanup(ctx context.Context) error {
	var keys []string
	// Across workspaces: the pool's own role is not confined to a tenant.
	err := pgx.BeginFunc(ctx, s.store.Pool(), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM drive_items WHERE trashed_at < $1`, s.now().Add(-TrashFor))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if keys, err = deleteItems(ctx, tx, ids); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `
			WITH old AS (DELETE FROM drive_uploads WHERE created_at < $1 RETURNING id)
			SELECT p.storage_key FROM drive_upload_parts p WHERE p.upload_id IN (SELECT id FROM old)`, s.now().Add(-AbandonAfter))
		if err != nil {
			return err
		}
		more, err := pgx.CollectRows(rows, pgx.RowTo[string])
		keys = append(keys, more...)
		return err
	})
	if err == nil {
		s.deleteObjects(ctx, keys)
	}
	return err
}
