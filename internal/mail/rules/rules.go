// Package rules files incoming mail by the mailbox's own rules: when a
// message matches a rule's conditions, its actions move it to a folder,
// set keywords, forward a copy or reject it. Rules run in order; a rule
// may stop the ones after it.
package rules

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Condition fields and operators.
const (
	FieldFrom          = "from"
	FieldTo            = "to" // To and Cc
	FieldSubject       = "subject"
	FieldBody          = "body"
	FieldHasAttachment = "has_attachment"
	FieldListID        = "list_id"

	OpContains    = "contains"
	OpNotContains = "not_contains"
	OpEquals      = "equals"
	OpStartsWith  = "starts_with"
	OpEndsWith    = "ends_with"
)

// Action types.
const (
	ActionMove     = "move"      // to FolderID
	ActionMarkRead = "mark_read" // $seen
	ActionStar     = "star"      // $flagged
	ActionKeyword  = "keyword"   // Keyword
	ActionForward  = "forward"   // a copy to To, through the relay
	ActionReject   = "reject"    // don't store the message; Reason says why
)

// MaxForwards is how many forward actions one rule may have.
const MaxForwards = 3

// Condition is one test on a message.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Action is one thing to do with a matching message.
type Action struct {
	Type     string     `json:"type"`
	FolderID *uuid.UUID `json:"folder_id,omitempty"`
	Keyword  string     `json:"keyword,omitempty"`
	// To is where a forward goes.
	To string `json:"to,omitempty"`
	// Reason is the user's note on a reject, kept with the record of it.
	Reason string `json:"reason,omitempty"`
}

// Rule is a mailbox's rule.
type Rule struct {
	ID         uuid.UUID   `json:"id"`
	MailboxID  uuid.UUID   `json:"mailbox_id"`
	Name       string      `json:"name"`
	Position   int32       `json:"position"`
	Enabled    bool        `json:"enabled"`
	MatchAll   bool        `json:"match_all"`
	Conditions []Condition `json:"conditions"`
	Actions    []Action    `json:"actions"`
	Stop       bool        `json:"stop"`
	CreatedAt  time.Time   `json:"created_at"`
}

// Outcome is what the rules decided for a message.
type Outcome struct {
	FolderID *uuid.UUID
	Keywords []string
	// Matched lists the names of the rules that matched.
	Matched []string
	// Forwards are the copies to send, in order, each address once.
	Forwards []Forward
	// Reject, when set, means the message is not stored.
	Reject *Rejection
}

// Forward is a copy a rule asks for.
type Forward struct {
	Rule string
	To   string
}

// Rejection says which rule discarded a message, and why.
type Rejection struct {
	Rule   string
	Reason string
}

func fieldText(m *mailmime.Message, field string) []string {
	addr := func(a mailmime.Address) string { return strings.ToLower(a.Name + " <" + a.Email + ">") }
	switch field {
	case FieldFrom:
		if m.From == nil {
			return []string{""}
		}
		return []string{addr(*m.From)}
	case FieldTo:
		var out []string
		for _, a := range append(append([]mailmime.Address{}, m.To...), m.Cc...) {
			out = append(out, addr(a))
		}
		if out == nil {
			out = []string{""}
		}
		return out
	case FieldSubject:
		return []string{strings.ToLower(m.Subject)}
	case FieldBody:
		return []string{strings.ToLower(m.Text)}
	case FieldListID:
		if m.Header.Has("List-Id") {
			return []string{strings.ToLower(m.Header.Get("List-Id"))}
		}
		return []string{""}
	}
	return []string{""}
}

func (c Condition) matches(m *mailmime.Message) bool {
	if c.Field == FieldHasAttachment {
		has := false
		for _, a := range m.Attachments {
			if !a.Inline {
				has = true
			}
		}
		return has == (c.Value != "false")
	}
	v := strings.ToLower(strings.TrimSpace(c.Value))
	texts := fieldText(m, c.Field)
	if c.Op == OpNotContains {
		for _, t := range texts {
			if strings.Contains(t, v) {
				return false
			}
		}
		return true
	}
	for _, t := range texts {
		email := t
		if i := strings.LastIndexByte(t, '<'); i >= 0 {
			email = strings.TrimSuffix(t[i+1:], ">")
		}
		switch c.Op {
		case OpContains:
			if strings.Contains(t, v) {
				return true
			}
		case OpEquals:
			if t == v || email == v {
				return true
			}
		case OpStartsWith:
			if strings.HasPrefix(t, v) || strings.HasPrefix(email, v) {
				return true
			}
		case OpEndsWith:
			if strings.HasSuffix(t, v) || strings.HasSuffix(email, v) {
				return true
			}
		}
	}
	return false
}

