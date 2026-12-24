package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

var emailProps = []string{"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
	"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc", "replyTo", "subject",
	"sentAt", "hasAttachment", "preview", "headers", "bodyStructure", "bodyValues", "textBody", "htmlBody", "attachments",
	"snoozedUntil", "avatar", "authentication"}

var defaultEmailProps = []string{"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
	"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc", "replyTo", "subject",
	"sentAt", "hasAttachment", "preview", "bodyValues", "textBody", "htmlBody", "attachments"}

// Properties that need the raw message.
var rawProps = set([]string{"sender", "headers", "bodyStructure", "bodyValues", "textBody", "htmlBody", "attachments"})

// emailRow is a message's stored metadata.
type emailRow struct {
	ID            uuid.UUID
	BlobID        uuid.UUID
	ThreadID      uuid.UUID
	FolderID      uuid.UUID
	Keywords      []string
	Size          int64
	ReceivedAt    time.Time
	MessageIDHdr  string
	InReplyTo     []string
	References    []string
	FromAddr      string
	FromName      string
	To, Cc, Bcc   []mailmime.Address
	ReplyTo       []mailmime.Address
	Subject       string
	SentAt        *time.Time
	SentOffset    *int16 // minutes east of UTC, from the Date header
	HasAttachment bool
	Preview       string
	// SnoozedUntil is when a snoozed message returns to the Inbox (only
	// loaded when asked for).
	SnoozedUntil *time.Time
	// Avatar is the URL of the sender's picture (only loaded when asked
	// for; see avatar.go).
	Avatar *string
	// Authentication is how the sender's checks came out (only loaded when
	// asked for).
	Authentication *authentication
}

// authentication is an email's authentication property: whether the mail
// really came from the From address's domain, as checked on arrival.
type authentication struct {
	SPF   string `json:"spf"`
	DKIM  string `json:"dkim"`
	DMARC string `json:"dmarc"`
	// Policy is what the domain asks for mail that fails DMARC: none,
	// quarantine or reject; empty when it publishes nothing.
	Policy string `json:"policy"`
}

func loadAuthentication(ctx context.Context, tx pgx.Tx, rows map[uuid.UUID]emailRow) error {
	res, err := tx.Query(ctx, `SELECT id, spf, dkim, dmarc, dmarc_policy FROM messages WHERE id = ANY ($1)`, slices.Collect(maps.Keys(rows)))
	if err != nil {
		return err
	}
	defer res.Close()
	for res.Next() {
		var id uuid.UUID
		var a authentication
		if err := res.Scan(&id, &a.SPF, &a.DKIM, &a.DMARC, &a.Policy); err != nil {
			return err
		}
		if r, ok := rows[id]; ok {
			r.Authentication = &a
			rows[id] = r
		}
	}
	return res.Err()
}

const emailColumns = `m.id, m.raw_blob_id, m.thread_id, m.folder_id, m.keywords, m.size, m.received_at,
	m.message_id_hdr, m.in_reply_to, m.references_hdr, m.from_addr, m.from_name, m.to_addrs, m.cc_addrs,
	m.bcc_addrs, m.reply_to, m.subject, m.sent_at, m.sent_at_offset, m.has_attachment, m.preview`

func scanEmail(r pgx.CollectableRow) (emailRow, error) {
	var e emailRow
	var to, cc, bcc, rt []byte
	err := r.Scan(&e.ID, &e.BlobID, &e.ThreadID, &e.FolderID, &e.Keywords, &e.Size, &e.ReceivedAt,
		&e.MessageIDHdr, &e.InReplyTo, &e.References, &e.FromAddr, &e.FromName, &to, &cc, &bcc, &rt,
		&e.Subject, &e.SentAt, &e.SentOffset, &e.HasAttachment, &e.Preview)
	if err != nil {
		return e, err
	}
	_ = json.Unmarshal(to, &e.To)
	_ = json.Unmarshal(cc, &e.Cc)
	_ = json.Unmarshal(bcc, &e.Bcc)
	_ = json.Unmarshal(rt, &e.ReplyTo)
	return e, nil
}

