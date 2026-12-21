// Package drive stores each user's files and folders: uploads in parts that
// resume after a dropped connection, a trash kept for 30 days, search by
// name, links that open a file or folder without signing in, and saving
// mail attachments.
package drive

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
)

const (
	// PartSize is the size of every uploaded part but the last.
	PartSize = 8 << 20
	// MaxFileSize is the largest file accepted.
	MaxFileSize = 5 << 30
	// TrashFor is how long deleted items stay in the trash.
	TrashFor = 30 * 24 * time.Hour
	// AbandonAfter is how long an unfinished upload is kept.
	AbandonAfter = 7 * 24 * time.Hour
)

// Kinds.
const (
	KindFolder = "folder"
	KindFile   = "file"
)

// Errors.
var (
	ErrNameTaken     = apperr.Conflict("name_taken", "Something with this name is already in the folder.")
	ErrQuotaExceeded = apperr.New(http.StatusRequestEntityTooLarge, "quota_exceeded", "Your workspace has used all its storage. Delete files or empty the trash to make room.")
	errNotFolder     = apperr.Invalid("not_a_folder", "Choose a folder.")
)

// Item is a file or folder.
type Item struct {
	ID          uuid.UUID  `json:"id"`
	ParentID    *uuid.UUID `json:"parent_id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Size        int64      `json:"size"`
	ContentType string     `json:"content_type"`
	Shared      bool       `json:"shared"`
	// SharedWith is how many people and groups the item itself is shared
	// with inside the workspace.
	SharedWith int        `json:"shared_with"`
	TrashedAt  *time.Time `json:"trashed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	// Role is what the caller may do: owner, editor or viewer.
	Role string `json:"role"`
	// Owner is set for someone else's item.
	Owner   *Person `json:"owner,omitempty"`
	ownerID uuid.UUID
}

// Person is the owner of an item shared with the caller.
type Person struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
}

// Roles.
const (
	RoleOwner  = "owner"
	RoleEditor = "editor"
	RoleViewer = "viewer"
)

// errViewOnly refuses changes to an item shared for viewing.
var errViewOnly = apperr.New(http.StatusForbidden, "view_only", "This is shared with you for viewing only.")

