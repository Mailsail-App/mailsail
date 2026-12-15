package imap

import (
	"bytes"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// candidate is a message being searched. What the database holds (flags,
// sizes, dates, the main address headers) is matched without reading the
// message; other headers and the text read it once.
type candidate struct {
	seq      uint32
	uid      imap.UID
	keywords map[string]bool
	size     int64
	received time.Time
	sent     *time.Time
	subject  string
	from     string
	to       string
	cc       string
	blob     uuid.UUID

	raw    []byte
	rawErr error
}

func (s *session) Search(kind imapserver.NumKind, c *imap.SearchCriteria, o *imap.SearchOptions) (*imap.SearchData, error) {
	v := s.sel
	byUID := map[imap.UID]uint32{}
	for i, u := range v.uids {
		if !v.gone[u] {
			byUID[u] = uint32(i + 1)
		}
	}
	var list []*candidate
	err := s.srv.o.Store.TenantTx(s.ctx, v.box.acct.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(s.ctx, `SELECT uid, keywords, size, received_at, sent_at, subject, from_name || ' ' || from_addr,
				to_addrs::text, cc_addrs::text, raw_blob_id
			FROM messages WHERE folder_id = $1 ORDER BY uid`, v.box.folder)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m := &candidate{keywords: map[string]bool{}}
			var uid int64
			var kws []string
			if err := rows.Scan(&uid, &kws, &m.size, &m.received, &m.sent, &m.subject, &m.from, &m.to, &m.cc, &m.blob); err != nil {
				return err
			}
			m.uid = imap.UID(uid)
			if m.seq = byUID[m.uid]; m.seq == 0 {
				continue
			}
			for _, k := range kws {
				m.keywords[k] = true
			}
			list = append(list, m)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, s.fail("search", err)
	}

	criteria := v.static(c)
	data := &imap.SearchData{}
	var seqs imap.SeqSet
	var uids imap.UIDSet
	for _, m := range list {
		ok, err := s.match(m, criteria)
		if err != nil {
			return nil, s.fail("search", err)
		}
		m.raw = nil
		if !ok {
			continue
		}
		uids.AddNum(m.uid)
		num := m.seq
		if kind == imapserver.NumKindUID {
			num = uint32(m.uid)
		} else {
			seqs.AddNum(m.seq)
		}
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		data.Max = max(data.Max, num)
		data.Count++
	}
	if kind == imapserver.NumKindUID {
		data.All = uids
	} else {
		data.All = seqs
	}
	if o.ReturnSave {
		v.searchRes = uids
	}
	return data, nil
}

// static resolves "*" and "$" in a criteria tree against the view.
func (v *view) static(c *imap.SearchCriteria) *imap.SearchCriteria {
	out := *c
	out.SeqNum, out.UID = nil, nil
	for _, set := range c.SeqNum {
		if imap.IsSearchRes(set) {
			out.UID = append(out.UID, v.searchRes)
			continue
		}
		var fixed imap.SeqSet
		for _, r := range set {
			start, stop := dynamic(r.Start, r.Stop, uint32(len(v.uids)))
			fixed.AddRange(start, stop)
		}
		out.SeqNum = append(out.SeqNum, fixed)
	}
	for _, set := range c.UID {
		if imap.IsSearchRes(set) {
			out.UID = append(out.UID, v.searchRes)
			continue
		}
		var fixed imap.UIDSet
		for _, r := range set {
			start, stop := dynamic(uint32(r.Start), uint32(r.Stop), uint32(v.maxUID()))
			fixed.AddRange(imap.UID(start), imap.UID(stop))
		}
		out.UID = append(out.UID, fixed)
	}
	out.Not = make([]imap.SearchCriteria, len(c.Not))
	for i := range c.Not {
		out.Not[i] = *v.static(&c.Not[i])
	}
	out.Or = make([][2]imap.SearchCriteria, len(c.Or))
	for i := range c.Or {
		out.Or[i] = [2]imap.SearchCriteria{*v.static(&c.Or[i][0]), *v.static(&c.Or[i][1])}
	}
	return &out
}

func (s *session) rawOf(m *candidate) ([]byte, error) {
	if m.raw == nil && m.rawErr == nil {
		m.raw, m.rawErr = s.srv.o.JMAP.ReadRaw(s.ctx, s.sel.box.acct.TenantID, m.blob)
	}
	return m.raw, m.rawErr
}

func (s *session) match(m *candidate, c *imap.SearchCriteria) (bool, error) {
	for _, set := range c.SeqNum {
		if !set.Contains(m.seq) {
			return false, nil
		}
	}
	for _, set := range c.UID {
		if !set.Contains(m.uid) {
			return false, nil
		}
	}
	if !inDates(m.received, c.Since, c.Before) {
		return false, nil
	}
	if !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
		if m.sent == nil || !inDates(*m.sent, c.SentSince, c.SentBefore) {
			return false, nil
		}
	}
	for _, f := range c.Flag {
		if k := keyword(f); k == "" || !m.keywords[k] {
			return false, nil
		}
	}
	for _, f := range c.NotFlag {
		if k := keyword(f); k != "" && m.keywords[k] {
			return false, nil
		}
	}
	if c.Larger != 0 && m.size <= c.Larger {
		return false, nil
	}
	if c.Smaller != 0 && m.size >= c.Smaller {
		return false, nil
	}
	for _, h := range c.Header {
		ok, err := s.matchHeader(m, h)
		if err != nil || !ok {
			return false, err
		}
	}
	for _, text := range c.Body {
		ok, err := s.matchText(m, text, false)
		if err != nil || !ok {
			return false, err
		}
	}
	for _, text := range c.Text {
		ok, err := s.matchText(m, text, true)
		if err != nil || !ok {
			return false, err
		}
	}
	for i := range c.Not {
		ok, err := s.match(m, &c.Not[i])
		if err != nil || ok {
			return false, err
		}
	}
	for i := range c.Or {
		a, err := s.match(m, &c.Or[i][0])
		if err != nil {
			return false, err
		}
		if a {
			continue
		}
		b, err := s.match(m, &c.Or[i][1])
		if err != nil || !b {
			return false, err
		}
	}
	return true, nil
}