// Matches reports whether the rule applies to the message.
func (r Rule) Matches(m *mailmime.Message) bool {
	if !r.Enabled || len(r.Conditions) == 0 {
		return false
	}
	for _, c := range r.Conditions {
		ok := c.matches(m)
		if r.MatchAll && !ok {
			return false
		}
		if !r.MatchAll && ok {
			return true
		}
	}
	return r.MatchAll
}

// Evaluate runs the rules (in order) on a message.
func Evaluate(list []Rule, m *mailmime.Message) Outcome {
	var out Outcome
	for _, r := range list {
		if !r.Matches(m) {
			continue
		}
		out.Matched = append(out.Matched, r.Name)
		for _, a := range r.Actions {
			switch a.Type {
			case ActionMove:
				out.FolderID = a.FolderID
			case ActionMarkRead:
				out.Keywords = append(out.Keywords, "$seen")
			case ActionStar:
				out.Keywords = append(out.Keywords, "$flagged")
			case ActionKeyword:
				out.Keywords = append(out.Keywords, strings.ToLower(a.Keyword))
			case ActionForward:
				to := strings.ToLower(strings.TrimSpace(a.To))
				dup := false
				for _, f := range out.Forwards {
					dup = dup || f.To == to
				}
				if to != "" && !dup {
					out.Forwards = append(out.Forwards, Forward{Rule: r.Name, To: to})
				}
			case ActionReject:
				if out.Reject == nil {
					out.Reject = &Rejection{Rule: r.Name, Reason: a.Reason}
				}
			}
		}
		if r.Stop {
			break
		}
	}
	return out
}

// Querier runs queries; a pgx.Tx or the pool.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

const columns = `id, mailbox_id, name, position, enabled, match_all, conditions, actions, stop, created_at`

func scan(r pgx.CollectableRow) (Rule, error) {
	var rule Rule
	var conds, acts []byte
	err := r.Scan(&rule.ID, &rule.MailboxID, &rule.Name, &rule.Position, &rule.Enabled, &rule.MatchAll, &conds, &acts, &rule.Stop, &rule.CreatedAt)
	if err != nil {
		return rule, err
	}
	if err := json.Unmarshal(conds, &rule.Conditions); err != nil {
		return rule, err
	}
	return rule, json.Unmarshal(acts, &rule.Actions)
}

// ForMailbox loads a mailbox's rules in order. q must be tenant-scoped.
func ForMailbox(ctx context.Context, q Querier, mailboxID uuid.UUID) ([]Rule, error) {
	rows, err := q.Query(ctx, `SELECT `+columns+` FROM mail_rules WHERE mailbox_id = $1 ORDER BY position, created_at`, mailboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// Service manages rules through the API.
type Service struct {
	store *db.Store
}

// New creates the service.
func New(store *db.Store) *Service { return &Service{store: store} }

const maxRules = 200

// access checks that the user may change the mailbox's rules.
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

// List returns a mailbox's rules.
func (s *Service) List(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Rule, error) {
	var out []Rule
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		var err error
		out, err = ForMailbox(ctx, tx, mailboxID)
		return err
	})
	if out == nil {
		out = []Rule{}
	}
	return out, err
}

// Input is a rule to save.
type Input struct {
	Name       string      `json:"name"`
	Enabled    bool        `json:"enabled"`
	MatchAll   bool        `json:"match_all"`
	Conditions []Condition `json:"conditions"`
	Actions    []Action    `json:"actions"`
	Stop       bool        `json:"stop"`
}

