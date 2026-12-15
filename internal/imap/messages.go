package imap

import (
	"bufio"
	"bytes"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/textproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/jmap"
)

// chunk is how many messages one database read or JMAP call covers.
const chunk = jmap.MaxObjectsInSet

// msg is what IMAP needs of a stored message.
type msg struct {
	id       uuid.UUID
	uid      imap.UID
	keywords []string
	size     int64
	received time.Time
	blob     uuid.UUID
}

func (m *msg) has(k string) bool {
	for _, x := range m.keywords {
		if x == k {
			return true
		}
	}
	return false
}

// load reads the messages of the selected folder with these UIDs.
func (s *session) load(v *view, uids []imap.UID) (map[imap.UID]*msg, error) {
	list := make([]int64, len(uids))
	for i, u := range uids {
		list[i] = int64(u)
	}
	out := make(map[imap.UID]*msg, len(uids))
	err := s.srv.o.Store.TenantTx(s.ctx, v.box.acct.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(s.ctx, `SELECT id, uid, keywords, size, received_at, raw_blob_id FROM messages
			WHERE folder_id = $1 AND uid = ANY ($2)`, v.box.folder, list)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m := &msg{}
			var uid int64
			if err := rows.Scan(&m.id, &uid, &m.keywords, &m.size, &m.received, &m.blob); err != nil {
				return err
			}
			m.uid = imap.UID(uid)
			out[m.uid] = m
		}
		return rows.Err()
	})
	return out, err
}

// batches calls fn with the entries in groups of chunk.
func batches(entries []entry, fn func([]entry) error) error {
	for len(entries) > 0 {
		n := min(len(entries), chunk)
		if err := fn(entries[:n]); err != nil {
			return err
		}
		entries = entries[n:]
	}
	return nil
}

func uidsOf(entries []entry) []imap.UID {
	out := make([]imap.UID, len(entries))
	for i, e := range entries {
		out[i] = e.uid
	}
	return out
}

// patchKeywords changes messages' keywords: per message id, keywords to
// set (true) or clear (false).
func (s *session) patchKeywords(a *jmap.Account, patches map[uuid.UUID]map[string]bool) error {
	update := map[string]any{}
	for id, p := range patches {
		patch := map[string]any{}
		for k, on := range p {
			if on {
				patch["keywords/"+k] = true
			} else {
				patch["keywords/"+k] = nil
			}
		}
		if len(patch) > 0 {
			update[id.String()] = patch
		}
	}
	if len(update) == 0 {
		return nil
	}
	_, err := s.set("Email/set", map[string]any{"accountId": a.ID.String(), "update": update})
	return err
}

func (s *session) Fetch(w *imapserver.FetchWriter, set imap.NumSet, o *imap.FetchOptions) error {
	v := s.sel
	markSeen := false
	for _, bs := range o.BodySection {
		markSeen = markSeen || !bs.Peek
	}
	for _, bs := range o.BinarySection {
		markSeen = markSeen || !bs.Peek
	}
	markSeen = markSeen && !v.readOnly
	needRaw := o.Envelope || o.BodyStructure != nil || len(o.BodySection) > 0 || len(o.BinarySection) > 0 || len(o.BinarySectionSize) > 0
	err := batches(v.resolve(set), func(entries []entry) error {
		msgs, err := s.load(v, uidsOf(entries))
		if err != nil {
			return err
		}
		if markSeen {
			patches := map[uuid.UUID]map[string]bool{}
			for _, m := range msgs {
				if !m.has("$seen") {
					patches[m.id] = map[string]bool{"$seen": true}
					m.keywords = append(m.keywords, "$seen")
				}
			}
			if err := s.patchKeywords(v.box.acct, patches); err != nil {
				return err
			}
			if len(patches) > 0 {
				v.dirty = true
			}
		}
		for _, e := range entries {
			m := msgs[e.uid]
			if m == nil {
				continue // gone since the client last heard
			}
			var raw []byte
			if needRaw {
				if raw, err = s.srv.o.JMAP.ReadRaw(s.ctx, v.box.acct.TenantID, m.blob); err != nil {
					return err
				}
			}
			if err := writeMessage(w.CreateMessage(e.seq), m, raw, o, markSeen); err != nil {
				return err
			}
		}
		return nil
	})
	return s.fail("fetch", err)
}