// Service runs the drive.
type Service struct {
	store  *db.Store
	blobs  storage.Store
	box    *secretbox.Box
	logger *slog.Logger
	now    func() time.Time
	// unlocks limits wrong share-link passwords per link and address.
	unlocks *auth.Limiter
	// linksAllowed tells whether a workspace allows public links.
	linksAllowed func(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// SetLinkPolicy makes public links follow the workspace's policy: while
// it does not allow them, none can be made and existing ones do not open.
func (s *Service) SetLinkPolicy(f func(ctx context.Context, tenantID uuid.UUID) (bool, error)) {
	s.linksAllowed = f
}

var errLinksOff = apperr.New(http.StatusForbidden, "links_off", "Your workspace does not allow sharing files by public link.")

func (s *Service) checkLinks(ctx context.Context, tenantID uuid.UUID) error {
	if s.linksAllowed == nil {
		return nil
	}
	ok, err := s.linksAllowed(ctx, tenantID)
	if err == nil && !ok {
		return errLinksOff
	}
	return err
}

// New returns the drive service.
func New(store *db.Store, blobs storage.Store, box *secretbox.Box, logger *slog.Logger) *Service {
	return &Service{store: store, blobs: blobs, box: box, logger: logger, now: time.Now,
		unlocks: auth.NewLimiter(10, 15*time.Minute)}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

const itemColumns = `i.id, i.parent_id, i.kind, i.name, i.size, i.content_type, i.trashed_at, i.created_at, i.updated_at, i.owner_id,
	EXISTS (SELECT 1 FROM drive_shares sh WHERE sh.item_id = i.id AND (sh.expires_at IS NULL OR sh.expires_at > now())),
	(SELECT count(*) FROM drive_grants dg WHERE dg.item_id = i.id)::int`

func scanItem(r pgx.CollectableRow) (Item, error) {
	var v Item
	return v, r.Scan(&v.ID, &v.ParentID, &v.Kind, &v.Name, &v.Size, &v.ContentType, &v.TrashedAt, &v.CreatedAt, &v.UpdatedAt, &v.ownerID, &v.Shared, &v.SharedWith)
}

func queryItems(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Item, error) {
	rows, err := tx.Query(ctx, `SELECT `+itemColumns+` FROM drive_items i WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanItem)
}

// owned returns one of the user's own items, in the trash or not.
func owned(ctx context.Context, tx pgx.Tx, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	items, err := queryItems(ctx, tx, `i.id = $1 AND i.owner_id = $2`, itemID, id.UserID)
	if err != nil {
		return Item{}, err
	}
	if len(items) == 0 {
		return Item{}, apperr.ErrNotFound
	}
	items[0].Role = RoleOwner
	return items[0], nil
}

// grantedRole is the best role granted to the user, or a group of theirs,
// on the item or a folder above it; "" for none.
func grantedRole(ctx context.Context, tx pgx.Tx, userID, itemID uuid.UUID) (string, error) {
	var best int
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.parent_id FROM drive_items d JOIN up ON d.id = up.parent_id
		)
		SELECT COALESCE(max(CASE g.role WHEN 'editor' THEN 2 ELSE 1 END), 0) FROM drive_grants g
		WHERE g.item_id IN (SELECT id FROM up)
		  AND (g.user_id = $2 OR g.group_id IN (SELECT group_id FROM group_members WHERE user_id = $2))`, itemID, userID).Scan(&best)
	switch best {
	case 2:
		return RoleEditor, err
	case 1:
		return RoleViewer, err
	}
	return "", err
}

// withOwner fills in the owner of an item that is not the caller's.
func withOwner(ctx context.Context, tx pgx.Tx, v *Item) error {
	p := Person{ID: v.ownerID}
	if err := tx.QueryRow(ctx, `SELECT email, display_name FROM users WHERE id = $1`, v.ownerID).Scan(&p.Email, &p.DisplayName); err != nil {
		return err
	}
	v.Owner = &p
	return nil
}

// get returns an item the user owns (in the trash or not), or one shared
// with them, or inside a folder shared with them (not in the trash), with
// their role on it.
func get(ctx context.Context, tx pgx.Tx, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	items, err := queryItems(ctx, tx, `i.id = $1`, itemID)
	if err != nil {
		return Item{}, err
	}
	if len(items) == 0 {
		return Item{}, apperr.ErrNotFound
	}
	v := items[0]
	if v.ownerID == id.UserID {
		v.Role = RoleOwner
		return v, nil
	}
	if v.Role, err = grantedRole(ctx, tx, id.UserID, itemID); err != nil {
		return Item{}, err
	}
	if v.Role == "" {
		return Item{}, apperr.ErrNotFound
	}
	if trashed, err := inTrash(ctx, tx, itemID); err != nil || trashed {
		return Item{}, errors.Join(err, apperr.ErrNotFound)
	}
	return v, withOwner(ctx, tx, &v)
}

// inTrash reports whether the item or a folder it is in was deleted.
func inTrash(ctx context.Context, tx pgx.Tx, itemID uuid.UUID) (bool, error) {
	var trashed bool
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, trashed_at FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.parent_id, d.trashed_at FROM drive_items d JOIN up ON d.id = up.parent_id
		)
		SELECT COALESCE(bool_or(trashed_at IS NOT NULL), false) FROM up`, itemID).Scan(&trashed)
	return trashed, err
}

// live returns an item the user can reach that is not in the trash.
func live(ctx context.Context, tx pgx.Tx, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	v, err := get(ctx, tx, id, itemID)
	if err != nil {
		return Item{}, err
	}
	if trashed, err := inTrash(ctx, tx, itemID); err != nil || trashed {
		return Item{}, errors.Join(err, apperr.ErrNotFound)
	}
	return v, nil
}

// editable fails unless the user may change the item.
func editable(v Item) error {
	if v.Role == RoleOwner || v.Role == RoleEditor {
		return nil
	}
	return errViewOnly
}

// folder checks that parentID (nil for the top of the user's drive) is a
// live folder the user may add to, and returns whose drive it is in:
// what is added there belongs to that person.
func folder(ctx context.Context, tx pgx.Tx, id *auth.Identity, parentID *uuid.UUID) (uuid.UUID, error) {
	if parentID == nil {
		return id.UserID, nil
	}
	f, err := live(ctx, tx, id, *parentID)
	if err != nil {
		return uuid.Nil, err
	}
	if f.Kind != KindFolder {
		return uuid.Nil, errNotFolder
	}
	if err := editable(f); err != nil {
		return uuid.Nil, err
	}
	return f.ownerID, nil
}

// cleanName validates a file or folder name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 255 || name == "." || name == ".." || strings.ContainsFunc(name, func(r rune) bool { return r == '/' || r < 0x20 }) {
		return "", apperr.Invalid("invalid_item_name", "Names are 1 to 255 characters, without slashes.")
	}
	return name, nil
}

// contentType is the type to store for a file: the one given, or one
// guessed from the name.
func contentType(given, name string) string {
	if t, _, err := mime.ParseMediaType(given); err == nil && given != "" {
		return t
	}
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" {
		if mt, _, err := mime.ParseMediaType(t); err == nil {
			return mt
		}
	}
	return "application/octet-stream"
}

// Listing is a folder's contents and where it is.
type Listing struct {
	Folder *Item `json:"folder"`
	// Path runs from the top folder down to Folder.
	Path  []Item `json:"path"`
	Items []Item `json:"items"`
}

// List returns what a folder holds (parentID nil: the top of the drive).
func (s *Service) List(ctx context.Context, id *auth.Identity, parentID *uuid.UUID) (Listing, error) {
	out := Listing{Path: []Item{}}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		if parentID != nil {
			f, err := live(ctx, tx, id, *parentID)
			if err != nil {
				return err
			}
			if f.Kind != KindFolder {
				return errNotFolder
			}
			out.Folder = &f
			if out.Path, err = ancestors(ctx, tx, id, f); err != nil {
				return err
			}
			// What a folder holds belongs to the folder's owner.
			out.Items, err = queryItems(ctx, tx, `i.owner_id = $1 AND i.parent_id = $2 AND i.trashed_at IS NULL ORDER BY i.kind DESC, lower(i.name)`, f.ownerID, *parentID)
			for i := range out.Items {
				out.Items[i].Role, out.Items[i].Owner = f.Role, f.Owner
			}
			return err
		}
		out.Items, err = queryItems(ctx, tx, `i.owner_id = $1 AND i.parent_id IS NULL AND i.trashed_at IS NULL ORDER BY i.kind DESC, lower(i.name)`, id.UserID)
		for i := range out.Items {
			out.Items[i].Role = RoleOwner
		}
		return err
	})
	return out, err
}

// ancestors returns the folders above f that the user can reach, and f
// itself, top first. For a folder shared with them, the path starts at
// the folder that was shared.
func ancestors(ctx context.Context, tx pgx.Tx, id *auth.Identity, f Item) ([]Item, error) {
	path := []Item{f}
	for cur := f; cur.ParentID != nil; {
		p, err := get(ctx, tx, id, *cur.ParentID)
		if errors.Is(err, apperr.ErrNotFound) && f.Role != RoleOwner {
			break
		}
		if err != nil {
			return nil, err
		}
		path = append([]Item{p}, path...)
		cur = p
	}
	return path, nil
}

// Get returns one item that is not in the trash.
func (s *Service) Get(ctx context.Context, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	var v Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		v, err = live(ctx, tx, id, itemID)
		return err
	})
	return v, err
}

// FolderInput makes a folder.
type FolderInput struct {
	ParentID *uuid.UUID `json:"parent_id"`
	Name     string     `json:"name"`
}

// CreateFolder makes a folder.
func (s *Service) CreateFolder(ctx context.Context, id *auth.Identity, in FolderInput) (Item, error) {
	name, err := cleanName(in.Name)
	if err != nil {
		return Item{}, err
	}
	var v Item
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		owner, err := folder(ctx, tx, id, in.ParentID)
		if err != nil {
			return err
		}
		itemID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, tenant_id, owner_id, parent_id, kind, name) VALUES ($1, $2, $3, $4, 'folder', $5)`,
			itemID, id.TenantID, owner, in.ParentID, name); err != nil {
			return nameErr(err)
		}
		v, err = get(ctx, tx, id, itemID)
		return err
	})
	return v, err
}

