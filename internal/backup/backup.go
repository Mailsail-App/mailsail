// Package backup writes a whole Mailsail instance to one archive and
// restores it into an empty one: every table of the database, and every
// stored object (raw messages, attachments, drive files, exports) or, for
// storage backed up on its own, a list of them to check against.
//
// The archive is a gzip-compressed tar:
//
//	backup.json        what made it, the schema version, the master key's check
//	objects/<key>      each object, with its SHA-256 in a PAX record
//	objects.list       instead of the objects: "<key>\t<size>" per line
//	db/<table>.copy    each table in COPY text format, parents before children
//
// Everything is read in one repeatable-read transaction, so the archive is
// one consistent moment even while the server runs.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mailsail-app/mailsail/internal/storage"
)

// Format is the archive's layout version.
const Format = 1

// PAX record names.
const (
	paxSHA256  = "MAILSAIL.sha256"
	paxRows    = "MAILSAIL.rows"
	paxColumns = "MAILSAIL.columns"
)

// skipped are tables that describe the schema or a running process, not
// data: the target has its own. The backups made from the admin pages, their
// schedule and restores describe the install's backups themselves: a backup
// leaves them out and a restore keeps the target's.
var skipped = []string{"goose_db_version", "river_migration", "river_leader", "backups", "backup_settings", "backup_restores"}

// Header is backup.json.
type Header struct {
	Format        int       `json:"format"`
	Version       string    `json:"mailsail_version"`
	Schema        int64     `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
	KeyCheck      string    `json:"master_key_check"`
	ObjectsInside bool      `json:"objects_included"`
	Tables        []string  `json:"tables"`
}

// Summary is what a backup or restore did.
type Summary struct {
	Tables  int
	Rows    int64
	Objects int
	Bytes   int64
}

// Options are a backup's settings.
type Options struct {
	Version   string
	MasterKey []byte
	// NoObjects writes the list of objects instead of their contents, for
	// storage backed up by other means (S3 versioning, replication).
	NoObjects bool
	// TempDir holds each table while it is measured for the archive.
	TempDir string
	Now     func() time.Time
}

// KeyCheck identifies a master key without revealing it.
func KeyCheck(key []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("mailsail backup master key check"))
	return hex.EncodeToString(m.Sum(nil))[:16]
}

func schemaVersion(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (int64, error) {
	var v int64
	err := q.QueryRow(ctx, `SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return v, nil
}

type table struct {
	name    string
	columns []string
}

