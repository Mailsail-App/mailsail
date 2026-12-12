package jmap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// bodyPartInput is an EmailBodyPart given to Email/set.
type bodyPartInput struct {
	PartID      *string         `json:"partId"`
	BlobID      *string         `json:"blobId"`
	Size        *int64          `json:"size"`
	Headers     json.RawMessage `json:"headers"`
	Name        *string         `json:"name"`
	Type        *string         `json:"type"`
	Charset     *string         `json:"charset"`
	Disposition *string         `json:"disposition"`
	Cid         *string         `json:"cid"`
	Language    []string        `json:"language"`
	Location    *string         `json:"location"`
	SubParts    []bodyPartInput `json:"subParts"`
}

// emailInput is an Email object given to Email/set create.
type emailInput struct {
	MailboxIDs    map[string]bool            `json:"mailboxIds"`
	Keywords      map[string]bool            `json:"keywords"`
	ReceivedAt    *string                    `json:"receivedAt"`
	MessageID     []string                   `json:"messageId"`
	InReplyTo     []string                   `json:"inReplyTo"`
	References    []string                   `json:"references"`
	Sender        []emailAddress             `json:"sender"`
	From          []emailAddress             `json:"from"`
	To            []emailAddress             `json:"to"`
	Cc            []emailAddress             `json:"cc"`
	Bcc           []emailAddress             `json:"bcc"`
	ReplyTo       []emailAddress             `json:"replyTo"`
	Subject       *string                    `json:"subject"`
	SentAt        *string                    `json:"sentAt"`
	BodyStructure *bodyPartInput             `json:"bodyStructure"`
	BodyValues    map[string]bodyValueIn     `json:"bodyValues"`
	TextBody      []bodyPartInput            `json:"textBody"`
	HTMLBody      []bodyPartInput            `json:"htmlBody"`
	Attachments   []bodyPartInput            `json:"attachments"`
	Headers       []map[string]string        `json:"headers"`
	extra         map[string]json.RawMessage // header:Name:asForm
}

type bodyValueIn struct {
	Value             string `json:"value"`
	IsEncodingProblem bool   `json:"isEncodingProblem"`
	IsTruncated       bool   `json:"isTruncated"`
}

var serverSetProps = set([]string{"id", "blobId", "threadId", "size", "hasAttachment", "preview"})

func decodeEmailInput(raw json.RawMessage) (*emailInput, *SetError) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, invalidProps("not an object")
	}
	in := &emailInput{extra: map[string]json.RawMessage{}}
	plain := map[string]json.RawMessage{}
	known := set(emailProps)
	for k, v := range all {
		switch {
		case strings.HasPrefix(k, "header:"):
			in.extra[k] = v
		case serverSetProps[k]:
			return nil, invalidProps("set by the server", k)
		case known[k] || k == "headers":
			plain[k] = v
		default:
			return nil, invalidProps("unknown property", k)
		}
	}
	b, _ := json.Marshal(plain)
	if err := json.Unmarshal(b, in); err != nil {
		return nil, invalidProps(err.Error())
	}
	return in, nil
}

var keywordRe = regexp.MustCompile(`^[\x21-\x7e]{1,255}$`)

