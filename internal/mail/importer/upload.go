package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
)

const (
	// maxZipEntries is the most entries a zip may have.
	maxZipEntries = 1_000_000
	// maxRatio is the most an entry of over a megabyte may expand when
	// decompressed; more is a zip bomb, not mail or documents.
	maxRatio = 200
	// DriveFolder is the folder a Takeout archive's Drive files go into,
	// at the top of the owner's drive.
	DriveFolder = "Google Drive"
)

// uploadCursor is how far an upload import got.
type uploadCursor struct {
	// File is the file being imported; Offset is how far into it, for an
	// mbox file.
	File   int   `json:"file,omitempty"`
	Offset int64 `json:"offset"`
	// Entry is the zip entry being imported; Inner is how far into it,
	// decompressed, for an mbox entry.
	Entry int   `json:"entry,omitempty"`
	Inner int64 `json:"inner,omitempty"`
	// QuotaFull counts Drive files left out for want of space.
	QuotaFull int `json:"quota_full,omitempty"`
}

// upload is one run of an upload import.
type upload struct {
	svc   *Service
	ctx   context.Context
	st    *state
	p     *progress
	cur   *uploadCursor
	parts []part
	own   map[string]bool
	// owner is who gets the calendars, contacts and Drive files: the
	// mailbox's owner, else who started the import. Loaded when needed.
	owner    *auth.Identity
	ownerErr error
	// folders caches Drive folders by path.
	folders map[string]uuid.UUID
}

func (s *Service) loadParts(ctx context.Context, st *state) ([]part, error) {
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
	return parts, err
}

// workUpload imports an upload's files one after the other.
func (s *Service) workUpload(ctx context.Context, st *state, p *progress) (bool, error) {
	var cur uploadCursor
	_ = json.Unmarshal(st.cursor, &cur)
	parts, err := s.loadParts(ctx, st)
	if err != nil {
		return false, err
	}
	own, err := s.ownAddresses(ctx, st)
	if err != nil {
		return false, err
	}
	files := st.files
	if len(files) == 0 {
		files = []UploadFile{{Name: st.filename, Size: st.uploadSize}}
	}
	u := &upload{svc: s, ctx: ctx, st: st, p: p, cur: &cur, parts: parts, own: own}
	p.save = func() error { return s.checkpoint(ctx, st, cur) }
	var start int64
	for i := range cur.File {
		start += files[i].Size
	}
	for first := true; cur.File < len(files); first = false {
		if !first && !p.more() {
			return false, p.save()
		}
		f := files[cur.File]
		done, err := u.file(f, start)
		if err != nil {
			return false, err
		}
		if !done {
			return false, p.save()
		}
		start += f.Size
		cur.File, cur.Offset, cur.Entry, cur.Inner = cur.File+1, 0, 0, 0
		st.bytesDone = start
		if err := p.save(); err != nil {
			return false, err
		}
	}
	if cur.QuotaFull > 0 {
		st.note = fmt.Sprintf("The storage is full: %d Drive files were not imported. Make room, then import the archive again to add them.", cur.QuotaFull)
	}
	st.bytesDone = st.uploadSize
	return true, p.save()
}

// section reads size bytes of the upload from offset on.
func (u *upload) section(offset, size int64) io.ReadCloser {
	pr := newPartsReader(u.ctx, u.svc.blobs, u.parts, offset)
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(pr, size), pr}
}

// file imports one file of the upload, which starts at start. It reports
// whether the file is done.
func (u *upload) file(f UploadFile, start int64) (bool, error) {
	r := u.section(start, min(f.Size, 512))
	head, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return false, err
	}
	switch kindOf(f.Name, head) {
	case "zip":
		return u.zip(f, start)
	case "mbox":
		r := u.section(start+u.cur.Offset, f.Size-u.cur.Offset)
		defer r.Close()
		done, err := u.mbox(r, u.cur.Offset, func(end int64) {
			u.cur.Offset = end
			u.st.bytesDone = start + end
		})
		if errors.Is(err, errNotMbox) {
			return false, &permanentError{msg: fmt.Sprintf("%s is not an mbox file. In Google Takeout, choose Mail and download the .zip or .mbox file.", f.Name)}
		}
		return done, err
	case "eml":
		if f.Size > MaxMessageBytes {
			return true, u.p.done(rejected)
		}
		r := u.section(start, f.Size)
		defer r.Close()
		raw, err := io.ReadAll(r)
		if err != nil {
			return false, err
		}
		return true, u.eml(raw)
	case "ics", "vcf":
		if f.Size > maxCardFile {
			return true, u.tooLarge(kindOf(f.Name, head))
		}
		r := u.section(start, f.Size)
		defer r.Close()
		data, err := io.ReadAll(r)
		if err != nil {
			return false, err
		}
		if kindOf(f.Name, head) == "ics" {
			return true, u.calendar(f.Name, data)
		}
		return true, u.contacts(data)
	}
	return false, &permanentError{msg: fmt.Sprintf("Mailsail cannot import %s. Choose .mbox, .eml, .zip, .ics or .vcf files.", f.Name)}
}

