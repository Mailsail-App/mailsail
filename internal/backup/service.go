package backup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Service makes, keeps and restores backups of a self-hosted install from
// its admin pages: the same archive as `mailsail backup`, stored in the
// object store under backups/. It is for the whole install, so the API
// offers it only off a hosted (multi-tenant) one, and only to the owner.
type Service struct {
	pool      *pgxpool.Pool
	blobs     storage.Store
	queue     *queue.Client
	logger    *slog.Logger
	masterKey []byte
	version   string
	now       func() time.Time
	// TempDir is where archives are assembled before they are stored.
	TempDir string

	mu        sync.Mutex
	restoring bool
	// restored is closed when a restore this process started ends (tests).
	restored chan struct{}
}

// NewService creates the service.
func NewService(pool *pgxpool.Pool, blobs storage.Store, masterKey []byte, version string, logger *slog.Logger) *Service {
	return &Service{pool: pool, blobs: blobs, masterKey: masterKey, version: version, logger: logger, now: time.Now}
}

// SetQueue sets the queue backup jobs go to.
func (s *Service) SetQueue(c *queue.Client) { s.queue = c }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// SingleWorkspace reports whether the install has at most one workspace,
// the only kind whose admin pages may back up and restore all of it.
func (s *Service) SingleWorkspace(ctx context.Context) (bool, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&n)
	return n <= 1, err
}

// Backup is one archive in the list.
type Backup struct {
	ID     uuid.UUID `json:"id"`
	Status string    `json:"status"` // queued, running, done or failed
	// Origin is manual, scheduled or uploaded.
	Origin  string `json:"origin"`
	Size    int64  `json:"size"`
	Error   string `json:"error,omitempty"`
	Version string `json:"mailsail_version,omitempty"`
	// Restorable is false when this server cannot restore the archive;
	// Problem then says why: "schema" (another Mailsail version's
	// database) or "key" (another master key).
	Restorable  bool       `json:"restorable"`
	Problem     string     `json:"problem,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	TakenAt     *time.Time `json:"taken_at"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// Settings is the backup schedule.
type Settings struct {
	// Schedule is off, daily or weekly.
	Schedule string `json:"schedule"`
	// Keep is how many scheduled backups are kept; older ones are deleted.
	// Backups made by hand or uploaded stay until deleted.
	Keep int `json:"keep"`
	// NextRun is about when the next scheduled backup starts.
	NextRun *time.Time `json:"next_run"`
}

// RestoreRun is a restore started from the admin pages.
type RestoreRun struct {
	ID          uuid.UUID  `json:"id"`
	BackupID    uuid.UUID  `json:"backup_id"`
	Status      string     `json:"status"` // running, done or failed
	Error       string     `json:"error,omitempty"`
	RequestedBy string     `json:"requested_by"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// RestoreState is the latest restore, if any.
type RestoreState struct {
	Last *RestoreRun `json:"last"`
}

// Args is the job that makes a backup.
type Args struct {
	BackupID uuid.UUID `json:"backup_id"`
}

// Kind names the job.
func (Args) Kind() string { return "backup.build" }

// ObjectKey is where a backup is stored.
func ObjectKey(id uuid.UUID) string { return "backups/" + id.String() + ".tar.gz" }

const columns = `id, status, origin, size, error, mailsail_version, schema_version, key_check, taken_at, requested_by, created_at, finished_at`

func (s *Service) scan(row pgx.Row, schema int64) (Backup, error) {
	var b Backup
	var bschema int64
	var keyCheck string
	err := row.Scan(&b.ID, &b.Status, &b.Origin, &b.Size, &b.Error, &b.Version, &bschema, &keyCheck, &b.TakenAt, &b.RequestedBy, &b.CreatedAt, &b.FinishedAt)
	if err != nil {
		return b, err
	}
	if b.Status == "done" {
		switch {
		case bschema != schema:
			b.Problem = "schema"
		case keyCheck != KeyCheck(s.masterKey):
			b.Problem = "key"
		default:
			b.Restorable = true
		}
	}
	return b, nil
}

// List returns the backups, newest first.
func (s *Service) List(ctx context.Context) ([]Backup, error) {
	schema, err := schemaVersion(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM backups ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		b, err := s.scan(rows, schema)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Service) get(ctx context.Context, id uuid.UUID) (Backup, string, error) {
	schema, err := schemaVersion(ctx, s.pool)
	if err != nil {
		return Backup{}, "", err
	}
	var key *string
	b, err := s.scan(s.pool.QueryRow(ctx, `SELECT `+columns+` FROM backups WHERE id = $1`, id), schema)
	if err != nil {
		return b, "", apperr.From(err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT object_key FROM backups WHERE id = $1`, id).Scan(&key); err != nil {
		return b, "", apperr.From(err)
	}
	if key == nil {
		return b, "", nil
	}
	return b, *key, nil
}