func validKeyword(k string) bool {
	return keywordRe.MatchString(k) && !strings.ContainsAny(k, `()]{%*"\`)
}

func keywordList(m map[string]bool) ([]string, bool) {
	out := []string{}
	for k, v := range m {
		if !v {
			return nil, false
		}
		k = strings.ToLower(k)
		if !validKeyword(k) {
			return nil, false
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, true
}

// headerSafe rejects values that would break the header.
func headerSafe(s string) bool { return !strings.ContainsAny(s, "\r\n\x00") }

func toGomail(list []emailAddress) ([]*gomail.Address, bool) {
	out := make([]*gomail.Address, 0, len(list))
	for _, a := range list {
		if !validEmail(a.Email) {
			return nil, false
		}
		name := ""
		if a.Name != nil {
			name = *a.Name
		}
		if !headerSafe(name) {
			return nil, false
		}
		out = append(out, &gomail.Address{Name: name, Address: a.Email})
	}
	return out, true
}

// buildEmail turns an Email object into a MIME message.
func (s *Server) buildEmail(ctx context.Context, a *Account, in *emailInput, domain string, now time.Time) ([]byte, *SetError) {
	var h gomail.Header
	h.Set("MIME-Version", "1.0")
	addrHeaders := []struct {
		name string
		list []emailAddress
		prop string
	}{{"From", in.From, "from"}, {"Sender", in.Sender, "sender"}, {"To", in.To, "to"}, {"Cc", in.Cc, "cc"},
		{"Bcc", in.Bcc, "bcc"}, {"Reply-To", in.ReplyTo, "replyTo"}}
	for _, ah := range addrHeaders {
		if ah.list == nil {
			continue
		}
		l, ok := toGomail(ah.list)
		if !ok {
			return nil, invalidProps("not a valid address list", ah.prop)
		}
		if len(l) > 0 {
			h.SetAddressList(ah.name, l)
		}
	}
	if in.Subject != nil {
		if !headerSafe(*in.Subject) || len(*in.Subject) > 998 {
			return nil, invalidProps("the subject is not valid", "subject")
		}
		h.SetSubject(*in.Subject)
	}
	date := now
	if in.SentAt != nil {
		t, ok := parseUTCDate(*in.SentAt)
		if !ok {
			return nil, invalidProps("not a date", "sentAt")
		}
		date = t
	}
	h.SetDate(date)
	msgID := uuid.Must(uuid.NewV7()).String() + "@" + domain
	if len(in.MessageID) > 1 {
		return nil, invalidProps("one message id", "messageId")
	}
	if len(in.MessageID) == 1 {
		if !headerSafe(in.MessageID[0]) || strings.ContainsAny(in.MessageID[0], "<> ") {
			return nil, invalidProps("not a message id", "messageId")
		}
		msgID = in.MessageID[0]
	}
	h.SetMessageID(msgID)
	for _, ids := range []struct {
		name string
		list []string
		prop string
	}{{"In-Reply-To", in.InReplyTo, "inReplyTo"}, {"References", in.References, "references"}} {
		for _, id := range ids.list {
			if !headerSafe(id) || strings.ContainsAny(id, "<> ") || id == "" {
				return nil, invalidProps("not a message id", ids.prop)
			}
		}
		if len(ids.list) > 0 {
			h.SetMsgIDList(ids.name, ids.list)
		}
	}
	for k, v := range in.extra {
		parts := strings.Split(k, ":")
		name := parts[1]
		form := "Raw"
		if len(parts) > 2 {
			form = strings.TrimPrefix(parts[2], "as")
		}
		lower := strings.ToLower(name)
		if lower == "content-type" || lower == "content-transfer-encoding" || lower == "mime-version" ||
			!regexp.MustCompile(`^[\x21-\x39\x3b-\x7e]+$`).MatchString(name) {
			return nil, invalidProps("this header cannot be set", k)
		}
		var str string
		if err := json.Unmarshal(v, &str); err != nil || !headerSafe(str) {
			return nil, invalidProps("header values are strings", k)
		}
		switch form {
		case "Raw":
			h.Set(name, strings.TrimSpace(str))
		case "Text":
			h.Set(name, mime.QEncoding.Encode("utf-8", str))
		default:
			return nil, invalidProps("only the Raw and Text forms can be set", k)
		}
	}

	root, se := s.bodyTree(ctx, a, in)
	if se != nil {
		return nil, se
	}
	var buf bytes.Buffer
	if err := writePart(&buf, h.Header, root, true); err != nil {
		return nil, invalidProps(err.Error())
	}
	if buf.Len() > outbound.MaxMessageBytes+(1<<20) {
		return nil, setErr("tooLarge", "the message is larger than 25 MB")
	}
	return buf.Bytes(), nil
}

// node is a part of a message being built.
type node struct {
	typ         string
	params      map[string]string
	disposition string
	name        string
	cid         string
	language    []string
	location    string
	content     []byte
	children    []*node
}

func (s *Server) leaf(ctx context.Context, a *Account, p bodyPartInput, values map[string]bodyValueIn, prop string) (*node, *SetError) {
	n := &node{params: map[string]string{}}
	switch {
	case p.PartID != nil && p.BlobID != nil:
		return nil, invalidProps("give a partId or a blobId, not both", prop)
	case p.PartID != nil:
		v, ok := values[*p.PartID]
		if !ok {
			return nil, invalidProps("no body value for part "+*p.PartID, prop)
		}
		if v.IsEncodingProblem || v.IsTruncated {
			return nil, invalidProps("body values cannot be truncated or have encoding problems", "bodyValues")
		}
		if p.Charset != nil && !strings.EqualFold(*p.Charset, "utf-8") {
			return nil, invalidProps("text parts are UTF-8", prop)
		}
		n.typ = "text/plain"
		n.content = []byte(v.Value)
		n.params["charset"] = "utf-8"
	case p.BlobID != nil:
		info, err := s.readBlob(ctx, a, *p.BlobID)
		if errors.Is(err, errBlobNotFound) {
			return nil, &SetError{Type: "blobNotFound", Description: "no such blob", Properties: []string{prop}}
		}
		if err != nil {
			return nil, setErr("serverFail", "could not read a blob")
		}
		n.typ = strings.SplitN(info.typ, ";", 2)[0]
		n.content = info.data
		if p.Charset != nil {
			n.params["charset"] = *p.Charset
		}
	default:
		return nil, invalidProps("a part needs a partId or a blobId", prop)
	}
	if p.Type != nil {
		t, params, err := mime.ParseMediaType(*p.Type)
		if err != nil || strings.HasPrefix(t, "multipart/") {
			return nil, invalidProps("not a valid type", prop)
		}
		n.typ = t
		for k, v := range params {
			n.params[k] = v
		}
	}
	if p.PartID != nil && !strings.HasPrefix(n.typ, "text/") {
		return nil, invalidProps("body values are text", prop)
	}
	for _, s := range []*string{p.Name, p.Disposition, p.Cid, p.Location} {
		if s != nil && !headerSafe(*s) {
			return nil, invalidProps("not a valid value", prop)
		}
	}
	if p.Name != nil {
		n.name = *p.Name
	}
	if p.Disposition != nil {
		n.disposition = strings.ToLower(*p.Disposition)
	}
	if p.Cid != nil {
		n.cid = strings.Trim(*p.Cid, "<>")
	}
	if p.Location != nil {
		n.location = *p.Location
	}
	n.language = p.Language
	return n, nil
}

func (s *Server) structure(ctx context.Context, a *Account, p bodyPartInput, values map[string]bodyValueIn, depth int) (*node, *SetError) {
	if depth > 10 {
		return nil, invalidProps("parts nested too deep", "bodyStructure")
	}
	if p.Type != nil && strings.HasPrefix(strings.ToLower(*p.Type), "multipart/") {
		if len(p.SubParts) == 0 {
			return nil, invalidProps("a multipart needs parts", "bodyStructure")
		}
		n := &node{typ: strings.ToLower(*p.Type), params: map[string]string{}}
		for _, c := range p.SubParts {
			cn, se := s.structure(ctx, a, c, values, depth+1)
			if se != nil {
				return nil, se
			}
			n.children = append(n.children, cn)
		}
		return n, nil
	}
	return s.leaf(ctx, a, p, values, "bodyStructure")
}

// bodyTree builds the MIME tree from bodyStructure, or from textBody,
// htmlBody and attachments.
func (s *Server) bodyTree(ctx context.Context, a *Account, in *emailInput) (*node, *SetError) {
	if in.BodyStructure != nil {
		if in.TextBody != nil || in.HTMLBody != nil || in.Attachments != nil {
			return nil, invalidProps("give bodyStructure or textBody/htmlBody/attachments", "bodyStructure")
		}
		return s.structure(ctx, a, *in.BodyStructure, in.BodyValues, 0)
	}
	if len(in.TextBody) > 1 || len(in.HTMLBody) > 1 {
		return nil, invalidProps("at most one text and one HTML body", "textBody")
	}
	var text, html *node
	var se *SetError
	if len(in.TextBody) == 1 {
		if text, se = s.leaf(ctx, a, in.TextBody[0], in.BodyValues, "textBody"); se != nil {
			return nil, se
		}
		if text.typ != "text/plain" {
			return nil, invalidProps("textBody is text/plain", "textBody")
		}
	}
	if len(in.HTMLBody) == 1 {
		if html, se = s.leaf(ctx, a, in.HTMLBody[0], in.BodyValues, "htmlBody"); se != nil {
			return nil, se
		}
		if html.typ == "text/plain" && in.HTMLBody[0].Type == nil {
			html.typ = "text/html"
		}
		if html.typ != "text/html" {
			return nil, invalidProps("htmlBody is text/html", "htmlBody")
		}
	}
	var body *node
	switch {
	case text != nil && html != nil:
		body = &node{typ: "multipart/alternative", params: map[string]string{}, children: []*node{text, html}}
	case html != nil:
		body = html
	case text != nil:
		body = text
	default:
		body = &node{typ: "text/plain", params: map[string]string{"charset": "utf-8"}}
	}
	var inline, attached []*node
	for _, p := range in.Attachments {
		n, se := s.leaf(ctx, a, p, in.BodyValues, "attachments")
		if se != nil {
			return nil, se
		}
		if n.disposition == "" {
			n.disposition = "attachment"
		}
		if n.disposition == "inline" && n.cid != "" && html != nil {
			inline = append(inline, n)
		} else {
			attached = append(attached, n)
		}
	}
	if len(inline) > 0 {
		body = &node{typ: "multipart/related", params: map[string]string{}, children: append([]*node{body}, inline...)}
	}
	if len(attached) > 0 {
		body = &node{typ: "multipart/mixed", params: map[string]string{}, children: append([]*node{body}, attached...)}
	}
	return body, nil
}

// partHeader sets the content fields of a node on h.
func partHeader(h *message.Header, n *node) {
	params := map[string]string{}
	for k, v := range n.params {
		params[k] = v
	}
	if n.name != "" && !strings.HasPrefix(n.typ, "multipart/") {
		params["name"] = n.name
	}
	h.SetContentType(n.typ, params)
	if strings.HasPrefix(n.typ, "multipart/") {
		return
	}
	if strings.HasPrefix(n.typ, "text/") {
		h.Set("Content-Transfer-Encoding", "quoted-printable")
	} else {
		h.Set("Content-Transfer-Encoding", "base64")
	}
	if n.disposition != "" {
		dp := map[string]string{}
		if n.name != "" {
			dp["filename"] = n.name
		}
		h.SetContentDisposition(n.disposition, dp)
	}
	if n.cid != "" {
		h.Set("Content-ID", "<"+n.cid+">")
	}
	if len(n.language) > 0 {
		h.Set("Content-Language", strings.Join(n.language, ", "))
	}
	if n.location != "" {
		h.Set("Content-Location", n.location)
	}
}

// writePart writes the message: the root node with the message header.
func writePart(w *bytes.Buffer, h message.Header, n *node, _ bool) error {
	partHeader(&h, n)
	mw, err := message.CreateWriter(w, h)
	if err != nil {
		return err
	}
	if err := fill(mw, n); err != nil {
		return err
	}
	return mw.Close()
}

func fill(mw *message.Writer, n *node) error {
	if !strings.HasPrefix(n.typ, "multipart/") {
		content := n.content
		if strings.HasPrefix(n.typ, "text/") {
			content = []byte(strings.ReplaceAll(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n", "\r\n"))
		}
		_, err := mw.Write(content)
		return err
	}
	for _, c := range n.children {
		var ch message.Header
		partHeader(&ch, c)
		cw, err := mw.CreatePart(ch)
		if err != nil {
			return err
		}
		if err := fill(cw, c); err != nil {
			return err
		}
		if err := cw.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) emailSet(c *call) (any, error) {
	var args setArgs
	a, resp, err := c.beginSet(&args, "Email")
	if err != nil {
		return nil, err
	}
	// Creations go first, each in its own transaction, since they write
	// blobs to object storage.
	for _, cid := range createOrder(args.Create) {
		raw := args.Create[cid]
		created, se, err := s.createEmail(c, a, raw)
		if err != nil {
			return nil, err
		}
		if se != nil {
			resp.NotCreated[cid] = se
			continue
		}
		c.created[cid] = created["id"].(string)
		resp.Created[cid] = created
	}
	err = c.tx(a, func(tx pgx.Tx) error {
		for rawID, patch := range args.Update {
			err := savepoint(c.ctx, tx, func(tx pgx.Tx) error {
				return updateEmail(c.ctx, tx, a, c.ref(rawID), patch, c)
			})
			if se := asSetError(err); se != nil {
				resp.NotUpdated[rawID] = se
				continue
			} else if err != nil {
				return err
			}
			resp.Updated[rawID] = nil
		}
		if args.Destroy != nil {
			var ids []uuid.UUID
			byID := map[uuid.UUID]string{}
			for _, raw := range *args.Destroy {
				id, err := uuid.Parse(c.ref(raw))
				if err != nil {
					resp.NotDestroyed[raw] = setErr("notFound", "no such email")
					continue
				}
				ids = append(ids, id)
				byID[id] = raw
			}
			gone, err := deleteMessages(c.ctx, tx, a.ID, ids)
			if err != nil {
				return err
			}
			done := map[uuid.UUID]bool{}
			for _, id := range gone {
				done[id] = true
				resp.Destroyed = append(resp.Destroyed, byID[id])
			}
			for _, id := range ids {
				if !done[id] {
					resp.NotDestroyed[byID[id]] = setErr("notFound", "no such email")
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.finishSet(a, resp, "Email")
}

// singleFolder checks mailboxIds and returns the one folder.
func singleFolder(ctx context.Context, tx pgx.Tx, a *Account, ids map[string]bool, c *call) (uuid.UUID, *SetError) {
	var list []string
	for k, v := range ids {
		if v {
			list = append(list, c.ref(k))
		}
	}
	if len(list) == 0 {
		return uuid.Nil, invalidProps("an email must be in a mailbox", "mailboxIds")
	}
	if len(list) > 1 {
		return uuid.Nil, &SetError{Type: "tooManyMailboxes", Description: "an email is in exactly one mailbox", Properties: []string{"mailboxIds"}}
	}
	id, err := uuid.Parse(list[0])
	if err != nil {
		return uuid.Nil, invalidProps("no such mailbox", "mailboxIds")
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE id = $1 AND mailbox_id = $2)`, id, a.ID).Scan(&ok); err != nil || !ok {
		return uuid.Nil, invalidProps("no such mailbox", "mailboxIds")
	}
	return id, nil
}

