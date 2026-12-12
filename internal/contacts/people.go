package contacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// Typed is a value with its kind (home, work, cell, ...).
type Typed struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}

// Person is a contact as the web client shows and edits it.
type Person struct {
	// Name identifies the contact within its address book.
	Name          string    `json:"name"`
	AddressBookID uuid.UUID `json:"addressbook_id"`
	UID           string    `json:"uid"`
	ETag          string    `json:"etag"`
	FullName      string    `json:"full_name"`
	GivenName     string    `json:"given_name"`
	FamilyName    string    `json:"family_name"`
	Emails        []Typed   `json:"emails"`
	Phones        []Typed   `json:"phones"`
	Org           string    `json:"org"`
	Title         string    `json:"title"`
	Birthday      string    `json:"birthday"`
	Note          string    `json:"note"`
}

// PersonInput is a new or changed contact.
type PersonInput struct {
	FullName   string  `json:"full_name"`
	GivenName  string  `json:"given_name"`
	FamilyName string  `json:"family_name"`
	Emails     []Typed `json:"emails"`
	Phones     []Typed `json:"phones"`
	Org        string  `json:"org"`
	Title      string  `json:"title"`
	Birthday   string  `json:"birthday"`
	Note       string  `json:"note"`
}

func typed(card vcard.Card, key string) []Typed {
	out := []Typed{}
	for _, f := range card[key] {
		v := strings.TrimSpace(f.Value)
		if key == vcard.FieldEmail {
			v = strings.TrimPrefix(strings.TrimPrefix(v, "mailto:"), "MAILTO:")
		}
		if v == "" {
			continue
		}
		var types []string
		for _, t := range f.Params.Types() {
			t = strings.ToLower(t)
			if t != "internet" && t != "pref" && t != "voice" {
				types = append(types, t)
			}
		}
		out = append(out, Typed{Value: v, Type: strings.Join(types, ",")})
	}
	return out
}

func toPerson(c *Contact) Person {
	p := Person{Name: c.Name, AddressBookID: c.AddressBookID, UID: c.UID, ETag: c.ETag, FullName: c.FullName, Emails: []Typed{}, Phones: []Typed{}}
	card, err := vcard.NewDecoder(strings.NewReader(c.VCard)).Decode()
	if err != nil {
		return p
	}
	if n := card.Name(); n != nil {
		p.GivenName, p.FamilyName = n.GivenName, n.FamilyName
	}
	p.Emails = typed(card, vcard.FieldEmail)
	p.Phones = typed(card, vcard.FieldTelephone)
	p.Org = strings.TrimSuffix(strings.ReplaceAll(card.Value(vcard.FieldOrganization), ";", " "), " ")
	p.Title = card.Value(vcard.FieldTitle)
	p.Birthday = card.Value(vcard.FieldBirthday)
	p.Note = card.Value(vcard.FieldNote)
	return p
}

// People lists an address book's contacts, by name.
func (s *Service) People(ctx context.Context, id *auth.Identity, bookID uuid.UUID) ([]Person, error) {
	list, err := s.Contacts(ctx, id, bookID, nil)
	if err != nil {
		return nil, err
	}
	out := make([]Person, len(list))
	for i := range list {
		out[i] = toPerson(&list[i])
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].FullName) < strings.ToLower(out[j].FullName)
	})
	return out, nil
}

func (in *PersonInput) check() error {
	in.FullName = strings.TrimSpace(in.FullName)
	in.GivenName, in.FamilyName = strings.TrimSpace(in.GivenName), strings.TrimSpace(in.FamilyName)
	if in.FullName == "" {
		in.FullName = strings.TrimSpace(in.GivenName + " " + in.FamilyName)
	}
	if in.FullName == "" && len(in.Emails) > 0 {
		in.FullName = in.Emails[0].Value
	}
	if in.FullName == "" && in.Org == "" {
		return apperr.Invalid("invalid_contact", "Give the contact a name, address or organization.")
	}
	if len(in.Emails) > 50 || len(in.Phones) > 50 || len(in.Note) > 32<<10 || len(in.FullName) > 500 {
		return apperr.Invalid("invalid_contact", "The contact has too much in it.")
	}
	for i, e := range in.Emails {
		e.Value = strings.TrimSpace(e.Value)
		if !strings.Contains(e.Value, "@") || strings.ContainsAny(e.Value, " <>,;\"") {
			return apperr.Invalid("invalid_email", "%q is not an email address.", e.Value)
		}
		in.Emails[i] = e
	}
	return nil
}

func setTyped(card vcard.Card, key string, list []Typed) {
	delete(card, key)
	for i, t := range list {
		f := &vcard.Field{Value: strings.TrimSpace(t.Value), Params: vcard.Params{}}
		if f.Value == "" {
			continue
		}
		if t.Type != "" {
			for _, x := range strings.Split(t.Type, ",") {
				if x = strings.TrimSpace(x); x != "" {
					f.Params.Add(vcard.ParamType, x)
				}
			}
		}
		if key == vcard.FieldEmail {
			f.Params.Add(vcard.ParamType, "internet")
		}
		if i == 0 {
			f.Params.Add(vcard.ParamType, "pref")
		}
		card.Add(key, f)
	}
}

func setValue(card vcard.Card, key, v string) {
	if strings.TrimSpace(v) == "" {
		delete(card, key)
		return
	}
	card.SetValue(key, strings.TrimSpace(v))
}

