// Package importer copies mail into a mailbox from another provider: from
// an IMAP server, or from files uploaded in parts: .mbox, .eml, .ics,
// .vcf, or a .zip of them such as a Google Takeout archive, whose
// calendars, contacts and Drive files go to the mailbox owner's calendars,
// address book and drive. Imports run as background jobs that save how
// far they got as they go, so they resume after a restart; what is
// already there is never copied twice.
package importer

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/contacts"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/netguard"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/secretbox"
	"github.com/mailsail-app/mailsail/internal/storage"
)

const (
	// PartSize is the size of every uploaded part but the last.
	PartSize = 8 << 20
	// MaxUpload is the largest upload accepted, all its files together.
	MaxUpload = 200 << 30
	// MaxFiles is the most files one upload may hold.
	MaxFiles = 1000
	// MaxMessageBytes is the largest message copied; larger ones are
	// counted as failed.
	MaxMessageBytes = 50 << 20
	// AbandonAfter is how long an unfinished upload is kept.
	AbandonAfter = 7 * 24 * time.Hour

	passwordPurpose = "mail-import-imap-password"
)

// Statuses.
const (
	StatusUploading = "uploading"
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
)

// Service runs mail imports.
type Service struct {
	store  *db.Store
	blobs  storage.Store
	box    *secretbox.Box
	logger *slog.Logger
	queue  *queue.Client
	now    func() time.Time
	// dial connects to IMAP servers: public addresses only, unless a test
	// replaced it.
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	tlsRoots *x509.CertPool
	// runFor is how long one job run works before it yields.
	runFor time.Duration
	// Where a Takeout archive's calendars, contacts and Drive files go;
	// nil skips them.
	cals  *calendar.Service
	cards *contacts.Service
	drive *drive.Service
}

// SetTargets sets the services that take a Takeout archive's calendars,
// contacts and Drive files.
func (s *Service) SetTargets(cals *calendar.Service, cards *contacts.Service, files *drive.Service) {
	s.cals, s.cards, s.drive = cals, cards, files
}

// New returns the import service.
func New(store *db.Store, blobs storage.Store, box *secretbox.Box, logger *slog.Logger) *Service {
	return &Service{
		store: store, blobs: blobs, box: box, logger: logger, now: time.Now,
		dial:   netguard.Dialer(15 * time.Second).DialContext,
		runFor: 2 * time.Minute,
	}
}

// SetQueue sets the queue imports run on.
func (s *Service) SetQueue(q *queue.Client) { s.queue = q }

// SetIMAPDialer replaces how IMAP servers are reached and which CAs are
// trusted (tests: a local server with its own certificate).
func (s *Service) SetIMAPDialer(dial func(ctx context.Context, network, addr string) (net.Conn, error), roots *x509.CertPool) {
	s.dial, s.tlsRoots = dial, roots
}

// SetRunFor sets how long one run works before yielding (tests).
func (s *Service) SetRunFor(d time.Duration) { s.runFor = d }

// Import is an import as the API shows it.
type Import struct {
	ID             uuid.UUID `json:"id"`
	MailboxID      uuid.UUID `json:"mailbox_id"`
	MailboxAddress string    `json:"mailbox_address"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	Filename       string    `json:"filename,omitempty"`
	UploadSize     int64     `json:"upload_size,omitempty"`
	PartSize       int64     `json:"part_size,omitempty"`
	// NextPart is the first part not uploaded yet; Uploaded is the bytes
	// received so far.
	NextPart     int    `json:"next_part"`
	Uploaded     int64  `json:"uploaded"`
	IMAPHost     string `json:"imap_host,omitempty"`
	IMAPUsername string `json:"imap_username,omitempty"`
	Total        int    `json:"total"`
	Imported     int    `json:"imported"`
	Skipped      int    `json:"skipped"`
	Failed       int    `json:"failed"`
	BytesDone    int64  `json:"bytes_done"`
	// Files are an upload's files, in the order they are sent; empty for
	// an upload of one file, named Filename.
	Files []UploadFile `json:"files,omitempty"`
	// Counts are what an upload brought besides mail (Total, Imported,
	// Skipped and Failed count mail).
	Counts     Counts     `json:"counts"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// UploadFile is one file of an upload.
type UploadFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Tally counts one kind of item.
type Tally struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
}

