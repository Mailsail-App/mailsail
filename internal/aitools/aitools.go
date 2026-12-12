// Package aitools is what the AI assistant and the MCP endpoint may do
// with a user's mail and calendars. Every operation runs as the caller,
// through the same services the web client uses, so it reaches only the
// mailboxes and calendars the caller can open; an API key's scopes and
// mailbox limits narrow that further.
package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/reader"
)

// Limits on what one call returns, so a tool result stays a reasonable
// size for a model's context.
const (
	MaxResults     = 50
	maxBodyChars   = 20000
	maxThreadChars = 8000
	maxThread      = 15
)

// Toolbox runs the operations.
type Toolbox struct {
	store     *db.Store
	reader    *reader.Service
	jmap      *jmap.Server
	calendars *calendar.Service
	sender    *outbound.Service
}

// New creates a Toolbox. calendars and sender may be nil, which turns
// calendar tools and sending off.
func New(store *db.Store, r *reader.Service, j *jmap.Server, cals *calendar.Service, sender *outbound.Service) *Toolbox {
	return &Toolbox{store: store, reader: r, jmap: j, calendars: cals, sender: sender}
}

// Errors for missing scopes.
var (
	ErrNoMailScope     = apperr.New(403, "scope_missing", "This key may not read mail.")
	ErrNoDraftScope    = apperr.New(403, "scope_missing", "This key may not save drafts.")
	ErrNoSendScope     = apperr.New(403, "scope_missing", "This key may not send mail.")
	ErrNoCalendarScope = apperr.New(403, "scope_missing", "This key may not read calendars.")
	ErrNoCalendarWrite = apperr.New(403, "scope_missing", "This key may not add events.")
)

// Folder is a folder with its counts.
type Folder struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Role   string    `json:"role,omitempty"`
	Total  int64     `json:"total"`
	Unread int64     `json:"unread"`
}

// Mailbox is a mailbox the caller can open.
type Mailbox struct {
	ID         uuid.UUID `json:"id"`
	Address    string    `json:"address"`
	Name       string    `json:"name"`
	Permission string    `json:"permission"`
	Folders    []Folder  `json:"folders"`
}

// Mailboxes lists the mailboxes the caller reaches, with their folders.
func (t *Toolbox) Mailboxes(ctx context.Context, id *auth.Identity) ([]Mailbox, error) {
	if !id.MayReadMail() {
		return nil, ErrNoMailScope
	}
	views, err := t.reader.Mailboxes(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []Mailbox{}
	for _, v := range views {
		if !id.MayUseMailbox(v.ID) {
			continue
		}
		perm := v.Permission
		if id.ReadOnly() && !id.MayDraft() {
			perm = "read"
		}
		mb := Mailbox{ID: v.ID, Address: v.Address, Name: v.DisplayName, Permission: perm, Folders: []Folder{}}
		for _, f := range v.Folders {
			role := ""
			if f.Role != nil {
				role = *f.Role
			}
			mb.Folders = append(mb.Folders, Folder{ID: f.ID, Name: f.Name, Role: role, Total: f.Total, Unread: f.Unread})
		}
		out = append(out, mb)
	}
	return out, nil
}

// Summary is a message in a list.
type Summary struct {
	ID         uuid.UUID  `json:"id"`
	MailboxID  uuid.UUID  `json:"mailbox_id"`
	ThreadID   uuid.UUID  `json:"thread_id"`
	From       string     `json:"from"`
	To         []string   `json:"to"`
	Subject    string     `json:"subject"`
	Preview    string     `json:"preview"`
	Unread     bool       `json:"unread"`
	Attachment bool       `json:"has_attachment"`
	ReceivedAt time.Time  `json:"received_at"`
	SentAt     *time.Time `json:"sent_at,omitempty"`
}

// SearchInput selects messages.
type SearchInput struct {
	// Query is full-text search over the whole mailbox (sender,
	// recipients, subject and body); empty lists a folder instead.
	Query string `json:"query"`
	// MailboxID limits the search to one mailbox; nil searches them all.
	MailboxID *uuid.UUID `json:"mailbox_id"`
	// Folder is a folder id or role (inbox, sent, drafts, archive, junk,
	// trash); used when Query is empty. Default inbox.
	Folder string `json:"folder"`
	Limit  int    `json:"limit"`
}

func addr(a reader.Address) string {
	if a.Name == "" {
		return a.Email
	}
	return (&mail.Address{Name: a.Name, Address: a.Email}).String()
}

func addrs(list []reader.Address) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, addr(a))
	}
	return out
}

