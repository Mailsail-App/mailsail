// Package store files messages into mailboxes: the folder, the thread,
// the search index, the attachments and the blob references, written in
// one transaction. Received mail, sent copies and bounce notices all go
// through it.
package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// maxSearchText caps how much body text is indexed per message.
const maxSearchText = 256 << 10

// BlobKey is where a blob with the given SHA-256 lives in object storage.
func BlobKey(tenantID uuid.UUID, sum []byte) string {
	h := hex.EncodeToString(sum)
	return "t/" + tenantID.String() + "/" + h[:2] + "/" + h
}

// Attachment is a parsed attachment whose content is already in object
// storage.
type Attachment struct {
	mailmime.Attachment
	Key string
	Sum []byte
}

// PutAttachments stores a message's attachments in object storage. Run it
// before the transaction that files the message.
func PutAttachments(ctx context.Context, blobs storage.Store, tenantID uuid.UUID, m *mailmime.Message) ([]Attachment, error) {
	var out []Attachment
	for _, a := range m.Attachments {
		sum := sha256.Sum256(a.Data)
		key := BlobKey(tenantID, sum[:])
		if err := blobs.Put(ctx, key, bytes.NewReader(a.Data), int64(len(a.Data))); err != nil {
			return nil, fmt.Errorf("store attachment: %w", err)
		}
		out = append(out, Attachment{Attachment: a, Key: key, Sum: sum[:]})
	}
	return out, nil
}

// PutRaw stores a raw message in object storage and returns its key and
// SHA-256.
func PutRaw(ctx context.Context, blobs storage.Store, tenantID uuid.UUID, raw []byte) (string, []byte, error) {
	sum := sha256.Sum256(raw)
	key := BlobKey(tenantID, sum[:])
	if err := blobs.Put(ctx, key, bytes.NewReader(raw), int64(len(raw))); err != nil {
		return "", nil, err
	}
	return key, sum[:], nil
}

// Auth is what the message's authentication checks found.
type Auth struct {
	SPF, DKIM, DMARC, DMARCPolicy string
	SpamScore                     float32
	// Details is stored as-is (JSON).
	Details []byte
}

// Message is one message to file into one mailbox.
type Message struct {
	TenantID  uuid.UUID
	MailboxID uuid.UUID
	// Role is the folder (inbox, junk, sent, …); FolderID, when set,
	// names the folder instead.
	Role     string
	FolderID uuid.UUID
	Keywords []string
	Parsed   *mailmime.Message
	// RawBlobID is the stored raw message (its blobs row), RawSize its size.
	RawBlobID   uuid.UUID
	RawSize     int64
	Attachments []Attachment
	// DeliveryID ties a received message to its inbound delivery, so filing
	// the same delivery twice is a no-op.
	DeliveryID *uuid.UUID
	ReceivedAt time.Time
	Auth       Auth
}

// ErrAlreadyFiled means the delivery was already filed into the mailbox.
var ErrAlreadyFiled = errors.New("store: already filed")

