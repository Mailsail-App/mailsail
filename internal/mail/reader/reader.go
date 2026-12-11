// Package reader lets users read the mail in mailboxes they are members of.
// It is a small read-only API until JMAP (M4) takes over; access is by
// mailbox membership only, so workspace admins do not see others' mail.
package reader

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Service reads mail.
type Service struct {
	store *db.Store
	blobs storage.Store
}

// New creates the service.
func New(store *db.Store, blobs storage.Store) *Service { return &Service{store: store, blobs: blobs} }

// FolderView is a folder with its message counts.
type FolderView struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Role   *string   `json:"role"`
	Total  int64     `json:"total"`
	Unread int64     `json:"unread"`
}

// MailboxView is a mailbox the user can read.
type MailboxView struct {
	ID          uuid.UUID    `json:"id"`
	Address     string       `json:"address"`
	DisplayName string       `json:"display_name"`
	Type        string       `json:"type"`
	Permission  string       `json:"permission"`
	Folders     []FolderView `json:"folders"`
}

// Address is a name and email.
type Address = mailmime.Address

// Auth is a message's authentication results.
type Auth struct {
	SPF         string  `json:"spf"`
	DKIM        string  `json:"dkim"`
	DMARC       string  `json:"dmarc"`
	DMARCPolicy string  `json:"dmarc_policy,omitempty"`
	SpamScore   float32 `json:"spam_score"`
}

// MessageSummary is a message in a list.
type MessageSummary struct {
	ID            uuid.UUID  `json:"id"`
	MailboxID     uuid.UUID  `json:"mailbox_id"`
	FolderID      uuid.UUID  `json:"folder_id"`
	ThreadID      uuid.UUID  `json:"thread_id"`
	From          Address    `json:"from"`
	To            []Address  `json:"to"`
	Subject       string     `json:"subject"`
	Preview       string     `json:"preview"`
	Size          int64      `json:"size"`
	HasAttachment bool       `json:"has_attachment"`
	Keywords      []string   `json:"keywords"`
	SentAt        *time.Time `json:"sent_at"`
	ReceivedAt    time.Time  `json:"received_at"`
	Auth          Auth       `json:"auth"`
}

// Page is one page of a message list.
type Page struct {
	Messages []MessageSummary `json:"messages"`
	// Next is the cursor for the following page; empty on the last.
	Next string `json:"next,omitempty"`
}