// maxCardFile is the largest .ics or .vcf file read; both services take
// at most 20 MB.
const maxCardFile = 20 << 20

// kindOf tells what a file is from its name and, when it has one, its
// first bytes: zip, mbox, eml, ics, vcf, or "" for something else.
func kindOf(name string, head []byte) string {
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")) {
		return "zip"
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".zip":
		return "zip"
	case ".mbox", ".mbx":
		return "mbox"
	case ".eml":
		return "eml"
	case ".ics", ".ical", ".icalendar":
		return "ics"
	case ".vcf", ".vcard":
		return "vcf"
	}
	t := bytes.TrimLeft(head, "\ufeff \t\r\n")
	upper := bytes.ToUpper(t[:min(len(t), 16)])
	switch {
	case bytes.HasPrefix(t, []byte("From ")):
		return "mbox"
	case bytes.HasPrefix(upper, []byte("BEGIN:VCALENDAR")):
		return "ics"
	case bytes.HasPrefix(upper, []byte("BEGIN:VCARD")):
		return "vcf"
	case looksLikeHeader(t):
		return "eml"
	}
	return ""
}

// looksLikeHeader reports whether b starts with a header field, such as
// "Received:" or "From:".
func looksLikeHeader(b []byte) bool {
	i := bytes.IndexByte(b, ':')
	if i < 1 || i > 76 {
		return false
	}
	for _, c := range b[:i] {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

// mailItem is how a message from a file is filed: by its Gmail labels if
// it has them, else to Sent when the mailbox wrote it and to the Inbox
// otherwise, already read.
func (u *upload) mailItem(raw []byte, received time.Time) (item, bool) {
	it := item{Raw: raw, Received: received}
	if labels := gmailHeader(raw); labels != nil {
		it.Place, it.Keywords = labels.Place, labels.Keywords
		return it, labels.Skip
	}
	it.Place, it.Keywords = plainPlacement(raw, u.own), []string{"$seen"}
	return it, false
}

// eml files one message.
func (u *upload) eml(raw []byte) error {
	// Some apps start a saved message with an mbox "From " line.
	if bytes.HasPrefix(raw, []byte("From ")) {
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		}
	}
	if !looksLikeHeader(bytes.TrimLeft(raw, "\ufeff \t\r\n")) {
		return u.p.done(rejected)
	}
	it, skip := u.mailItem(raw, time.Time{})
	o := skipped
	if !skip {
		var err error
		if o, err = u.p.file(it); err != nil {
			return err
		}
	}
	return u.p.done(o)
}

// mbox files the messages of r, which is offset bytes into an mbox; at
// is told where the next message starts after each one. It reports
// whether it reached the end.
func (u *upload) mbox(r io.Reader, offset int64, at func(end int64)) (bool, error) {
	sc := newMboxScanner(r, offset, MaxMessageBytes)
	// At least one message per run, so every run makes progress.
	for first := true; first || u.p.more(); first = false {
		m, err := sc.Next()
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		o := rejected
		if !m.TooLarge {
			it, skip := u.mailItem(m.Raw, m.From)
			it.Pieces = m.Pieces
			if skip {
				o = skipped
			} else if o, err = u.p.file(it); err != nil {
				return false, err
			}
		}
		at(m.End)
		if err := u.p.done(o); err != nil {
			return false, err
		}
	}
	return false, nil
}

// tooLarge counts a file of the kind that is too large to import.
func (u *upload) tooLarge(kind string) error {
	switch kind {
	case "ics":
		return u.p.tally(&u.st.counts.Events, 0, 0, 1)
	case "vcf":
		return u.p.tally(&u.st.counts.Contacts, 0, 0, 1)
	case "drive":
		return u.p.tally(&u.st.counts.Files, 0, 0, 1)
	}
	return u.p.done(rejected)
}

// rejectedInput is an error about the data itself, not a passing failure:
// the item is counted as failed and the import goes on.
func rejectedInput(err error) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500
}

