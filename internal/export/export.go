// Package export builds a zip of everything in a workspace: mail as mbox,
// calendars as iCalendar, contacts as vCard, and drive files as they are.
package export

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/queue"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// KeepFor is how long a finished export can be downloaded.
const KeepFor = 7 * 24 * time.Hour

// Service builds and serves exports.
type Service struct {
	store  *db.Store
	blobs  storage.Store
	queue  *queue.Client
	logger *slog.Logger
	now    func() time.Time
	// TempDir is where exports are assembled before they are stored.
	TempDir string
}

// New creates the service.
func New(store *db.Store, blobs storage.Store, logger *slog.Logger) *Service {
	return &Service{store: store, blobs: blobs, logger: logger, now: time.Now}
}

// SetQueue sets the queue export jobs go to.
func (s *Service) SetQueue(c *queue.Client) { s.queue = c }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Export is one export of the workspace.
type Export struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"` // queued, running, done or failed
	Size       int64      `json:"size"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

func view(e dbgen.Export) Export {
	return Export{ID: e.ID, Status: e.Status, Size: e.Size, Error: e.Error, CreatedAt: e.CreatedAt, FinishedAt: e.FinishedAt, ExpiresAt: e.ExpiresAt}
}

// Args is the job that builds an export.
type Args struct {
	TenantID uuid.UUID `json:"tenant_id"`
	ExportID uuid.UUID `json:"export_id"`
}

// Kind names the job.
func (Args) Kind() string { return "export.build" }

// Start queues an export of the whole workspace.
func (s *Service) Start(ctx context.Context, id *auth.Identity) (Export, error) {
	var out Export
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		e, err := dbgen.New(tx).CreateExport(ctx, dbgen.CreateExportParams{ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, RequestedBy: &id.UserID})
		if err != nil {
			return err
		}
		out = view(e)
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		_, err = s.queue.InsertTx(ctx, tx, Args{TenantID: id.TenantID, ExportID: e.ID}, &river.InsertOpts{MaxAttempts: 3})
		return err
	})
	if apperr.IsUniqueViolation(err, "exports_active_key") {
		return out, apperr.Conflict("export_running", "An export is already being prepared.")
	}
	return out, err
}

// List returns recent exports, newest first.
func (s *Service) List(ctx context.Context, id *auth.Identity) ([]Export, error) {
	out := []Export{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		rows, err := q.ListExports(ctx)
		for _, e := range rows {
			out = append(out, view(e))
		}
		return err
	})
	return out, err
}

// Open opens a finished export for download.
func (s *Service) Open(ctx context.Context, id *auth.Identity, exportID uuid.UUID) (Export, io.ReadCloser, error) {
	var e dbgen.Export
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		e, err = q.GetExport(ctx, exportID)
		return apperr.From(err)
	})
	if err != nil {
		return Export{}, nil, err
	}
	if e.Status != "done" || e.StorageKey == nil || (e.ExpiresAt != nil && s.now().After(*e.ExpiresAt)) {
		return Export{}, nil, apperr.ErrNotFound
	}
	rc, err := s.blobs.Get(ctx, *e.StorageKey)
	return view(e), rc, err
}

// Serve writes an export as a download.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, id *auth.Identity, exportID uuid.UUID) error {
	e, rc, err := s.Open(r.Context(), id, exportID)
	if err != nil {
		return err
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Length", fmt.Sprint(e.Size))
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="mailsail-export-%s.zip"`, e.CreatedAt.UTC().Format("2006-01-02")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_, err = io.Copy(w, rc)
	if err != nil {
		s.logger.WarnContext(r.Context(), "export: download interrupted", "export_id", exportID, "error", err)
	}
	return nil
}

type worker struct {
	river.WorkerDefaults[Args]
	svc *Service
}

func (w *worker) Timeout(*river.Job[Args]) time.Duration { return 6 * time.Hour }

func (w *worker) Work(ctx context.Context, job *river.Job[Args]) error {
	return w.svc.Build(ctx, job.Args.TenantID, job.Args.ExportID)
}

type cleanupArgs struct{}

func (cleanupArgs) Kind() string { return "export.cleanup" }

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	svc *Service
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[cleanupArgs]) error {
	_, err := w.svc.Cleanup(ctx)
	return err
}

// Register adds the workers.
func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, &worker{svc: s})
	river.AddWorker(w, &cleanupWorker{svc: s})
}