func (s *Server) createEmail(c *call, a *Account, raw json.RawMessage) (map[string]any, *SetError, error) {
	in, se := decodeEmailInput(raw)
	if se != nil {
		return nil, se, nil
	}
	kws, ok := keywordList(in.Keywords)
	if !ok {
		return nil, invalidProps("not valid keywords", "keywords"), nil
	}
	received := s.now()
	if in.ReceivedAt != nil {
		t, ok := parseUTCDate(*in.ReceivedAt)
		if !ok {
			return nil, invalidProps("not a date", "receivedAt"), nil
		}
		received = t
	}
	domain := a.Address[strings.LastIndexByte(a.Address, '@')+1:]
	rawMsg, se := s.buildEmail(c.ctx, a, in, domain, s.now())
	if se != nil {
		return nil, se, nil
	}
	return s.fileEmail(c, a, rawMsg, in.MailboxIDs, kws, received)
}

// fileEmail stores a message into a folder of the account.
func (s *Server) fileEmail(c *call, a *Account, rawMsg []byte, mailboxIDs map[string]bool, kws []string, received time.Time) (map[string]any, *SetError, error) {
	parsed := mailmime.ParseBytes(rawMsg)
	key, sum, err := store.PutRaw(c.ctx, s.blobs, a.TenantID, rawMsg)
	if err != nil {
		return nil, nil, err
	}
	atts, err := store.PutAttachments(c.ctx, s.blobs, a.TenantID, parsed)
	if err != nil {
		return nil, nil, err
	}
	var out map[string]any
	var fail *SetError
	err = c.tx(a, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := folders.Ensure(c.ctx, q, a.TenantID, a.ID); err != nil {
			return err
		}
		folder, se := singleFolder(c.ctx, tx, a, mailboxIDs, c)
		if se != nil {
			fail = se
			return nil
		}
		blob, err := q.UpsertBlob(c.ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: a.TenantID, StorageKey: key, Size: int64(len(rawMsg)), Sha256: sum,
		})
		if err != nil {
			return err
		}
		id, err := store.File(c.ctx, q, store.Message{
			TenantID: a.TenantID, MailboxID: a.ID, FolderID: folder, Keywords: kws, Parsed: parsed,
			RawBlobID: blob.ID, RawSize: int64(len(rawMsg)), Attachments: atts, ReceivedAt: received,
		})
		if err != nil {
			return err
		}
		// File took the message's own reference.
		if err := q.ReleaseBlob(c.ctx, blob.ID); err != nil {
			return err
		}
		var thread uuid.UUID
		if err := tx.QueryRow(c.ctx, `SELECT thread_id FROM messages WHERE id = $1`, id).Scan(&thread); err != nil {
			return err
		}
		out = map[string]any{"id": id.String(), "blobId": blob.ID.String(), "threadId": thread.String(), "size": len(rawMsg)}
		return nil
	})
	return out, fail, err
}

