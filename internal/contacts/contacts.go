// Package contacts stores users' address books and their vCards, shared by
// CardDAV and the REST API.
package contacts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/davsync"
	"github.com/mailsail-app/mailsail/internal/db"
)

// MaxCardBytes is the largest vCard accepted (photos included).
const MaxCardBytes = 1 << 20

// AddressBook is one of a user's address books.
type AddressBook struct {
	ID          uuid.UUID         `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	IsDefault   bool              `json:"is_default"`
	SyncSeq     int64             `json:"-"`
	DeadProps   map[string]string `json:"-"`
	CreatedAt   time.Time         `json:"created_at"`
}

// Contact is one stored vCard.
type Contact struct {
	ID            uuid.UUID `json:"id"`
	AddressBookID uuid.UUID `json:"addressbook_id"`
	Name          string    `json:"-"`
	UID           string    `json:"uid"`
	ETag          string    `json:"-"`
	VCard         string    `json:"-"`
	FullName      string    `json:"full_name"`
	Emails        []string  `json:"emails"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Service stores address books.
type Service struct {
	store *db.Store
}

func New(store *db.Store) *Service { return &Service{store: store} }

// ErrPrecondition is an If-Match or If-None-Match that does not hold.
var ErrPrecondition = apperr.New(http.StatusPreconditionFailed, "precondition_failed", "The resource has changed.")

// ErrUIDConflict is a UID already used in the address book.
var ErrUIDConflict = apperr.Conflict("uid_conflict", "Another contact in this address book has the same UID.")

const selectBook = `SELECT id, slug, name, description, is_default, sync_seq, dead_props, created_at FROM addressbooks`

func scanBook(r pgx.CollectableRow) (AddressBook, error) {
	var b AddressBook
	return b, r.Scan(&b.ID, &b.Slug, &b.Name, &b.Description, &b.IsDefault, &b.SyncSeq, &b.DeadProps, &b.CreatedAt)
}

func ensureDefault(ctx context.Context, tx pgx.Tx, id *auth.Identity) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO addressbooks (id, tenant_id, owner_id, slug, name, is_default)
		SELECT $1, $2, $3, 'default', 'Contacts', true
		WHERE NOT EXISTS (SELECT 1 FROM addressbooks WHERE owner_id = $3)
		ON CONFLICT DO NOTHING`, uuid.Must(uuid.NewV7()), id.TenantID, id.UserID)
	return err
}

// Books lists the caller's address books.
func (s *Service) Books(ctx context.Context, id *auth.Identity) ([]AddressBook, error) {
	var list []AddressBook
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := ensureDefault(ctx, tx, id); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectBook+` WHERE owner_id = $1 ORDER BY NOT is_default, created_at`, id.UserID)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanBook)
		return err
	})
	return list, err
}

func getBook(ctx context.Context, tx pgx.Tx, id *auth.Identity, bookID uuid.UUID) (AddressBook, error) {
	rows, err := tx.Query(ctx, selectBook+` WHERE id = $1 AND owner_id = $2`, bookID, id.UserID)
	if err != nil {
		return AddressBook{}, err
	}
	b, err := pgx.CollectExactlyOneRow(rows, scanBook)
	if errors.Is(err, pgx.ErrNoRows) {
		return AddressBook{}, apperr.ErrNotFound
	}
	return b, err
}

// Book returns one of the caller's address books.
func (s *Service) Book(ctx context.Context, id *auth.Identity, bookID uuid.UUID) (AddressBook, error) {
	var b AddressBook
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) (err error) {
		b, err = getBook(ctx, tx, id, bookID)
		return err
	})
	return b, err
}

// BookInput is a new address book or changes to one.
type BookInput struct {
	Slug        string  `json:"-"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (in *BookInput) check() error {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 200 {
			return apperr.Invalid("invalid_addressbook_name", "Give the address book a name of up to 200 characters.")
		}
		in.Name = &n
	}
	if in.Description != nil && len(*in.Description) > 2000 {
		return apperr.Invalid("invalid_description", "The description is too long.")
	}
	if in.Slug != "" && (len(in.Slug) > 128 || strings.ContainsAny(in.Slug, "/\\ \x00") || in.Slug == "." || in.Slug == "..") {
		return apperr.Invalid("invalid_slug", "Invalid address book name.")
	}
	return nil
}

