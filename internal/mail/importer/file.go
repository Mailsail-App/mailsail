package importer

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	"github.com/mailsail-app/mailsail/internal/mail/labels"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/store"
)

// outcome is what happened to one source message.
type outcome int

const (
	imported outcome = iota
	// duplicate: the mailbox already has it (an earlier run, another
	// folder, or the mail was there before the import).
	duplicate
	// skipped: not mail to copy (Hangouts chats, deleted messages).
	skipped
	// rejected: too large or not a message.
	rejected
)

// target is the mailbox an import writes into, with its folders.
type target struct {
	tenantID, mailboxID uuid.UUID
	folders             map[string]uuid.UUID
}

// item is one message to file.
type item struct {
	Raw      []byte
	Place    placement
	Keywords []string
	// Received is when the source got it; zero falls back to the Date
	// header, then to now.
	Received time.Time
	// Label, for a duplicate, is a keyword to add to the copy already
	// there (a Gmail label seen in another folder).
	Label string
	// Pieces is how an earlier release cut the message up (see
	// mboxMessage); what it filed of them is replaced by the message.
	Pieces [][]byte
}

// file copies one message into the mailbox unless it is already there.
func (s *Service) file(ctx context.Context, t *target, it item) (outcome, error) {
	if len(it.Raw) == 0 || int64(len(it.Raw)) > MaxMessageBytes {
		return rejected, nil
	}
	parsed := mailmime.ParseBytes(it.Raw)
	sum := sha256.Sum256(it.Raw)
	var existing uuid.UUID
	var old leftovers
	err := s.store.TenantTx(ctx, t.tenantID, func(tx pgx.Tx) error {
		var err error
		if old, err = findLeftovers(ctx, tx, t, it.Pieces); err != nil {
			return err
		}
		existing, err = findCopy(ctx, tx, t.mailboxID, parsed.MessageID, sum[:], old.IDs)
		if err != nil || existing == uuid.Nil {
			return err
		}
		if _, err := store.Delete(ctx, tx, t.mailboxID, old.IDs); err != nil {
			return err
		}
		if it.Label == "" {
			return nil
		}
		if err := addKeywords(ctx, tx, existing, []string{it.Label}); err != nil {
			return err
		}
		return labels.Register(ctx, tx, t.tenantID, t.mailboxID, []string{it.Label})
	})
	if err != nil {
		return 0, err
	}
	if existing != uuid.Nil {
		return duplicate, nil
	}

	key, _, err := store.PutRaw(ctx, s.blobs, t.tenantID, it.Raw)
	if err != nil {
		return 0, err
	}
	atts, err := store.PutAttachments(ctx, s.blobs, t.tenantID, parsed)
	if err != nil {
		return 0, err
	}
	received := it.Received
	if received.IsZero() {
		received = parsed.Date
	}
	if received.IsZero() || received.After(s.now().Add(24*time.Hour)) {
		received = s.now()
	}
	kws := normalizeKeywords(it.Keywords)
	if old.Folder != uuid.Nil {
		kws = old.Keywords // as the user left the cut-off message
	}
	err = s.store.TenantTx(ctx, t.tenantID, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := folders.Ensure(ctx, q, t.tenantID, t.mailboxID); err != nil {
			return err
		}
		msg := store.Message{
			TenantID: t.tenantID, MailboxID: t.mailboxID, Keywords: kws, Parsed: parsed,
			RawSize: int64(len(it.Raw)), Attachments: atts, ReceivedAt: received.UTC(),
		}
		if old.Folder != uuid.Nil {
			msg.FolderID = old.Folder
		} else if it.Place.Role != "" {
			msg.Role = it.Place.Role
		} else {
			id, err := t.folder(ctx, tx, it.Place.Path)
			if err != nil {
				return err
			}
			msg.FolderID = id
		}
		blob, err := q.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: t.tenantID, StorageKey: key, Size: int64(len(it.Raw)), Sha256: sum[:],
		})
		if err != nil {
			return err
		}
		msg.RawBlobID = blob.ID
		if _, err := store.Delete(ctx, tx, t.mailboxID, old.IDs); err != nil {
			return err
		}
		if _, err := store.File(ctx, q, msg); err != nil {
			return err
		}
		if err := labels.Register(ctx, tx, t.tenantID, t.mailboxID, kws); err != nil {
			return err
		}
		// File took the message's own reference.
		return q.ReleaseBlob(ctx, blob.ID)
	})
	if err != nil {
		// A folder created in a rolled-back transaction is gone again.
		clear(t.folders)
		return 0, err
	}
	return imported, nil
}