// File writes m into its mailbox and returns the new message's id. q must
// run inside a transaction scoped to m.TenantID.
func File(ctx context.Context, q *dbgen.Queries, m Message) (uuid.UUID, error) {
	p := m.Parsed
	if m.DeliveryID != nil {
		exists, err := q.MessageExists(ctx, dbgen.MessageExistsParams{MailboxID: m.MailboxID, DeliveryID: m.DeliveryID})
		if err != nil {
			return uuid.Nil, err
		}
		if exists {
			return uuid.Nil, ErrAlreadyFiled
		}
	}
	if err := folders.Ensure(ctx, q, m.TenantID, m.MailboxID); err != nil {
		return uuid.Nil, err
	}
	var folder dbgen.Folder
	if m.FolderID != uuid.Nil {
		f, err := q.GetFolder(ctx, m.FolderID)
		if err == nil && f.MailboxID != m.MailboxID {
			err = pgx.ErrNoRows
		}
		if err != nil {
			return uuid.Nil, fmt.Errorf("folder %s: %w", m.FolderID, err)
		}
		folder = f
	} else {
		role := m.Role
		f, err := q.FolderByRole(ctx, dbgen.FolderByRoleParams{MailboxID: m.MailboxID, Role: &role})
		if err != nil {
			return uuid.Nil, fmt.Errorf("folder %s: %w", role, err)
		}
		folder = f
	}
	if err := q.LockMailbox(ctx, m.MailboxID.String()); err != nil {
		return uuid.Nil, err
	}
	threadID, err := assignThread(ctx, q, m.TenantID, m.MailboxID, p, threadRefs(p), m.ReceivedAt)
	if err != nil {
		return uuid.Nil, err
	}
	// A new message in a conversation takes on the conversation's labels.
	inherited, err := q.ThreadLabelKeywords(ctx, dbgen.ThreadLabelKeywordsParams{MailboxID: m.MailboxID, ThreadID: threadID})
	if err != nil {
		return uuid.Nil, err
	}
	keywords := nonNil(m.Keywords)
	for _, k := range inherited {
		if !slices.Contains(keywords, k) {
			keywords = append(keywords, k)
		}
	}

	searchText := p.Subject + " " + addressText(p.From) + " " + addressesText(p.To) + " " + addressesText(p.Cc)
	for _, a := range p.Attachments {
		searchText += " " + a.Filename
	}
	body := p.Text
	if len(body) > maxSearchText {
		body = strings.ToValidUTF8(body[:maxSearchText], "")
	}
	searchText = mailmime.SearchText(searchText + " " + body)
	var sentAt *time.Time
	var sentOffset *int16
	if !p.Date.IsZero() {
		t := p.Date
		sentAt = &t
		_, off := t.Zone()
		o := int16(off / 60)
		sentOffset = &o
	}
	fromAddr, fromName := "", ""
	if p.From != nil {
		fromAddr, fromName = p.From.Email, p.From.Name
	}
	hasAttachment := false
	for _, a := range p.Attachments {
		if !a.Inline {
			hasAttachment = true
		}
	}
	details := m.Auth.Details
	if details == nil {
		details = []byte("{}")
	}
	spf, dkim, dmarc := orNone(m.Auth.SPF), orNone(m.Auth.DKIM), orNone(m.Auth.DMARC)
	msgID, err := q.InsertMessage(ctx, dbgen.InsertMessageParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: m.TenantID, MailboxID: m.MailboxID,
		FolderID: folder.ID, ThreadID: threadID, DeliveryID: m.DeliveryID,
		MessageIDHdr: p.MessageID, InReplyTo: nonNil(p.InReplyTo), ReferencesHdr: nonNil(p.References),
		FromAddr: fromAddr, FromName: fromName,
		ToAddrs: addrJSON(p.To), CcAddrs: addrJSON(p.Cc), ReplyTo: addrJSON(p.ReplyTo),
		Subject: p.Subject, Preview: mailmime.Preview(p.Text, 256), Size: m.RawSize,
		HasAttachment: hasAttachment, Keywords: keywords, SentAt: sentAt, ReceivedAt: m.ReceivedAt,
		RawBlobID: m.RawBlobID,
		Spf:       spf, Dkim: dkim, Dmarc: dmarc, DmarcPolicy: m.Auth.DMARCPolicy,
		SpamScore: m.Auth.SpamScore, AuthDetails: details, SearchText: searchText, BccAddrs: addrJSON(p.Bcc),
		SentAtOffset: sentOffset,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrAlreadyFiled // filed concurrently
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.RetainBlob(ctx, m.RawBlobID); err != nil {
		return uuid.Nil, err
	}
	for _, a := range m.Attachments {
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: m.TenantID, StorageKey: a.Key, Size: int64(len(a.Data)), Sha256: a.Sum,
		})
		if err != nil {
			return uuid.Nil, err
		}
		if err := q.InsertAttachment(ctx, dbgen.InsertAttachmentParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: m.TenantID, MessageID: msgID, PartID: a.PartID,
			Filename: a.Filename, ContentType: a.ContentType, ContentID: a.ContentID,
			Size: int64(len(a.Data)), BlobID: blob.ID, IsInline: a.Inline,
		}); err != nil {
			return uuid.Nil, err
		}
	}
	return msgID, nil
}

