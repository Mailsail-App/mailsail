package importer

import (
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// partsAt reads a section of an upload at any offset, for archive/zip.
// It keeps the last part it read in memory: reading an entry goes through
// a part once, and only jumps load a part again.
type partsAt struct {
	ctx   context.Context
	blobs storage.Store
	parts []part
	// starts are the upload offsets the parts start at.
	starts     []int64
	base, size int64
	loaded     int
	buf        []byte
}

func newPartsAt(ctx context.Context, blobs storage.Store, parts []part, base, size int64) *partsAt {
	r := &partsAt{ctx: ctx, blobs: blobs, parts: parts, base: base, size: size, loaded: -1}
	var at int64
	for _, p := range parts {
		r.starts = append(r.starts, at)
		at += p.Size
	}
	return r
}

func (r *partsAt) load(i int) error {
	if r.loaded == i {
		return nil
	}
	r.loaded = -1
	rc, err := r.blobs.Get(r.ctx, r.parts[i].Key)
	if err != nil {
		return err
	}
	defer rc.Close()
	if int64(cap(r.buf)) < r.parts[i].Size {
		r.buf = make([]byte, r.parts[i].Size)
	}
	r.buf = r.buf[:r.parts[i].Size]
	if _, err := io.ReadFull(rc, r.buf); err != nil {
		return err
	}
	r.loaded = i
	return nil
}

func (r *partsAt) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("importer: negative offset")
	}
	n := 0
	for n < len(b) && off < r.size {
		abs := r.base + off
		i := sort.Search(len(r.parts), func(i int) bool { return r.starts[i]+r.parts[i].Size > abs })
		if i == len(r.parts) {
			break
		}
		if err := r.load(i); err != nil {
			return n, err
		}
		k := copy(b[n:min(int64(len(b)), int64(n)+r.size-off)], r.buf[abs-r.starts[i]:])
		n += k
		off += int64(k)
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// corrupt reports whether err is about a damaged entry rather than a
// passing failure to read the upload.
func corrupt(err error) bool {
	var ce flate.CorruptInputError
	return errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrAlgorithm) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &ce)
}

// bomb reports whether an entry expands too much to be honest data.
func bomb(f *zip.File) bool {
	return f.Method != zip.Store && f.UncompressedSize64 > 1<<20 && f.UncompressedSize64/max(f.CompressedSize64, 1) > maxRatio
}

// zip imports the entries of a zip file, such as a Google Takeout
// archive: mail (.mbox, .eml), calendars (.ics), contacts (.vcf) and the
// files of its Drive folder. Anything else in it is left out.
func (u *upload) zip(f UploadFile, start int64) (bool, error) {
	zr, err := zip.NewReader(newPartsAt(u.ctx, u.svc.blobs, u.parts, start, f.Size), f.Size)
	if errors.Is(err, zip.ErrInsecurePath) {
		err = nil // names are checked one by one below
	}
	if corrupt(err) {
		return false, &permanentError{msg: fmt.Sprintf("%s is not a zip file Mailsail can read.", f.Name)}
	}
	if err != nil {
		return false, err
	}
	if len(zr.File) > maxZipEntries {
		return false, &permanentError{msg: fmt.Sprintf("%s has more than %d files. Split the export into smaller archives.", f.Name, maxZipEntries)}
	}
	for first := true; u.cur.Entry < len(zr.File); first = false {
		if !first && !u.p.more() {
			return false, nil
		}
		zf := zr.File[u.cur.Entry]
		done, err := u.entry(zf, start)
		if err != nil || !done {
			return false, err
		}
		u.cur.Entry++
		u.cur.Inner = 0
		if off, err := zf.DataOffset(); err == nil {
			u.st.bytesDone = start + min(off+int64(zf.CompressedSize64), f.Size)
		}
	}
	return true, nil
}