func summaryOf(m reader.MessageSummary) Summary {
	return Summary{
		ID: m.ID, MailboxID: m.MailboxID, ThreadID: m.ThreadID, From: addr(m.From), To: addrs(m.To),
		Subject: m.Subject, Preview: m.Preview, Unread: !slices.Contains(m.Keywords, "$seen"),
		Attachment: m.HasAttachment, ReceivedAt: m.ReceivedAt, SentAt: m.SentAt,
	}
}

// Search finds messages, newest first, across the mailboxes the caller
// reaches (or one of them).
func (t *Toolbox) Search(ctx context.Context, id *auth.Identity, in SearchInput) ([]Summary, error) {
	boxes, err := t.Mailboxes(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Limit <= 0 || in.Limit > MaxResults {
		in.Limit = 20
	}
	if len(in.Query) > 500 {
		return nil, apperr.Invalid("query_too_long", "The search is too long.")
	}
	out := []Summary{}
	found := false
	for _, mb := range boxes {
		if in.MailboxID != nil && *in.MailboxID != mb.ID {
			continue
		}
		found = true
		page, err := t.reader.List(ctx, id, mb.ID, reader.ListInput{Query: in.Query, Folder: in.Folder, Limit: in.Limit})
		if errors.Is(err, apperr.ErrNotFound) && in.MailboxID == nil {
			continue // no such folder in this mailbox
		}
		if err != nil {
			return nil, err
		}
		for _, m := range page.Messages {
			out = append(out, summaryOf(m))
		}
	}
	if in.MailboxID != nil && !found {
		return nil, apperr.ErrNotFound
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReceivedAt.After(out[j].ReceivedAt) })
	if len(out) > in.Limit {
		out = out[:in.Limit]
	}
	return out, nil
}

// Message is one message with its plain-text body.
type Message struct {
	Summary
	Cc          []string `json:"cc"`
	ReplyTo     []string `json:"reply_to,omitempty"`
	Text        string   `json:"text"`
	Truncated   bool     `json:"truncated,omitempty"`
	Attachments []string `json:"attachments"`
	// MessageID and References are the message's own headers, for
	// threading a reply.
	MessageID  string   `json:"-"`
	References []string `json:"-"`
}

func truncate(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s, true
}

func (t *Toolbox) message(ctx context.Context, id *auth.Identity, messageID uuid.UUID, limit int) (Message, error) {
	if !id.MayReadMail() {
		return Message{}, ErrNoMailScope
	}
	m, err := t.reader.Get(ctx, id, messageID)
	if err != nil {
		return Message{}, err
	}
	if !id.MayUseMailbox(m.MailboxID) {
		return Message{}, apperr.ErrNotFound
	}
	text, cut := truncate(m.Text, limit)
	out := Message{Summary: summaryOf(m.MessageSummary), Cc: addrs(m.Cc), ReplyTo: addrs(m.ReplyTo), Text: text, Truncated: cut,
		Attachments: []string{}, MessageID: m.MessageID, References: m.References}
	for _, a := range m.Attachments {
		if !a.Inline {
			out.Attachments = append(out.Attachments, fmt.Sprintf("%s (%s, %d bytes)", a.Filename, a.ContentType, a.Size))
		}
	}
	return out, nil
}

// Read returns one message.
func (t *Toolbox) Read(ctx context.Context, id *auth.Identity, messageID uuid.UUID) (Message, error) {
	return t.message(ctx, id, messageID, maxBodyChars)
}