func loadEmails(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]emailRow, error) {
	rows, err := tx.Query(ctx, `SELECT `+emailColumns+` FROM messages m WHERE m.mailbox_id = $1 AND m.id = ANY ($2)`, mailbox, ids)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanEmail)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]emailRow, len(list))
	for _, e := range list {
		out[e.ID] = e
	}
	return out, nil
}

type emailGetArgs struct {
	getArgs
	BodyProperties      *[]string `json:"bodyProperties"`
	FetchTextBodyValues bool      `json:"fetchTextBodyValues"`
	FetchHTMLBodyValues bool      `json:"fetchHTMLBodyValues"`
	FetchAllBodyValues  bool      `json:"fetchAllBodyValues"`
	MaxBodyValueBytes   int       `json:"maxBodyValueBytes"`
}

func (a *emailGetArgs) UnmarshalJSON(b []byte) error {
	type plain emailGetArgs
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &p.getArgs); err != nil {
		return err
	}
	*a = emailGetArgs(p)
	return nil
}

// emailView is what Email/get renders an email from.
type emailView struct {
	row *emailRow
	// root and header come from the raw message, when it was read.
	root *mailmime.Part
}

func addrList(list []mailmime.Address) any {
	if len(list) == 0 {
		return nil
	}
	return addressesJSON(list)
}

func idsOrNull(list []string) any {
	if len(list) == 0 {
		return nil
	}
	return list
}