// AttachmentView describes an attachment.
type AttachmentView struct {
	ID          uuid.UUID `json:"id"`
	PartID      string    `json:"part_id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	ContentID   string    `json:"content_id,omitempty"`
	Size        int64     `json:"size"`
	Inline      bool      `json:"inline"`
}

// Message is one message with its plain-text body. HTML bodies are not
// served until the sanitising viewer (M4) exists.
type Message struct {
	MessageSummary
	Cc          []Address        `json:"cc"`
	ReplyTo     []Address        `json:"reply_to"`
	MessageID   string           `json:"message_id"`
	InReplyTo   []string         `json:"in_reply_to"`
	References  []string         `json:"references"`
	Text        string           `json:"text"`
	HasHTML     bool             `json:"has_html"`
	Attachments []AttachmentView `json:"attachments"`
}

// Mailboxes lists the mailboxes the user is a member of, with folders.
func (s *Service) Mailboxes(ctx context.Context, id *auth.Identity) ([]MailboxView, error) {
	out := []MailboxView{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		boxes, err := q.MailboxesForUser(ctx, id.UserID)
		if err != nil {
			return err
		}
		for _, b := range boxes {
			v := MailboxView{ID: b.ID, Address: b.Address, DisplayName: b.DisplayName, Type: b.Type, Permission: b.Permission, Folders: []FolderView{}}
			folders, err := q.ListFolders(ctx, b.ID)
			if err != nil {
				return err
			}
			counts, err := q.FolderCounts(ctx, b.ID)
			if err != nil {
				return err
			}
			byFolder := map[uuid.UUID]dbgen.FolderCountsRow{}
			for _, c := range counts {
				byFolder[c.FolderID] = c
			}
			for _, f := range folders {
				c := byFolder[f.ID]
				v.Folders = append(v.Folders, FolderView{ID: f.ID, Name: f.Name, Role: f.Role, Total: c.Total, Unread: c.Unread})
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

// ListInput selects messages.
type ListInput struct {
	// Folder is a folder id or role (default inbox). Ignored with Query,
	// which searches the whole mailbox.
	Folder string
	Query  string
	Limit  int
	Cursor string
}

// List returns messages of a mailbox, newest first.
func (s *Service) List(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in ListInput) (Page, error) {
	if in.Limit <= 0 || in.Limit > 200 {
		in.Limit = 50
	}
	page := Page{Messages: []MessageSummary{}}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		if err := canRead(ctx, q, mailboxID, id.UserID); err != nil {
			return err
		}
		if strings.TrimSpace(in.Query) != "" {
			tsq := mailmime.SearchQuery(in.Query)
			if tsq == "" {
				return nil
			}
			rows, err := q.SearchMessages(ctx, dbgen.SearchMessagesParams{MailboxID: mailboxID, Query: tsq, Lim: int32(in.Limit)})
			for _, r := range rows {
				page.Messages = append(page.Messages, summary(dbgen.ListMessagesRow(r)))
			}
			return err
		}
		folderID, err := resolveFolder(ctx, q, mailboxID, in.Folder)
		if err != nil {
			return err
		}
		params := dbgen.ListMessagesParams{FolderID: folderID, Lim: int32(in.Limit) + 1}
		if in.Cursor != "" {
			at, mid, err := decodeCursor(in.Cursor)
			if err != nil {
				return apperr.Invalid("invalid_cursor", "The page cursor is not valid.")
			}
			params.BeforeAt, params.BeforeID = &at, &mid
		}
		rows, err := q.ListMessages(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[len(rows)-1]
			page.Next = encodeCursor(last.ReceivedAt, last.ID)
		}
		for _, r := range rows {
			page.Messages = append(page.Messages, summary(r))
		}
		return nil
	})
	return page, err
}

// Get returns one message.
func (s *Service) Get(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (Message, error) {
	var m dbgen.Message
	var blob dbgen.Blob
	var atts []dbgen.Attachment
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		var err error
		if m, err = q.GetMessage(ctx, messageID); err != nil {
			return apperr.From(err)
		}
		if err := canRead(ctx, q, m.MailboxID, id.UserID); err != nil {
			return err
		}
		if blob, err = q.GetBlob(ctx, m.RawBlobID); err != nil {
			return err
		}
		atts, err = q.ListAttachments(ctx, m.ID)
		return err
	})
	if err != nil {
		return Message{}, err
	}
	rc, err := s.blobs.Get(ctx, blob.StorageKey)
	if err != nil {
		return Message{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(rc, blob.Size+1))
	rc.Close()
	if err != nil {
		return Message{}, err
	}
	parsed := mailmime.ParseBytes(raw)
	out := Message{
		MessageSummary: MessageSummary{
			ID: m.ID, MailboxID: m.MailboxID, FolderID: m.FolderID, ThreadID: m.ThreadID,
			From: Address{Name: m.FromName, Email: m.FromAddr}, To: addresses(m.ToAddrs), Subject: m.Subject,
			Preview: m.Preview, Size: m.Size, HasAttachment: m.HasAttachment, Keywords: m.Keywords,
			SentAt: m.SentAt, ReceivedAt: m.ReceivedAt,
			Auth: Auth{SPF: m.Spf, DKIM: m.Dkim, DMARC: m.Dmarc, DMARCPolicy: m.DmarcPolicy, SpamScore: m.SpamScore},
		},
		Cc: addresses(m.CcAddrs), ReplyTo: addresses(m.ReplyTo), MessageID: m.MessageIDHdr,
		InReplyTo: m.InReplyTo, References: m.ReferencesHdr,
		Text: parsed.Text, HasHTML: parsed.HTML != "", Attachments: []AttachmentView{},
	}
	for _, a := range atts {
		out.Attachments = append(out.Attachments, AttachmentView{
			ID: a.ID, PartID: a.PartID, Filename: a.Filename, ContentType: a.ContentType,
			ContentID: a.ContentID, Size: a.Size, Inline: a.IsInline,
		})
	}
	return out, nil
}

// canRead hides mailboxes the user is not a member of behind 404.
func canRead(ctx context.Context, q *dbgen.Queries, mailboxID, userID uuid.UUID) error {
	_, err := q.MailboxPermission(ctx, dbgen.MailboxPermissionParams{MailboxID: mailboxID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	return err
}

func resolveFolder(ctx context.Context, q *dbgen.Queries, mailboxID uuid.UUID, folder string) (uuid.UUID, error) {
	if folder == "" {
		folder = "inbox"
	}
	if id, err := uuid.Parse(folder); err == nil {
		f, err := q.GetFolder(ctx, id)
		if err != nil || f.MailboxID != mailboxID {
			return uuid.Nil, apperr.ErrNotFound
		}
		return f.ID, nil
	}
	role := folder
	f, err := q.FolderByRole(ctx, dbgen.FolderByRoleParams{MailboxID: mailboxID, Role: &role})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, apperr.ErrNotFound
	}
	return f.ID, err
}

func summary(r dbgen.ListMessagesRow) MessageSummary {
	return MessageSummary{
		ID: r.ID, MailboxID: r.MailboxID, FolderID: r.FolderID, ThreadID: r.ThreadID,
		From: Address{Name: r.FromName, Email: r.FromAddr}, To: addresses(r.ToAddrs), Subject: r.Subject,
		Preview: r.Preview, Size: r.Size, HasAttachment: r.HasAttachment, Keywords: r.Keywords,
		SentAt: r.SentAt, ReceivedAt: r.ReceivedAt,
		Auth: Auth{SPF: r.Spf, DKIM: r.Dkim, DMARC: r.Dmarc, SpamScore: r.SpamScore},
	}
}

func addresses(raw []byte) []Address {
	out := []Address{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func encodeCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	ts, rawID, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, uuid.Nil, errors.New("bad cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(rawID)
	return at, id, err
}

// Parsed reads and parses a message the user may read.
func (s *Service) Parsed(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (dbgen.Message, *mailmime.Message, error) {
	var m dbgen.Message
	var blob dbgen.Blob
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		var err error
		if m, err = q.GetMessage(ctx, messageID); err != nil {
			return apperr.From(err)
		}
		if err := canRead(ctx, q, m.MailboxID, id.UserID); err != nil {
			return err
		}
		blob, err = q.GetBlob(ctx, m.RawBlobID)
		return err
	})
	if err != nil {
		return m, nil, err
	}
	rc, err := s.blobs.Get(ctx, blob.StorageKey)
	if err != nil {
		return m, nil, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, blob.Size+1))
	if err != nil {
		return m, nil, err
	}
	return m, mailmime.ParseBytes(raw), nil
}

// OpenAttachment opens an attachment's content for a user who can read its
// message: by its id, or by its message and stored blob (as JMAP names
// it; attachmentID is then uuid.Nil). The caller closes the reader.
func (s *Service) OpenAttachment(ctx context.Context, id *auth.Identity, attachmentID, messageID, blobID uuid.UUID) (AttachmentView, io.ReadCloser, error) {
	var v AttachmentView
	var key string
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var mailboxID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT a.id, a.part_id, a.filename, a.content_type, a.content_id, a.size, a.is_inline, m.mailbox_id, b.storage_key
			FROM attachments a JOIN messages m ON m.id = a.message_id JOIN blobs b ON b.id = a.blob_id
			WHERE a.id = $1 OR (a.message_id = $2 AND a.blob_id = $3) LIMIT 1`, attachmentID, messageID, blobID).
			Scan(&v.ID, &v.PartID, &v.Filename, &v.ContentType, &v.ContentID, &v.Size, &v.Inline, &mailboxID, &key)
		if err != nil {
			return apperr.From(err)
		}
		return canRead(ctx, dbgen.New(tx), mailboxID, id.UserID)
	})
	if err != nil {
		return AttachmentView{}, nil, err
	}
	rc, err := s.blobs.Get(ctx, key)
	return v, rc, err
}
