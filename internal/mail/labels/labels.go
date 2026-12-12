// Package labels names the keywords a mailbox's messages carry, so they
// can be used as labels: a message may have any number of them, and a
// label does not take it out of its folder. Each label's keyword is
// derived from its name, so labels from an import or set by an IMAP
// client line up with the ones made here.
package labels

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
)

// Limits.
const (
	MaxPerMailbox = 500
	MaxName       = 100
)

// Colors a label may have.
var Colors = []string{"gray", "red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"}

// Label is one of a mailbox's labels.
type Label struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Keyword string    `json:"keyword"`
	Color   string    `json:"color"`
	// Unread is how many conversations with the label have unread mail,
	// outside Trash and Junk.
	Unread    int64     `json:"unread"`
	CreatedAt time.Time `json:"created_at"`
}

// Input creates or changes a label.
type Input struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Service keeps labels.
type Service struct{ store *db.Store }

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

// Keyword turns a label name into a JMAP keyword: lower case, spaces as
// underscores, and anything outside printable ASCII in IMAP's modified
// UTF-7, so names in any language survive. It is "" for a name that
// cannot be a label.
func Keyword(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		units := utf16.Encode(run)
		buf := make([]byte, 0, len(units)*2)
		for _, u := range units {
			buf = append(buf, byte(u>>8), byte(u))
		}
		enc := base64.RawStdEncoding.EncodeToString(buf)
		b.WriteString("&" + strings.ReplaceAll(enc, "/", ",") + "-")
		run = run[:0]
	}
	for _, r := range name {
		switch {
		case r == ' ' || strings.ContainsRune(`()]{%*"\`, r):
			flush()
			b.WriteByte('_')
		case r == '&':
			flush()
			b.WriteString("&-")
		case r > 0x20 && r < 0x7f:
			flush()
			b.WriteRune(r)
		default:
			run = append(run, r)
		}
	}
	flush()
	k := b.String()
	if k == "" || strings.HasPrefix(k, "$") || len(k) > 255 {
		return ""
	}
	return k
}

// Name turns a keyword back into a name: modified UTF-7 decoded and
// underscores as spaces. A keyword that is not valid modified UTF-7 is
// kept as it is.
func Name(keyword string) string {
	var b strings.Builder
	for i := 0; i < len(keyword); i++ {
		c := keyword[i]
		switch {
		case c == '_':
			b.WriteByte(' ')
		case c == '&':
			end := strings.IndexByte(keyword[i:], '-')
			if end < 0 {
				return keyword
			}
			enc := keyword[i+1 : i+end]
			i += end
			if enc == "" {
				b.WriteByte('&')
				continue
			}
			raw, err := base64.RawStdEncoding.DecodeString(strings.ReplaceAll(enc, ",", "/"))
			if err != nil || len(raw)%2 != 0 {
				return keyword
			}
			units := make([]uint16, len(raw)/2)
			for j := range units {
				units[j] = uint16(raw[2*j])<<8 | uint16(raw[2*j+1])
			}
			b.WriteString(string(utf16.Decode(units)))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// notLabels are keywords that mark something else, which IMAP clients set.
var notLabels = []string{"junk", "nonjunk", "notjunk", "forwarded", "phishing"}

// Register makes labels for the keywords of imported mail that have none
// yet, named from the keyword. q must run inside the tenant's transaction.
func Register(ctx context.Context, tx pgx.Tx, tenantID, mailboxID uuid.UUID, keywords []string) error {
	var add []string
	for _, k := range keywords {
		k = strings.ToLower(k)
		if k == "" || strings.HasPrefix(k, "$") || slices.Contains(notLabels, k) || slices.Contains(add, k) {
			continue
		}
		add = append(add, k)
	}
	for _, k := range add {
		name := Name(k)
		if utf8.RuneCountInString(name) > MaxName {
			name = string([]rune(name)[:MaxName])
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_labels (id, tenant_id, mailbox_id, name, keyword)
			SELECT $1, $2, $3, $4, $5 WHERE (SELECT count(*) FROM mail_labels WHERE mailbox_id = $3) < $6
			ON CONFLICT (mailbox_id, keyword) DO NOTHING`,
			uuid.Must(uuid.NewV7()), tenantID, mailboxID, name, k, MaxPerMailbox); err != nil {
			return err
		}
	}
	return nil
}

func access(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID, write bool) error {
	var perm string
	err := tx.QueryRow(ctx, `SELECT permission FROM mailbox_members WHERE mailbox_id = $1 AND user_id = $2`, mailboxID, id.UserID).Scan(&perm)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if write && perm == "read" {
		return apperr.ErrForbidden
	}
	return nil
}

func (in *Input) check() (keyword string, err error) {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if in.Color == "" {
		in.Color = "gray"
	}
	switch {
	case in.Name == "":
		return "", apperr.Invalid("invalid_name", "Give the label a name.")
	case utf8.RuneCountInString(in.Name) > MaxName:
		return "", apperr.Invalid("invalid_name", "A label name can be at most %d characters.", MaxName)
	case !slices.Contains(Colors, in.Color):
		return "", apperr.Invalid("invalid_color", "Pick one of the label colours.")
	}
	k := Keyword(in.Name)
	if k == "" {
		return "", apperr.Invalid("invalid_name", "A label name cannot start with $ or be this long.")
	}
	return k, nil
}

const columns = `l.id, l.name, l.keyword, l.color, l.created_at`