func writeMessage(w *imapserver.FetchResponseWriter, m *msg, raw []byte, o *imap.FetchOptions, withFlags bool) error {
	w.WriteUID(m.uid)
	if o.Flags || withFlags {
		w.WriteFlags(flags(m.keywords))
	}
	if o.InternalDate {
		w.WriteInternalDate(m.received)
	}
	if o.RFC822Size {
		w.WriteRFC822Size(m.size)
	}
	if o.Envelope {
		h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
		if err == nil {
			w.WriteEnvelope(imapserver.ExtractEnvelope(h))
		} else {
			w.WriteEnvelope(&imap.Envelope{})
		}
	}
	if o.BodyStructure != nil {
		w.WriteBodyStructure(imapserver.ExtractBodyStructure(bytes.NewReader(raw)))
	}
	for _, bs := range o.BodySection {
		buf := imapserver.ExtractBodySection(bytes.NewReader(raw), bs)
		if err := writeAll(w.WriteBodySection(bs, int64(len(buf))), buf); err != nil {
			return err
		}
	}
	for _, bs := range o.BinarySection {
		buf := imapserver.ExtractBinarySection(bytes.NewReader(raw), bs)
		if err := writeAll(w.WriteBinarySection(bs, int64(len(buf))), buf); err != nil {
			return err
		}
	}
	for _, bss := range o.BinarySectionSize {
		w.WriteBinarySectionSize(bss, imapserver.ExtractBinarySectionSize(bytes.NewReader(raw), bss))
	}
	return w.Close()
}