// updateEmail applies a patch to keywords and mailboxIds.
func updateEmail(ctx context.Context, tx pgx.Tx, a *Account, rawID string, patch json.RawMessage, c *call) error {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return fail(setErr("notFound", "no such email"))
	}
	var folder uuid.UUID
	var keywords []string
	err = tx.QueryRow(ctx, `SELECT folder_id, keywords FROM messages WHERE id = $1 AND mailbox_id = $2 FOR UPDATE`, id, a.ID).Scan(&folder, &keywords)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(setErr("notFound", "no such email"))
	}
	if err != nil {
		return err
	}
	var p map[string]json.RawMessage
	if err := json.Unmarshal(patch, &p); err != nil {
		return fail(invalidProps("the patch is not an object"))
	}
	kw := map[string]bool{}
	for _, k := range keywords {
		kw[k] = true
	}
	boxes := map[string]bool{folder.String(): true}
	var snooze *snoozeChange
	for path, v := range p {
		switch {
		case path == "keywords":
			var m map[string]bool
			if err := json.Unmarshal(v, &m); err != nil {
				return fail(invalidProps("keywords is an object", "keywords"))
			}
			kw = map[string]bool{}
			for k, on := range m {
				if on {
					kw[strings.ToLower(k)] = true
				}
			}
		case strings.HasPrefix(path, "keywords/"):
			k := strings.ToLower(unescapePointer(strings.TrimPrefix(path, "keywords/")))
			var on *bool
			if err := json.Unmarshal(v, &on); err != nil || (on != nil && !*on) {
				return fail(invalidProps("a keyword is true or null", path))
			}
			if on == nil {
				delete(kw, k)
			} else {
				kw[k] = true
			}
		case path == "mailboxIds":
			var m map[string]bool
			if err := json.Unmarshal(v, &m); err != nil {
				return fail(invalidProps("mailboxIds is an object", "mailboxIds"))
			}
			boxes = map[string]bool{}
			for k, on := range m {
				if on {
					boxes[c.ref(k)] = true
				}
			}
		case strings.HasPrefix(path, "mailboxIds/"):
			k := c.ref(unescapePointer(strings.TrimPrefix(path, "mailboxIds/")))
			var on *bool
			if err := json.Unmarshal(v, &on); err != nil || (on != nil && !*on) {
				return fail(invalidProps("a mailbox id is true or null", path))
			}
			if on == nil {
				delete(boxes, k)
			} else {
				boxes[k] = true
			}
		case path == "snoozedUntil":
			var str *string
			if err := json.Unmarshal(v, &str); err != nil {
				return fail(invalidProps("snoozedUntil is a date or null", path))
			}
			snooze = &snoozeChange{}
			if str != nil {
				t, ok := parseUTCDate(*str)
				if !ok || !t.After(c.s.now()) {
					return fail(invalidProps("snoozedUntil is a date in the future", path))
				}
				snooze.until = &t
			}
		default:
			return fail(invalidProps("this property cannot be changed", path))
		}
	}
	newFolder, se := singleFolder(ctx, tx, a, boxes, c)
	if se != nil {
		return fail(se)
	}
	snoozeChanged, err := applySnooze(ctx, tx, a, id, &newFolder, kw, snooze)
	if err != nil {
		return err
	}
	newKW, ok := keywordList(kw)
	if !ok {
		return fail(invalidProps("not valid keywords", "keywords"))
	}
	sort.Strings(keywords)
	if newFolder == folder && slices.Equal(newKW, keywords) {
		if snoozeChanged {
			// Only the wake-up time changed: no trigger sees that.
			_, err = tx.Exec(ctx, `SELECT jmap_record($1, $2, 'Email', $3, 'u', false)`, a.TenantID, a.ID, id)
		}
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE messages SET folder_id = $2, keywords = $3 WHERE id = $1`, id, newFolder, newKW)
	return err
}

// snoozeChange is a patch to snoozedUntil: a time, or nil to unsnooze.
type snoozeChange struct{ until *time.Time }

// KeywordSnoozed marks a message that is snoozed.
const KeywordSnoozed = "$snoozed"

// applySnooze adjusts an Email/set update for snoozing. Snoozing moves the
// message to the Snoozed folder and adds $snoozed; unsnoozing moves it
// from there back to the Inbox. Moving a snoozed message out of the
// Snoozed folder by hand ends its snooze. It reports whether the stored
// wake-up time changed.
func applySnooze(ctx context.Context, tx pgx.Tx, a *Account, id uuid.UUID, newFolder *uuid.UUID, kw map[string]bool, ch *snoozeChange) (bool, error) {
	var snoozed, inbox *uuid.UUID
	var current *time.Time
	err := tx.QueryRow(ctx, `SELECT (SELECT id FROM folders WHERE mailbox_id = $1 AND role = 'snoozed'),
			(SELECT id FROM folders WHERE mailbox_id = $1 AND role = 'inbox'),
			(SELECT until FROM snoozes WHERE message_id = $2)`, a.ID, id).Scan(&snoozed, &inbox, &current)
	if err != nil {
		return false, err
	}
	if snoozed == nil && ch != nil && ch.until != nil {
		if err := folders.Ensure(ctx, dbgen.New(tx), a.TenantID, a.ID); err != nil {
			return false, err
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM folders WHERE mailbox_id = $1 AND role = 'snoozed'`, a.ID).Scan(&snoozed); err != nil {
			return false, err
		}
	}
	inSnoozed := func(f uuid.UUID) bool { return snoozed != nil && f == *snoozed }
	switch {
	case ch != nil && ch.until != nil:
		*newFolder = *snoozed
		kw[KeywordSnoozed] = true
		if current != nil && current.Equal(*ch.until) {
			return false, nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO snoozes (message_id, tenant_id, mailbox_id, until) VALUES ($1, $2, $3, $4)
			ON CONFLICT (message_id) DO UPDATE SET until = EXCLUDED.until`, id, a.TenantID, a.ID, *ch.until)
		return true, err
	case ch != nil || (current != nil && !inSnoozed(*newFolder)):
		// Unsnoozed, or moved out of Snoozed by hand.
		if ch != nil && inSnoozed(*newFolder) && inbox != nil {
			*newFolder = *inbox
		}
		delete(kw, KeywordSnoozed)
		if current == nil {
			return false, nil
		}
		_, err := tx.Exec(ctx, `DELETE FROM snoozes WHERE message_id = $1`, id)
		return true, err
	}
	return false, nil
}

func unescapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

func (s *Server) emailImport(c *call) (any, error) {
	var args struct {
		AccountID string  `json:"accountId"`
		IfInState *string `json:"ifInState"`
		Emails    map[string]struct {
			BlobID     string          `json:"blobId"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
			Keywords   map[string]bool `json:"keywords"`
			ReceivedAt *string         `json:"receivedAt"`
		} `json:"emails"`
	}
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.writable(args.AccountID)
	if err != nil {
		return nil, err
	}
	if len(args.Emails) > maxObjectsInSet {
		return nil, methodErr(errRequestTooLarge, "at most %d emails", maxObjectsInSet)
	}
	var oldState string
	if err := c.tx(a, func(tx pgx.Tx) (err error) {
		oldState, err = currentState(c.ctx, tx, a.ID, "Email")
		return err
	}); err != nil {
		return nil, err
	}
	if args.IfInState != nil && *args.IfInState != oldState {
		return nil, methodErr(errStateMismatch, "the state is %s", oldState)
	}
	created := map[string]any{}
	notCreated := map[string]*SetError{}
	for cid, e := range args.Emails {
		kws, ok := keywordList(e.Keywords)
		if !ok {
			notCreated[cid] = invalidProps("not valid keywords", "keywords")
			continue
		}
		received := s.now()
		if e.ReceivedAt != nil {
			t, ok := parseUTCDate(*e.ReceivedAt)
			if !ok {
				notCreated[cid] = invalidProps("not a date", "receivedAt")
				continue
			}
			received = t
		}
		info, err := s.readBlob(c.ctx, a, c.ref(e.BlobID))
		if errors.Is(err, errBlobNotFound) {
			notCreated[cid] = &SetError{Type: "blobNotFound", Description: "no such blob", Properties: []string{"blobId"}}
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(info.data) > outbound.MaxMessageBytes*2 {
			notCreated[cid] = setErr("tooLarge", "the message is too large")
			continue
		}
		out, se, err := s.fileEmail(c, a, info.data, e.MailboxIDs, kws, received)
		if err != nil {
			return nil, err
		}
		if se != nil {
			notCreated[cid] = se
			continue
		}
		c.created[cid] = out["id"].(string)
		created[cid] = out
	}
	var newState string
	if err := c.tx(a, func(tx pgx.Tx) (err error) {
		newState, err = currentState(c.ctx, tx, a.ID, "Email")
		return err
	}); err != nil {
		return nil, err
	}
	return map[string]any{"accountId": a.ID.String(), "oldState": oldState, "newState": newState,
		"created": created, "notCreated": notCreated}, nil
}