// CreateBook makes an address book.
func (s *Service) CreateBook(ctx context.Context, id *auth.Identity, in BookInput) (AddressBook, error) {
	if in.Name == nil {
		n := "Contacts"
		in.Name = &n
	}
	if err := in.check(); err != nil {
		return AddressBook{}, err
	}
	if in.Slug == "" {
		in.Slug = uuid.NewString()
	}
	bookID := uuid.Must(uuid.NewV7())
	var b AddressBook
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := ensureDefault(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO addressbooks (id, tenant_id, owner_id, slug, name, description) VALUES ($1, $2, $3, $4, $5, coalesce($6, ''))`,
			bookID, id.TenantID, id.UserID, in.Slug, *in.Name, in.Description)
		if apperr.IsUniqueViolation(err) {
			return apperr.Conflict("addressbook_exists", "An address book already exists at this address.")
		}
		if err != nil {
			return err
		}
		b, err = getBook(ctx, tx, id, bookID)
		return err
	})
	return b, err
}

// UpdateBook renames an address book.
func (s *Service) UpdateBook(ctx context.Context, id *auth.Identity, bookID uuid.UUID, in BookInput) (AddressBook, error) {
	if err := in.check(); err != nil {
		return AddressBook{}, err
	}
	var b AddressBook
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getBook(ctx, tx, id, bookID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE addressbooks SET name = coalesce($2, name), description = coalesce($3, description), sync_seq = sync_seq + 1 WHERE id = $1`,
			bookID, in.Name, in.Description); err != nil {
			return err
		}
		var err error
		b, err = getBook(ctx, tx, id, bookID)
		return err
	})
	return b, err
}

// SetDeadProps stores and removes client properties of an address book.
func (s *Service) SetDeadProps(ctx context.Context, id *auth.Identity, bookID uuid.UUID, set map[string]string, remove []string) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getBook(ctx, tx, id, bookID); err != nil {
			return err
		}
		return calendar.SetDead(ctx, tx, "addressbooks", bookID, set, remove)
	})
}

// DeleteBook removes an address book other than the default.
func (s *Service) DeleteBook(ctx context.Context, id *auth.Identity, bookID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		b, err := getBook(ctx, tx, id, bookID)
		if err != nil {
			return err
		}
		if b.IsDefault {
			return apperr.Conflict("default_addressbook", "The default address book cannot be deleted.")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM dav_changes WHERE collection_id = $1`, bookID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM addressbooks WHERE id = $1`, bookID)
		return err
	})
}

const selectContact = `SELECT id, addressbook_id, name, uid, etag, vcard, full_name, emails, updated_at FROM contacts`

func scanContact(r pgx.CollectableRow) (Contact, error) {
	var c Contact
	return c, r.Scan(&c.ID, &c.AddressBookID, &c.Name, &c.UID, &c.ETag, &c.VCard, &c.FullName, &c.Emails, &c.UpdatedAt)
}

// Contacts lists an address book's contacts, all or those named.
func (s *Service) Contacts(ctx context.Context, id *auth.Identity, bookID uuid.UUID, names []string) ([]Contact, error) {
	var list []Contact
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getBook(ctx, tx, id, bookID); err != nil {
			return err
		}
		var rows pgx.Rows
		var err error
		if names == nil {
			rows, err = tx.Query(ctx, selectContact+` WHERE addressbook_id = $1 ORDER BY lower(full_name), name`, bookID)
		} else {
			rows, err = tx.Query(ctx, selectContact+` WHERE addressbook_id = $1 AND name = ANY($2) ORDER BY name`, bookID, names)
		}
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanContact)
		return err
	})
	return list, err
}

