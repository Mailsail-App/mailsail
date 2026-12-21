package imap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// maxAppend is the largest message APPEND accepts, as JMAP uploads.
const maxAppend = 50 << 20

type session struct {
	srv    *Server
	conn   *imapserver.Conn
	ctx    context.Context
	cancel context.CancelFunc
	id     *auth.Identity
	sel    *view

	// cached is the folder list, kept briefly: mail apps ask for the
	// status of every folder in a row. Any change made here drops it.
	cached   *tree
	cachedAt time.Time
}

// treeTTL is how long the folder list is reused.
const treeTTL = 2 * time.Second

var (
	_ imapserver.SessionIMAP4rev2   = (*session)(nil)
	_ imapserver.SessionAppendLimit = (*session)(nil)
)

func newSession(s *Server, c *imapserver.Conn) *session {
	ctx, cancel := context.WithCancel(context.Background())
	return &session{srv: s, conn: c, ctx: ctx, cancel: cancel}
}

func noErr(code imap.ResponseCode, text string) *imap.Error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: code, Text: text}
}

var (
	errNoMailbox = noErr(imap.ResponseCodeNonExistent, "No such mailbox")
	errReadOnly  = noErr(imap.ResponseCodeNoPerm, "This mailbox is read-only")
)

// fail logs an unexpected error and hides its details from the client.
func (s *session) fail(op string, err error) error {
	if err == nil {
		return nil
	}
	var ie *imap.Error
	if errors.As(err, &ie) {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	s.srv.o.Logger.Error("imap: "+op, "error", err, "user", s.userID())
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeServerBug, Text: "Server error, try again later"}
}

func (s *session) userID() string {
	if s.id == nil {
		return ""
	}
	return s.id.UserID.String()
}

func (s *session) Close() error {
	if s.sel != nil {
		s.sel.close()
		s.sel = nil
	}
	if s.id != nil {
		s.srv.release(s.id.UserID)
		s.id = nil
	}
	s.cancel()
	return nil
}

func (s *session) Login(username, password string) error {
	ip := ""
	if addr, ok := s.conn.NetConn().RemoteAddr().(*net.TCPAddr); ok {
		ip = addr.IP.String()
	}
	id, err := s.srv.o.Auth.VerifyAppPassword(s.ctx, username, password, auth.Meta{IP: ip, UserAgent: "IMAP"})
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		return noErr(imap.ResponseCodeUnavailable, "Too many failed attempts, try again in a minute")
	case errors.Is(err, auth.ErrInvalidCredentials):
		return noErr(imap.ResponseCodeAuthenticationFailed, "Sign in with your email address and an app password (Settings, Security)")
	case errors.Is(err, auth.ErrSecondFactor):
		return noErr(imap.ResponseCodeAuthorizationFailed, "Your workspace requires two-step sign-in. Turn it on in the web app (Settings, Password & 2FA), then sign in again")
	case err != nil:
		return s.fail("login", err)
	}
	if !s.srv.acquire(id.UserID) {
		return noErr(imap.ResponseCodeLimit, "Too many connections for this user")
	}
	s.id = id
	return nil
}

// call runs one JMAP method as the signed-in user and returns its
// arguments; a method error becomes a NO.
func (s *session) call(method string, args any) (json.RawMessage, error) {
	raw, err := s.srv.o.JMAP.Call(s.ctx, s.id, method, args)
	var ce *jmap.CallError
	if errors.As(err, &ce) {
		return nil, jmapErr(ce.Type, ce.Description)
	}
	return raw, err
}

// jmapErr turns a JMAP error into the IMAP answer for it.
func jmapErr(typ, desc string) error {
	if desc == "" {
		desc = typ
	}
	switch typ {
	case "accountReadOnly", "forbidden":
		return noErr(imap.ResponseCodeNoPerm, desc)
	case "notFound", "accountNotFound":
		return noErr(imap.ResponseCodeNonExistent, desc)
	case "overQuota":
		return noErr(imap.ResponseCodeOverQuota, desc)
	case "tooLarge", "requestTooLarge":
		return noErr(imap.ResponseCodeTooBig, desc)
	case "alreadyExists":
		return noErr(imap.ResponseCodeAlreadyExists, desc)
	case "mailboxHasChild":
		return noErr(imap.ResponseCodeHasChildren, desc)
	case "invalidProperties", "invalidArguments", "invalidPatch":
		return noErr(imap.ResponseCodeCannot, desc)
	}
	return noErr(imap.ResponseCodeCannot, desc)
}