// Thread returns the messages of the thread a message belongs to, oldest
// first (at most the last 15).
func (t *Toolbox) Thread(ctx context.Context, id *auth.Identity, messageID uuid.UUID) ([]Message, error) {
	first, err := t.message(ctx, id, messageID, maxThreadChars)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	err = t.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM (SELECT id, received_at FROM messages WHERE mailbox_id = $1 AND thread_id = $2
			ORDER BY received_at DESC, id DESC LIMIT $3) t ORDER BY received_at, id`, first.MailboxID, first.ThreadID, maxThread)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	if err != nil {
		return nil, err
	}
	out := []Message{}
	for _, mid := range ids {
		m, err := t.message(ctx, id, mid, maxThreadChars)
		if errors.Is(err, apperr.ErrNotFound) {
			continue // deleted meanwhile
		}
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// DraftInput is a draft to save, or a message to send.
type DraftInput struct {
	// From is the address to write from: one of the caller's mailboxes.
	// Empty uses the mailbox of the message replied to, or the caller's
	// first mailbox.
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Bcc     []string `json:"bcc"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	// InReplyTo is the id of the message being answered.
	InReplyTo *uuid.UUID `json:"in_reply_to"`
}

// Draft is a saved draft.
type Draft struct {
	ID        string    `json:"id"`
	MailboxID uuid.UUID `json:"mailbox_id"`
	From      string    `json:"from"`
}

// writeFrom picks the mailbox to write from.
func (t *Toolbox) writeFrom(ctx context.Context, id *auth.Identity, in *DraftInput) (Mailbox, *Message, error) {
	boxes, err := t.Mailboxes(ctx, id)
	if err != nil {
		return Mailbox{}, nil, err
	}
	var parent *Message
	if in.InReplyTo != nil {
		m, err := t.Read(ctx, id, *in.InReplyTo)
		if err != nil {
			return Mailbox{}, nil, err
		}
		parent = &m
	}
	from := strings.ToLower(strings.TrimSpace(in.From))
	for _, mb := range boxes {
		if mb.Permission == "read" {
			continue
		}
		switch {
		case from != "" && strings.EqualFold(mb.Address, from):
			return mb, parent, nil
		case from == "" && parent != nil && parent.MailboxID == mb.ID:
			return mb, parent, nil
		case from == "" && parent == nil:
			return mb, parent, nil
		}
	}
	return Mailbox{}, nil, apperr.Invalid("invalid_sender", "Choose one of your mailboxes to write from.")
}

func emailList(list []string) ([]map[string]string, error) {
	out := []map[string]string{}
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		a, err := mail.ParseAddress(raw)
		if err != nil {
			return nil, apperr.Invalid("invalid_recipient", "%q is not an email address.", raw)
		}
		e := map[string]string{"email": a.Address}
		if a.Name != "" {
			e["name"] = a.Name
		}
		out = append(out, e)
	}
	return out, nil
}