var errBusy = apperr.Conflict("backup_running", "A backup is already being made.")
var errRestoring = apperr.Conflict("restore_running", "A restore is running. Wait for it to finish.")

// Start queues a backup made by hand.
func (s *Service) Start(ctx context.Context, by string) (Backup, error) {
	if s.isRestoring() {
		return Backup{}, errRestoring
	}
	return s.queueBackup(ctx, "manual", by)
}

func (s *Service) queueBackup(ctx context.Context, origin, by string) (Backup, error) {
	var out Backup
	id := uuid.Must(uuid.NewV7())
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO backups (id, status, origin, requested_by, created_at) VALUES ($1, 'queued', $2, $3, $4) RETURNING `+columns, id, origin, by, s.now())
		var err error
		if out, err = s.scan(row, 0); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, Args{BackupID: id}, &river.InsertOpts{MaxAttempts: 3})
		return err
	})
	if apperr.IsUniqueViolation(err, "backups_active_key") {
		return out, errBusy
	}
	return out, err
}

// Settings returns the schedule.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	if err := s.pool.QueryRow(ctx, `SELECT schedule, keep FROM backup_settings`).Scan(&st.Schedule, &st.Keep); err != nil {
		return st, err
	}
	if every := interval(st.Schedule); every > 0 {
		next := s.now()
		var last *time.Time
		if err := s.pool.QueryRow(ctx, `SELECT max(created_at) FROM backups WHERE origin = 'scheduled'`).Scan(&last); err != nil {
			return st, err
		}
		if last != nil && last.Add(every).After(next) {
			next = last.Add(every)
		}
		st.NextRun = &next
	}
	return st, nil
}

// SettingsInput changes the schedule.
type SettingsInput struct {
	Schedule string `json:"schedule"`
	Keep     int    `json:"keep"`
}

// UpdateSettings changes the schedule, and deletes the scheduled backups
// beyond the new number to keep.
func (s *Service) UpdateSettings(ctx context.Context, in SettingsInput) (Settings, error) {
	if in.Schedule != "off" && interval(in.Schedule) == 0 {
		return Settings{}, apperr.Invalid("invalid_schedule", "Choose off, daily or weekly.")
	}
	if in.Keep < 1 || in.Keep > 100 {
		return Settings{}, apperr.Invalid("invalid_keep", "Keep between 1 and 100 backups.")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE backup_settings SET schedule = $1, keep = $2, updated_at = now()`, in.Schedule, in.Keep); err != nil {
		return Settings{}, err
	}
	if err := s.prune(ctx, in.Keep); err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

func interval(schedule string) time.Duration {
	switch schedule {
	case "daily":
		return 24 * time.Hour
	case "weekly":
		return 7 * 24 * time.Hour
	}
	return 0
}

// slack lets a scheduled backup start a little early, so the hour of day
// does not drift with the check's period.
const slack = 15 * time.Minute