// ownerIdentity is who gets the calendars, contacts and Drive files.
func (u *upload) ownerIdentity() (*auth.Identity, error) {
	if u.owner != nil || u.ownerErr != nil {
		return u.owner, u.ownerErr
	}
	id := &auth.Identity{TenantID: u.st.tenantID}
	err := u.svc.store.TenantTx(u.ctx, u.st.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(u.ctx, `
			SELECT id, email, display_name, role FROM users
			WHERE id = coalesce((SELECT user_id FROM mailbox_members WHERE mailbox_id = $1 AND permission = 'owner' ORDER BY user_id LIMIT 1), $2)`,
			u.st.mailboxID, u.st.createdBy).Scan(&id.UserID, &id.Email, &id.DisplayName, &id.Role)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		u.ownerErr = &permanentError{msg: "The mailbox has no owner to give the calendars, contacts and files to."}
		return nil, u.ownerErr
	}
	if err != nil {
		return nil, err
	}
	u.owner = id
	return id, nil
}

// noOwner is ownerIdentity's error for a mailbox nobody owns: what needs
// an owner is counted as failed.
func noOwner(err error) bool {
	var perm *permanentError
	return errors.As(err, &perm)
}

// calendar imports an .ics file into a calendar of its own, named as in
// the file: the one made by an earlier import of it, or a new one.
func (u *upload) calendar(filename string, data []byte) error {
	cals := u.svc.cals
	if cals == nil {
		return nil
	}
	owner, err := u.ownerIdentity()
	if noOwner(err) {
		return u.p.tally(&u.st.counts.Events, 0, 0, 1)
	} else if err != nil {
		return err
	}
	name := calendarName(filename, data)
	list, err := cals.Calendars(u.ctx, owner)
	if err != nil {
		return err
	}
	var calID uuid.UUID
	created := false
	for _, c := range list {
		if c.OwnerID == owner.UserID && c.SourceURL == "" && c.Name == name {
			calID = c.ID
			break
		}
	}
	if calID == uuid.Nil {
		c, err := cals.Create(u.ctx, owner, calendar.Input{Name: &name})
		if rejectedInput(err) {
			return u.p.tally(&u.st.counts.Events, 0, 0, 1)
		}
		if err != nil {
			return err
		}
		calID, created = c.ID, true
	}
	res, err := cals.ImportMissing(u.ctx, owner, calID, data)
	if rejectedInput(err) {
		if created {
			_ = cals.Delete(u.ctx, owner, calID)
		}
		return u.p.tally(&u.st.counts.Events, 0, 0, 1)
	}
	if err != nil {
		return err
	}
	return u.p.tally(&u.st.counts.Events, res.Created+res.Updated, res.Existing, res.Skipped)
}

// calendarName is the name an .ics file gives its calendar
// (X-WR-CALNAME), else the file's name without its extension.
func calendarName(filename string, data []byte) string {
	name := ""
	for line := range bytes.SplitSeq(data[:min(len(data), 64<<10)], []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		if bytes.HasPrefix(bytes.ToUpper(line), []byte("BEGIN:VEVENT")) {
			break
		}
		if k, v, ok := bytes.Cut(line, []byte(":")); ok && bytes.EqualFold(bytes.SplitN(k, []byte(";"), 2)[0], []byte("X-WR-CALNAME")) {
			name = strings.TrimSpace(strings.NewReplacer(`\,`, ",", `\;`, ";", `\\`, `\`).Replace(string(v)))
			break
		}
	}
	if name == "" {
		name = strings.TrimSpace(strings.TrimSuffix(path.Base(filename), path.Ext(filename)))
	}
	// Calendar names are at most 200 bytes; cut on a character boundary.
	for len(name) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = strings.TrimSpace(name[:len(name)-size])
	}
	if name == "" {
		name = "Calendar"
	}
	return name
}

// contacts imports a .vcf file into the owner's default address book.
func (u *upload) contacts(data []byte) error {
	cards := u.svc.cards
	if cards == nil {
		return nil
	}
	owner, err := u.ownerIdentity()
	if noOwner(err) {
		return u.p.tally(&u.st.counts.Contacts, 0, 0, 1)
	} else if err != nil {
		return err
	}
	books, err := cards.Books(u.ctx, owner)
	if err != nil {
		return err
	}
	if len(books) == 0 {
		return errors.New("importer: no address book")
	}
	res, err := cards.ImportMissing(u.ctx, owner, books[0].ID, data)
	if rejectedInput(err) {
		return u.p.tally(&u.st.counts.Contacts, res.Created+res.Updated, res.Existing, res.Skipped+1)
	}
	if err != nil {
		return err
	}
	return u.p.tally(&u.st.counts.Contacts, res.Created+res.Updated, res.Existing, res.Skipped)
}