func (s *Server) emailParse(c *call) (any, error) {
	var args emailGetArgs
	var extra struct {
		BlobIDs []string `json:"blobIds"`
	}
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	if err := c.decode(&extra); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if len(extra.BlobIDs) > maxObjectsInGet {
		return nil, methodErr(errRequestTooLarge, "at most %d blobs", maxObjectsInGet)
	}
	parseable := []string{"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc", "replyTo",
		"subject", "sentAt", "hasAttachment", "preview", "headers", "bodyStructure", "bodyValues", "textBody",
		"htmlBody", "attachments"}
	want, err := wanted(args.Properties, []string{"messageId", "inReplyTo", "references", "sender", "from", "to",
		"cc", "bcc", "replyTo", "subject", "sentAt", "hasAttachment", "preview", "bodyValues", "textBody",
		"htmlBody", "attachments"}, set(parseable))
	if err != nil {
		return nil, err
	}
	delete(want, "id")
	parsed := map[string]any{}
	notParsable, notFound := []string{}, []string{}
	for _, id := range extra.BlobIDs {
		info, err := s.readBlob(c.ctx, a, c.ref(id))
		if errors.Is(err, errBlobNotFound) {
			notFound = append(notFound, id)
			continue
		}
		if err != nil {
			return nil, err
		}
		root := mailmime.Structure(info.data)
		if root == nil {
			notParsable = append(notParsable, id)
			continue
		}
		out := s.renderEmail(emailView{root: root}, uuid.Nil, nil, want, &args)
		// Parts of a parsed blob are not stored and cannot be downloaded.
		stripBlobIDs(out)
		if want["size"] {
			out["size"] = len(info.data)
		}
		parsed[id] = out
	}
	return map[string]any{"accountId": a.ID.String(), "parsed": parsed, "notParsable": notParsable, "notFound": notFound}, nil
}

func stripBlobIDs(v any) {
	switch t := v.(type) {
	case map[string]any:
		if _, ok := t["blobId"]; ok {
			t["blobId"] = nil
		}
		for _, x := range t {
			stripBlobIDs(x)
		}
	case []any:
		for _, x := range t {
			stripBlobIDs(x)
		}
	}
}