func nameErr(err error) error {
	if apperr.IsUniqueViolation(err, "drive_items_name_key") {
		return ErrNameTaken
	}
	return err
}

// UpdateInput renames or moves an item. ParentID moves it; MoveToTop
// moves it to the top of the drive.
type UpdateInput struct {
	Name      *string    `json:"name,omitempty"`
	ParentID  *uuid.UUID `json:"parent_id,omitempty"`
	MoveToTop bool       `json:"move_to_top,omitempty"`
}

// Update renames or moves an item.
func (s *Service) Update(ctx context.Context, id *auth.Identity, itemID uuid.UUID, in UpdateInput) (Item, error) {
	var v Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := live(ctx, tx, id, itemID)
		if err != nil {
			return err
		}
		if err := editable(cur); err != nil {
			return err
		}
		name, parent := cur.Name, cur.ParentID
		if in.Name != nil {
			if name, err = cleanName(*in.Name); err != nil {
				return err
			}
		}
		if in.MoveToTop {
			// Only to the top of the owner's own drive.
			if cur.Role != RoleOwner {
				return errViewOnly
			}
			parent = nil
		} else if in.ParentID != nil {
			owner, err := folder(ctx, tx, id, in.ParentID)
			if err != nil {
				return err
			}
			if owner != cur.ownerID {
				return apperr.Invalid("invalid_move", "Items cannot move into someone else's drive. Copy them instead.")
			}
			var cycle bool
			// A folder cannot go into itself or into a folder inside it.
			if err := tx.QueryRow(ctx, `
				WITH RECURSIVE up AS (
					SELECT id, parent_id FROM drive_items WHERE id = $1
					UNION ALL
					SELECT d.id, d.parent_id FROM drive_items d JOIN up ON d.id = up.parent_id
				)
				SELECT EXISTS (SELECT 1 FROM up WHERE id = $2)`, *in.ParentID, itemID).Scan(&cycle); err != nil {
				return err
			}
			if cycle {
				return apperr.Invalid("invalid_move", "A folder cannot go inside itself.")
			}
			parent = in.ParentID
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_items SET name = $2, parent_id = $3, updated_at = now() WHERE id = $1`, itemID, name, parent); err != nil {
			return nameErr(err)
		}
		v, err = get(ctx, tx, id, itemID)
		return err
	})
	return v, err
}

// Trash moves an item, and what it contains, to the trash.
func (s *Service) Trash(ctx context.Context, id *auth.Identity, itemID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := live(ctx, tx, id, itemID)
		if err != nil {
			return err
		}
		if err := editable(cur); err != nil {
			return err
		}
		// In the owner's trash, which only they can empty.
		_, err = tx.Exec(ctx, `UPDATE drive_items SET trashed_at = $2 WHERE id = $1`, itemID, s.now())
		return err
	})
}

// TrashList returns the items the user deleted, newest first.
func (s *Service) TrashList(ctx context.Context, id *auth.Identity) ([]Item, error) {
	var out []Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		out, err = queryItems(ctx, tx, `i.owner_id = $1 AND i.trashed_at IS NOT NULL ORDER BY i.trashed_at DESC`, id.UserID)
		for i := range out {
			out[i].Role = RoleOwner
		}
		return err
	})
	return out, err
}

// Restore takes an item out of the trash, back into its folder, or to the
// top of the drive if that folder is gone or in the trash itself.
func (s *Service) Restore(ctx context.Context, id *auth.Identity, itemID uuid.UUID) (Item, error) {
	var v Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := owned(ctx, tx, id, itemID)
		if err != nil {
			return err
		}
		if cur.TrashedAt == nil {
			return apperr.ErrNotFound
		}
		parent := cur.ParentID
		if parent != nil {
			if trashed, err := inTrash(ctx, tx, *parent); err != nil {
				return err
			} else if trashed {
				parent = nil
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_items SET trashed_at = NULL, parent_id = $2, updated_at = now() WHERE id = $1`, itemID, parent); err != nil {
			return nameErr(err)
		}
		v, err = get(ctx, tx, id, itemID)
		return err
	})
	return v, err
}