// RunSchedule queues the scheduled backup when one is due, and fails
// backups whose job has gone.
func (s *Service) RunSchedule(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE backups SET status = 'failed', error = 'The backup was interrupted.', finished_at = $1
		WHERE status IN ('queued', 'running') AND created_at < $2`, s.now(), s.now().Add(-24*time.Hour)); err != nil {
		return err
	}
	st, err := s.Settings(ctx)
	if err != nil || st.NextRun == nil || st.NextRun.After(s.now().Add(slack)) || s.isRestoring() {
		return err
	}
	_, err = s.queueBackup(ctx, "scheduled", "")
	if errors.Is(err, errBusy) {
		return nil // next time
	}
	return err
}

// prune keeps the newest keep finished scheduled backups and deletes the
// rest, and forgets scheduled backups that failed over a month ago.
func (s *Service) prune(ctx context.Context, keep int) error {
	keys, err := s.pruneRows(ctx, s.pool, keep)
	if err != nil {
		return err
	}
	return s.deleteObjects(ctx, keys)
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// pruneRows deletes the rows prune drops and returns their archives' keys.
func (s *Service) pruneRows(ctx context.Context, q querier, keep int) ([]string, error) {
	rows, err := q.Query(ctx, `
		DELETE FROM backups WHERE id IN (
			SELECT id FROM backups WHERE origin = 'scheduled' AND status = 'done'
			ORDER BY created_at DESC, id DESC OFFSET $1)
		RETURNING object_key`, keep)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[*string])
	if err != nil {
		return nil, err
	}
	if _, err := q.Exec(ctx, `DELETE FROM backups WHERE origin = 'scheduled' AND status = 'failed' AND created_at < $1`, s.now().Add(-30*24*time.Hour)); err != nil {
		return nil, err
	}
	var out []string
	for _, k := range keys {
		if k != nil {
			out = append(out, *k)
		}
	}
	return out, nil
}

func (s *Service) deleteObjects(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := s.blobs.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) remove(ctx context.Context, id uuid.UUID) error {
	var key *string
	if err := s.pool.QueryRow(ctx, `SELECT object_key FROM backups WHERE id = $1`, id).Scan(&key); err != nil {
		return apperr.From(err)
	}
	if key != nil {
		if err := s.blobs.Delete(ctx, *key); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM backups WHERE id = $1`, id)
	return err
}

// Delete deletes a finished (or failed) backup and its archive.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	b, _, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if b.Status == "queued" || b.Status == "running" {
		return apperr.Conflict("backup_running", "The backup is still being made.")
	}
	if s.isRestoring() {
		return errRestoring
	}
	return s.remove(ctx, id)
}