// Delete destroys messages of a mailbox, releases their blobs and
// removes threads left empty. It returns the ids actually deleted.
func Delete(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `WITH att AS (
			SELECT a.blob_id FROM attachments a JOIN messages m ON m.id = a.message_id
			WHERE m.id = ANY ($2) AND m.mailbox_id = $1
		), del AS (
			DELETE FROM messages WHERE id = ANY ($2) AND mailbox_id = $1 RETURNING id, raw_blob_id, thread_id
		), released AS (
			UPDATE blobs b SET ref_count = greatest(b.ref_count - x.n, 0)
			FROM (SELECT blob_id, count(*) AS n FROM (SELECT blob_id FROM att UNION ALL SELECT raw_blob_id FROM del) r GROUP BY blob_id) x
			WHERE b.id = x.blob_id
		)
		SELECT id, thread_id FROM del`, mailbox, ids)
	if err != nil {
		return nil, err
	}
	var gone, threads []uuid.UUID
	for rows.Next() {
		var id, th uuid.UUID
		if err := rows.Scan(&id, &th); err != nil {
			rows.Close()
			return nil, err
		}
		gone = append(gone, id)
		threads = append(threads, th)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM threads t WHERE t.id = ANY ($1) AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id)`, threads)
	return gone, err
}

func orNone(v string) string {
	if v == "" {
		return "none"
	}
	return v
}

// threadRefs are the Message-IDs this message replies to.
func threadRefs(m *mailmime.Message) []string {
	var refs []string
	for _, id := range append(slices.Clone(m.InReplyTo), m.References...) {
		if id != "" && id != m.MessageID && !slices.Contains(refs, id) {
			refs = append(refs, id)
		}
	}
	return refs
}

// assignThread puts a message in the thread of the messages it references
// and of earlier-arrived messages that reference it, merging those threads
// if they differ. Threads follow only Message-ID references: two messages
// with the same subject but no references stay apart.
func assignThread(ctx context.Context, q *dbgen.Queries, tenantID, mailboxID uuid.UUID, m *mailmime.Message, refs []string, at time.Time) (uuid.UUID, error) {
	var threads []uuid.UUID
	if len(refs) > 0 {
		ids, err := q.ThreadsReferencedBy(ctx, dbgen.ThreadsReferencedByParams{MailboxID: mailboxID, Ids: refs})
		if err != nil {
			return uuid.Nil, err
		}
		threads = append(threads, ids...)
	}
	if m.MessageID != "" {
		ids, err := q.ThreadsReferencing(ctx, dbgen.ThreadsReferencingParams{MailboxID: mailboxID, MessageID: m.MessageID})
		if err != nil {
			return uuid.Nil, err
		}
		threads = append(threads, ids...)
	}
	slices.SortFunc(threads, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	threads = slices.Compact(threads)
	if len(threads) == 0 {
		id := uuid.Must(uuid.NewV7())
		return id, q.CreateThread(ctx, dbgen.CreateThreadParams{
			ID: id, TenantID: tenantID, MailboxID: mailboxID, SubjectNorm: mailmime.NormalizeSubject(m.Subject), LastMessageAt: at,
		})
	}
	// UUIDv7 sorts by creation time: keep the oldest thread.
	target := threads[0]
	if len(threads) > 1 {
		if err := q.MergeThreads(ctx, dbgen.MergeThreadsParams{Target: target, Sources: threads[1:]}); err != nil {
			return uuid.Nil, err
		}
	}
	return target, q.TouchThread(ctx, dbgen.TouchThreadParams{ID: target, At: at})
}

func addrJSON(list []mailmime.Address) []byte {
	if list == nil {
		list = []mailmime.Address{}
	}
	b, _ := json.Marshal(list)
	return b
}

func addressText(a *mailmime.Address) string {
	if a == nil {
		return ""
	}
	return a.Name + " " + a.Email
}

func addressesText(list []mailmime.Address) string {
	var b strings.Builder
	for i := range list {
		b.WriteString(addressText(&list[i]))
		b.WriteByte(' ')
	}
	return b.String()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