// Periodic is the hourly job that deletes expired exports.
func Periodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Cleanup deletes expired exports, and ones stuck for a day.
func (s *Service) Cleanup(ctx context.Context) (int, error) {
	var rows []dbgen.ExpiredExportsRow
	now := s.now()
	if err := s.store.System(ctx, func(q *dbgen.Queries) (err error) {
		rows, err = q.ExpiredExports(ctx, dbgen.ExpiredExportsParams{Now: &now, Stale: now.Add(-24 * time.Hour)})
		return err
	}); err != nil {
		return 0, err
	}
	for _, r := range rows {
		if r.StorageKey != nil {
			if err := s.blobs.Delete(ctx, *r.StorageKey); err != nil {
				return 0, err
			}
		}
		if err := s.store.System(ctx, func(q *dbgen.Queries) error { return q.DeleteExport(ctx, r.ID) }); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// Key is where an export is stored.
func Key(tenantID, exportID uuid.UUID) string {
	return "exports/" + tenantID.String() + "/" + exportID.String() + ".zip"
}

// Build assembles the export and stores it.
func (s *Service) Build(ctx context.Context, tenantID, exportID uuid.UUID) error {
	var started int64
	if err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) (err error) {
		started, err = q.StartExport(ctx, exportID)
		return err
	}); err != nil || started == 0 {
		return err // gone, or already built
	}
	f, err := os.CreateTemp(s.TempDir, "mailsail-export-*.zip")
	if err != nil {
		return s.fail(ctx, tenantID, exportID, err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := s.write(ctx, tenantID, f); err != nil {
		return s.fail(ctx, tenantID, exportID, err)
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	key := Key(tenantID, exportID)
	if err == nil {
		err = s.blobs.Put(ctx, key, f, size)
	}
	if err != nil {
		return s.fail(ctx, tenantID, exportID, err)
	}
	expires := s.now().Add(KeepFor)
	err = s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		return q.FinishExport(ctx, dbgen.FinishExportParams{ID: exportID, StorageKey: &key, Size: size, ExpiresAt: &expires})
	})
	if err == nil {
		s.logger.InfoContext(ctx, "export built", "tenant_id", tenantID, "export_id", exportID, "size", size)
	}
	return err
}

func (s *Service) fail(ctx context.Context, tenantID, exportID uuid.UUID, cause error) error {
	s.logger.ErrorContext(ctx, "export failed", "tenant_id", tenantID, "export_id", exportID, "error", cause)
	err := s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
		return q.FailExport(ctx, dbgen.FailExportParams{ID: exportID, Error: "The export could not be built. Try again later."})
	})
	if err != nil {
		return err
	}
	return river.JobCancel(cause) // recorded; do not retry
}

// Counts is how much the export holds, written to manifest.json.
type Counts struct {
	Mailboxes int `json:"mailboxes"`
	Messages  int `json:"messages"`
	Calendars int `json:"calendars"`
	Events    int `json:"calendar_objects"`
	Books     int `json:"address_books"`
	Contacts  int `json:"contacts"`
	Files     int `json:"files"`
}

func (s *Service) write(ctx context.Context, tenantID uuid.UUID, w io.Writer) error {
	z := zip.NewWriter(w)
	var c Counts
	var name string
	if err := s.store.System(ctx, func(q *dbgen.Queries) error {
		t, err := q.GetTenant(ctx, tenantID)
		name = t.Name
		return err
	}); err != nil {
		return err
	}
	steps := []func(context.Context, uuid.UUID, *zip.Writer, *Counts) error{s.writeMail, s.writeCalendars, s.writeContacts, s.writeFiles}
	for _, step := range steps {
		if err := step(ctx, tenantID, z, &c); err != nil {
			return err
		}
	}
	m, err := z.Create("manifest.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(m)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{
		"format": 1, "workspace": name, "exported_at": s.now().UTC(), "counts": c,
		"layout": map[string]string{
			"mail/<mailbox>/<folder>.mbox":        "messages in mboxrd format, oldest first",
			"calendars/<owner>/<calendar>.ics":    "one iCalendar file per calendar",
			"contacts/<owner>/<address book>.vcf": "one vCard file per address book",
			"files/<owner>/...":                   "drive files and folders, without the trash",
		},
	}); err != nil {
		return err
	}
	return z.Close()
}

// clean makes a name safe as one path segment in the zip.
func clean(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 0x20 {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		return "_"
	}
	return name
}

type node struct {
	parent *uuid.UUID
	name   string
}