// Serve writes a finished backup as a download.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	b, key, err := s.get(r.Context(), id)
	if err != nil {
		return err
	}
	if b.Status != "done" || key == "" {
		return apperr.ErrNotFound
	}
	rc, err := s.blobs.Get(r.Context(), key)
	if err != nil {
		return err
	}
	defer rc.Close()
	at := b.CreatedAt
	if b.TakenAt != nil {
		at = *b.TakenAt
	}
	h := w.Header()
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Length", fmt.Sprint(b.Size))
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="mailsail-backup-%s.tar.gz"`, at.UTC().Format("20060102-150405")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if _, err := io.Copy(w, rc); err != nil {
		s.logger.WarnContext(r.Context(), "backup: download interrupted", "backup_id", id, "error", err)
	}
	return nil
}

// Upload stores an archive made elsewhere (by `mailsail backup`, or
// downloaded earlier), so it can be restored.
func (s *Service) Upload(ctx context.Context, by string, body io.Reader) (Backup, error) {
	if s.isRestoring() {
		return Backup{}, errRestoring
	}
	f, err := os.CreateTemp(s.TempDir, "mailsail-backup-upload-*")
	if err != nil {
		return Backup{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	size, err := io.Copy(f, body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return Backup{}, apperr.New(http.StatusRequestEntityTooLarge, "too_large", "The file is too large.")
		}
		return Backup{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Backup{}, err
	}
	h, err := ReadHeader(bufio.NewReader(f))
	if err != nil {
		return Backup{}, apperr.Invalid("not_a_backup", "This file is not a Mailsail backup.")
	}
	if !h.ObjectsInside {
		return Backup{}, apperr.Invalid("backup_without_files", "This backup lists the stored files instead of holding them; restore it with `mailsail restore`.")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Backup{}, err
	}
	id := uuid.Must(uuid.NewV7())
	key := ObjectKey(id)
	if err := s.blobs.Put(ctx, key, f, size); err != nil {
		return Backup{}, err
	}
	schema, err := schemaVersion(ctx, s.pool)
	if err != nil {
		return Backup{}, err
	}
	now := s.now()
	b, err := s.scan(s.pool.QueryRow(ctx, `
		INSERT INTO backups (id, status, origin, object_key, size, mailsail_version, schema_version, key_check, taken_at, requested_by, created_at, finished_at)
		VALUES ($1, 'done', 'uploaded', $2, $3, $4, $5, $6, $7, $8, $9, $9) RETURNING `+columns,
		id, key, size, h.Version, h.Schema, h.KeyCheck, h.CreatedAt, by, now), schema)
	if err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
	}
	return b, err
}

type worker struct {
	river.WorkerDefaults[Args]
	svc *Service
}

func (w *worker) Timeout(*river.Job[Args]) time.Duration { return 12 * time.Hour }

func (w *worker) Work(ctx context.Context, job *river.Job[Args]) error {
	return w.svc.Build(ctx, job.Args.BackupID)
}

type scheduleArgs struct{}

func (scheduleArgs) Kind() string { return "backup.schedule" }

type scheduleWorker struct {
	river.WorkerDefaults[scheduleArgs]
	svc *Service
}

func (w *scheduleWorker) Work(ctx context.Context, _ *river.Job[scheduleArgs]) error {
	return w.svc.RunSchedule(ctx)
}

// Register adds the workers.
func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, &worker{svc: s})
	river.AddWorker(w, &scheduleWorker{svc: s})
}

// Periodic is the job that starts scheduled backups when they are due.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return scheduleArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Build makes the backup and stores it.
func (s *Service) Build(ctx context.Context, id uuid.UUID) error {
	var origin string
	err := s.pool.QueryRow(ctx, `UPDATE backups SET status = 'running' WHERE id = $1 AND status IN ('queued', 'running') RETURNING origin`, id).Scan(&origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted, or already finished
	}
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.TempDir, "mailsail-backup-*.tar.gz")
	if err != nil {
		return s.fail(ctx, id, err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	w := bufio.NewWriterSize(f, 1<<20)
	sum, err := Write(ctx, s.pool, s.blobs, w, Options{Version: s.version, MasterKey: s.masterKey, TempDir: s.TempDir, Now: s.now})
	if err == nil {
		err = w.Flush()
	}
	if err != nil {
		return s.fail(ctx, id, err)
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return s.fail(ctx, id, err)
	}
	var h Header
	if _, err = f.Seek(0, io.SeekStart); err == nil {
		h, err = ReadHeader(f)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	key := ObjectKey(id)
	if err == nil {
		err = s.blobs.Put(ctx, key, f, size)
	}
	if err != nil {
		return s.fail(ctx, id, err)
	}
	// Finished and pruned at once, so the list never shows more than the
	// schedule keeps.
	var pruned []string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE backups SET status = 'done', object_key = $2, size = $3, mailsail_version = $4, schema_version = $5, key_check = $6, taken_at = $7, finished_at = $8, error = ''
			WHERE id = $1`, id, key, size, h.Version, h.Schema, h.KeyCheck, h.CreatedAt, s.now()); err != nil {
			return err
		}
		if origin != "scheduled" {
			return nil
		}
		var keep int
		if err := tx.QueryRow(ctx, `SELECT keep FROM backup_settings`).Scan(&keep); err != nil {
			return err
		}
		pruned, err = s.pruneRows(ctx, tx, keep)
		return err
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "backup made", "backup_id", id, "size", size, "tables", sum.Tables, "rows", sum.Rows, "objects", sum.Objects)
	return s.deleteObjects(ctx, pruned)
}

func (s *Service) fail(ctx context.Context, id uuid.UUID, cause error) error {
	s.logger.ErrorContext(ctx, "backup failed", "backup_id", id, "error", cause)
	if _, err := s.pool.Exec(context.WithoutCancel(ctx), `UPDATE backups SET status = 'failed', error = 'The backup could not be made. The server log has the details.', finished_at = $2 WHERE id = $1`, id, s.now()); err != nil {
		return err
	}
	return river.JobCancel(cause) // recorded; do not retry
}

func (s *Service) isRestoring() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restoring
}

// LastRestore returns the latest restore started from the admin pages.
func (s *Service) LastRestore(ctx context.Context) (RestoreState, error) {
	var r RestoreRun
	err := s.pool.QueryRow(ctx, `
		SELECT id, backup_id, status, error, requested_by, started_at, finished_at FROM backup_restores
		ORDER BY started_at DESC, id DESC LIMIT 1`).Scan(&r.ID, &r.BackupID, &r.Status, &r.Error, &r.RequestedBy, &r.StartedAt, &r.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RestoreState{}, nil
	}
	if err != nil {
		return RestoreState{}, err
	}
	if r.Status == "running" && !s.isRestoring() {
		// This process did not start it (or restarted since): it ended
		// with that process, and its transaction rolled back.
		r.Status, r.Error = "failed", "The restore was interrupted; nothing was changed."
	}
	return RestoreState{Last: &r}, nil
}

