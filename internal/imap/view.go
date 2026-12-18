package imap

import (
	"errors"
	"sort"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/jmap"
)

// recheck is how often a selected mailbox is checked without a change
// notification, in case one was missed.
const recheck = 30 * time.Second

// view is the selected mailbox as this connection last told the client:
// message sequence number n is uids[n-1]. Messages gone from the folder
// keep their number until the client may be told (EXPUNGE is not allowed
// after FETCH, STORE and SEARCH).
type view struct {
	box      *mbox
	readOnly bool
	uids     []imap.UID
	gone     map[imap.UID]bool

	uidNext    int64
	modseqNext int64 // changes at or above it are new to the client

	sub       *jmap.Subscription
	dirty     bool // check the database at the next poll
	lastCheck time.Time
	searchRes imap.UIDSet
}

func (s *session) open(m *mbox, readOnly bool) (*view, error) {
	v := &view{box: m, readOnly: readOnly, gone: map[imap.UID]bool{}}
	err := s.srv.o.Store.TenantTx(s.ctx, m.acct.TenantID, func(tx pgx.Tx) error {
		// Counters first: anything that lands after them is picked up
		// again by the next poll.
		if err := tx.QueryRow(s.ctx, `SELECT uid_next, modseq_next FROM imap_folder_uids WHERE folder_id = $1`, m.folder).
			Scan(&v.uidNext, &v.modseqNext); err != nil {
			return err
		}
		rows, err := tx.Query(s.ctx, `SELECT uid FROM messages WHERE folder_id = $1 ORDER BY uid`, m.folder)
		if err != nil {
			return err
		}
		v.uids, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (imap.UID, error) {
			var u int64
			err := r.Scan(&u)
			return imap.UID(u), err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	v.sub = s.srv.o.JMAP.Hub().Subscribe(map[uuid.UUID]*jmap.Account{m.acct.ID: m.acct})
	v.lastCheck = time.Now()
	return v, nil
}

func (v *view) close() {
	if v.sub != nil {
		v.sub.Close()
		v.sub = nil
	}
}

// seq returns a UID's sequence number, 0 when the client does not know it.
func (v *view) seq(uid imap.UID) uint32 {
	i := sort.Search(len(v.uids), func(i int) bool { return v.uids[i] >= uid })
	if i < len(v.uids) && v.uids[i] == uid {
		return uint32(i + 1)
	}
	return 0
}

func (v *view) maxUID() imap.UID {
	if len(v.uids) == 0 {
		return 0
	}
	return v.uids[len(v.uids)-1]
}

// entry is a message the client named: its sequence number and UID.
type entry struct {
	seq uint32
	uid imap.UID
}

// resolve lists the messages a set names, lowest first, leaving out
// those already gone.
func (v *view) resolve(set imap.NumSet) []entry {
	if imap.IsSearchRes(set) {
		set = v.searchRes
	}
	var out []entry
	seen := map[uint32]bool{}
	addIdx := func(i int) {
		if i < 0 || i >= len(v.uids) || seen[uint32(i)] || v.gone[v.uids[i]] {
			return
		}
		seen[uint32(i)] = true
		out = append(out, entry{seq: uint32(i + 1), uid: v.uids[i]})
	}
	n := uint32(len(v.uids))
	switch set := set.(type) {
	case imap.SeqSet:
		for _, r := range set {
			start, stop := dynamic(r.Start, r.Stop, n)
			if n == 0 {
				continue
			}
			for q := max(start, 1); q <= min(stop, n); q++ {
				addIdx(int(q) - 1)
			}
		}
	case imap.UIDSet:
		top := v.maxUID()
		for _, r := range set {
			start, stop := dynamic(uint32(r.Start), uint32(r.Stop), uint32(top))
			if top == 0 {
				continue
			}
			i := sort.Search(len(v.uids), func(i int) bool { return v.uids[i] >= imap.UID(start) })
			for ; i < len(v.uids) && v.uids[i] <= imap.UID(stop); i++ {
				addIdx(i)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// dynamic replaces "*" (0) with the largest number in use.
func dynamic(start, stop, top uint32) (uint32, uint32) {
	if start == 0 {
		start = top
	}
	if stop == 0 {
		stop = top
	}
	if start > stop {
		start, stop = stop, start
	}
	return start, stop
}

func (v *view) firstUnseen(s *session) (uint32, error) {
	var uid *int64
	err := s.srv.o.Store.TenantTx(s.ctx, v.box.acct.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(s.ctx, `SELECT min(uid) FROM messages WHERE folder_id = $1 AND NOT ('$seen' = ANY (keywords))`, v.box.folder).Scan(&uid)
	})
	if err != nil || uid == nil {
		return 0, err
	}
	return v.seq(imap.UID(*uid)), nil
}

// pending says whether the folder may have changed since the last check.
func (v *view) pending() bool {
	if v.dirty || time.Since(v.lastCheck) > recheck {
		return true
	}
	select {
	case <-v.sub.C:
		return true
	default:
		return false
	}
}

func (s *session) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	if s.sel == nil {
		return nil
	}
	return s.fail("poll", s.sel.poll(s, w, allowExpunge))
}

// poll tells the client what changed in the folder: new messages, flag
// changes and (when allowed) messages gone.
func (v *view) poll(s *session, w *imapserver.UpdateWriter, allowExpunge bool) error {
	if v.pending() {
		if err := v.refresh(s, w); err != nil {
			return err
		}
	}
	if allowExpunge && len(v.gone) > 0 {
		for i := len(v.uids) - 1; i >= 0; i-- {
			if v.gone[v.uids[i]] {
				if err := w.WriteExpunge(uint32(i + 1)); err != nil {
					return err
				}
				delete(v.gone, v.uids[i])
				v.uids = append(v.uids[:i], v.uids[i+1:]...)
			}
		}
	}
	return nil
}

type changed struct {
	uid      imap.UID
	keywords []string
}

func (v *view) refresh(s *session, w *imapserver.UpdateWriter) error {
	v.dirty = false
	v.lastCheck = time.Now()
	var uidNext, modseqNext, total int64
	var rows []changed
	var all []imap.UID
	exists := true
	err := s.srv.o.Store.TenantTx(s.ctx, v.box.acct.TenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(s.ctx, `SELECT u.uid_next, u.modseq_next, coalesce(c.total, 0)
			FROM imap_folder_uids u LEFT JOIN folder_counts c ON c.folder_id = u.folder_id WHERE u.folder_id = $1`, v.box.folder).
			Scan(&uidNext, &modseqNext, &total)
		if errors.Is(err, pgx.ErrNoRows) {
			exists = false
			return nil
		}
		if err != nil {
			return err
		}
		if modseqNext != v.modseqNext {
			r, err := tx.Query(s.ctx, `SELECT uid, keywords FROM messages WHERE folder_id = $1 AND modseq >= $2 ORDER BY uid`, v.box.folder, v.modseqNext)
			if err != nil {
				return err
			}
			rows, err = pgx.CollectRows(r, func(r pgx.CollectableRow) (changed, error) {
				var c changed
				var u int64
				err := r.Scan(&u, &c.keywords)
				c.uid = imap.UID(u)
				return c, err
			})
			if err != nil {
				return err
			}
		}
		// Messages only leave a folder without moving its counters; the
		// count shows whether any did.
		known := int64(len(v.uids) - len(v.gone))
		top := v.maxUID()
		for _, c := range rows {
			if c.uid > top {
				known++
			}
		}
		if total != known {
			r, err := tx.Query(s.ctx, `SELECT uid FROM messages WHERE folder_id = $1 ORDER BY uid`, v.box.folder)
			if err != nil {
				return err
			}
			all, err = pgx.CollectRows(r, func(r pgx.CollectableRow) (imap.UID, error) {
				var u int64
				err := r.Scan(&u)
				return imap.UID(u), err
			})
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !exists {
		// The folder was deleted: every message is gone.
		for _, u := range v.uids {
			v.gone[u] = true
		}
		return nil
	}
	before := len(v.uids)
	top := v.maxUID()
	for _, c := range rows {
		if c.uid > top {
			v.uids = append(v.uids, c.uid)
			top = c.uid
			continue
		}
		if seq := v.seq(c.uid); seq != 0 && !v.gone[c.uid] {
			if err := w.WriteMessageFlags(seq, c.uid, flags(c.keywords)); err != nil {
				return err
			}
		}
	}
	if all != nil {
		present := make(map[imap.UID]bool, len(all))
		for _, u := range all {
			present[u] = true
		}
		for _, u := range v.uids {
			if !present[u] {
				v.gone[u] = true
			}
		}
		for _, u := range all {
			if u > top {
				v.uids = append(v.uids, u)
				top = u
			}
		}
	}
	if len(v.uids) != before {
		if err := w.WriteNumMessages(uint32(len(v.uids))); err != nil {
			return err
		}
	}
	v.uidNext, v.modseqNext = uidNext, modseqNext
	return nil
}

func (s *session) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	if s.sel == nil {
		<-stop
		return nil
	}
	v := s.sel
	tick := time.NewTicker(recheck)
	defer tick.Stop()
	for {
		if err := s.fail("idle", v.poll(s, w, true)); err != nil {
			return err
		}
		select {
		case <-stop:
			return nil
		case <-s.ctx.Done():
			return nil
		case <-v.sub.C:
			v.dirty = true
		case <-tick.C:
		}
	}
}