// CreateDraft saves a draft in the Drafts folder of the mailbox it is
// written from. Nothing is sent.
func (t *Toolbox) CreateDraft(ctx context.Context, id *auth.Identity, in DraftInput) (Draft, error) {
	if !id.MayDraft() {
		return Draft{}, ErrNoDraftScope
	}
	mb, parent, err := t.writeFrom(ctx, id, &in)
	if err != nil {
		return Draft{}, err
	}
	var drafts uuid.UUID
	for _, f := range mb.Folders {
		if f.Role == "drafts" {
			drafts = f.ID
		}
	}
	if drafts == uuid.Nil {
		return Draft{}, apperr.Invalid("no_drafts_folder", "The mailbox has no Drafts folder.")
	}
	email := map[string]any{
		"mailboxIds": map[string]bool{drafts.String(): true},
		"keywords":   map[string]bool{"$draft": true, "$seen": true},
		"from":       []map[string]string{{"name": id.DisplayName, "email": mb.Address}},
		"subject":    strings.TrimSpace(in.Subject),
		"bodyValues": map[string]any{"1": map[string]string{"value": in.Text}},
		"textBody":   []map[string]string{{"partId": "1", "type": "text/plain"}},
	}
	for field, list := range map[string][]string{"to": in.To, "cc": in.Cc, "bcc": in.Bcc} {
		l, err := emailList(list)
		if err != nil {
			return Draft{}, err
		}
		if len(l) > 0 {
			email[field] = l
		}
	}
	if parent != nil && parent.MessageID != "" {
		email["inReplyTo"] = []string{parent.MessageID}
		email["references"] = append(slices.Clone(parent.References), parent.MessageID)
	}
	// A "mail:draft" key is read-only over JMAP; this one call, which only
	// creates a draft in the Drafts folder, runs with write access.
	caller := *id
	if caller.ViaKey() && !slices.Contains(caller.Scopes, auth.ScopeMail) {
		caller.Scopes = append(slices.DeleteFunc(slices.Clone(caller.Scopes), func(s string) bool { return s == auth.ScopeMailDraft }), auth.ScopeMail)
	}
	args, _ := json.Marshal(map[string]any{"accountId": mb.ID.String(), "create": map[string]any{"d": email}})
	resp, prob := t.jmap.Execute(ctx, &caller, &jmap.Request{
		Using:       []string{jmap.CapCore, jmap.CapMail},
		MethodCalls: []jmap.Invocation{{Name: "Email/set", Args: args, CallID: "0"}},
	})
	if prob != nil {
		return Draft{}, fmt.Errorf("save draft: %s", prob.Detail)
	}
	if len(resp.MethodResponses) != 1 {
		return Draft{}, errors.New("save draft: no response")
	}
	var res struct {
		Type       string                         `json:"type"`
		Created    map[string]struct{ ID string } `json:"created"`
		NotCreated map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"notCreated"`
	}
	_ = json.Unmarshal(resp.MethodResponses[0].Args, &res)
	if c, ok := res.Created["d"]; ok {
		return Draft{ID: c.ID, MailboxID: mb.ID, From: mb.Address}, nil
	}
	if nc, ok := res.NotCreated["d"]; ok {
		return Draft{}, apperr.Invalid("draft_refused", "The draft was not saved: %s %s", nc.Type, nc.Description)
	}
	return Draft{}, fmt.Errorf("save draft: %s %s", resp.MethodResponses[0].Name, resp.MethodResponses[0].Args)
}

// Send sends a message from one of the caller's mailboxes.
func (t *Toolbox) Send(ctx context.Context, id *auth.Identity, in DraftInput) (outbound.SendResult, error) {
	if !id.MaySend() || t.sender == nil {
		return outbound.SendResult{}, ErrNoSendScope
	}
	mb, parent, err := t.writeFrom(ctx, id, &in)
	if err != nil {
		return outbound.SendResult{}, err
	}
	out := outbound.SendInput{From: mb.Address, FromName: id.DisplayName, To: in.To, Cc: in.Cc, Bcc: in.Bcc,
		Subject: in.Subject, Text: in.Text}
	if parent != nil {
		out.InReplyTo = &parent.ID
	}
	return t.sender.Send(ctx, id, out)
}

// Calendar is a calendar the caller can see.
type Calendar struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Owner    string    `json:"owner"`
	Access   string    `json:"access"`
	TimeZone string    `json:"time_zone,omitempty"`
	Default  bool      `json:"is_default,omitempty"`
}

// Calendars lists the caller's calendars and those shared with them.
func (t *Toolbox) Calendars(ctx context.Context, id *auth.Identity) ([]Calendar, error) {
	if !id.MayReadCalendar() || t.calendars == nil {
		return nil, ErrNoCalendarScope
	}
	list, err := t.calendars.Calendars(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []Calendar{}
	for _, c := range list {
		if !slices.Contains(c.Components, "VEVENT") && len(c.Components) > 0 {
			continue
		}
		access := c.Access
		if !c.Writable() || !id.MayWriteCalendar() {
			access = calendar.Read
		}
		out = append(out, Calendar{ID: c.ID, Name: c.Name, Owner: c.OwnerEmail, Access: access, TimeZone: c.TimeZone,
			Default: c.IsDefault && c.OwnerID == id.UserID})
	}
	return out, nil
}

// Event is one occurrence of an event.
type Event struct {
	CalendarID  uuid.UUID `json:"calendar_id"`
	Summary     string    `json:"summary"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllDay      bool      `json:"all_day,omitempty"`
	TimeZone    string    `json:"time_zone,omitempty"`
	Location    string    `json:"location,omitempty"`
	Description string    `json:"description,omitempty"`
	Organizer   string    `json:"organizer,omitempty"`
	Attendees   []string  `json:"attendees,omitempty"`
	Recurring   bool      `json:"recurring,omitempty"`
}

func eventOf(e calendar.Event) Event {
	desc, _ := truncate(e.Description, 2000)
	out := Event{CalendarID: e.CalendarID, Summary: e.Summary, Start: e.Start, End: e.End, AllDay: e.AllDay, TimeZone: e.TimeZone,
		Location: e.Location, Description: desc, Recurring: e.Recurring}
	if e.Organizer != nil {
		out.Organizer = e.Organizer.Email
	}
	for _, a := range e.Attendees {
		out.Attendees = append(out.Attendees, a.Email)
	}
	return out
}

// MaxEvents is the most events one call returns.
const MaxEvents = 200

// Events lists the occurrences in [from, to) in all the caller's
// calendars, or in one.
func (t *Toolbox) Events(ctx context.Context, id *auth.Identity, from, to time.Time, calID *uuid.UUID) ([]Event, error) {
	if !id.MayReadCalendar() || t.calendars == nil {
		return nil, ErrNoCalendarScope
	}
	var ids []uuid.UUID
	if calID != nil {
		if _, err := t.calendars.Calendar(ctx, id, *calID); err != nil {
			return nil, err
		}
		ids = []uuid.UUID{*calID}
	}
	list, err := t.calendars.Events(ctx, id, ids, from, to)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Start.Before(list[j].Start) })
	out := []Event{}
	for _, e := range list {
		if len(out) == MaxEvents {
			break
		}
		out = append(out, eventOf(e))
	}
	return out, nil
}