// fill writes the input into a card, keeping fields it does not cover.
func fill(card vcard.Card, in *PersonInput) {
	setValue(card, vcard.FieldFormattedName, in.FullName)
	if in.FullName == "" {
		card.SetValue(vcard.FieldFormattedName, in.Org)
	}
	card.SetName(&vcard.Name{GivenName: in.GivenName, FamilyName: in.FamilyName})
	setTyped(card, vcard.FieldEmail, in.Emails)
	setTyped(card, vcard.FieldTelephone, in.Phones)
	setValue(card, vcard.FieldOrganization, in.Org)
	setValue(card, vcard.FieldTitle, in.Title)
	setValue(card, vcard.FieldBirthday, in.Birthday)
	setValue(card, vcard.FieldNote, in.Note)
}

func encode(card vcard.Card) ([]byte, error) {
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return nil, apperr.Invalid("invalid_contact", "%v", err)
	}
	return buf.Bytes(), nil
}

// CreatePerson adds a contact.
func (s *Service) CreatePerson(ctx context.Context, id *auth.Identity, bookID uuid.UUID, in PersonInput) (Person, error) {
	if err := in.check(); err != nil {
		return Person{}, err
	}
	uid := uuid.NewString()
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, uid)
	fill(card, &in)
	data, err := encode(card)
	if err != nil {
		return Person{}, err
	}
	c, _, err := s.Put(ctx, id, bookID, uid+".vcf", data, Conditions{IfNoneMatch: "*"})
	if err != nil {
		return Person{}, err
	}
	return toPerson(&c), nil
}

// UpdatePerson changes a contact.
func (s *Service) UpdatePerson(ctx context.Context, id *auth.Identity, bookID uuid.UUID, name, ifMatch string, in PersonInput) (Person, error) {
	if err := in.check(); err != nil {
		return Person{}, err
	}
	cur, err := s.Contact(ctx, id, bookID, name)
	if err != nil {
		return Person{}, err
	}
	card, err := vcard.NewDecoder(strings.NewReader(cur.VCard)).Decode()
	if err != nil {
		return Person{}, apperr.Invalid("invalid_address_data", "%v", err)
	}
	fill(card, &in)
	delete(card, vcard.FieldRevision)
	data, err := encode(card)
	if err != nil {
		return Person{}, err
	}
	if ifMatch == "" {
		ifMatch = cur.ETag
	}
	c, _, err := s.Put(ctx, id, bookID, name, data, Conditions{IfMatch: ifMatch})
	if err != nil {
		return Person{}, err
	}
	return toPerson(&c), nil
}

// ImportResult counts what an import did.
type ImportResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
	// Existing counts contacts ImportMissing found already there.
	Existing int `json:"existing,omitempty"`
}

// MaxImportBytes is the largest .vcf file imported.
const MaxImportBytes = 20 << 20

// Import adds the contacts of a .vcf file (such as a Google Contacts
// export) to an address book. Contacts already there (same UID) are
// replaced.
func (s *Service) Import(ctx context.Context, id *auth.Identity, bookID uuid.UUID, data []byte) (ImportResult, error) {
	return s.importCards(ctx, id, bookID, data, false)
}

// ImportMissing is Import that leaves contacts already there as they are,
// counting them in Existing: a contact is there when its UID is, or, when
// it has no UID, when one of its email addresses is.
func (s *Service) ImportMissing(ctx context.Context, id *auth.Identity, bookID uuid.UUID, data []byte) (ImportResult, error) {
	return s.importCards(ctx, id, bookID, data, true)
}

func (s *Service) importCards(ctx context.Context, id *auth.Identity, bookID uuid.UUID, data []byte, keep bool) (ImportResult, error) {
	var res ImportResult
	if len(data) > MaxImportBytes {
		return res, apperr.New(http.StatusRequestEntityTooLarge, "file_too_large", "The file is larger than 20 MB.")
	}
	existing, err := s.Contacts(ctx, id, bookID, nil)
	if err != nil {
		return res, err
	}
	byUID := map[string]string{}
	byEmail := map[string]bool{}
	for _, c := range existing {
		byUID[c.UID] = c.Name
		for _, e := range c.Emails {
			byEmail[e] = true
		}
	}
	dec := vcard.NewDecoder(bytes.NewReader(data))
	n := 0
	for {
		card, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if n == 0 {
				return res, apperr.Invalid("invalid_address_data", "This is not a vCard (.vcf) file.")
			}
			res.Skipped++
			break
		}
		n++
		if n > 50000 {
			return res, apperr.Invalid("too_many_contacts", "A file can hold at most 50,000 contacts.")
		}
		uid := strings.TrimSpace(card.Value(vcard.FieldUID))
		if keep && uid == "" && slices.ContainsFunc(describe(card).Emails, func(e string) bool { return byEmail[e] }) {
			res.Existing++
			continue
		}
		if uid == "" {
			// Google exports have no UID: derive a stable one, so importing
			// the same file again updates instead of duplicating.
			raw, _ := encode(card)
			sum := sha256.Sum256(raw)
			uid = "import-" + hex.EncodeToString(sum[:12])
			card.SetValue(vcard.FieldUID, uid)
		}
		body, err := encode(card)
		if err != nil {
			res.Skipped++
			continue
		}
		name, had := byUID[uid]
		if had && keep {
			res.Existing++
			continue
		}
		if !had {
			sum := sha256.Sum256([]byte(uid))
			name = hex.EncodeToString(sum[:12]) + ".vcf"
		}
		_, created, err := s.Put(ctx, id, bookID, name, body, Conditions{})
		switch {
		case err == nil && created:
			res.Created++
			byUID[uid] = name
			for _, e := range describe(card).Emails {
				byEmail[e] = true
			}
		case err == nil:
			res.Updated++
		default:
			res.Skipped++
		}
	}
	if n == 0 {
		return res, apperr.Invalid("invalid_address_data", "The file has no contacts.")
	}
	return res, nil
}