// StartRestore replaces everything in the install with a backup's
// contents. It runs in the background; LastRestore tells how it went.
// Every table is locked while it runs, so the server answers nothing else
// until it ends. On failure nothing changes.
func (s *Service) StartRestore(ctx context.Context, by string, backupID uuid.UUID) (RestoreRun, error) {
	b, key, err := s.get(ctx, backupID)
	if err != nil {
		return RestoreRun{}, err
	}
	if b.Status != "done" || key == "" {
		return RestoreRun{}, apperr.Conflict("backup_not_ready", "This backup is not finished.")
	}
	switch b.Problem {
	case "schema":
		return RestoreRun{}, apperr.Conflict("backup_other_version", "This backup was made by another version of Mailsail (%s). Restore it with that version, then upgrade.", b.Version)
	case "key":
		return RestoreRun{}, apperr.Conflict("backup_other_key", "This backup was made with another master key. Set the same MAILSAIL_MASTER_KEY, or restore it with `mailsail restore --other-key`.")
	}
	s.mu.Lock()
	if s.restoring {
		s.mu.Unlock()
		return RestoreRun{}, errRestoring
	}
	var active int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM backups WHERE status IN ('queued', 'running')`).Scan(&active); err != nil || active > 0 {
		s.mu.Unlock()
		if err == nil {
			err = apperr.Conflict("backup_running", "A backup is being made. Restore once it is finished.")
		}
		return RestoreRun{}, err
	}
	// A restore left running is one an earlier process did not finish.
	if _, err := s.pool.Exec(ctx, `UPDATE backup_restores SET status = 'failed', error = 'The restore was interrupted; nothing was changed.', finished_at = $1 WHERE status = 'running'`, s.now()); err != nil {
		s.mu.Unlock()
		return RestoreRun{}, err
	}
	r := RestoreRun{ID: uuid.Must(uuid.NewV7()), BackupID: backupID, Status: "running", RequestedBy: by, StartedAt: s.now()}
	if _, err := s.pool.Exec(ctx, `INSERT INTO backup_restores (id, backup_id, status, requested_by, started_at) VALUES ($1, $2, 'running', $3, $4)`, r.ID, r.BackupID, by, r.StartedAt); err != nil {
		s.mu.Unlock()
		return RestoreRun{}, err
	}
	s.restoring = true
	done := make(chan struct{})
	s.restored = done
	s.mu.Unlock()

	go func() {
		ctx := context.WithoutCancel(ctx)
		err := s.restore(ctx, key)
		status, msg := "done", ""
		if err != nil {
			status, msg = "failed", restoreMessage(err)
			s.logger.ErrorContext(ctx, "restore failed", "backup_id", backupID, "error", err)
		} else {
			s.logger.InfoContext(ctx, "backup restored", "backup_id", backupID)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE backup_restores SET status = $2, error = $3, finished_at = $4 WHERE id = $1`, r.ID, status, msg, s.now()); err != nil {
			s.logger.ErrorContext(ctx, "restore: record the outcome", "error", err)
		}
		s.mu.Lock()
		s.restoring = false
		s.mu.Unlock()
		close(done)
	}()
	return r, nil
}

// WaitRestore waits for a restore this process started (tests).
func (s *Service) WaitRestore() {
	s.mu.Lock()
	done := s.restored
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) restore(ctx context.Context, key string) error {
	rc, err := s.blobs.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	_, _, err = Restore(ctx, s.pool, s.blobs, bufio.NewReaderSize(rc, 1<<20), RestoreOptions{MasterKey: s.masterKey, Force: true})
	return err
}

func restoreMessage(err error) string {
	switch {
	case errors.Is(err, ErrOtherKey):
		return "The backup was made with another master key. Nothing was changed."
	case errors.Is(err, ErrSchema):
		return "The backup was made by another version of Mailsail. Nothing was changed."
	case errors.Is(err, ErrNotABackup), errors.Is(err, ErrChecksum):
		return "The backup is damaged. Nothing was changed."
	case errors.Is(err, ErrMissingObject):
		return "A file the backup lists is missing from storage. Nothing was changed."
	}
	return "The restore failed and nothing was changed. The server log has the details."
}