func (s *Server) renderEmail(v emailView, emailID uuid.UUID, stored map[string]uuid.UUID, want map[string]bool, args *emailGetArgs) map[string]any {
	out := map[string]any{}
	r := v.row
	hdr := func(prop string) any { return headerValue(v.root.Header, prop) }
	if r != nil {
		out["id"] = r.ID.String()
		out["blobId"] = r.BlobID.String()
		out["threadId"] = r.ThreadID.String()
		out["mailboxIds"] = map[string]bool{r.FolderID.String(): true}
		kw := map[string]bool{}
		for _, k := range r.Keywords {
			kw[k] = true
		}
		out["keywords"] = kw
		out["size"] = r.Size
		out["receivedAt"] = utcDate(r.ReceivedAt)
		out["hasAttachment"] = r.HasAttachment
		out["preview"] = r.Preview
		if r.MessageIDHdr != "" {
			out["messageId"] = []string{r.MessageIDHdr}
		} else {
			out["messageId"] = nil
		}
		out["inReplyTo"] = idsOrNull(r.InReplyTo)
		out["references"] = idsOrNull(r.References)
		if r.FromAddr != "" {
			out["from"] = addrList([]mailmime.Address{{Name: r.FromName, Email: r.FromAddr}})
		} else {
			out["from"] = nil
		}
		out["to"], out["cc"], out["bcc"], out["replyTo"] = addrList(r.To), addrList(r.Cc), addrList(r.Bcc), addrList(r.ReplyTo)
		out["subject"] = r.Subject
		if r.SnoozedUntil != nil {
			out["snoozedUntil"] = utcDate(*r.SnoozedUntil)
		} else {
			out["snoozedUntil"] = nil
		}
		if r.Avatar != nil {
			out["avatar"] = *r.Avatar
		} else {
			out["avatar"] = nil
		}
		out["authentication"] = r.Authentication
		if r.SentAt != nil {
			t := *r.SentAt
			if r.SentOffset != nil {
				t = t.In(time.FixedZone("", int(*r.SentOffset)*60))
			}
			out["sentAt"] = jmapDate(t)
		} else {
			out["sentAt"] = nil
		}
	} else if v.root != nil {
		// Email/parse: everything comes from the message itself.
		out["messageId"] = hdr("header:Message-ID:asMessageIds")
		out["inReplyTo"] = hdr("header:In-Reply-To:asMessageIds")
		out["references"] = hdr("header:References:asMessageIds")
		for k, h := range map[string]string{"from": "From", "to": "To", "cc": "Cc", "bcc": "Bcc", "replyTo": "Reply-To"} {
			if vals := rawValues(v.root.Header, h); len(vals) > 0 {
				out[k] = addrList(mailmime.ParseAddressList(unfold(vals[len(vals)-1])))
			} else {
				out[k] = nil
			}
		}
		if t := hdr("header:Subject:asText"); t != nil {
			out["subject"] = t
		} else {
			out["subject"] = nil
		}
		out["sentAt"] = hdr("header:Date:asDate")
		out["size"] = 0
		_, _, atts := bodyLists(v.root)
		has := false
		for _, a := range atts {
			if a.Disposition == "attachment" || !isInlineMediaType(a.Type) || a.ContentID == "" {
				has = true
			}
		}
		out["hasAttachment"] = has
		text, html, _ := bodyLists(v.root)
		pv := ""
		for _, p := range text {
			if p.Type == "text/plain" {
				pv += string(p.Body)
			}
		}
		if pv == "" {
			for _, p := range html {
				pv += mailmime.HTMLToText(string(p.Body))
			}
		}
		out["preview"] = mailmime.Preview(pv, 256)
	}
	if v.root != nil {
		if want["sender"] {
			if vals := rawValues(v.root.Header, "Sender"); len(vals) > 0 {
				out["sender"] = addrList(mailmime.ParseAddressList(unfold(vals[len(vals)-1])))
			} else {
				out["sender"] = nil
			}
		}
		if want["headers"] {
			out["headers"] = rawHeaders(v.root.Header)
		}
		for k := range want {
			if strings.HasPrefix(k, "header:") {
				out[k] = hdr(k)
			}
		}
		bodyProps := set(defaultBodyProps)
		if args.BodyProperties != nil {
			bodyProps = set(*args.BodyProperties)
		}
		if want["bodyStructure"] {
			p := bodyProps
			if args.BodyProperties == nil {
				p = set(append(defaultBodyProps, "subParts"))
			} else {
				p["subParts"] = true
			}
			out["bodyStructure"] = partJSON(v.root, emailID, stored, p)
		}
		text, html, atts := bodyLists(v.root)
		list := func(parts []*mailmime.Part) []any {
			l := []any{}
			for _, p := range parts {
				l = append(l, partJSON(p, emailID, stored, bodyProps))
			}
			return l
		}
		out["textBody"], out["htmlBody"], out["attachments"] = list(text), list(html), list(atts)
		values := map[string]bodyValue{}
		add := func(parts []*mailmime.Part) {
			for _, p := range parts {
				if strings.HasPrefix(p.Type, "text/") {
					values[p.PartID] = makeBodyValue(p, args.MaxBodyValueBytes)
				}
			}
		}
		if args.FetchAllBodyValues {
			add(v.root.Leaves())
		}
		if args.FetchTextBodyValues {
			add(text)
		}
		if args.FetchHTMLBodyValues {
			add(html)
		}
		out["bodyValues"] = values
	}
	return pick(out, want)
}

// attachmentBlobs maps part ids to stored blob ids, per email.
func attachmentBlobs(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]map[string]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT message_id, part_id, blob_id FROM attachments WHERE message_id = ANY ($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]map[string]uuid.UUID{}
	for rows.Next() {
		var m, b uuid.UUID
		var p string
		if err := rows.Scan(&m, &p, &b); err != nil {
			return nil, err
		}
		if out[m] == nil {
			out[m] = map[string]uuid.UUID{}
		}
		out[m][p] = b
	}
	return out, rows.Err()
}

