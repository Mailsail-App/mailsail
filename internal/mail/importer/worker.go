package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// RunArgs is the job that works on one import. A run works for runFor,
// saves where it got and snoozes, so a long import is many short runs.
type RunArgs struct {
	TenantID uuid.UUID `json:"tenant_id"`
	ImportID uuid.UUID `json:"import_id"`
}

// Kind implements river.JobArgs.
func (RunArgs) Kind() string { return "mail.import" }

// maxAttempts bounds runs that fail (snoozes do not count): a source that
// keeps failing for about a day ends the import.
const maxAttempts = 12

type runWorker struct {
	river.WorkerDefaults[RunArgs]
	svc *Service
}

func (w *runWorker) Timeout(*river.Job[RunArgs]) time.Duration { return w.svc.runFor + 2*time.Minute }

// NextRetry waits 30 s, 1, 2, 4 … minutes, at most two hours.
func (w *runWorker) NextRetry(job *river.Job[RunArgs]) time.Time {
	d := 30 * time.Second
	for i := 1; i < job.Attempt && d < 2*time.Hour; i++ {
		d *= 2
	}
	return time.Now().Add(min(d, 2*time.Hour))
}

func (w *runWorker) Work(ctx context.Context, job *river.Job[RunArgs]) error {
	return w.svc.run(ctx, job.Args.TenantID, job.Args.ImportID, job.Attempt >= job.MaxAttempts)
}

// cleanupArgs is the periodic job that ends abandoned uploads.
type cleanupArgs struct{}

func (cleanupArgs) Kind() string { return "mail.import.cleanup" }

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	svc *Service
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[cleanupArgs]) error {
	return w.svc.Cleanup(ctx)
}

// Register adds the import workers.
func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, &runWorker{svc: s})
	river.AddWorker(w, &cleanupWorker{svc: s})
}

// Periodic is the hourly clean-up of abandoned uploads.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Cleanup cancels uploads left unfinished for AbandonAfter and deletes
// their parts.
func (s *Service) Cleanup(ctx context.Context) error {
	type stale struct{ tenant, id uuid.UUID }
	// Across workspaces: the pool's own role is not confined to a tenant.
	rows, err := s.store.Pool().Query(ctx, `
		UPDATE mail_imports SET status = 'canceled', finished_at = now(), error = 'The upload was not finished.'
		WHERE status = 'uploading' AND created_at < $1 RETURNING tenant_id, id`, s.now().Add(-AbandonAfter))
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (stale, error) {
		var v stale
		return v, r.Scan(&v.tenant, &v.id)
	})
	for _, v := range list {
		s.dropParts(ctx, v.tenant, v.id)
	}
	return err
}

// state is an import as a run sees it.
type state struct {
	tenantID, id, mailboxID uuid.UUID
	kind                    string
	host, security, user    string
	port                    int
	password                []byte
	cursor                  json.RawMessage
	uploadSize              int64
	total, imported         int
	skipped, failed         int
	bytesDone               int64
}

// leaseFor is how long a run holds an import; longer than a run lasts.
func (s *Service) leaseFor() time.Duration { return s.runFor + 3*time.Minute }

// errCanceled stops a run whose import was canceled meanwhile.
var errCanceled = errors.New("import canceled")

// permanentError ends the import as failed with a message for the user.
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

func (s *Service) run(ctx context.Context, tenantID, importID uuid.UUID, lastAttempt bool) error {
	st, wait, err := s.claim(ctx, tenantID, importID)
	if err != nil || st == nil {
		if wait > 0 {
			return river.JobSnooze(wait)
		}
		return err
	}
	deadline := s.now().Add(s.runFor)
	finished, err := s.work(ctx, st, deadline)
	switch {
	case errors.Is(err, errCanceled):
		s.dropParts(ctx, tenantID, importID)
		return nil
	case err != nil:
		var perm *permanentError
		if errors.As(err, &perm) || lastAttempt {
			msg := "The import stopped: the old server kept failing. Start it again to continue where it stopped."
			if perm != nil {
				msg = perm.msg
			}
			s.logger.Warn("import failed", "import_id", importID, "error", err)
			return s.end(ctx, st, StatusFailed, msg)
		}
		s.logger.Info("import run failed, will retry", "import_id", importID, "error", err)
		_ = s.release(ctx, st)
		return err
	case finished:
		s.logger.Info("import done", "import_id", importID, "imported", st.imported, "skipped", st.skipped, "failed", st.failed)
		return s.end(ctx, st, StatusDone, "")
	default:
		if err := s.release(ctx, st); err != nil {
			return err
		}
		return river.JobSnooze(time.Second)
	}
}