// Contact returns one contact by resource name.
func (s *Service) Contact(ctx context.Context, id *auth.Identity, bookID uuid.UUID, name string) (Contact, error) {
	list, err := s.Contacts(ctx, id, bookID, []string{name})
	if err != nil {
		return Contact{}, err
	}
	if len(list) == 0 {
		return Contact{}, apperr.ErrNotFound
	}
	return list[0], nil
}

// Card is a parsed vCard with what the store indexes.
type Card struct {
	Card     vcard.Card
	UID      string
	FullName string
	Emails   []string
}

// ParseCard reads one vCard.
func ParseCard(data []byte) (*Card, error) {
	dec := vcard.NewDecoder(bytes.NewReader(data))
	card, err := dec.Decode()
	if err != nil {
		return nil, apperr.Invalid("invalid_address_data", "This is not a vCard: %v", err)
	}
	if _, err := dec.Decode(); !errors.Is(err, io.EOF) {
		return nil, apperr.Invalid("invalid_address_data", "Send one vCard per contact.")
	}
	return describe(card), nil
}

func describe(card vcard.Card) *Card {
	c := &Card{Card: card, UID: strings.TrimSpace(card.Value(vcard.FieldUID)), FullName: strings.TrimSpace(card.Value(vcard.FieldFormattedName))}
	if c.FullName == "" {
		if n := card.Name(); n != nil {
			c.FullName = strings.TrimSpace(strings.Join(slices.DeleteFunc([]string{n.GivenName, n.FamilyName}, func(s string) bool { return s == "" }), " "))
		}
	}
	if c.FullName == "" {
		c.FullName = card.Value(vcard.FieldOrganization)
	}
	for _, e := range card.Values(vcard.FieldEmail) {
		e = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(e, "mailto:"), "MAILTO:")))
		if e != "" && !slices.Contains(c.Emails, e) {
			c.Emails = append(c.Emails, e)
		}
	}
	if len(c.FullName) > 500 {
		c.FullName = c.FullName[:500]
	}
	if c.Emails == nil {
		c.Emails = []string{}
	}
	return c
}

// Conditions are a request's If-Match and If-None-Match, unquoted.
type Conditions struct {
	IfMatch     string
	IfNoneMatch string
}

func (c Conditions) check(cur *Contact) error {
	switch {
	case c.IfMatch != "" && (cur == nil || (c.IfMatch != "*" && c.IfMatch != cur.ETag)):
		return ErrPrecondition
	case c.IfNoneMatch == "*" && cur != nil, c.IfNoneMatch != "" && c.IfNoneMatch != "*" && cur != nil && c.IfNoneMatch == cur.ETag:
		return ErrPrecondition
	}
	return nil
}

// Put stores a vCard under a resource name.
func (s *Service) Put(ctx context.Context, id *auth.Identity, bookID uuid.UUID, name string, data []byte, cond Conditions) (Contact, bool, error) {
	if len(data) > MaxCardBytes {
		return Contact{}, false, apperr.New(http.StatusRequestEntityTooLarge, "contact_too_large", "The contact is larger than 1 MB.")
	}
	if name == "" || len(name) > 255 || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return Contact{}, false, apperr.Invalid("invalid_name", "Invalid resource name.")
	}
	card, err := ParseCard(data)
	if err != nil {
		return Contact{}, false, err
	}
	if card.UID == "" {
		card.UID = strings.TrimSuffix(name, ".vcf")
	}
	var (
		saved   Contact
		created bool
	)
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getBook(ctx, tx, id, bookID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectContact+` WHERE addressbook_id = $1 AND name = $2 FOR UPDATE`, bookID, name)
		if err != nil {
			return err
		}
		var cur *Contact
		if c, err := pgx.CollectExactlyOneRow(rows, scanContact); err == nil {
			cur = &c
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := cond.check(cur); err != nil {
			return err
		}
		var other string
		err = tx.QueryRow(ctx, `SELECT name FROM contacts WHERE addressbook_id = $1 AND uid = $2 AND name <> $3`, bookID, card.UID, name).Scan(&other)
		if err == nil {
			return ErrUIDConflict
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		saved, err = s.write(ctx, tx, id.TenantID, bookID, cur, name, data, card)
		created = cur == nil
		return err
	})
	return saved, created, err
}