type setResult struct {
	Created      map[string]struct{ ID string } `json:"created"`
	NotCreated   map[string]setError            `json:"notCreated"`
	NotUpdated   map[string]setError            `json:"notUpdated"`
	NotDestroyed map[string]setError            `json:"notDestroyed"`
	Destroyed    []string                       `json:"destroyed"`
}

type setError struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// set runs a /set or /import method and fails on the first object it
// could not change.
func (s *session) set(method string, args any) (*setResult, error) {
	s.cached = nil
	raw, err := s.call(method, args)
	if err != nil {
		return nil, err
	}
	var r setResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	for _, m := range []map[string]setError{r.NotCreated, r.NotUpdated, r.NotDestroyed} {
		for _, e := range m {
			return &r, jmapErr(e.Type, e.Description)
		}
	}
	return &r, nil
}

func (s *session) tree() (*tree, error) {
	if s.cached != nil && time.Since(s.cachedAt) < treeTTL {
		return s.cached, nil
	}
	t, err := s.loadTree(s.ctx)
	if err != nil {
		return nil, s.fail("list folders", err)
	}
	s.cached, s.cachedAt = t, time.Now()
	return t, nil
}

func (s *session) Namespace() (*imap.NamespaceData, error) {
	t, err := s.tree()
	if err != nil {
		return nil, err
	}
	data := &imap.NamespaceData{Personal: []imap.NamespaceDescriptor{{Prefix: "", Delim: delim}}}
	if t.shared {
		data.Shared = []imap.NamespaceDescriptor{{Prefix: sharedRoot + string(delim), Delim: delim}}
	}
	return data, nil
}

