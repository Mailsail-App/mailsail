package drive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// partsReader reads a file's parts in order and can seek, for range
// requests. Parts are opened one at a time.
type partsReader struct {
	ctx   context.Context
	blobs storage.Store
	keys  []string
	sizes []int64
	total int64
	pos   int64
	cur   io.ReadCloser
	// curPart and curOff are where cur is positioned.
	curPart int
	curOff  int64
}

func (r *partsReader) Read(p []byte) (int, error) {
	if r.pos >= r.total {
		return 0, io.EOF
	}
	// Find the part that holds pos.
	part, off := 0, r.pos
	for off >= r.sizes[part] {
		off -= r.sizes[part]
		part++
	}
	if r.cur == nil || r.curPart != part || r.curOff != off {
		r.closeCur()
		rc, err := r.blobs.Get(r.ctx, r.keys[part])
		if err != nil {
			return 0, err
		}
		if _, err := io.CopyN(io.Discard, rc, off); err != nil {
			rc.Close()
			return 0, err
		}
		r.cur, r.curPart, r.curOff = rc, part, off
	}
	if left := r.sizes[part] - off; int64(len(p)) > left {
		p = p[:left]
	}
	n, err := r.cur.Read(p)
	r.pos += int64(n)
	r.curOff += int64(n)
	if errors.Is(err, io.EOF) {
		if r.curOff < r.sizes[part] {
			return n, io.ErrUnexpectedEOF
		}
		err = nil
	}
	if r.curOff == r.sizes[part] {
		r.closeCur()
	}
	return n, err
}

func (r *partsReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.pos
	case io.SeekEnd:
		offset += r.total
	}
	if offset < 0 {
		return 0, errors.New("drive: negative position")
	}
	r.pos = offset
	return offset, nil
}

func (r *partsReader) closeCur() {
	if r.cur != nil {
		r.cur.Close()
		r.cur = nil
	}
}

func (r *partsReader) Close() error { r.closeCur(); return nil }

// fileParts returns the objects that hold a file, in order.
func fileParts(ctx context.Context, tx pgx.Tx, itemID uuid.UUID) ([]string, []int64, error) {
	rows, err := tx.Query(ctx, `SELECT storage_key, size FROM drive_file_parts WHERE item_id = $1 ORDER BY n`, itemID)
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	var sizes []int64
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			return nil, nil, err
		}
		keys, sizes = append(keys, k), append(sizes, n)
	}
	return keys, sizes, rows.Err()
}

// safeInline are types a browser may show in place. Anything else is
// served as a download, so a stored HTML or SVG file never runs on the
// server's origin.
var safeInline = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"application/pdf": true, "text/plain": true, "video/mp4": true, "audio/mpeg": true,
}

// serve writes a file, honouring range requests.
func (s *Service) serve(w http.ResponseWriter, r *http.Request, it Item, keys []string, sizes []int64) {
	pr := &partsReader{ctx: r.Context(), blobs: s.blobs, keys: keys, sizes: sizes, total: it.Size}
	defer pr.Close()
	ctype := it.ContentType
	disposition := "attachment"
	if safeInline[ctype] && r.URL.Query().Get("inline") == "1" {
		disposition = "inline"
	} else if !safeInline[ctype] {
		ctype = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": it.Name}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", it.UpdatedAt, pr)
}

// Download writes one of the user's files.
func (s *Service) Download(w http.ResponseWriter, r *http.Request, id *auth.Identity, itemID uuid.UUID) error {
	var it Item
	var keys []string
	var sizes []int64
	err := s.store.TenantTx(r.Context(), id.TenantID, func(tx pgx.Tx) (err error) {
		if it, err = live(r.Context(), tx, id, itemID); err != nil {
			return err
		}
		if it.Kind != KindFile {
			return apperr.Invalid("not_a_file", "Folders cannot be downloaded.")
		}
		keys, sizes, err = fileParts(r.Context(), tx, itemID)
		return err
	})
	if err != nil {
		return err
	}
	s.serve(w, r, it, keys, sizes)
	return nil
}

// Share is a link to a file or folder.
type Share struct {
	ID          uuid.UUID  `json:"id"`
	ItemID      uuid.UUID  `json:"item_id"`
	HasPassword bool       `json:"has_password"`
	ExpiresAt   *time.Time `json:"expires_at"`
	Expired     bool       `json:"expired"`
	CreatedAt   time.Time  `json:"created_at"`
}

// ShareCreated is a new link; Token is shown only now.
type ShareCreated struct {
	Share
	Token string `json:"token"`
}