// EventInput is a new event. It invites no one: events with attendees are
// made in the calendar, where the user sees who gets an invitation.
type EventInput struct {
	CalendarID  *uuid.UUID `json:"calendar_id"`
	Summary     string     `json:"summary"`
	Start       time.Time  `json:"start"`
	End         time.Time  `json:"end"`
	AllDay      bool       `json:"all_day"`
	TimeZone    string     `json:"time_zone"`
	Location    string     `json:"location"`
	Description string     `json:"description"`
}

// CreateEvent adds an event to a calendar (by default the caller's own
// default calendar).
func (t *Toolbox) CreateEvent(ctx context.Context, id *auth.Identity, in EventInput) (Event, error) {
	if !id.MayWriteCalendar() || t.calendars == nil {
		return Event{}, ErrNoCalendarWrite
	}
	var cal calendar.Calendar
	var err error
	if in.CalendarID != nil {
		cal, err = t.calendars.Calendar(ctx, id, *in.CalendarID)
	} else {
		cal, err = t.calendars.DefaultCalendar(ctx, id)
	}
	if err != nil {
		return Event{}, err
	}
	if !cal.Writable() {
		return Event{}, apperr.ErrForbidden
	}
	if strings.TrimSpace(in.Summary) == "" {
		return Event{}, apperr.Invalid("invalid_event", "Give the event a title.")
	}
	ev, err := t.calendars.CreateEvent(ctx, id, cal.ID, calendar.EventInput{Summary: in.Summary, Start: in.Start, End: in.End,
		AllDay: in.AllDay, TimeZone: in.TimeZone, Location: in.Location, Description: in.Description})
	if err != nil {
		return Event{}, err
	}
	return eventOf(ev), nil
}