func (in *Input) check(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 {
		return apperr.Invalid("invalid_rule_name", "Give the rule a name of at most 100 characters.")
	}
	if len(in.Conditions) == 0 || len(in.Conditions) > 20 {
		return apperr.Invalid("invalid_rule_conditions", "A rule needs between 1 and 20 conditions.")
	}
	for _, c := range in.Conditions {
		switch c.Field {
		case FieldFrom, FieldTo, FieldSubject, FieldBody, FieldListID:
			switch c.Op {
			case OpContains, OpNotContains, OpEquals, OpStartsWith, OpEndsWith:
			default:
				return apperr.Invalid("invalid_rule_conditions", "Unknown condition %q.", c.Op)
			}
			if strings.TrimSpace(c.Value) == "" || len(c.Value) > 500 {
				return apperr.Invalid("invalid_rule_conditions", "Each condition needs a value of at most 500 characters.")
			}
		case FieldHasAttachment:
		default:
			return apperr.Invalid("invalid_rule_conditions", "Unknown field %q.", c.Field)
		}
	}
	if len(in.Actions) == 0 || len(in.Actions) > 10 {
		return apperr.Invalid("invalid_rule_actions", "A rule needs between 1 and 10 actions.")
	}
	forwards := 0
	for i, a := range in.Actions {
		switch a.Type {
		case ActionMove:
			if a.FolderID == nil {
				return apperr.Invalid("invalid_rule_actions", "Choose the folder to move messages to.")
			}
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE id = $1 AND mailbox_id = $2)`, *a.FolderID, mailboxID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return apperr.Invalid("invalid_rule_actions", "The folder does not exist in this mailbox.")
			}
		case ActionMarkRead, ActionStar:
		case ActionKeyword:
			k := strings.ToLower(strings.TrimSpace(a.Keyword))
			if k == "" || len(k) > 64 || strings.ContainsAny(k, " ()]{%*\"\\") {
				return apperr.Invalid("invalid_rule_actions", "Labels are one word of at most 64 characters.")
			}
			in.Actions[i].Keyword = k
		case ActionForward:
			forwards++
			if forwards > MaxForwards {
				return apperr.Invalid("invalid_rule_actions", "A rule forwards to at most %d addresses.", MaxForwards)
			}
			to, err := forwardAddress(a.To)
			if err != nil {
				return err
			}
			var own bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mailboxes WHERE id = $1 AND address = $2)
				OR EXISTS (SELECT 1 FROM aliases WHERE mailbox_id = $1 AND address = $2)`, mailboxID, to).Scan(&own); err != nil {
				return err
			}
			if own {
				return apperr.Invalid("invalid_forward_address", "A mailbox cannot forward to its own address.")
			}
			in.Actions[i] = Action{Type: ActionForward, To: to}
		case ActionReject:
			reason := strings.TrimSpace(a.Reason)
			if utf8.RuneCountInString(reason) > 200 {
				return apperr.Invalid("invalid_rule_actions", "Keep the reason under 200 characters.")
			}
			in.Actions[i] = Action{Type: ActionReject, Reason: reason}
		default:
			return apperr.Invalid("invalid_rule_actions", "Unknown action %q.", a.Type)
		}
	}
	return nil
}

// forwardAddress checks a forwarding address: one plain address.
func forwardAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || strings.ContainsAny(s, "<>,; \t\r\n") || len(s) > 254 {
		return "", apperr.Invalid("invalid_forward_address", "Enter one address like name@example.com to forward to.")
	}
	local, domain, ok := strings.Cut(strings.ToLower(a.Address), "@")
	if !ok || local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", apperr.Invalid("invalid_forward_address", "Enter one address like name@example.com to forward to.")
	}
	return local + "@" + domain, nil
}

// forwardsOf lists the addresses a rule's actions forward to.
func forwardsOf(acts []Action) []string {
	var out []string
	for _, a := range acts {
		if a.Type == ActionForward {
			out = append(out, a.To)
		}
	}
	return out
}

// auditForwards records rules that send mail out of the workspace: a
// mailbox's mail leaving is worth an administrator's attention.
func auditForwards(ctx context.Context, tx pgx.Tx, id *auth.Identity, mailboxID uuid.UUID, name string, before, after []string) error {
	var added []string
	for _, a := range after {
		if !slices.Contains(before, a) {
			added = append(added, a)
		}
	}
	if len(added) == 0 {
		return nil
	}
	actor := id.UserID
	return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &actor, Action: audit.RuleForward,
		Target: mailboxID.String(), Detail: map[string]any{"rule": name, "to": added}})
}