// Counts are an import's calendar events, contacts and Drive files.
type Counts struct {
	Events   Tally `json:"events"`
	Contacts Tally `json:"contacts"`
	Files    Tally `json:"files"`
}

const selectImport = `
	SELECT i.id, i.mailbox_id, b.address, i.kind, i.status, i.filename, i.upload_size, i.imap_host, i.imap_username,
	       i.total, i.imported, i.skipped, i.failed, i.bytes_done, i.error, i.created_at, i.started_at, i.finished_at,
	       i.files, i.counts,
	       coalesce((SELECT sum(size) FROM mail_import_parts p WHERE p.import_id = i.id), 0),
	       coalesce((SELECT min(g) FROM generate_series(0, (SELECT count(*) FROM mail_import_parts p WHERE p.import_id = i.id)::int) g
	                 WHERE NOT EXISTS (SELECT 1 FROM mail_import_parts p WHERE p.import_id = i.id AND p.n = g)), 0)
	FROM mail_imports i JOIN mailboxes b ON b.id = i.mailbox_id`

func scanImport(row pgx.Row) (Import, error) {
	var v Import
	err := row.Scan(&v.ID, &v.MailboxID, &v.MailboxAddress, &v.Kind, &v.Status, &v.Filename, &v.UploadSize, &v.IMAPHost, &v.IMAPUsername,
		&v.Total, &v.Imported, &v.Skipped, &v.Failed, &v.BytesDone, &v.Error, &v.CreatedAt, &v.StartedAt, &v.FinishedAt,
		&v.Files, &v.Counts, &v.Uploaded, &v.NextPart)
	if v.Kind == "mbox" {
		v.PartSize = PartSize
	}
	return v, err
}

// visible is the condition for imports the caller may see: all of the
// workspace's for admins; otherwise those they started or that write
// into a mailbox they may write to.
func visible(id *auth.Identity) (string, []any) {
	if id.IsAdmin() {
		return "TRUE", nil
	}
	return `(i.created_by = $1 OR EXISTS (SELECT 1 FROM mailbox_members m WHERE m.mailbox_id = i.mailbox_id AND m.user_id = $1 AND m.permission <> 'read'))`,
		[]any{id.UserID}
}

// List returns the imports the caller may see, newest first.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]Import, error) {
	out := []Import{}
	cond, args := visible(id)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectImport+" WHERE "+cond+" ORDER BY i.created_at DESC LIMIT 100", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v, err := scanImport(rows)
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

// Get returns one import.
func (s *Service) Get(ctx context.Context, id *auth.Identity, importID uuid.UUID) (Import, error) {
	var v Import
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		v, err = s.get(ctx, tx, id, importID)
		return err
	})
	return v, err
}

func (s *Service) get(ctx context.Context, tx pgx.Tx, id *auth.Identity, importID uuid.UUID) (Import, error) {
	cond, args := visible(id)
	args = append(args, importID)
	v, err := scanImport(tx.QueryRow(ctx, selectImport+" WHERE "+cond+fmt.Sprintf(" AND i.id = $%d", len(args)), args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, apperr.ErrNotFound
	}
	return v, err
}

// canWrite checks that the caller may import into the mailbox: admins
// into any of the workspace's, others into those they may write to.
func canWrite(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID) error {
	if id.ReadOnly() {
		return apperr.ErrForbidden
	}
	var perm string
	var err error
	if id.IsAdmin() {
		err = tx.QueryRow(ctx, `SELECT 'admin' FROM mailboxes WHERE id = $1`, mailboxID).Scan(&perm)
	} else {
		err = tx.QueryRow(ctx, `SELECT permission FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2`, mailboxID, id.UserID).Scan(&perm)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if perm == "read" {
		return apperr.ErrForbidden
	}
	return nil
}

var errBusy = apperr.Conflict("import_in_progress", "This mailbox already has an import that has not finished.")

// IMAPInput starts an import from an IMAP server.
type IMAPInput struct {
	MailboxID uuid.UUID `json:"mailbox_id"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	// Security is "tls" (port 993) or "starttls" (port 143).
	Security string `json:"security"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (in *IMAPInput) validate() error {
	in.Host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.Host)), ".")
	if in.Host == "" || len(in.Host) > 253 || strings.ContainsAny(in.Host, "/:@ \t") {
		return apperr.Invalid("invalid_imap_host", "Enter the server's host name, such as imap.gmail.com.")
	}
	switch in.Security {
	case "", "tls":
		in.Security = "tls"
		if in.Port == 0 {
			in.Port = 993
		}
	case "starttls":
		if in.Port == 0 {
			in.Port = 143
		}
	default:
		return apperr.Invalid("invalid_imap_security", "Choose TLS or STARTTLS; unencrypted connections are not allowed.")
	}
	if in.Port < 1 || in.Port > 65535 {
		return apperr.Invalid("invalid_imap_port", "Enter a port between 1 and 65535.")
	}
	if in.Username == "" || len(in.Username) > 320 || in.Password == "" || len(in.Password) > 1024 {
		return apperr.Invalid("invalid_imap_credentials", "Enter the user name and password for the old server.")
	}
	return nil
}