// findCopy looks for the message in the mailbox: by Message-ID, or by its
// exact bytes when it has none. The messages in except do not count.
func findCopy(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID, messageID string, sum []byte, except []uuid.UUID) (uuid.UUID, error) {
	if except == nil {
		except = []uuid.UUID{} // not NULL
	}
	var id uuid.UUID
	var err error
	if messageID != "" {
		err = tx.QueryRow(ctx, `SELECT id FROM messages WHERE mailbox_id = $1 AND message_id_hdr = $2 AND id <> ALL ($3) LIMIT 1`, mailboxID, messageID, except).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `
			SELECT m.id FROM messages m JOIN blobs b ON b.id = m.raw_blob_id
			WHERE m.mailbox_id = $1 AND b.sha256 = $2 AND m.id <> ALL ($3) LIMIT 1`, mailboxID, sum, except).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

// leftovers are the pieces of one message that an earlier release filed.
type leftovers struct {
	IDs []uuid.UUID
	// Folder and Keywords are those of the message's cut-off start; Folder
	// is nil when that is not there.
	Folder   uuid.UUID
	Keywords []string
}

// findLeftovers looks for pieces in the mailbox by their exact bytes. The
// pieces after the first were filed without a Message-ID; a message that
// has one is never taken for one of them.
func findLeftovers(ctx context.Context, tx pgx.Tx, t *target, pieces [][]byte) (leftovers, error) {
	var old leftovers
	if len(pieces) == 0 {
		return old, nil
	}
	sums := make([][]byte, 0, len(pieces))
	for i, p := range pieces {
		if i == 0 || len(p) > 0 { // empty ones were not filed
			sum := sha256.Sum256(p)
			sums = append(sums, sum[:])
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT m.id, m.folder_id, m.keywords, b.sha256 = $3 FROM messages m JOIN blobs b ON b.id = m.raw_blob_id
		WHERE m.mailbox_id = $1 AND b.tenant_id = $2 AND b.sha256 = ANY ($4) AND (b.sha256 = $3 OR m.message_id_hdr = '')`,
		t.mailboxID, t.tenantID, sums[0], sums)
	if err != nil {
		return old, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, folder uuid.UUID
		var kws []string
		var start bool
		if err := rows.Scan(&id, &folder, &kws, &start); err != nil {
			return old, err
		}
		old.IDs = append(old.IDs, id)
		if start {
			old.Folder, old.Keywords = folder, kws
		}
	}
	return old, rows.Err()
}

// addKeywords merges label keywords into a message already in the
// mailbox; its flags stay as they are.
func addKeywords(ctx context.Context, tx pgx.Tx, id uuid.UUID, kws []string) error {
	var add []string
	for _, k := range normalizeKeywords(kws) {
		if !strings.HasPrefix(k, "$") {
			add = append(add, k)
		}
	}
	if len(add) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		UPDATE messages SET keywords = (SELECT array_agg(DISTINCT k ORDER BY k) FROM unnest(keywords || $2::text[]) k)
		WHERE id = $1 AND NOT keywords @> $2::text[]`, id, add)
	return err
}

func normalizeKeywords(kws []string) []string {
	out := make([]string, 0, len(kws))
	for _, k := range kws {
		if k = strings.ToLower(k); k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

// folder finds or creates a folder path under the top level.
func (t *target) folder(ctx context.Context, tx pgx.Tx, path []string) (uuid.UUID, error) {
	if t.folders == nil {
		t.folders = map[string]uuid.UUID{}
	}
	var parent *uuid.UUID
	for i := range path {
		key := strings.Join(path[:i+1], "\x00")
		id, ok := t.folders[key]
		if !ok {
			err := tx.QueryRow(ctx, `
				SELECT id FROM folders WHERE mailbox_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND lower(name) = lower($3)
				ORDER BY created_at LIMIT 1`, t.mailboxID, parent, path[i]).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				id = uuid.Must(uuid.NewV7())
				_, err = tx.Exec(ctx, `INSERT INTO folders (id, tenant_id, mailbox_id, parent_id, name) VALUES ($1, $2, $3, $4, $5)`,
					id, t.tenantID, t.mailboxID, parent, path[i])
			}
			if err != nil {
				return uuid.Nil, err
			}
			t.folders[key] = id
		}
		parent = &id
	}
	return *parent, nil
}