func (s *session) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if len(patterns) == 0 {
		// LIST "" "" asks for the delimiter.
		return w.WriteList(&imap.ListData{Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}, Delim: delim})
	}
	t, err := s.tree()
	if err != nil {
		return err
	}
	for _, m := range t.list {
		match := false
		for _, p := range patterns {
			if imapserver.MatchList(m.name, delim, ref, p) || (canonical(p) != p && imapserver.MatchList(m.name, delim, ref, canonical(p))) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		if options.SelectSpecialUse && (!m.primary || roleAttrs[m.role] == "") {
			continue
		}
		if options.SelectSubscribed && !m.selectable() {
			continue
		}
		data := &imap.ListData{Mailbox: m.name, Delim: delim, Attrs: m.attrs(options)}
		if options.ReturnStatus != nil && m.selectable() {
			if data.Status, err = s.status(m, options.ReturnStatus); err != nil {
				return err
			}
		}
		if err := w.WriteList(data); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	t, err := s.tree()
	if err != nil {
		return nil, err
	}
	m := t.find(name)
	if m == nil || !m.selectable() {
		return nil, errNoMailbox
	}
	return s.status(m, options)
}

func (s *session) status(m *mbox, o *imap.StatusOptions) (*imap.StatusData, error) {
	d := &imap.StatusData{Mailbox: m.name}
	if o.NumMessages {
		n := uint32(m.total)
		d.NumMessages = &n
	}
	if o.NumUnseen {
		n := uint32(m.unread)
		d.NumUnseen = &n
	}
	if o.NumRecent {
		n := uint32(0)
		d.NumRecent = &n
	}
	if o.UIDNext {
		d.UIDNext = imap.UID(m.uidNext)
	}
	if o.UIDValidity {
		d.UIDValidity = uint32(m.uidValidity)
	}
	if o.Size || o.NumDeleted {
		var size int64
		var deleted uint32
		err := s.srv.o.Store.TenantTx(s.ctx, m.acct.TenantID, func(tx pgx.Tx) error {
			return tx.QueryRow(s.ctx, `SELECT coalesce(sum(size), 0)::bigint, count(*) FILTER (WHERE '$deleted' = ANY (keywords))
				FROM messages WHERE folder_id = $1`, m.folder).Scan(&size, &deleted)
		})
		if err != nil {
			return nil, s.fail("status", err)
		}
		if o.Size {
			d.Size = &size
		}
		if o.NumDeleted {
			d.NumDeleted = &deleted
		}
	}
	return d, nil
}

func (s *session) Subscribe(name string) error {
	t, err := s.tree()
	if err != nil {
		return err
	}
	if m := t.find(name); m == nil {
		return errNoMailbox
	}
	return nil // every mailbox is subscribed
}

func (s *session) Unsubscribe(string) error { return nil }

func (s *session) Create(name string, _ *imap.CreateOptions) error {
	t, err := s.tree()
	if err != nil {
		return err
	}
	if m := t.find(strings.TrimSuffix(name, string(delim))); m != nil {
		return noErr(imap.ResponseCodeAlreadyExists, "That mailbox already exists")
	}
	acct, parent, levels, err := t.split(name)
	if err != nil {
		return err
	}
	if acct.ReadOnly() {
		return errReadOnly
	}
	var parentID any
	if parent != nil {
		parentID = parent.folder.String()
	}
	for i, level := range levels {
		r, err := s.set("Mailbox/set", map[string]any{
			"accountId": acct.ID.String(),
			"create":    map[string]any{"m": map[string]any{"name": level, "parentId": parentID}},
		})
		if err != nil {
			return s.fail("create mailbox", err)
		}
		c, ok := r.Created["m"]
		if !ok {
			return s.fail("create mailbox", fmt.Errorf("level %d not created", i))
		}
		parentID = c.ID
	}
	return nil
}

func (s *session) Delete(name string) error {
	t, err := s.tree()
	if err != nil {
		return err
	}
	m := t.find(name)
	if m == nil || !m.selectable() {
		return errNoMailbox
	}
	if m.role != "" {
		return noErr(imap.ResponseCodeCannot, "Standard mailboxes cannot be deleted")
	}
	if s.sel != nil && s.sel.box.folder == m.folder {
		return noErr(imap.ResponseCodeInUse, "Close the mailbox before deleting it")
	}
	_, err = s.set("Mailbox/set", map[string]any{
		"accountId": m.acct.ID.String(), "destroy": []string{m.folder.String()}, "onDestroyRemoveEmails": true,
	})
	return s.fail("delete mailbox", err)
}

func (s *session) Rename(oldName, newName string, _ *imap.RenameOptions) error {
	t, err := s.tree()
	if err != nil {
		return err
	}
	m := t.find(oldName)
	if m == nil || !m.selectable() {
		return errNoMailbox
	}
	if m.role == "inbox" {
		return noErr(imap.ResponseCodeCannot, "INBOX cannot be renamed")
	}
	if t.find(strings.TrimSuffix(newName, string(delim))) != nil {
		return noErr(imap.ResponseCodeAlreadyExists, "That mailbox already exists")
	}
	acct, parent, levels, err := t.split(newName)
	if err != nil {
		return err
	}
	if acct.ID != m.acct.ID {
		return noErr(imap.ResponseCodeCannot, "Mailboxes cannot be moved to another account")
	}
	if len(levels) != 1 {
		return noErr(imap.ResponseCodeCannot, "Create the mailbox above it first")
	}
	var parentID any
	if parent != nil {
		for p := parent; p != nil; p = p.parent {
			if p.folder == m.folder {
				return noErr(imap.ResponseCodeCannot, "A mailbox cannot be moved inside itself")
			}
		}
		parentID = parent.folder.String()
	}
	_, err = s.set("Mailbox/set", map[string]any{
		"accountId": m.acct.ID.String(),
		"update":    map[string]any{m.folder.String(): map[string]any{"name": levels[0], "parentId": parentID}},
	})
	return s.fail("rename mailbox", err)
}

func (s *session) AppendLimit() uint32 { return maxAppend }

func (s *session) Append(name string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	if r.Size() > maxAppend {
		return nil, noErr(imap.ResponseCodeTooBig, "The message is too large")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxAppend+1))
	if err != nil {
		return nil, err
	}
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
	if m.role == folders.Sent {
		// A mail app that sent the message through Mailsail saves its own
		// copy in Sent afterwards; the server filed one already.
		if uid, err := s.sentCopy(m, data); err != nil {
			return nil, s.fail("append", err)
		} else if uid != 0 {
			return &imap.AppendData{UID: uid, UIDValidity: uint32(m.uidValidity)}, nil
		}
	}
	received := options.Time
	if received.IsZero() {
		received = time.Now()
	}
	ids, err := s.importRaw(m, [][]byte{data}, []map[string]bool{keywordsOf(options.Flags)}, []time.Time{received})
	if err != nil {
		return nil, s.fail("append", err)
	}
	uids, err := s.uidsOf(m, ids)
	if err != nil {
		return nil, s.fail("append", err)
	}
	if s.sel != nil {
		s.sel.dirty = true
	}
	return &imap.AppendData{UID: uids[0], UIDValidity: uint32(m.uidValidity)}, nil
}