// inDates compares the day (in UTC) with SINCE and BEFORE.
func inDates(t, since, before time.Time) bool {
	t = t.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if !since.IsZero() && day.Before(since) {
		return false
	}
	return before.IsZero() || day.Before(before)
}

func contains(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func (s *session) matchHeader(m *candidate, h imap.SearchCriteriaHeaderField) (bool, error) {
	if h.Value != "" {
		switch strings.ToLower(h.Key) {
		case "subject":
			return contains(m.subject, h.Value), nil
		case "from":
			return contains(m.from, h.Value), nil
		case "to":
			return contains(m.to, h.Value), nil
		case "cc":
			return contains(m.cc, h.Value), nil
		}
	}
	raw, err := s.rawOf(m)
	if err != nil {
		return false, err
	}
	e, err := gomessage.Read(bytes.NewReader(raw))
	if e == nil {
		return false, nil
	}
	_ = err // an unknown charset still leaves the header readable
	mh := mail.Header{Header: e.Header}
	fields := mh.FieldsByKey(h.Key)
	if h.Value == "" {
		return fields.Len() > 0, nil
	}
	for fields.Next() {
		if t, _ := fields.Text(); contains(t, h.Value) {
			return true, nil
		}
	}
	return false, nil
}

func (s *session) matchText(m *candidate, text string, withHeader bool) (bool, error) {
	if text == "" {
		return true, nil
	}
	if withHeader && (contains(m.subject, text) || contains(m.from, text) || contains(m.to, text) || contains(m.cc, text)) {
		return true, nil
	}
	raw, err := s.rawOf(m)
	if err != nil {
		return false, err
	}
	e, _ := gomessage.Read(bytes.NewReader(raw))
	if e == nil {
		return false, nil
	}
	return matchEntity(e, strings.ToLower(text), withHeader, 0), nil
}

// matchEntity looks for text in a message's decoded text parts (and its
// headers, with withHeader).
func matchEntity(e *gomessage.Entity, text string, withHeader bool, depth int) bool {
	if depth > 20 {
		return false
	}
	if withHeader {
		f := e.Header.Fields()
		for f.Next() {
			if v, _ := f.Text(); strings.Contains(strings.ToLower(v), text) {
				return true
			}
		}
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if err != nil {
				return false
			}
			if matchEntity(part, text, withHeader, depth+1) {
				return true
			}
		}
	}
	t, _, _ := e.Header.ContentType()
	if t != "" && !strings.HasPrefix(t, "text/") && !strings.HasPrefix(t, "message/") {
		return false
	}
	buf, err := io.ReadAll(io.LimitReader(e.Body, 16<<20))
	if err != nil && len(buf) == 0 {
		return false
	}
	return bytes.Contains(bytes.ToLower(buf), []byte(text))
}