// entryPath splits an entry's name into clean segments; nil means the
// entry is to be left out.
func entryPath(name string) []string {
	name = strings.ReplaceAll(name, `\`, "/")
	var segs []string
	for s := range strings.SplitSeq(name, "/") {
		switch s {
		case "", ".":
			continue
		case "..":
			return nil
		}
		segs = append(segs, s)
	}
	if len(segs) == 0 || segs[0] == "__MACOSX" || segs[len(segs)-1] == ".DS_Store" {
		return nil
	}
	return segs
}

// drivePath is the path under a Takeout archive's Drive folder
// ("Takeout/Drive/…"), or nil for an entry outside it.
func drivePath(segs []string) []string {
	for i, s := range segs[:min(len(segs), 2)] {
		if (strings.EqualFold(s, "Drive") || strings.EqualFold(s, "Google Drive")) && (i == 0 || strings.EqualFold(segs[0], "Takeout")) {
			return segs[i+1:]
		}
	}
	return nil
}

// entry imports one zip entry and reports whether it is done.
func (u *upload) entry(zf *zip.File, start int64) (bool, error) {
	segs := entryPath(zf.Name)
	if segs == nil {
		return true, nil
	}
	isDir := strings.HasSuffix(zf.Name, "/") || zf.FileInfo().IsDir()
	if rest := drivePath(segs); rest != nil {
		if len(rest) == 0 || u.svc.drive == nil {
			return true, nil
		}
		if isDir {
			// Folders are made so that empty ones come along too.
			_, err := u.driveFolder(rest)
			if noOwner(err) || rejectedInput(err) {
				err = nil
			}
			return true, err
		}
		return true, u.driveFile(zf, rest)
	}
	if isDir {
		return true, nil
	}
	name := segs[len(segs)-1]
	kind := kindOf(name, nil)
	switch kind {
	case "mbox":
		return u.zipMbox(zf, start)
	case "eml", "ics", "vcf":
		limit := int64(maxCardFile)
		if kind == "eml" {
			limit = MaxMessageBytes
		}
		data, err := u.read(zf, limit)
		if errors.Is(err, errTooLarge) || corrupt(err) {
			return true, u.tooLarge(kind)
		}
		if err != nil {
			return false, err
		}
		switch kind {
		case "eml":
			return true, u.eml(data)
		case "ics":
			return true, u.calendar(name, data)
		default:
			return true, u.contacts(data)
		}
	}
	return true, nil
}

var errTooLarge = errors.New("entry too large")

// read reads a whole entry of at most limit bytes.
func (u *upload) read(zf *zip.File, limit int64) ([]byte, error) {
	if zf.UncompressedSize64 > uint64(limit) || bomb(zf) {
		return nil, errTooLarge
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, nil
}

// zipMbox imports an mbox inside a zip. A run that stops in the middle
// saves how far it got, decompressed; the next one decompresses the
// entry again up to there.
func (u *upload) zipMbox(zf *zip.File, start int64) (bool, error) {
	if bomb(zf) {
		return true, u.p.done(rejected)
	}
	rc, err := zf.Open()
	if corrupt(err) {
		return true, u.p.done(rejected)
	}
	if err != nil {
		return false, err
	}
	defer rc.Close()
	if u.cur.Inner > 0 {
		if _, err := io.CopyN(io.Discard, rc, u.cur.Inner); err != nil {
			if corrupt(err) {
				return true, u.p.done(rejected)
			}
			return false, err
		}
	}
	dataOff, _ := zf.DataOffset()
	full := max(int64(zf.UncompressedSize64), 1)
	done, err := u.mbox(rc, u.cur.Inner, func(end int64) {
		u.cur.Inner = end
		u.st.bytesDone = start + dataOff + int64(float64(zf.CompressedSize64)*float64(min(end, full))/float64(full))
	})
	switch {
	case errors.Is(err, errNotMbox), corrupt(err):
		// What was read stays; the rest of the entry is lost.
		return true, u.p.done(rejected)
	case err != nil:
		return false, err
	}
	return done, nil
}

// driveFolder finds or makes the Drive folder at path, under DriveFolder.
func (u *upload) driveFolder(dirs []string) (uuid.UUID, error) {
	owner, err := u.ownerIdentity()
	if err != nil {
		return uuid.Nil, err
	}
	if u.folders == nil {
		u.folders = map[string]uuid.UUID{}
	}
	full := append([]string{DriveFolder}, dirs...)
	var parent *uuid.UUID
	for i := range full {
		key := strings.Join(full[:i+1], "/")
		id, ok := u.folders[key]
		if !ok {
			if id, err = u.svc.drive.EnsureFolder(u.ctx, owner, parent, full[i]); err != nil {
				return uuid.Nil, err
			}
			u.folders[key] = id
		}
		parent = &id
	}
	return *parent, nil
}

// driveFile copies a file of the archive's Drive folder into the owner's
// drive, unless a file of that name is already in its folder. Documents
// Google exported (.docx, .xlsx, …) are imported as those files.
func (u *upload) driveFile(zf *zip.File, rest []string) error {
	if u.svc.drive == nil {
		return nil
	}
	files := &u.st.counts.Files
	if zf.UncompressedSize64 > drive.MaxFileSize || bomb(zf) {
		return u.p.tally(files, 0, 0, 1)
	}
	parent, err := u.driveFolder(rest[:len(rest)-1])
	if noOwner(err) || rejectedInput(err) {
		return u.p.tally(files, 0, 0, 1)
	}
	if err != nil {
		return err
	}
	owner, _ := u.ownerIdentity()
	rc, err := zf.Open()
	if corrupt(err) {
		return u.p.tally(files, 0, 0, 1)
	}
	if err != nil {
		return err
	}
	defer rc.Close()
	added, err := u.svc.drive.ImportFile(u.ctx, owner, &parent, rest[len(rest)-1], int64(zf.UncompressedSize64), rc)
	switch {
	case err == nil && added:
		return u.p.tally(files, 1, 0, 0)
	case err == nil:
		return u.p.tally(files, 0, 1, 0)
	case errors.Is(err, drive.ErrQuotaExceeded):
		u.cur.QuotaFull++
		return u.p.tally(files, 0, 0, 1)
	case rejectedInput(err), corrupt(err):
		return u.p.tally(files, 0, 0, 1)
	}
	return err
}