// ShareInput makes a link.
type ShareInput struct {
	// Password, when set, must be entered to open the link.
	Password  string     `json:"password,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func (s *Service) scanShare(r pgx.CollectableRow) (Share, error) {
	var v Share
	err := r.Scan(&v.ID, &v.ItemID, &v.HasPassword, &v.ExpiresAt, &v.CreatedAt)
	v.Expired = v.ExpiresAt != nil && !v.ExpiresAt.After(s.now())
	return v, err
}

const shareColumns = `id, item_id, password_hash IS NOT NULL, expires_at, created_at`

// CreateShare makes a link to one of the user's items.
func (s *Service) CreateShare(ctx context.Context, id *auth.Identity, itemID uuid.UUID, in ShareInput) (ShareCreated, error) {
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.now()) {
		return ShareCreated{}, apperr.Invalid("invalid_expiry", "Choose an expiry time in the future.")
	}
	if err := s.checkLinks(ctx, id.TenantID); err != nil {
		return ShareCreated{}, err
	}
	var hash *string
	if in.Password != "" {
		if len(in.Password) > 256 {
			return ShareCreated{}, apperr.Invalid("invalid_password", "The password is too long.")
		}
		h, err := auth.HashPassword(in.Password)
		if err != nil {
			return ShareCreated{}, err
		}
		hash = &h
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return ShareCreated{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	var out ShareCreated
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := owned(ctx, tx, id, itemID); err != nil {
			return err
		}
		if trashed, err := inTrash(ctx, tx, itemID); err != nil || trashed {
			return errors.Join(err, apperr.ErrNotFound)
		}
		shareID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_shares (id, tenant_id, item_id, token_hash, password_hash, expires_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			shareID, id.TenantID, itemID, hashToken(token), hash, in.ExpiresAt, id.UserID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+shareColumns+` FROM drive_shares WHERE id = $1`, shareID)
		if err != nil {
			return err
		}
		out.Share, err = pgx.CollectExactlyOneRow(rows, s.scanShare)
		return err
	})
	out.Token = token
	return out, err
}

// Shares lists the links to one of the user's items.
func (s *Service) Shares(ctx context.Context, id *auth.Identity, itemID uuid.UUID) ([]Share, error) {
	var out []Share
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := owned(ctx, tx, id, itemID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+shareColumns+` FROM drive_shares WHERE item_id = $1 ORDER BY created_at`, itemID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, s.scanShare)
		return err
	})
	return out, err
}

// DeleteShare turns a link off.
func (s *Service) DeleteShare(ctx context.Context, id *auth.Identity, shareID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM drive_shares sh USING drive_items i
			WHERE sh.id = $1 AND i.id = sh.item_id AND i.owner_id = $2`, shareID, id.UserID)
		if err == nil && tag.RowsAffected() == 0 {
			err = apperr.ErrNotFound
		}
		return err
	})
}

// link is a share link as an anonymous visitor reaches it.
type link struct {
	id, tenantID uuid.UUID
	item         Item
	passwordHash *string
}