func writeAll(wc interface {
	Write([]byte) (int, error)
	Close() error
}, buf []byte) error {
	_, werr := wc.Write(buf)
	cerr := wc.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func (s *session) Store(w *imapserver.FetchWriter, set imap.NumSet, sf *imap.StoreFlags, _ *imap.StoreOptions) error {
	v := s.sel
	if v.readOnly {
		return errReadOnly
	}
	err := batches(v.resolve(set), func(entries []entry) error {
		msgs, err := s.load(v, uidsOf(entries))
		if err != nil {
			return err
		}
		patches := map[uuid.UUID]map[string]bool{}
		for _, m := range msgs {
			add, remove := applyStore(m.keywords, sf.Op, sf.Flags)
			if len(add)+len(remove) == 0 {
				continue
			}
			p := map[string]bool{}
			next := map[string]bool{}
			for _, k := range m.keywords {
				next[k] = true
			}
			for _, k := range add {
				p[k], next[k] = true, true
			}
			for _, k := range remove {
				p[k] = false
				delete(next, k)
			}
			patches[m.id] = p
			m.keywords = m.keywords[:0]
			for k := range next {
				m.keywords = append(m.keywords, k)
			}
		}
		if err := s.patchKeywords(v.box.acct, patches); err != nil {
			return err
		}
		if len(patches) > 0 {
			v.dirty = true
		}
		if sf.Silent {
			return nil
		}
		for _, e := range entries {
			if m := msgs[e.uid]; m != nil {
				if err := writeMessage(w.CreateMessage(e.seq), m, nil, &imap.FetchOptions{Flags: true}, true); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return s.fail("store", err)
}

// target finds the mailbox COPY, MOVE and APPEND write to.
func (s *session) target(name string) (*mbox, error) {
	t, err := s.tree()
	if err != nil {
		return nil, err
	}
	m := t.find(name)
	if m == nil || !m.selectable() {
		return nil, noErr(imap.ResponseCodeTryCreate, "No such mailbox")
	}
	if m.acct.ReadOnly() {
		return nil, errReadOnly
	}
	return m, nil
}

// copyTo files copies of messages into another mailbox and returns the
// UIDs they got there.
func (s *session) copyTo(dest *mbox, msgs []*msg) ([]imap.UID, error) {
	v := s.sel
	raws := make([][]byte, len(msgs))
	kws := make([]map[string]bool, len(msgs))
	received := make([]time.Time, len(msgs))
	for i, m := range msgs {
		raw, err := s.srv.o.JMAP.ReadRaw(s.ctx, v.box.acct.TenantID, m.blob)
		if err != nil {
			return nil, err
		}
		raws[i], received[i] = raw, m.received
		kws[i] = map[string]bool{}
		for _, k := range m.keywords {
			if !protectedKeywords[k] {
				kws[i][k] = true
			}
		}
	}
	ids, err := s.importRaw(dest, raws, kws, received)
	if err != nil {
		return nil, err
	}
	return s.uidsOf(dest, ids)
}

func (s *session) Copy(set imap.NumSet, destName string) (*imap.CopyData, error) {
	v := s.sel
	dest, err := s.target(destName)
	if err != nil {
		return nil, err
	}
	data := &imap.CopyData{UIDValidity: uint32(dest.uidValidity)}
	err = batches(v.resolve(set), func(entries []entry) error {
		loaded, err := s.load(v, uidsOf(entries))
		if err != nil {
			return err
		}
		var msgs []*msg
		for _, e := range entries {
			if m := loaded[e.uid]; m != nil {
				msgs = append(msgs, m)
			}
		}
		if len(msgs) == 0 {
			return nil
		}
		uids, err := s.copyTo(dest, msgs)
		if err != nil {
			return err
		}
		for i, m := range msgs {
			data.SourceUIDs.AddNum(m.uid)
			data.DestUIDs.AddNum(uids[i])
		}
		return nil
	})
	if err != nil {
		return nil, s.fail("copy", err)
	}
	if dest.folder == v.box.folder {
		v.dirty = true
	}
	return data, nil
}

func (s *session) Move(w *imapserver.MoveWriter, set imap.NumSet, destName string) error {
	v := s.sel
	if v.readOnly {
		return errReadOnly
	}
	dest, err := s.target(destName)
	if err != nil {
		return err
	}
	if dest.folder == v.box.folder {
		return noErr(imap.ResponseCodeCannot, "The messages are already in that mailbox")
	}
	data := &imap.CopyData{UIDValidity: uint32(dest.uidValidity)}
	var moved []imap.UID
	err = batches(v.resolve(set), func(entries []entry) error {
		loaded, err := s.load(v, uidsOf(entries))
		if err != nil {
			return err
		}
		var msgs []*msg
		for _, e := range entries {
			if m := loaded[e.uid]; m != nil {
				msgs = append(msgs, m)
			}
		}
		if len(msgs) == 0 {
			return nil
		}
		ids := make([]uuid.UUID, len(msgs))
		for i, m := range msgs {
			ids[i] = m.id
		}
		var uids []imap.UID
		if dest.acct.ID == v.box.acct.ID {
			update := map[string]any{}
			for _, id := range ids {
				update[id.String()] = map[string]any{"mailboxIds": map[string]bool{dest.folder.String(): true}}
			}
			if _, err := s.set("Email/set", map[string]any{"accountId": dest.acct.ID.String(), "update": update}); err != nil {
				return err
			}
			if uids, err = s.uidsOf(dest, ids); err != nil {
				return err
			}
		} else {
			if uids, err = s.copyTo(dest, msgs); err != nil {
				return err
			}
			if err := s.destroy(v.box.acct, ids); err != nil {
				return err
			}
		}
		for i, m := range msgs {
			data.SourceUIDs.AddNum(m.uid)
			data.DestUIDs.AddNum(uids[i])
			moved = append(moved, m.uid)
		}
		return nil
	})
	if err != nil {
		return s.fail("move", err)
	}
	if len(moved) == 0 {
		return nil
	}
	if err := w.WriteCopyData(data); err != nil {
		return err
	}
	return v.expunge(moved, w.WriteExpunge)
}

func (s *session) destroy(a *jmap.Account, ids []uuid.UUID) error {
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = id.String()
	}
	_, err := s.set("Email/set", map[string]any{"accountId": a.ID.String(), "destroy": list})
	return err
}

// expunge takes messages out of the view, telling the client each
// sequence number from the highest down.
func (v *view) expunge(uids []imap.UID, write func(uint32) error) error {
	drop := map[imap.UID]bool{}
	for _, u := range uids {
		drop[u] = true
	}
	for i := len(v.uids) - 1; i >= 0; i-- {
		if u := v.uids[i]; drop[u] {
			if err := write(uint32(i + 1)); err != nil {
				return err
			}
			delete(v.gone, u)
			v.uids = append(v.uids[:i], v.uids[i+1:]...)
		}
	}
	v.dirty = true
	return nil
}

func (s *session) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	v := s.sel
	if v.readOnly {
		return errReadOnly
	}
	var deleted []imap.UID
	var ids []uuid.UUID
	err := s.srv.o.Store.TenantTx(s.ctx, v.box.acct.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(s.ctx, `SELECT id, uid FROM messages WHERE folder_id = $1 AND '$deleted' = ANY (keywords) ORDER BY uid`, v.box.folder)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var uid int64
			if err := rows.Scan(&id, &uid); err != nil {
				return err
			}
			if uids != nil && !uids.Contains(imap.UID(uid)) {
				continue
			}
			if v.seq(imap.UID(uid)) == 0 {
				continue // the client has not heard of it yet
			}
			ids = append(ids, id)
			deleted = append(deleted, imap.UID(uid))
		}
		return rows.Err()
	})
	if err != nil {
		return s.fail("expunge", err)
	}
	for len(ids) > 0 {
		n := min(len(ids), chunk)
		if err := s.destroy(v.box.acct, ids[:n]); err != nil {
			return s.fail("expunge", err)
		}
		ids = ids[n:]
	}
	return v.expunge(deleted, w.WriteExpunge)
}