// pathOf joins a node's ancestors' names.
func pathOf(id uuid.UUID, nodes map[uuid.UUID]node) string {
	var parts []string
	for cur, seen := &id, 0; cur != nil && seen < 64; seen++ {
		n, ok := nodes[*cur]
		if !ok {
			break
		}
		parts = append([]string{clean(n.name)}, parts...)
		cur = n.parent
	}
	return path.Join(parts...)
}

func (s *Service) query(ctx context.Context, tenantID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return s.store.TenantTx(ctx, tenantID, fn)
}

func (s *Service) writeMail(ctx context.Context, tenantID uuid.UUID, z *zip.Writer, c *Counts) error {
	type box struct {
		id      uuid.UUID
		address string
	}
	type folder struct {
		id   uuid.UUID
		path string
	}
	var boxes []box
	folders := map[uuid.UUID][]folder{}
	err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, address FROM mailboxes ORDER BY address`)
		if err != nil {
			return err
		}
		boxes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (box, error) {
			var b box
			return b, r.Scan(&b.id, &b.address)
		})
		if err != nil {
			return err
		}
		nodes := map[uuid.UUID]node{}
		owner := map[uuid.UUID]uuid.UUID{}
		rows, err = tx.Query(ctx, `SELECT id, mailbox_id, parent_id, name FROM folders ORDER BY sort_order, name`)
		if err != nil {
			return err
		}
		var order []uuid.UUID
		for rows.Next() {
			var id, mb uuid.UUID
			var n node
			if err := rows.Scan(&id, &mb, &n.parent, &n.name); err != nil {
				return err
			}
			nodes[id], owner[id] = n, mb
			order = append(order, id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range order {
			folders[owner[id]] = append(folders[owner[id]], folder{id: id, path: pathOf(id, nodes)})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, b := range boxes {
		c.Mailboxes++
		for _, f := range folders[b.id] {
			w, err := z.Create("mail/" + clean(b.address) + "/" + f.path + ".mbox")
			if err != nil {
				return err
			}
			type msg struct {
				key  string
				from string
				at   time.Time
			}
			var msgs []msg
			if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT b.storage_key, m.from_addr, m.received_at FROM messages m JOIN blobs b ON b.id = m.raw_blob_id
					WHERE m.folder_id = $1 ORDER BY m.received_at, m.id`, f.id)
				if err != nil {
					return err
				}
				msgs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (msg, error) {
					var m msg
					return m, r.Scan(&m.key, &m.from, &m.at)
				})
				return err
			}); err != nil {
				return err
			}
			for _, m := range msgs {
				if err := s.writeMessage(ctx, w, m.key, m.from, m.at); err != nil {
					return err
				}
				c.Messages++
			}
		}
	}
	return nil
}

// writeMessage appends one message in mboxrd format: a "From " line, the
// message with LF line ends and every line matching ^>*From quoted with
// one more '>', and a blank line.
func (s *Service) writeMessage(ctx context.Context, w io.Writer, key, from string, at time.Time) error {
	rc, err := s.blobs.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	if from == "" || strings.ContainsAny(from, " \t\r\n") {
		from = "MAILER-DAEMON"
	}
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "From %s %s\n", from, at.UTC().Format("Mon Jan _2 15:04:05 2006"))
	br := bufio.NewReaderSize(rc, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			if bytes.HasPrefix(bytes.TrimLeft(line, ">"), []byte("From ")) {
				bw.WriteByte('>')
			}
			bw.Write(line)
			bw.WriteByte('\n')
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	bw.WriteByte('\n')
	return bw.Flush()
}

func (s *Service) writeCalendars(ctx context.Context, tenantID uuid.UUID, z *zip.Writer, c *Counts) error {
	type cal struct {
		id                uuid.UUID
		owner, slug, name string
	}
	var cals []cal
	if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.id, u.email, c.slug, c.name FROM calendars c JOIN users u ON u.id = c.owner_id ORDER BY u.email, c.sort_order, c.slug`)
		if err != nil {
			return err
		}
		cals, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (cal, error) {
			var x cal
			return x, r.Scan(&x.id, &x.owner, &x.slug, &x.name)
		})
		return err
	}); err != nil {
		return err
	}
	for _, k := range cals {
		var objects []string
		if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT ics FROM calendar_objects WHERE calendar_id = $1 ORDER BY name`, k.id)
			if err != nil {
				return err
			}
			objects, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			return err
		}
		w, err := z.Create("calendars/" + clean(k.owner) + "/" + clean(k.slug) + ".ics")
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, MergeCalendars(k.name, objects)); err != nil {
			return err
		}
		c.Calendars++
		c.Events += len(objects)
	}
	return nil
}