func scan(r pgx.CollectableRow) (Label, error) {
	var l Label
	err := r.Scan(&l.ID, &l.Name, &l.Keyword, &l.Color, &l.CreatedAt)
	return l, err
}

// List returns a mailbox's labels by name, with their unread counts.
func (s *Service) List(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Label, error) {
	out := []Label{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM mail_labels l WHERE l.mailbox_id = $1 ORDER BY lower(l.name), l.id`, mailboxID)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, scan); err != nil || len(out) == 0 {
			return err
		}
		kws := make([]string, len(out))
		for i, l := range out {
			kws[i] = l.Keyword
		}
		rows, err = tx.Query(ctx, `
			SELECT k, count(DISTINCT m.thread_id) FROM messages m
			JOIN folders f ON f.id = m.folder_id, unnest(m.keywords) k
			WHERE m.mailbox_id = $1 AND m.keywords && $2::text[] AND NOT m.keywords @> '{$seen}'
			  AND f.role IS DISTINCT FROM 'trash' AND f.role IS DISTINCT FROM 'junk' AND k = ANY ($2::text[])
			GROUP BY k`, mailboxID, kws)
		if err != nil {
			return err
		}
		counts := map[string]int64{}
		var k string
		var n int64
		if _, err := pgx.ForEachRow(rows, []any{&k, &n}, func() error { counts[k] = n; return nil }); err != nil {
			return err
		}
		for i := range out {
			out[i].Unread = counts[out[i].Keyword]
		}
		return nil
	})
	return out, err
}

func exists() error {
	return apperr.Conflict("label_exists", "The mailbox already has a label with this name.")
}

// Create adds a label.
func (s *Service) Create(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in Input) (Label, error) {
	k, err := in.check()
	if err != nil {
		return Label{}, err
	}
	l := Label{ID: uuid.Must(uuid.NewV7()), Name: in.Name, Keyword: k, Color: in.Color}
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_labels WHERE mailbox_id = $1`, mailboxID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPerMailbox {
			return apperr.Conflict("too_many_labels", "A mailbox can have at most %d labels.", MaxPerMailbox)
		}
		err := tx.QueryRow(ctx, `INSERT INTO mail_labels (id, tenant_id, mailbox_id, name, keyword, color) VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING created_at`, l.ID, id.TenantID, mailboxID, l.Name, l.Keyword, l.Color).Scan(&l.CreatedAt)
		if apperr.IsUniqueViolation(err) {
			return exists()
		}
		return err
	})
	return l, err
}

func get(ctx context.Context, tx pgx.Tx, mailboxID, labelID uuid.UUID) (Label, error) {
	rows, err := tx.Query(ctx, `SELECT `+columns+` FROM mail_labels l WHERE l.id = $1 AND l.mailbox_id = $2 FOR UPDATE`, labelID, mailboxID)
	if err != nil {
		return Label{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return Label{}, apperr.ErrNotFound
	}
	return l, err
}

// Update renames or recolours a label. A new name changes the label's
// keyword on the mailbox's messages and in its rules.
func (s *Service) Update(ctx context.Context, id *auth.Identity, mailboxID, labelID uuid.UUID, in Input) (Label, error) {
	k, err := in.check()
	if err != nil {
		return Label{}, err
	}
	var l Label
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		if l, err = get(ctx, tx, mailboxID, labelID); err != nil {
			return err
		}
		old := l.Keyword
		l.Name, l.Keyword, l.Color = in.Name, k, in.Color
		_, err := tx.Exec(ctx, `UPDATE mail_labels SET name = $2, keyword = $3, color = $4 WHERE id = $1`, l.ID, l.Name, l.Keyword, l.Color)
		if apperr.IsUniqueViolation(err) {
			return exists()
		}
		if err != nil || old == k {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE messages SET keywords = (SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(array_replace(keywords, $2, $3)) x)
			WHERE mailbox_id = $1 AND keywords @> ARRAY[$2]::text[]`, mailboxID, old, k); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE mail_rules SET actions = (
			  SELECT jsonb_agg(CASE WHEN a->>'type' = 'keyword' AND a->>'keyword' = $2 THEN jsonb_set(a, '{keyword}', to_jsonb($3::text)) ELSE a END)
			  FROM jsonb_array_elements(actions) a)
			WHERE mailbox_id = $1 AND actions @> jsonb_build_array(jsonb_build_object('type', 'keyword', 'keyword', $2::text))`, mailboxID, old, k)
		return err
	})
	if err != nil {
		return Label{}, err
	}
	all, err := s.List(ctx, id, mailboxID)
	if i := slices.IndexFunc(all, func(x Label) bool { return x.ID == l.ID }); err == nil && i >= 0 {
		l = all[i]
	}
	return l, nil
}

// Delete removes a label from the mailbox, its messages and its rules.
// The messages stay where they are.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, mailboxID, labelID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		l, err := get(ctx, tx, mailboxID, labelID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_labels WHERE id = $1`, l.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE messages SET keywords = array_remove(keywords, $2) WHERE mailbox_id = $1 AND keywords @> ARRAY[$2]::text[]`,
			mailboxID, l.Keyword); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE mail_rules SET actions = COALESCE((
			  SELECT jsonb_agg(a) FROM jsonb_array_elements(actions) a WHERE NOT (a->>'type' = 'keyword' AND a->>'keyword' = $2)), '[]')
			WHERE mailbox_id = $1 AND actions @> jsonb_build_array(jsonb_build_object('type', 'keyword', 'keyword', $2::text))`, mailboxID, l.Keyword)
		return err
	})
}