// tables lists the data tables, parents before the tables that refer to
// them, with their stored (not generated) columns.
func tables(ctx context.Context, tx pgx.Tx) ([]table, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relpersistence = 'p'
		  AND c.relname <> ALL($1) ORDER BY c.relname`, skipped)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `
		SELECT c.relname, p.relname FROM pg_constraint k
		JOIN pg_class c ON c.oid = k.conrelid JOIN pg_class p ON p.oid = k.confrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE k.contype = 'f' AND n.nspname = 'public' AND c.oid <> p.oid`)
	if err != nil {
		return nil, err
	}
	parents := map[string][]string{}
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, err
		}
		parents[child] = append(parents[child], parent)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Kahn's algorithm, alphabetical among the ready, so archives of the
	// same schema list tables in the same order.
	done := map[string]bool{}
	var order []string
	for len(order) < len(names) {
		progressed := false
		for _, n := range names {
			if done[n] {
				continue
			}
			ready := true
			for _, p := range parents[n] {
				if !done[p] && slices.Contains(names, p) {
					ready = false
					break
				}
			}
			if ready {
				done[n] = true
				order = append(order, n)
				progressed = true
			}
		}
		if !progressed {
			return nil, errors.New("backup: the tables' foreign keys form a cycle")
		}
	}
	out := make([]table, 0, len(order))
	for _, n := range order {
		rows, err := tx.Query(ctx, `
			SELECT attname FROM pg_attribute
			WHERE attrelid = ('public.' || quote_ident($1))::regclass AND attnum > 0 AND NOT attisdropped AND attgenerated = ''
			ORDER BY attnum`, n)
		if err != nil {
			return nil, err
		}
		cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		out = append(out, table{name: n, columns: cols})
	}
	return out, nil
}

func quoteCols(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = pgx.Identifier{c}.Sanitize()
	}
	return strings.Join(q, ", ")
}

// objectKeys lists every stored object the database refers to: the
// values of every storage_key column.
func objectKeys(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.table_name FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = 'public' AND c.column_name = 'storage_key' AND t.table_type = 'BASE TABLE'
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	tabs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if len(tabs) == 0 {
		return nil, nil
	}
	parts := make([]string, len(tabs))
	for i, t := range tabs {
		parts[i] = "SELECT storage_key FROM " + pgx.Identifier{t}.Sanitize() + " WHERE storage_key IS NOT NULL"
	}
	rows, err = tx.Query(ctx, strings.Join(parts, " UNION ")+" ORDER BY 1")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Write writes a backup of the instance to w.
func Write(ctx context.Context, pool *pgxpool.Pool, blobs storage.Store, w io.Writer, opt Options) (Summary, error) {
	var sum Summary
	if opt.Now == nil {
		opt.Now = time.Now
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return sum, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	schema, err := schemaVersion(ctx, tx)
	if err != nil {
		return sum, err
	}
	tabs, err := tables(ctx, tx)
	if err != nil {
		return sum, err
	}
	keys, err := objectKeys(ctx, tx)
	if err != nil {
		return sum, err
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	h := Header{Format: Format, Version: opt.Version, Schema: schema, CreatedAt: opt.Now().UTC(), KeyCheck: KeyCheck(opt.MasterKey), ObjectsInside: !opt.NoObjects}
	for _, t := range tabs {
		h.Tables = append(h.Tables, t.name)
	}
	head, _ := json.MarshalIndent(h, "", "  ")
	if err := writeEntry(tw, "backup.json", head, nil, h.CreatedAt); err != nil {
		return sum, err
	}

	if opt.NoObjects {
		var list strings.Builder
		for _, k := range keys {
			info, err := blobs.Stat(ctx, k)
			if err != nil {
				return sum, fmt.Errorf("object %s: %w", k, err)
			}
			fmt.Fprintf(&list, "%s\t%d\n", k, info.Size)
			sum.Objects++
		}
		if err := writeEntry(tw, "objects.list", []byte(list.String()), nil, h.CreatedAt); err != nil {
			return sum, err
		}
	} else {
		for _, k := range keys {
			n, err := writeObject(ctx, tw, blobs, k, opt.TempDir, h.CreatedAt)
			if err != nil {
				return sum, fmt.Errorf("object %s: %w", k, err)
			}
			sum.Objects++
			sum.Bytes += n
		}
	}

	for _, t := range tabs {
		rows, err := writeTable(ctx, tx, tw, t, opt.TempDir, h.CreatedAt)
		if err != nil {
			return sum, fmt.Errorf("table %s: %w", t.name, err)
		}
		sum.Tables++
		sum.Rows += rows
	}
	if err := tw.Close(); err != nil {
		return sum, err
	}
	return sum, gz.Close()
}

func writeEntry(tw *tar.Writer, name string, data []byte, pax map[string]string, at time.Time) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: at, Format: tar.FormatPAX, PAXRecords: pax}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// spool copies r to a temporary file, hashing it, so its size is known
// before the tar header is written.
func spool(dir string, r io.Reader) (*os.File, int64, string, error) {
	f, err := os.CreateTemp(dir, "mailsail-backup-*")
	if err != nil {
		return nil, 0, "", err
	}
	_ = os.Remove(f.Name()) // gone when closed
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), r)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, 0, "", err
	}
	return f, n, hex.EncodeToString(sum.Sum(nil)), nil
}

func writeObject(ctx context.Context, tw *tar.Writer, blobs storage.Store, key, dir string, at time.Time) (int64, error) {
	rc, err := blobs.Get(ctx, key)
	if err != nil {
		return 0, err
	}
	f, n, sum, err := spool(dir, rc)
	rc.Close()
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := tw.WriteHeader(&tar.Header{Name: "objects/" + key, Mode: 0o600, Size: n, ModTime: at, Format: tar.FormatPAX, PAXRecords: map[string]string{paxSHA256: sum}}); err != nil {
		return 0, err
	}
	_, err = io.Copy(tw, f)
	return n, err
}

func writeTable(ctx context.Context, tx pgx.Tx, tw *tar.Writer, t table, dir string, at time.Time) (int64, error) {
	pr, pw := io.Pipe()
	var tag int64
	done := make(chan error, 1)
	go func() {
		ct, err := tx.Conn().PgConn().CopyTo(ctx, pw, "COPY (SELECT "+quoteCols(t.columns)+" FROM "+pgx.Identifier{"public", t.name}.Sanitize()+") TO STDOUT")
		tag = ct.RowsAffected()
		pw.CloseWithError(err)
		done <- err
	}()
	f, n, sum, err := spool(dir, pr)
	if err != nil {
		pr.CloseWithError(err) // stops the copy if it is still writing
	}
	if cerr := <-done; err == nil {
		err = cerr
	}
	if err != nil {
		if f != nil {
			f.Close()
		}
		return 0, err
	}
	defer f.Close()
	cols, _ := json.Marshal(t.columns)
	pax := map[string]string{paxSHA256: sum, paxRows: strconv.FormatInt(tag, 10), paxColumns: string(cols)}
	if err := tw.WriteHeader(&tar.Header{Name: "db/" + t.name + ".copy", Mode: 0o600, Size: n, ModTime: at, Format: tar.FormatPAX, PAXRecords: pax}); err != nil {
		return 0, err
	}
	_, err = io.Copy(tw, f)
	return tag, err
}

// RestoreOptions are a restore's settings.
type RestoreOptions struct {
	MasterKey []byte
	// Force restores over a database that already has workspaces; their
	// data is replaced.
	Force bool
	// OtherKey restores although the backup was made with another master
	// key: secrets in it (relay credentials, TOTP) will not open.
	OtherKey bool
}

// Errors a restore refuses with.
var (
	ErrNotEmpty      = errors.New("backup: the database already has workspaces; restore into an empty one (or --force to replace them)")
	ErrOtherKey      = errors.New("backup: the backup was made with another master key; set the same MAILSAIL_MASTER_KEY (or --other-key to restore without its secrets)")
	ErrSchema        = errors.New("backup: the backup's schema version differs from this server's")
	ErrNotABackup    = errors.New("backup: not a Mailsail backup")
	ErrChecksum      = errors.New("backup: an entry is damaged (checksum differs)")
	ErrMissingObject = errors.New("backup: an object on the backup's list is missing from storage")
)

// ReadHeader reads only the archive's header.
func ReadHeader(r io.Reader) (Header, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Header{}, ErrNotABackup
	}
	tr := tar.NewReader(gz)
	return readHeader(tr)
}

func readHeader(tr *tar.Reader) (Header, error) {
	var h Header
	hd, err := tr.Next()
	if err != nil || hd.Name != "backup.json" || hd.Size > 1<<20 {
		return h, ErrNotABackup
	}
	if err := json.NewDecoder(tr).Decode(&h); err != nil || h.Format == 0 {
		return h, ErrNotABackup
	}
	if h.Format > Format {
		return h, fmt.Errorf("backup: format %d is newer than this server reads (%d); restore with a newer Mailsail", h.Format, Format)
	}
	return h, nil
}

// Restore loads a backup into the database pool (already migrated to the
// backup's schema version) and the object store. It is one transaction:
// on any error the database is left as it was.
func Restore(ctx context.Context, pool *pgxpool.Pool, blobs storage.Store, r io.Reader, opt RestoreOptions) (Header, Summary, error) {
	var sum Summary
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Header{}, sum, ErrNotABackup
	}
	tr := tar.NewReader(gz)
	h, err := readHeader(tr)
	if err != nil {
		return h, sum, err
	}
	if h.KeyCheck != KeyCheck(opt.MasterKey) && !opt.OtherKey {
		return h, sum, ErrOtherKey
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return h, sum, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	schema, err := schemaVersion(ctx, tx)
	if err != nil {
		return h, sum, err
	}
	if schema != h.Schema {
		return h, sum, fmt.Errorf("%w: backup %d, server %d; restore with the Mailsail version that made it (%s), then upgrade", ErrSchema, h.Schema, schema, h.Version)
	}
	var tenants int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenants); err != nil {
		return h, sum, err
	}
	if tenants > 0 && !opt.Force {
		return h, sum, ErrNotEmpty
	}
	names := make([]string, len(h.Tables))
	for i, t := range h.Tables {
		names[i] = pgx.Identifier{"public", t}.Sanitize()
	}
	if len(names) > 0 {
		if err := truncate(ctx, tx, names); err != nil {
			return h, sum, fmt.Errorf("empty the tables: %w", err)
		}
	}
	// The rows go back as they were: triggers that derive rows from others
	// (counts, the JMAP change log) stay off while they load. Constraint
	// triggers (foreign keys) stay on.
	for _, n := range names {
		if _, err := tx.Exec(ctx, "ALTER TABLE "+n+" DISABLE TRIGGER USER"); err != nil {
			return h, sum, fmt.Errorf("pause triggers: %w", err)
		}
	}

	for {
		hd, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return h, sum, fmt.Errorf("read backup: %w", err)
		}
		switch {
		case strings.HasPrefix(hd.Name, "objects/"):
			key := strings.TrimPrefix(hd.Name, "objects/")
			if err := storage.ValidateKey(key); err != nil {
				return h, sum, fmt.Errorf("object %q: %w", key, err)
			}
			if err := restoreObject(ctx, blobs, key, tr, hd); err != nil {
				return h, sum, fmt.Errorf("object %s: %w", key, err)
			}
			sum.Objects++
			sum.Bytes += hd.Size
		case hd.Name == "objects.list":
			n, err := checkObjects(ctx, blobs, tr)
			if err != nil {
				return h, sum, err
			}
			sum.Objects += n
		case strings.HasPrefix(hd.Name, "db/") && strings.HasSuffix(hd.Name, ".copy"):
			name := strings.TrimSuffix(strings.TrimPrefix(hd.Name, "db/"), ".copy")
			if !slices.Contains(h.Tables, name) {
				return h, sum, fmt.Errorf("backup: table %s is not in the header", name)
			}
			n, err := restoreTable(ctx, tx, name, tr, hd)
			if err != nil {
				return h, sum, fmt.Errorf("table %s: %w", name, err)
			}
			sum.Tables++
			sum.Rows += n
		default:
			return h, sum, fmt.Errorf("backup: unexpected entry %q", hd.Name)
		}
	}
	if sum.Tables != len(h.Tables) {
		return h, sum, fmt.Errorf("backup: %d of %d tables in the archive; it is cut short", sum.Tables, len(h.Tables))
	}
	if err := resetSequences(ctx, tx); err != nil {
		return h, sum, err
	}
	if err := renumberIMAP(ctx, tx); err != nil {
		return h, sum, err
	}
	for _, n := range names {
		if _, err := tx.Exec(ctx, "ALTER TABLE "+n+" ENABLE TRIGGER USER"); err != nil {
			return h, sum, fmt.Errorf("resume triggers: %w", err)
		}
	}
	return h, sum, tx.Commit(ctx)
}

func restoreObject(ctx context.Context, blobs storage.Store, key string, tr *tar.Reader, hd *tar.Header) error {
	sum := sha256.New()
	if err := blobs.Put(ctx, key, io.TeeReader(tr, sum), hd.Size); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != hd.PAXRecords[paxSHA256] {
		_ = blobs.Delete(ctx, key)
		return ErrChecksum
	}
	return nil
}

func checkObjects(ctx context.Context, blobs storage.Store, r io.Reader) (int, error) {
	n := 0
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), 64<<10)
	for s.Scan() {
		key, size, ok := strings.Cut(s.Text(), "\t")
		if !ok {
			continue
		}
		info, err := blobs.Stat(ctx, key)
		if err != nil {
			return n, fmt.Errorf("%w: %s", ErrMissingObject, key)
		}
		if strconv.FormatInt(info.Size, 10) != size {
			return n, fmt.Errorf("%w: %s has another size", ErrMissingObject, key)
		}
		n++
	}
	return n, s.Err()
}

func restoreTable(ctx context.Context, tx pgx.Tx, name string, tr *tar.Reader, hd *tar.Header) (int64, error) {
	var cols []string
	if err := json.Unmarshal([]byte(hd.PAXRecords[paxColumns]), &cols); err != nil || len(cols) == 0 {
		return 0, ErrNotABackup
	}
	sum := sha256.New()
	ct, err := tx.Conn().PgConn().CopyFrom(ctx, io.TeeReader(tr, sum), "COPY "+pgx.Identifier{"public", name}.Sanitize()+" ("+quoteCols(cols)+") FROM STDIN")
	if err != nil {
		return 0, err
	}
	if hex.EncodeToString(sum.Sum(nil)) != hd.PAXRecords[paxSHA256] {
		return 0, ErrChecksum
	}
	if want := hd.PAXRecords[paxRows]; want != "" && want != strconv.FormatInt(ct.RowsAffected(), 10) {
		return 0, fmt.Errorf("%w: %d rows, %s expected", ErrChecksum, ct.RowsAffected(), want)
	}
	return ct.RowsAffected(), nil
}

// resetSequences moves every column's sequence past the restored values.
func resetSequences(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `
		SELECT s.relname, t.relname, a.attname FROM pg_class s
		JOIN pg_depend d ON d.objid = s.oid AND d.classid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')
		JOIN pg_class t ON t.oid = d.refobjid
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
		JOIN pg_namespace n ON n.oid = s.relnamespace
		WHERE s.relkind = 'S' AND n.nspname = 'public'`)
	if err != nil {
		return err
	}
	type seq struct{ seq, table, col string }
	var seqs []seq
	for rows.Next() {
		var s seq
		if err := rows.Scan(&s.seq, &s.table, &s.col); err != nil {
			return err
		}
		seqs = append(seqs, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range seqs {
		q := fmt.Sprintf(`SELECT setval(%s, coalesce((SELECT max(%s) FROM %s), 0) + 1, false)`,
			quoteLiteral(pgx.Identifier{"public", s.seq}.Sanitize()), pgx.Identifier{s.col}.Sanitize(), pgx.Identifier{"public", s.table}.Sanitize())
		if _, err := tx.Exec(ctx, q); err != nil {
			return fmt.Errorf("reset sequence %s: %w", s.seq, err)
		}
	}
	return nil
}

// renumberIMAP gives every folder a new UIDVALIDITY: the restored UID
// counters are those of the backup, so UIDs handed out after it may be
// handed out again, and IMAP clients must drop what they cached.
func renumberIMAP(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `
		SELECT setval('imap_uidvalidity_seq', greatest(extract(epoch FROM now())::bigint,
			(SELECT coalesce(max(uidvalidity), 0) FROM imap_folder_uids), (SELECT last_value FROM imap_uidvalidity_seq)));
		UPDATE imap_folder_uids SET uidvalidity = nextval('imap_uidvalidity_seq')`)
	if err != nil {
		return fmt.Errorf("renumber IMAP folders: %w", err)
	}
	return nil
}

func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// truncate empties the tables. On a running server its background work can
// hold some of them while the locks are taken; a deadlock is tried again.
func truncate(ctx context.Context, tx pgx.Tx, names []string) error {
	for try := 1; ; try++ {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		_, err = sp.Exec(ctx, "TRUNCATE "+strings.Join(names, ", ")+" CASCADE")
		if err == nil {
			return sp.Commit(ctx)
		}
		_ = sp.Rollback(ctx)
		var pe *pgconn.PgError
		if try == 5 || !errors.As(err, &pe) || pe.Code != "40P01" {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * 200 * time.Millisecond):
		}
	}
}