// MergeCalendars joins iCalendar objects into one VCALENDAR, keeping each
// distinct VTIMEZONE once.
func MergeCalendars(name string, objects []string) string {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Mailsail//Export//EN\r\n")
	if name != "" {
		b.WriteString("X-WR-CALNAME:" + strings.NewReplacer("\\", "\\\\", ",", "\\,", ";", "\\;", "\n", "\\n").Replace(name) + "\r\n")
	}
	zones := map[string]bool{}
	var body strings.Builder
	for _, obj := range objects {
		depth := 0
		var comp []string
		for _, l := range strings.Split(strings.ReplaceAll(obj, "\r\n", "\n"), "\n") {
			upper := strings.ToUpper(l)
			switch {
			case l == "":
				continue
			case strings.HasPrefix(upper, "BEGIN:"):
				depth++
			case strings.HasPrefix(upper, "END:"):
				depth--
			}
			if depth < 1 || (depth == 1 && !strings.HasPrefix(upper, "END:")) {
				continue // VCALENDAR itself and its properties
			}
			comp = append(comp, l)
			if depth == 1 { // a component just ended
				text := strings.Join(comp, "\r\n") + "\r\n"
				switch {
				case !strings.HasPrefix(strings.ToUpper(comp[0]), "BEGIN:VTIMEZONE"):
					body.WriteString(text)
				case !zones[text]:
					zones[text] = true
					b.WriteString(text)
				}
				comp = comp[:0]
			}
		}
	}
	b.WriteString(body.String())
	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

func (s *Service) writeContacts(ctx context.Context, tenantID uuid.UUID, z *zip.Writer, c *Counts) error {
	type book struct {
		id          uuid.UUID
		owner, slug string
	}
	var books []book
	if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.id, u.email, a.slug FROM addressbooks a JOIN users u ON u.id = a.owner_id ORDER BY u.email, a.slug`)
		if err != nil {
			return err
		}
		books, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (book, error) {
			var x book
			return x, r.Scan(&x.id, &x.owner, &x.slug)
		})
		return err
	}); err != nil {
		return err
	}
	for _, bk := range books {
		var cards []string
		if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT vcard FROM contacts WHERE addressbook_id = $1 ORDER BY full_name, name`, bk.id)
			if err != nil {
				return err
			}
			cards, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			return err
		}
		w, err := z.Create("contacts/" + clean(bk.owner) + "/" + clean(bk.slug) + ".vcf")
		if err != nil {
			return err
		}
		for _, card := range cards {
			card = strings.TrimRight(strings.ReplaceAll(card, "\r\n", "\n"), "\n")
			if _, err := io.WriteString(w, strings.ReplaceAll(card, "\n", "\r\n")+"\r\n"); err != nil {
				return err
			}
		}
		c.Books++
		c.Contacts += len(cards)
	}
	return nil
}

func (s *Service) writeFiles(ctx context.Context, tenantID uuid.UUID, z *zip.Writer, c *Counts) error {
	type item struct {
		id    uuid.UUID
		owner string
		kind  string
	}
	var items []item
	nodes := map[uuid.UUID]node{}
	if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id, u.email, i.parent_id, i.kind, i.name FROM drive_items i JOIN users u ON u.id = i.owner_id
			WHERE i.trashed_at IS NULL ORDER BY u.email, i.kind DESC, i.name`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var it item
			var n node
			if err := rows.Scan(&it.id, &it.owner, &n.parent, &it.kind, &n.name); err != nil {
				return err
			}
			nodes[it.id] = n
			items = append(items, it)
		}
		return rows.Err()
	}); err != nil {
		return err
	}
	for _, it := range items {
		// Items under a trashed folder are left out: their path is broken.
		reachable := true
		for p := nodes[it.id].parent; p != nil; p = nodes[*p].parent {
			if _, ok := nodes[*p]; !ok {
				reachable = false
				break
			}
		}
		if !reachable {
			continue
		}
		name := "files/" + clean(it.owner) + "/" + pathOf(it.id, nodes)
		if it.kind == "folder" {
			if _, err := z.Create(name + "/"); err != nil {
				return err
			}
			continue
		}
		var keys []string
		if err := s.query(ctx, tenantID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT storage_key FROM drive_file_parts WHERE item_id = $1 ORDER BY n`, it.id)
			if err != nil {
				return err
			}
			keys, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			return err
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		for _, k := range keys {
			rc, err := s.blobs.Get(ctx, k)
			if err != nil {
				return err
			}
			_, err = io.Copy(w, rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
		c.Files++
	}
	return nil
}