// claim takes the import for this run. It returns nil when there is
// nothing to do, with wait > 0 when another run holds it.
func (s *Service) claim(ctx context.Context, tenantID, importID uuid.UUID) (*state, time.Duration, error) {
	st := &state{tenantID: tenantID, id: importID}
	var wait time.Duration
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE mail_imports SET status = 'running', started_at = coalesce(started_at, $2), lease_until = $3
			WHERE id = $1 AND status IN ('queued', 'running') AND (lease_until IS NULL OR lease_until < $2)
			RETURNING mailbox_id, kind, imap_host, imap_port, imap_security, imap_username, imap_password, cursor,
			          upload_size, total, imported, skipped, failed, bytes_done`,
			importID, s.now(), s.now().Add(s.leaseFor())).Scan(
			&st.mailboxID, &st.kind, &st.host, &st.port, &st.security, &st.user, &st.password, &st.cursor,
			&st.uploadSize, &st.total, &st.imported, &st.skipped, &st.failed, &st.bytesDone)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var status string
		var lease *time.Time
		err = tx.QueryRow(ctx, `SELECT status, lease_until FROM mail_imports WHERE id = $1`, importID).Scan(&status, &lease)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted
		}
		if err == nil && (status == StatusQueued || status == StatusRunning) && lease != nil {
			wait = max(lease.Sub(s.now()), time.Second)
		}
		st = nil
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return st, wait, nil
}

// checkpoint saves progress and renews the lease; it reports errCanceled
// if the import was canceled meanwhile.
func (s *Service) checkpoint(ctx context.Context, st *state, cursor any) error {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	st.cursor = raw
	return s.store.TenantTx(ctx, st.tenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE mail_imports SET cursor = $2, total = $3, imported = $4, skipped = $5, failed = $6, bytes_done = $7, lease_until = $8
			WHERE id = $1 AND status = 'running'`,
			st.id, raw, st.total, st.imported, st.skipped, st.failed, st.bytesDone, s.now().Add(s.leaseFor()))
		if err == nil && tag.RowsAffected() == 0 {
			return errCanceled
		}
		return err
	})
}

func (s *Service) release(ctx context.Context, st *state) error {
	return s.store.TenantTx(ctx, st.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE mail_imports SET lease_until = NULL WHERE id = $1 AND status = 'running'`, st.id)
		return err
	})
}

func (s *Service) end(ctx context.Context, st *state, status, msg string) error {
	err := s.store.TenantTx(ctx, st.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE mail_imports SET status = $2, error = $3, finished_at = $4, lease_until = NULL, imap_password = NULL,
			       imported = $5, skipped = $6, failed = $7, bytes_done = $8, total = greatest(total, $5::int + $6::int + $7::int)
			WHERE id = $1 AND status = 'running'`,
			st.id, status, msg, s.now(), st.imported, st.skipped, st.failed, st.bytesDone)
		return err
	})
	if err == nil {
		s.dropParts(ctx, st.tenantID, st.id)
	}
	return err
}

// progress is the sink a run files into.
type progress struct {
	svc      *Service
	ctx      context.Context
	st       *state
	t        *target
	deadline time.Time
	save     func() error
	last     time.Time
}

func (p *progress) file(it item) (outcome, error) { return p.svc.file(p.ctx, p.t, it) }

func (p *progress) done(o outcome) error {
	switch o {
	case imported:
		p.st.imported++
	case duplicate, skipped:
		p.st.skipped++
	case rejected:
		p.st.failed++
	}
	// Saving after every message keeps a resumed run from refetching;
	// duplicates would be skipped anyway, so a second is enough.
	if p.svc.now().Sub(p.last) < time.Second {
		return nil
	}
	p.last = p.svc.now()
	return p.save()
}

func (p *progress) more() bool { return p.svc.now().Before(p.deadline) && p.ctx.Err() == nil }

// work runs the import until it is finished or the deadline passes.
func (s *Service) work(ctx context.Context, st *state, deadline time.Time) (bool, error) {
	p := &progress{svc: s, ctx: ctx, st: st, t: &target{tenantID: st.tenantID, mailboxID: st.mailboxID}, deadline: deadline}
	switch st.kind {
	case "mbox":
		return s.workMbox(ctx, st, p)
	case "imap":
		return s.workIMAP(ctx, st, p)
	}
	return false, &permanentError{msg: "Unknown import kind."}
}

type mboxCursor struct {
	Offset int64 `json:"offset"`
}