func (s *Service) write(ctx context.Context, tx pgx.Tx, tenant, bookID uuid.UUID, cur *Contact, name string, data []byte, card *Card) (Contact, error) {
	cID := uuid.Must(uuid.NewV7())
	if cur != nil {
		cID = cur.ID
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO contacts (id, tenant_id, addressbook_id, name, uid, etag, vcard, full_name, emails, size)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (addressbook_id, name) DO UPDATE SET uid = excluded.uid, etag = excluded.etag, vcard = excluded.vcard,
		  full_name = excluded.full_name, emails = excluded.emails, size = excluded.size, updated_at = now()
		RETURNING id, addressbook_id, name, uid, etag, vcard, full_name, emails, updated_at`,
		cID, tenant, bookID, name, card.UID, davsync.ETag(data), string(data), card.FullName, card.Emails, len(data))
	if err != nil {
		return Contact{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanContact)
	if err != nil {
		return Contact{}, err
	}
	_, err = davsync.Bump(ctx, tx, "addressbooks", bookID, tenant, name, false)
	return c, err
}

// Delete removes a contact by resource name.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, bookID uuid.UUID, name, ifMatch string) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if _, err := getBook(ctx, tx, id, bookID); err != nil {
			return err
		}
		var etag string
		var cID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id, etag FROM contacts WHERE addressbook_id = $1 AND name = $2 FOR UPDATE`, bookID, name).Scan(&cID, &etag)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		} else if err != nil {
			return err
		}
		if ifMatch != "" && ifMatch != "*" && ifMatch != etag {
			return ErrPrecondition
		}
		if _, err := tx.Exec(ctx, `DELETE FROM contacts WHERE id = $1`, cID); err != nil {
			return err
		}
		_, err = davsync.Bump(ctx, tx, "addressbooks", bookID, id.TenantID, name, true)
		return err
	})
}

// Changes lists what changed in an address book after since, and the
// current position.
func (s *Service) Changes(ctx context.Context, id *auth.Identity, bookID uuid.UUID, since int64) ([]davsync.Change, int64, error) {
	var (
		list []davsync.Change
		now  int64
	)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		b, err := getBook(ctx, tx, id, bookID)
		if err != nil {
			return err
		}
		now = b.SyncSeq
		list, err = davsync.Since(ctx, tx, bookID, since, now)
		return err
	})
	return list, now, err
}

// Suggestion is a name and address for completing recipients.
type Suggestion struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Suggest finds contacts across the caller's address books whose name or
// address starts with prefix, or (empty prefix) none.
func (s *Service) Suggest(ctx context.Context, id *auth.Identity, prefix string, limit int) ([]Suggestion, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		return []Suggestion{}, nil
	}
	like := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix)
	var out []Suggestion
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT c.full_name, e FROM contacts c JOIN addressbooks b ON b.id = c.addressbook_id, unnest(c.emails) e
			WHERE b.owner_id = $1 AND (e LIKE $2 || '%' OR lower(c.full_name) LIKE $2 || '%' OR lower(c.full_name) LIKE '% ' || $2 || '%')
			ORDER BY lower(c.full_name), e LIMIT $3`, id.UserID, like, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Suggestion, error) {
			var v Suggestion
			return v, r.Scan(&v.Name, &v.Email)
		})
		return err
	})
	if out == nil {
		out = []Suggestion{}
	}
	return out, err
}