func (s *Server) emailGet(c *call) (any, error) {
	var args emailGetArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	known := set(emailProps)
	want, err := wanted(args.Properties, defaultEmailProps, known)
	if err != nil {
		return nil, err
	}
	if args.BodyProperties != nil {
		bp := set(bodyPartProps)
		for _, p := range *args.BodyProperties {
			if !bp[p] && !strings.HasPrefix(p, "header:") {
				return nil, methodErr(errInvalidArguments, "unknown body property %q", p)
			}
		}
	}
	if args.IDs == nil {
		return nil, methodErr(errRequestTooLarge, "give the ids of the emails to get")
	}
	if len(*args.IDs) > maxObjectsInGet {
		return nil, methodErr(errRequestTooLarge, "at most %d ids", maxObjectsInGet)
	}
	needRaw := false
	for p := range want {
		if rawProps[p] || strings.HasPrefix(p, "header:") {
			needRaw = true
		}
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	var ids []uuid.UUID
	for _, raw := range *args.IDs {
		if id, err := uuid.Parse(c.ref(raw)); err == nil {
			ids = append(ids, id)
		}
	}
	var rows map[uuid.UUID]emailRow
	var stored map[uuid.UUID]map[string]uuid.UUID
	err = c.tx(a, func(tx pgx.Tx) error {
		var err error
		if resp.State, err = currentState(c.ctx, tx, a.ID, "Email"); err != nil {
			return err
		}
		if rows, err = loadEmails(c.ctx, tx, a.ID, ids); err != nil {
			return err
		}
		if want["snoozedUntil"] {
			if err := loadSnoozes(c.ctx, tx, rows); err != nil {
				return err
			}
		}
		if want["avatar"] {
			if err := s.loadAvatars(c.ctx, tx, c.id.UserID, rows); err != nil {
				return err
			}
		}
		if want["authentication"] {
			if err := loadAuthentication(c.ctx, tx, rows); err != nil {
				return err
			}
		}
		if needRaw {
			stored, err = attachmentBlobs(c.ctx, tx, ids)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, raw := range *args.IDs {
		id, perr := uuid.Parse(c.ref(raw))
		r, ok := rows[id]
		if perr != nil || !ok {
			resp.NotFound = append(resp.NotFound, raw)
			continue
		}
		v := emailView{row: &r}
		if needRaw {
			data, err := s.readStored(c.ctx, a.TenantID, r.BlobID)
			if err != nil {
				return nil, err
			}
			v.root = mailmime.Structure(data)
		}
		resp.List = append(resp.List, s.renderEmail(v, r.ID, stored[r.ID], want, &args))
	}
	return resp, nil
}

func (s *Server) emailChanges(c *call) (any, error) {
	cs, err := s.standardChanges(c, "Email")
	if err != nil {
		return nil, err
	}
	return cs, nil
}

func (s *Server) threadChanges(c *call) (any, error) {
	cs, err := s.standardChanges(c, "Thread")
	if err != nil {
		return nil, err
	}
	return cs, nil
}

func (s *Server) threadGet(c *call) (any, error) {
	var args getArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if args.IDs == nil {
		return nil, methodErr(errRequestTooLarge, "give the ids of the threads to get")
	}
	if len(*args.IDs) > maxObjectsInGet {
		return nil, methodErr(errRequestTooLarge, "at most %d ids", maxObjectsInGet)
	}
	want, err := wanted(args.Properties, []string{"id", "emailIds"}, set([]string{"id", "emailIds"}))
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, raw := range *args.IDs {
		if id, err := uuid.Parse(c.ref(raw)); err == nil {
			ids = append(ids, id)
		}
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	members := map[uuid.UUID][]string{}
	err = c.tx(a, func(tx pgx.Tx) error {
		var err error
		if resp.State, err = currentState(c.ctx, tx, a.ID, "Thread"); err != nil {
			return err
		}
		rows, err := tx.Query(c.ctx, `SELECT thread_id, id FROM messages WHERE mailbox_id = $1 AND thread_id = ANY ($2)
			ORDER BY received_at, id`, a.ID, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t, m uuid.UUID
			if err := rows.Scan(&t, &m); err != nil {
				return err
			}
			members[t] = append(members[t], m.String())
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	for _, raw := range *args.IDs {
		id, perr := uuid.Parse(c.ref(raw))
		if perr != nil || len(members[id]) == 0 {
			resp.NotFound = append(resp.NotFound, raw)
			continue
		}
		resp.List = append(resp.List, pick(map[string]any{"id": id.String(), "emailIds": members[id]}, want))
	}
	return resp, nil
}

// readStored reads a stored blob's bytes.
func (s *Server) readStored(ctx context.Context, tenantID, blobID uuid.UUID) ([]byte, error) {
	var key string
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT storage_key FROM blobs WHERE id = $1`, blobID).Scan(&key)
	})
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w", blobID, err)
	}
	r, err := s.blobs.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, 64<<20))
}

var errBlobNotFound = errors.New("blob not found")

// blobInfo is a blob an account can read.
type blobInfo struct {
	data []byte
	typ  string
	name string
}

// readBlob reads a blob of the account by its JMAP id; errBlobNotFound
// when the account has no such blob.
func (s *Server) readBlob(ctx context.Context, a *Account, id string) (blobInfo, error) {
	if emailID, partID, ok := parsePartBlobID(id); ok {
		var raw uuid.UUID
		err := s.store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT raw_blob_id FROM messages WHERE id = $1 AND mailbox_id = $2`, emailID, a.ID).Scan(&raw)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return blobInfo{}, errBlobNotFound
		}
		if err != nil {
			return blobInfo{}, err
		}
		data, err := s.readStored(ctx, a.TenantID, raw)
		if err != nil {
			return blobInfo{}, err
		}
		p := mailmime.Structure(data).Find(partID)
		if p == nil {
			return blobInfo{}, errBlobNotFound
		}
		typ := p.Type
		if strings.HasPrefix(typ, "text/") {
			typ += "; charset=utf-8"
		}
		return blobInfo{data: p.Body, typ: typ, name: p.Name}, nil
	}
	bid, err := uuid.Parse(id)
	if err != nil {
		return blobInfo{}, errBlobNotFound
	}
	var info blobInfo
	var key string
	var typ *string
	err = s.store.TenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT b.storage_key, coalesce(
				(SELECT u.type FROM jmap_uploads u WHERE u.blob_id = b.id AND u.mailbox_id = $2),
				(SELECT a.content_type FROM attachments a JOIN messages m ON m.id = a.message_id
				 WHERE a.blob_id = b.id AND m.mailbox_id = $2 LIMIT 1),
				(SELECT 'message/rfc822' FROM messages m WHERE m.raw_blob_id = b.id AND m.mailbox_id = $2 LIMIT 1))
			FROM blobs b WHERE b.id = $1`, bid, a.ID).Scan(&key, &typ)
	})
	// A NULL type means the account cannot see the blob.
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && typ == nil) {
		return blobInfo{}, errBlobNotFound
	}
	if err != nil {
		return blobInfo{}, err
	}
	info.typ = *typ
	r, err := s.blobs.Get(ctx, key)
	if err != nil {
		return blobInfo{}, err
	}
	defer r.Close()
	info.data, err = io.ReadAll(io.LimitReader(r, maxSizeUpload+1))
	return info, err
}

// loadSnoozes fills in when each snoozed message wakes.
func loadSnoozes(ctx context.Context, tx pgx.Tx, rows map[uuid.UUID]emailRow) error {
	ids := make([]uuid.UUID, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	res, err := tx.Query(ctx, `SELECT message_id, until FROM snoozes WHERE message_id = ANY ($1)`, ids)
	if err != nil {
		return err
	}
	defer res.Close()
	for res.Next() {
		var id uuid.UUID
		var until time.Time
		if err := res.Scan(&id, &until); err != nil {
			return err
		}
		r := rows[id]
		r.SnoozedUntil = &until
		rows[id] = r
	}
	return res.Err()
}