// DeleteForever deletes an item in the trash and what it contains.
func (s *Service) DeleteForever(ctx context.Context, id *auth.Identity, itemID uuid.UUID) error {
	var keys []string
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := owned(ctx, tx, id, itemID)
		if err != nil {
			return err
		}
		if cur.TrashedAt == nil {
			return apperr.Conflict("not_in_trash", "Move the item to the trash first.")
		}
		keys, err = deleteItems(ctx, tx, []uuid.UUID{itemID})
		return err
	})
	if err == nil {
		s.deleteObjects(ctx, keys)
	}
	return err
}

// EmptyTrash deletes everything in the user's trash.
func (s *Service) EmptyTrash(ctx context.Context, id *auth.Identity) error {
	var keys []string
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM drive_items WHERE owner_id = $1 AND trashed_at IS NOT NULL`, id.UserID)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		keys, err = deleteItems(ctx, tx, ids)
		return err
	})
	if err == nil {
		s.deleteObjects(ctx, keys)
	}
	return err
}

// deleteItems deletes items and everything inside them, and returns the
// objects that held their content.
func deleteItems(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE down AS (
			SELECT id FROM drive_items WHERE id = ANY($1)
			UNION ALL
			SELECT d.id FROM drive_items d JOIN down ON d.parent_id = down.id
		)
		SELECT p.storage_key FROM drive_file_parts p WHERE p.item_id IN (SELECT id FROM down)`, ids)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM drive_items WHERE id = ANY($1)`, ids)
	return keys, err
}

// deleteObjects removes stored objects; a failure only leaves garbage.
func (s *Service) deleteObjects(ctx context.Context, keys []string) {
	for _, k := range keys {
		if err := s.blobs.Delete(ctx, k); err != nil {
			s.logger.Warn("drive: delete object", "err", err)
		}
	}
}

// Search finds the user's files and folders whose name contains q,
// outside the trash.
func (s *Service) Search(ctx context.Context, id *auth.Identity, q string) ([]Item, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Item{}, nil
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
	var out []Item
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		// The user's own drive, and what is shared with them.
		rows, err := tx.Query(ctx, `
			WITH RECURSIVE live AS (
				SELECT id FROM drive_items WHERE owner_id = $1 AND parent_id IS NULL AND trashed_at IS NULL
				UNION
				SELECT g.item_id FROM drive_grants g JOIN drive_items d ON d.id = g.item_id AND d.trashed_at IS NULL
				WHERE g.user_id = $1 OR g.group_id IN (SELECT group_id FROM group_members WHERE user_id = $1)
				UNION
				SELECT d.id FROM drive_items d JOIN live ON d.parent_id = live.id WHERE d.trashed_at IS NULL
			)
			SELECT `+itemColumns+` FROM drive_items i
			WHERE i.id IN (SELECT id FROM live) AND i.name ILIKE $2
			ORDER BY i.kind DESC, lower(i.name) LIMIT 100`, id.UserID, pattern)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, scanItem)
		if err != nil {
			return err
		}
		out = []Item{}
		for _, v := range found {
			if v.ownerID == id.UserID {
				v.Role = RoleOwner
				out = append(out, v)
				continue
			}
			// Shared: skip what is in the owner's trash.
			full, err := get(ctx, tx, id, v.ID)
			if errors.Is(err, apperr.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, full)
		}
		return nil
	})
	return out, err
}

// Usage is the workspace's storage: mail, files and unfinished uploads.
type Usage struct {
	Used  int64  `json:"used"`
	Limit *int64 `json:"limit"`
	// Drive is what the user's own files take, the trash included.
	Drive int64 `json:"drive"`
}

// Usage returns the workspace's storage use and limit.
func (s *Service) Usage(ctx context.Context, id *auth.Identity) (Usage, error) {
	var u Usage
	var err error
	if u.Limit, err = s.storageLimit(ctx, id.TenantID); err != nil {
		return Usage{}, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		if u.Used, err = StorageUsed(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT COALESCE(sum(size), 0)::bigint FROM drive_items WHERE owner_id = $1 AND kind = 'file'`, id.UserID).Scan(&u.Drive)
	})
	return u, err
}