// StartIMAP checks that the server accepts the credentials, then queues
// the import.
func (s *Service) StartIMAP(ctx context.Context, id *auth.Identity, in IMAPInput) (Import, error) {
	if err := in.validate(); err != nil {
		return Import{}, err
	}
	if err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error { return canWrite(ctx, tx, id, in.MailboxID) }); err != nil {
		return Import{}, err
	}
	src, err := s.connectIMAP(ctx, in.Host, in.Port, in.Security, in.Username, in.Password)
	if errors.Is(err, errLogin) {
		return Import{}, apperr.Invalid("imap_login_failed", "The server refused the user name or password. For Gmail, use an app password.")
	}
	if err != nil {
		return Import{}, apperr.Invalid("imap_connect_failed", "Could not connect to %s:%d: %s.", in.Host, in.Port, connectReason(err))
	}
	src.close()
	sealed, err := s.box.Seal([]byte(in.Password), passwordPurpose)
	if err != nil {
		return Import{}, err
	}
	return s.create(ctx, id, func(tx pgx.Tx, importID uuid.UUID) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO mail_imports (id, tenant_id, mailbox_id, created_by, kind, status, imap_host, imap_port, imap_security, imap_username, imap_password)
			VALUES ($1, $2, $3, $4, 'imap', 'queued', $5, $6, $7, $8, $9)`,
			importID, id.TenantID, in.MailboxID, id.UserID, in.Host, in.Port, in.Security, in.Username, sealed)
		if err != nil {
			return err
		}
		return s.enqueue(ctx, tx, id.TenantID, importID)
	})
}

// connectReason is a short, safe description of a connection failure.
func connectReason(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, netguard.ErrNotAllowed):
		return "the address is not on the public internet"
	case errors.As(err, &ne) && ne.Timeout():
		return "no answer"
	case strings.Contains(err.Error(), "tls") || strings.Contains(err.Error(), "certificate"):
		return "the TLS handshake failed"
	case strings.Contains(err.Error(), "no such host"):
		return "the host name does not resolve"
	default:
		return "the connection failed"
	}
}

// MboxInput announces an upload: one file (.mbox, .eml, .zip, .ics or
// .vcf) of Size bytes, or several sent one after the other as one stream
// of Size bytes, listed in Files.
type MboxInput struct {
	MailboxID uuid.UUID    `json:"mailbox_id"`
	Filename  string       `json:"filename"`
	Size      int64        `json:"size"`
	Files     []UploadFile `json:"files,omitempty"`
}

func validFilename(name string) bool {
	return name != "" && len(name) <= 255 && !strings.ContainsAny(name, "\x00\r\n")
}

// StartMbox creates an import that waits for the upload's parts.
func (s *Service) StartMbox(ctx context.Context, id *auth.Identity, in MboxInput) (Import, error) {
	in.Filename = strings.TrimSpace(in.Filename)
	if !validFilename(in.Filename) {
		return Import{}, apperr.Invalid("invalid_filename", "The file needs a name of at most 255 characters.")
	}
	if in.Size < 1 || in.Size > MaxUpload {
		return Import{}, apperr.Invalid("invalid_upload_size", "The upload must be between 1 byte and 200 GB.")
	}
	if len(in.Files) > MaxFiles {
		return Import{}, apperr.Invalid("too_many_files", "Upload at most %d files at once.", MaxFiles)
	}
	if len(in.Files) > 0 {
		var sum int64
		for i := range in.Files {
			f := &in.Files[i]
			f.Name = strings.TrimSpace(f.Name)
			if !validFilename(f.Name) || f.Size < 1 || f.Size > MaxUpload {
				return Import{}, apperr.Invalid("invalid_files", "Every file needs a name of at most 255 characters and at least one byte.")
			}
			sum += f.Size
		}
		if sum != in.Size {
			return Import{}, apperr.Invalid("invalid_files", "The files add up to %d bytes, not %d.", sum, in.Size)
		}
	} else {
		in.Files = []UploadFile{}
	}
	return s.create(ctx, id, func(tx pgx.Tx, importID uuid.UUID) error {
		if err := canWrite(ctx, tx, id, in.MailboxID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO mail_imports (id, tenant_id, mailbox_id, created_by, kind, status, filename, upload_size, files)
			VALUES ($1, $2, $3, $4, 'mbox', 'uploading', $5, $6, $7)`,
			importID, id.TenantID, in.MailboxID, id.UserID, in.Filename, in.Size, in.Files)
		return err
	})
}