// Create adds a rule at the end of the list.
func (s *Service) Create(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, in Input) (Rule, error) {
	var out Rule
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		if err := in.check(ctx, tx, mailboxID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_rules WHERE mailbox_id = $1`, mailboxID).Scan(&n); err != nil {
			return err
		}
		if n >= maxRules {
			return apperr.New(http.StatusConflict, "too_many_rules", "A mailbox can have at most %d rules.", maxRules)
		}
		conds, _ := json.Marshal(in.Conditions)
		acts, _ := json.Marshal(in.Actions)
		rows, err := tx.Query(ctx, `INSERT INTO mail_rules (id, tenant_id, mailbox_id, name, position, enabled, match_all, conditions, actions, stop)
			VALUES ($1, $2, $3, $4, (SELECT coalesce(max(position), 0) + 1 FROM mail_rules WHERE mailbox_id = $3), $5, $6, $7, $8, $9)
			RETURNING `+columns, uuid.Must(uuid.NewV7()), id.TenantID, mailboxID, in.Name, in.Enabled, in.MatchAll, conds, acts, in.Stop)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectExactlyOneRow(rows, scan); err != nil {
			return err
		}
		return auditForwards(ctx, tx, id, mailboxID, out.Name, nil, forwardsOf(out.Actions))
	})
	return out, err
}

// Update replaces a rule.
func (s *Service) Update(ctx context.Context, id *auth.Identity, mailboxID, ruleID uuid.UUID, in Input) (Rule, error) {
	var out Rule
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		if err := in.check(ctx, tx, mailboxID); err != nil {
			return err
		}
		var before []Action
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT actions FROM mail_rules WHERE id = $1 AND mailbox_id = $2`, ruleID, mailboxID).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		_ = json.Unmarshal(raw, &before)
		conds, _ := json.Marshal(in.Conditions)
		acts, _ := json.Marshal(in.Actions)
		rows, err := tx.Query(ctx, `UPDATE mail_rules SET name = $3, enabled = $4, match_all = $5, conditions = $6, actions = $7, stop = $8
			WHERE id = $1 AND mailbox_id = $2 RETURNING `+columns, ruleID, mailboxID, in.Name, in.Enabled, in.MatchAll, conds, acts, in.Stop)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, scan)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		return auditForwards(ctx, tx, id, mailboxID, out.Name, forwardsOf(before), forwardsOf(out.Actions))
	})
	return out, err
}

// Delete removes a rule.
func (s *Service) Delete(ctx context.Context, id *auth.Identity, mailboxID, ruleID uuid.UUID) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM mail_rules WHERE id = $1 AND mailbox_id = $2`, ruleID, mailboxID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return nil
	})
}

// Reorder sets the order of a mailbox's rules.
func (s *Service) Reorder(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID, order []uuid.UUID) ([]Rule, error) {
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, true); err != nil {
			return err
		}
		for i, rid := range order {
			if _, err := tx.Exec(ctx, `UPDATE mail_rules SET position = $3 WHERE id = $1 AND mailbox_id = $2`, rid, mailboxID, i+1); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.List(ctx, id, mailboxID)
}

// Event is something a rule did with mail that did not simply land in the
// mailbox: a forwarded copy (or one that was not sent, and why) or a
// rejected message.
type Event struct {
	ID      uuid.UUID `json:"id"`
	Kind    string    `json:"kind"`   // forward, reject
	Status  string    `json:"status"` // forwarded, skipped, rejected
	Rule    string    `json:"rule"`
	Target  string    `json:"target"`
	Sender  string    `json:"sender"`
	Subject string    `json:"subject"`
	// Reason is the user's own note for a rejection, and for a forward
	// that was not sent a code: no_sender, unauthenticated, too_large,
	// too_many_hops, off, self, loop, daily_limit, cannot_send, send_failed.
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

// Events returns a mailbox's latest rule events, newest first.
func (s *Service) Events(ctx context.Context, id *auth.Identity, mailboxID uuid.UUID) ([]Event, error) {
	out := []Event{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		if err := access(ctx, tx, id, mailboxID, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, kind, status, rule_name, target, sender, subject, reason, created_at
			FROM mail_rule_events WHERE mailbox_id = $1 ORDER BY created_at DESC, id DESC LIMIT 100`, mailboxID)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
		out = append(out, list...)
		return err
	})
	return out, err
}