// StorageUsed returns what a workspace stores: mail, files, and the
// declared size of uploads in progress. It runs in the workspace's
// transaction.
func StorageUsed(ctx context.Context, tx pgx.Tx) (int64, error) {
	var used int64
	err := tx.QueryRow(ctx, `
		SELECT (SELECT COALESCE(sum(size), 0) FROM blobs)
		     + (SELECT COALESCE(sum(size), 0) FROM drive_file_parts)
		     + (SELECT COALESCE(sum(size), 0) FROM drive_uploads)`).Scan(&used)
	return used, err
}

// storageLimit is the workspace's storage limit; nil means none. Read
// outside the workspace's transaction: the application role cannot see
// the tenants table.
func (s *Service) storageLimit(ctx context.Context, tenantID uuid.UUID) (*int64, error) {
	var limit *int64
	err := s.store.Pool().QueryRow(ctx, `SELECT quota_storage_bytes FROM tenants WHERE id = $1`, tenantID).Scan(&limit)
	return limit, err
}

// reserve fails if adding size bytes would go over the workspace's limit.
func (s *Service) reserve(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, size int64) error {
	limit, err := s.storageLimit(ctx, tenantID)
	if err != nil || limit == nil {
		return err
	}
	// Serialise reservations in a workspace, so two uploads cannot both
	// take the last free space.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('drive-quota:' || $1::text, 0))`, tenantID); err != nil {
		return err
	}
	used, err := StorageUsed(ctx, tx)
	if err != nil {
		return err
	}
	if used+size > *limit {
		return ErrQuotaExceeded
	}
	return nil
}

func partCount(size int64) int { return int((size + PartSize - 1) / PartSize) }

func partKey(tenantID, uploadID uuid.UUID, n int) string {
	return fmt.Sprintf("drive/%s/%s/%06d", tenantID, uploadID, n)
}