func (s *Service) create(ctx context.Context, id *auth.Identity, insert func(tx pgx.Tx, importID uuid.UUID) error) (Import, error) {
	importID := uuid.Must(uuid.NewV7())
	var v Import
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := insert(tx, importID); err != nil {
			if apperr.IsUniqueViolation(err, "mail_imports_active_key") {
				return errBusy
			}
			return err
		}
		var err error
		v, err = s.get(ctx, tx, id, importID)
		return err
	})
	return v, err
}

func (s *Service) enqueue(ctx context.Context, tx pgx.Tx, tenantID, importID uuid.UUID) error {
	if s.queue == nil {
		return errors.New("importer: no queue")
	}
	// The queue's tables are not the application role's; switch back
	// afterwards, as the transaction goes on with tenant queries.
	if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
		return err
	}
	if _, err := s.queue.InsertTx(ctx, tx, RunArgs{TenantID: tenantID, ImportID: importID}, &river.InsertOpts{MaxAttempts: maxAttempts}); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "SET LOCAL ROLE "+db.AppRole)
	return err
}

func partCount(size int64) int { return int((size + PartSize - 1) / PartSize) }

func partKey(tenantID, importID uuid.UUID, n int) string {
	return fmt.Sprintf("imports/%s/%s/%06d", tenantID, importID, n)
}