// sentCopy returns the UID of the message in a Sent folder with the same
// Message-ID as raw, 0 when there is none.
func (s *session) sentCopy(m *mbox, raw []byte) (imap.UID, error) {
	id := mailmime.ParseBytes(raw).MessageID
	if id == "" {
		return 0, nil
	}
	var uid int64
	err := s.srv.o.Store.TenantTx(s.ctx, m.acct.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(s.ctx, `SELECT uid FROM messages WHERE mailbox_id = $3 AND folder_id = $1 AND message_id_hdr = $2 ORDER BY uid LIMIT 1`, m.folder, id, m.acct.ID).Scan(&uid)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return imap.UID(uid), err
}

// importRaw files messages into a mailbox and returns their ids.
func (s *session) importRaw(m *mbox, raws [][]byte, kws []map[string]bool, received []time.Time) ([]uuid.UUID, error) {
	emails := map[string]any{}
	for i, raw := range raws {
		blob, err := s.srv.o.JMAP.Upload(s.ctx, m.acct, raw, "message/rfc822")
		if err != nil {
			return nil, err
		}
		emails[fmt.Sprint(i)] = map[string]any{
			"blobId": blob.String(), "mailboxIds": map[string]bool{m.folder.String(): true},
			"keywords": kws[i], "receivedAt": received[i].UTC().Format(time.RFC3339),
		}
	}
	r, err := s.set("Email/import", map[string]any{"accountId": m.acct.ID.String(), "emails": emails})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(raws))
	for i := range raws {
		c, ok := r.Created[fmt.Sprint(i)]
		if !ok {
			return nil, fmt.Errorf("message %d not imported", i)
		}
		if ids[i], err = uuid.Parse(c.ID); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// uidsOf returns the UIDs that messages have in a mailbox, in order.
func (s *session) uidsOf(m *mbox, ids []uuid.UUID) ([]imap.UID, error) {
	byID := map[uuid.UUID]imap.UID{}
	err := s.srv.o.Store.TenantTx(s.ctx, m.acct.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(s.ctx, `SELECT id, uid FROM messages WHERE folder_id = $1 AND id = ANY ($2)`, m.folder, ids)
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
			byID[id] = imap.UID(uid)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	out := make([]imap.UID, len(ids))
	for i, id := range ids {
		uid, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("message %s is not in the mailbox", id)
		}
		out[i] = uid
	}
	return out, nil
}

func (s *session) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	if s.sel != nil {
		s.sel.close()
		s.sel = nil
	}
	t, err := s.tree()
	if err != nil {
		return nil, err
	}
	m := t.find(name)
	if m == nil || !m.selectable() {
		return nil, errNoMailbox
	}
	v, err := s.open(m, options.ReadOnly || m.acct.ReadOnly())
	if err != nil {
		return nil, s.fail("select", err)
	}
	s.sel = v
	data := &imap.SelectData{
		Flags:       selectFlags,
		NumMessages: uint32(len(v.uids)),
		UIDNext:     imap.UID(v.uidNext),
		UIDValidity: uint32(m.uidValidity),
		ReadOnly:    v.readOnly,
	}
	if !v.readOnly {
		data.PermanentFlags = append(append([]imap.Flag{}, selectFlags...), imap.FlagWildcard)
	}
	if first, err := v.firstUnseen(s); err != nil {
		return nil, s.fail("select", err)
	} else {
		data.FirstUnseenSeqNum = first
	}
	return data, nil
}

func (s *session) Unselect() error {
	if s.sel != nil {
		s.sel.close()
		s.sel = nil
	}
	return nil
}