// open resolves a link token. Links that expired, were turned off, or
// whose item is in the trash are not found.
func (s *Service) open(ctx context.Context, token string) (link, error) {
	if token == "" || len(token) > 64 {
		return link{}, apperr.ErrNotFound
	}
	var l link
	// Across workspaces: the token is all a visitor has.
	err := pgx.BeginFunc(ctx, s.store.Pool(), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, tenant_id, item_id, password_hash FROM drive_shares WHERE token_hash = $1 AND (expires_at IS NULL OR expires_at > $2)`,
			hashToken(token), s.now()).Scan(&l.id, &l.tenantID, &l.item.ID, &l.passwordHash)
	})
	if err != nil {
		return link{}, apperr.From(err)
	}
	// While the workspace does not allow links, they are not found.
	if err := s.checkLinks(ctx, l.tenantID); errors.Is(err, errLinksOff) {
		return link{}, apperr.ErrNotFound
	} else if err != nil {
		return link{}, err
	}
	err = s.store.TenantTx(ctx, l.tenantID, func(tx pgx.Tx) error {
		items, err := queryItems(ctx, tx, `i.id = $1`, l.item.ID)
		if err != nil || len(items) == 0 {
			return errors.Join(err, apperr.ErrNotFound)
		}
		l.item = items[0]
		if trashed, err := inTrash(ctx, tx, l.item.ID); err != nil || trashed {
			return errors.Join(err, apperr.ErrNotFound)
		}
		return nil
	})
	return l, err
}

// accessFor is how long an unlocked password-protected link stays open.
const accessFor = 12 * time.Hour

const accessPurpose = "drive-share-access"

// accessKey proves that the visitor entered the link's password.
func (s *Service) accessKey(shareID uuid.UUID) (string, error) {
	plain := make([]byte, 16+8)
	copy(plain, shareID[:])
	binary.BigEndian.PutUint64(plain[16:], uint64(s.now().Add(accessFor).Unix()))
	sealed, err := s.box.Seal(plain, accessPurpose)
	return base64.RawURLEncoding.EncodeToString(sealed), err
}

func (s *Service) checkAccess(l link, key string) error {
	if l.passwordHash == nil {
		return nil
	}
	errLocked := apperr.New(http.StatusUnauthorized, "password_required", "Enter the link's password.")
	sealed, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil {
		return errLocked
	}
	plain, err := s.box.Open(sealed, accessPurpose)
	if err != nil || len(plain) != 24 || uuid.UUID(plain[:16]) != l.id ||
		time.Unix(int64(binary.BigEndian.Uint64(plain[16:])), 0).Before(s.now()) {
		return errLocked
	}
	return nil
}

// Shared is what a link shows a visitor.
type Shared struct {
	NeedsPassword bool `json:"needs_password"`
	// Item is the shared file or folder; hidden until the password is
	// entered.
	Item *Item `json:"item,omitempty"`
	// Folder is the folder being looked at, inside a shared folder.
	Folder *Item  `json:"folder,omitempty"`
	Path   []Item `json:"path,omitempty"`
	Items  []Item `json:"items,omitempty"`
}

// within checks that itemID is the shared item or inside it, and returns
// the path from the shared item down to it.
func within(ctx context.Context, tx pgx.Tx, root, itemID uuid.UUID) ([]Item, error) {
	items, err := queryItems(ctx, tx, `i.id = $1 AND i.trashed_at IS NULL`, itemID)
	if err != nil || len(items) == 0 {
		return nil, errors.Join(err, apperr.ErrNotFound)
	}
	path := []Item{items[0]}
	for cur := items[0]; cur.ID != root; {
		if cur.ParentID == nil {
			return nil, apperr.ErrNotFound
		}
		ps, err := queryItems(ctx, tx, `i.id = $1 AND i.trashed_at IS NULL`, *cur.ParentID)
		if err != nil || len(ps) == 0 {
			return nil, errors.Join(err, apperr.ErrNotFound)
		}
		cur = ps[0]
		path = append([]Item{cur}, path...)
	}
	return path, nil
}

// Visit shows a link: the file, or a folder's contents (folderID, inside
// a shared folder; nil for the shared folder itself).
func (s *Service) Visit(ctx context.Context, token, key string, folderID *uuid.UUID) (Shared, error) {
	l, err := s.open(ctx, token)
	if err != nil {
		return Shared{}, err
	}
	if err := s.checkAccess(l, key); err != nil {
		return Shared{NeedsPassword: true}, nil
	}
	out := Shared{Item: &l.item, NeedsPassword: false}
	if l.item.Kind != KindFolder {
		return out, nil
	}
	at := l.item.ID
	if folderID != nil {
		at = *folderID
	}
	err = s.store.TenantTx(ctx, l.tenantID, func(tx pgx.Tx) error {
		path, err := within(ctx, tx, l.item.ID, at)
		if err != nil {
			return err
		}
		f := path[len(path)-1]
		if f.Kind != KindFolder {
			return errNotFolder
		}
		out.Folder, out.Path = &f, path
		out.Items, err = queryItems(ctx, tx, `i.parent_id = $1 AND i.trashed_at IS NULL ORDER BY i.kind DESC, lower(i.name)`, f.ID)
		return err
	})
	return out, err
}

// Unlock checks a link's password and returns the key that opens it.
func (s *Service) Unlock(ctx context.Context, token, password, client string) (string, error) {
	l, err := s.open(ctx, token)
	if err != nil {
		return "", err
	}
	if l.passwordHash == nil {
		return s.accessKey(l.id)
	}
	limitKey := fmt.Sprintf("%s|%s", l.id, client)
	if s.unlocks.Exceeded(limitKey) {
		return "", apperr.New(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again later.")
	}
	ok, err := auth.VerifyPassword(*l.passwordHash, password)
	if err != nil {
		return "", err
	}
	if !ok {
		s.unlocks.Add(limitKey)
		return "", apperr.New(http.StatusUnauthorized, "wrong_password", "That password is not right.")
	}
	return s.accessKey(l.id)
}

// DownloadShared writes a shared file, or a file inside a shared folder.
func (s *Service) DownloadShared(w http.ResponseWriter, r *http.Request, token, key string, itemID *uuid.UUID) error {
	l, err := s.open(r.Context(), token)
	if err != nil {
		return err
	}
	if err := s.checkAccess(l, key); err != nil {
		return err
	}
	target := l.item.ID
	if itemID != nil {
		target = *itemID
	}
	var it Item
	var keys []string
	var sizes []int64
	err = s.store.TenantTx(r.Context(), l.tenantID, func(tx pgx.Tx) error {
		path, err := within(r.Context(), tx, l.item.ID, target)
		if err != nil {
			return err
		}
		if it = path[len(path)-1]; it.Kind != KindFile {
			return apperr.Invalid("not_a_file", "Folders cannot be downloaded.")
		}
		keys, sizes, err = fileParts(r.Context(), tx, it.ID)
		return err
	})
	if err != nil {
		return err
	}
	s.serve(w, r, it, keys, sizes)
	return nil
}