// UploadPart stores part n of an mbox upload. Every part but the last is
// PartSize bytes; uploading a part again replaces it.
func (s *Service) UploadPart(ctx context.Context, id *auth.Identity, importID uuid.UUID, n int, body io.Reader) (Import, error) {
	var imp Import
	if err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var err error
		if imp, err = s.get(ctx, tx, id, importID); err != nil {
			return err
		}
		return canWrite(ctx, tx, id, imp.MailboxID)
	}); err != nil {
		return Import{}, err
	}
	if imp.Kind != "mbox" || imp.Status != StatusUploading {
		return Import{}, apperr.Conflict("import_not_uploading", "This import is not waiting for an upload.")
	}
	parts := partCount(imp.UploadSize)
	if n < 0 || n >= parts {
		return Import{}, apperr.Invalid("invalid_part", "The file has parts 0 to %d.", parts-1)
	}
	want := int64(PartSize)
	if n == parts-1 {
		want = imp.UploadSize - int64(n)*PartSize
	}
	data, err := io.ReadAll(io.LimitReader(body, want+1))
	if err != nil {
		return Import{}, apperr.Invalid("invalid_part", "The upload was cut off. Send the part again.")
	}
	if int64(len(data)) != want {
		return Import{}, apperr.Invalid("invalid_part", "Part %d must be %d bytes.", n, want)
	}
	key := partKey(id.TenantID, importID, n)
	if err := s.blobs.Put(ctx, key, bytes.NewReader(data), want); err != nil {
		return Import{}, err
	}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO mail_import_parts (import_id, n, tenant_id, storage_key, size)
			SELECT $1, $2, $3, $4, $5 FROM mail_imports WHERE id = $1 AND status = 'uploading'
			ON CONFLICT (import_id, n) DO UPDATE SET storage_key = EXCLUDED.storage_key, size = EXCLUDED.size`,
			importID, n, id.TenantID, key, want)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.Conflict("import_not_uploading", "This import is not waiting for an upload.")
		}
		imp, err = s.get(ctx, tx, id, importID)
		return err
	})
	return imp, err
}

// Finish queues an mbox import once every part is there.
func (s *Service) Finish(ctx context.Context, id *auth.Identity, importID uuid.UUID) (Import, error) {
	var v Import
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := s.get(ctx, tx, id, importID)
		if err != nil {
			return err
		}
		if err := canWrite(ctx, tx, id, cur.MailboxID); err != nil {
			return err
		}
		if cur.Kind != "mbox" || cur.Status != StatusUploading {
			return apperr.Conflict("import_not_uploading", "This import is not waiting for an upload.")
		}
		if cur.Uploaded != cur.UploadSize || cur.NextPart != partCount(cur.UploadSize) {
			return apperr.Conflict("upload_incomplete", "Part %d has not been uploaded yet.", cur.NextPart)
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_imports SET status = 'queued' WHERE id = $1`, importID); err != nil {
			return err
		}
		if err := s.enqueue(ctx, tx, id.TenantID, importID); err != nil {
			return err
		}
		v, err = s.get(ctx, tx, id, importID)
		return err
	})
	return v, err
}

// Cancel stops an unfinished import. Mail copied so far stays.
func (s *Service) Cancel(ctx context.Context, id *auth.Identity, importID uuid.UUID) (Import, error) {
	var v Import
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := s.get(ctx, tx, id, importID)
		if err != nil {
			return err
		}
		if err := canWrite(ctx, tx, id, cur.MailboxID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE mail_imports SET status = 'canceled', finished_at = now(), imap_password = NULL, lease_until = NULL
			WHERE id = $1 AND status IN ('uploading', 'queued', 'running')`, importID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.Conflict("import_finished", "This import has already finished.")
		}
		v, err = s.get(ctx, tx, id, importID)
		return err
	})
	if err == nil {
		s.dropParts(ctx, id.TenantID, importID)
	}
	return v, err
}

// Delete removes a finished import from the list.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, importID uuid.UUID) error {
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		cur, err := s.get(ctx, tx, id, importID)
		if err != nil {
			return err
		}
		if err := canWrite(ctx, tx, id, cur.MailboxID); err != nil {
			return err
		}
		if cur.Status == StatusUploading || cur.Status == StatusQueued || cur.Status == StatusRunning {
			return apperr.Conflict("import_unfinished", "Cancel the import before removing it.")
		}
		// Parts normally went when the import ended; make sure.
		s.dropParts(ctx, id.TenantID, importID)
		tag, err := tx.Exec(ctx, `DELETE FROM mail_imports WHERE id = $1 AND status IN ('done', 'failed', 'canceled')`, importID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.Conflict("import_unfinished", "Cancel the import before removing it.")
		}
		return nil
	})
	return err
}

// dropParts deletes an import's uploaded parts; the file is not kept once
// it is imported. Failures only leave garbage behind, so they are logged.
func (s *Service) dropParts(ctx context.Context, tenantID, importID uuid.UUID) {
	var keys []string
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM mail_import_parts WHERE import_id = $1 RETURNING storage_key`, importID)
		if err != nil {
			return err
		}
		keys, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		s.logger.Warn("import: drop parts", "import_id", importID, "error", err)
		return
	}
	for _, k := range keys {
		if err := s.blobs.Delete(ctx, k); err != nil {
			s.logger.Warn("import: delete part", "import_id", importID, "error", err)
		}
	}
}