func (s *Service) workMbox(ctx context.Context, st *state, p *progress) (bool, error) {
	var cur mboxCursor
	_ = json.Unmarshal(st.cursor, &cur)
	var parts []part
	err := s.store.TenantTx(ctx, st.tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT storage_key, size FROM mail_import_parts WHERE import_id = $1 ORDER BY n`, st.id)
		if err != nil {
			return err
		}
		parts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (part, error) {
			var v part
			return v, r.Scan(&v.Key, &v.Size)
		})
		return err
	})
	if err != nil {
		return false, err
	}
	pr := newPartsReader(ctx, s.blobs, parts, cur.Offset)
	defer pr.Close()
	sc := newMboxScanner(pr, cur.Offset, MaxMessageBytes)
	own, err := s.ownAddresses(ctx, st)
	if err != nil {
		return false, err
	}
	p.save = func() error { return s.checkpoint(ctx, st, cur) }
	// At least one message per run, so every run makes progress.
	for first := true; first || p.more(); first = false {
		m, err := sc.Next()
		if errors.Is(err, io.EOF) {
			st.bytesDone = st.uploadSize
			return true, p.save()
		}
		if errors.Is(err, errNotMbox) {
			return false, &permanentError{msg: "This is not an mbox file. In Google Takeout, choose Mail and download the .mbox file."}
		}
		if err != nil {
			return false, fmt.Errorf("read mbox: %w", err)
		}
		o := rejected
		if !m.TooLarge {
			it := item{Raw: m.Raw, Received: m.From}
			labels := gmailHeader(m.Raw)
			if labels != nil {
				it.Place, it.Keywords = labels.Place, labels.Keywords
			} else {
				// A plain mbox has no folders: what the mailbox sent goes to
				// Sent, the rest to the Inbox, all of it already read.
				it.Place, it.Keywords = plainPlacement(m.Raw, own), []string{"$seen"}
			}
			if labels != nil && labels.Skip {
				o = skipped
			} else if o, err = p.file(it); err != nil {
				return false, err
			}
		}
		cur.Offset = m.End
		st.bytesDone = m.End
		if err := p.done(o); err != nil {
			return false, err
		}
	}
	return false, p.save()
}

// header reads a message's header, or nil when it cannot be read.
func header(raw []byte) mail.Header {
	end := bytes.Index(raw, []byte("\n\r\n"))
	if e := bytes.Index(raw, []byte("\n\n")); e >= 0 && (end < 0 || e < end) {
		end = e
	}
	if end < 0 {
		end = len(raw)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(append(bytes.Clone(raw[:min(end+1, len(raw))]), '\n')))
	if err != nil {
		return nil
	}
	return msg.Header
}

// plainPlacement files a message from an mbox without folders: Sent when
// one of own (the mailbox's addresses, lower case) wrote it, else Inbox.
func plainPlacement(raw []byte, own map[string]bool) placement {
	if h := header(raw); h != nil {
		if from, err := mail.ParseAddress(h.Get("From")); err == nil && own[strings.ToLower(from.Address)] {
			return placement{Role: "sent"}
		}
	}
	return placement{Role: "inbox"}
}

// ownAddresses are the import's mailbox's address and aliases, lower case.
func (s *Service) ownAddresses(ctx context.Context, st *state) (map[string]bool, error) {
	own := map[string]bool{}
	err := s.store.TenantTx(ctx, st.tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT m.address, d.name FROM mailboxes m JOIN domains d ON d.id = m.domain_id WHERE m.id = $1
			UNION ALL
			SELECT a.address, d.name FROM aliases a JOIN domains d ON d.id = a.domain_id WHERE a.mailbox_id = $1 AND NOT a.is_catch_all`, st.mailboxID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var addr, dom string
			if err := rows.Scan(&addr, &dom); err != nil {
				return err
			}
			if !strings.Contains(addr, "@") {
				addr += "@" + dom
			}
			own[strings.ToLower(addr)] = true
		}
		return rows.Err()
	})
	return own, err
}

// gmailHeader maps the X-Gmail-Labels header, or returns nil without one.
func gmailHeader(raw []byte) *gmailLabels {
	h := header(raw)
	if h == nil {
		return nil
	}
	labels := h.Get("X-Gmail-Labels")
	if labels == "" {
		return nil
	}
	l := mapGmailLabels(labels)
	return &l
}

func (s *Service) workIMAP(ctx context.Context, st *state, p *progress) (bool, error) {
	if st.password == nil {
		return false, &permanentError{msg: "The password for the old server is gone. Start the import again."}
	}
	password, err := s.box.Open(st.password, passwordPurpose)
	if err != nil {
		return false, &permanentError{msg: "The password for the old server cannot be read. Start the import again."}
	}
	src, err := s.connectIMAP(ctx, st.host, st.port, st.security, st.user, string(password))
	if errors.Is(err, errLogin) {
		return false, &permanentError{msg: "The old server no longer accepts the password."}
	}
	if err != nil {
		return false, err
	}
	defer src.close()
	var cur imapCursor
	_ = json.Unmarshal(st.cursor, &cur)
	p.save = func() error { return s.checkpoint(ctx, st, cur) }
	if !cur.Planned {
		folders, total, err := src.plan()
		if err != nil {
			return false, err
		}
		cur = imapCursor{Planned: true, Folders: folders}
		st.total = total
		if err := p.save(); err != nil {
			return false, err
		}
	}
	started := false
	for i := range cur.Folders {
		f := &cur.Folders[i]
		if f.Done {
			continue
		}
		if started && !p.more() {
			return false, p.save()
		}
		started = true
		done, err := src.copyFolder(f, p)
		if err != nil {
			return false, err
		}
		if !done {
			return false, p.save()
		}
		f.Done = true
		if err := p.save(); err != nil {
			return false, err
		}
	}
	return true, nil
}
