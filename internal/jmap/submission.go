package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// maxDelayedSend is the longest a submission can be held (FUTURERELEASE):
// short holds are undo send, longer ones scheduled send.
const maxDelayedSend = 366 * 24 * time.Hour

var submissionProps = []string{"id", "identityId", "emailId", "threadId", "envelope", "sendAt", "undoStatus",
	"deliveryStatus", "dsnBlobIds", "mdnBlobIds"}

// submission is an outbound job seen as an EmailSubmission.
type submission struct {
	ID         uuid.UUID
	IdentityID *uuid.UUID
	EmailID    *uuid.UUID
	ThreadID   *uuid.UUID
	MailFrom   string
	Recipients []string
	Status     string
	SendAt     *time.Time
	CreatedAt  time.Time
	SentAt     *time.Time
	LastError  string
	// events: the latest delivery event per recipient.
	events map[string][2]string
}

func (s submission) undoStatus(now time.Time) string {
	switch {
	case s.Status == "cancelled":
		return "canceled"
	case s.Status == "queued" && s.SendAt != nil && s.SendAt.After(now):
		return "pending"
	}
	return "final"
}

func (s submission) json(now time.Time) map[string]any {
	var identityID, emailID, threadID any
	if s.IdentityID != nil {
		identityID = s.IdentityID.String()
	}
	if s.EmailID != nil {
		emailID = s.EmailID.String()
	}
	if s.ThreadID != nil {
		threadID = s.ThreadID.String()
	}
	rcpt := []any{}
	status := map[string]any{}
	for _, r := range s.Recipients {
		rcpt = append(rcpt, map[string]any{"email": r, "parameters": nil})
		delivered, reply := "queued", "250 2.0.0 queued"
		switch s.Status {
		case "sent":
			delivered, reply = "unknown", "250 2.0.0 accepted by the relay"
		case "failed":
			delivered, reply = "no", "550 5.0.0 "+oneLine(s.LastError)
		case "cancelled":
			delivered, reply = "no", "550 5.0.0 cancelled"
		}
		if ev, ok := s.events[strings.ToLower(r)]; ok {
			switch ev[0] {
			case "delivered":
				delivered, reply = "yes", "250 2.0.0 delivered"
			case "bounced_hard", "failed", "complaint":
				delivered, reply = "no", "550 5.0.0 "+oneLine(ev[1])
			case "bounced_soft", "deferred":
				delivered, reply = "queued", "450 4.0.0 "+oneLine(ev[1])
			}
		}
		status[r] = map[string]any{"smtpReply": reply, "delivered": delivered, "displayed": "unknown"}
	}
	sendAt := s.CreatedAt
	if s.SendAt != nil {
		sendAt = *s.SendAt
	}
	return map[string]any{
		"id": s.ID.String(), "identityId": identityID, "emailId": emailID, "threadId": threadID,
		"envelope": map[string]any{"mailFrom": map[string]any{"email": s.MailFrom, "parameters": nil}, "rcptTo": rcpt},
		"sendAt":   utcDate(sendAt), "undoStatus": s.undoStatus(now), "deliveryStatus": status,
		"dsnBlobIds": []string{}, "mdnBlobIds": []string{},
	}
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func loadSubmissions(ctx context.Context, tx pgx.Tx, a *Account, ids []uuid.UUID) ([]submission, error) {
	where := "j.mailbox_id = $1"
	args := []any{a.ID}
	if ids != nil {
		where += " AND j.id = ANY ($2)"
		args = append(args, ids)
	}
	rows, err := tx.Query(ctx, `SELECT j.id, j.identity_id, j.message_id, m.thread_id, j.mail_from, j.recipients, j.status,
			j.send_at, j.created_at, j.sent_at, j.last_error
		FROM outbound_jobs j LEFT JOIN messages m ON m.id = j.message_id
		WHERE `+where+` ORDER BY j.created_at, j.id`, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (submission, error) {
		var s submission
		err := r.Scan(&s.ID, &s.IdentityID, &s.EmailID, &s.ThreadID, &s.MailFrom, &s.Recipients, &s.Status,
			&s.SendAt, &s.CreatedAt, &s.SentAt, &s.LastError)
		s.events = map[string][2]string{}
		return s, err
	})
	if err != nil || len(list) == 0 {
		return list, err
	}
	jobIDs := make([]uuid.UUID, len(list))
	idx := map[uuid.UUID]int{}
	for i, s := range list {
		jobIDs[i] = s.ID
		idx[s.ID] = i
	}
	evs, err := tx.Query(ctx, `SELECT outbound_job_id, recipient, type, detail FROM delivery_events
		WHERE outbound_job_id = ANY ($1) ORDER BY occurred_at, created_at`, jobIDs)
	if err != nil {
		return nil, err
	}
	defer evs.Close()
	for evs.Next() {
		var job uuid.UUID
		var rcpt, typ, detail string
		if err := evs.Scan(&job, &rcpt, &typ, &detail); err != nil {
			return nil, err
		}
		list[idx[job]].events[strings.ToLower(rcpt)] = [2]string{typ, detail}
	}
	return list, evs.Err()
}

func (s *Server) submissionGet(c *call) (any, error) {
	var args getArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	want, err := wanted(args.Properties, submissionProps, set(submissionProps))
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	if args.IDs != nil {
		if len(*args.IDs) > maxObjectsInGet {
			return nil, methodErr(errRequestTooLarge, "at most %d ids", maxObjectsInGet)
		}
		ids = []uuid.UUID{}
		for _, raw := range *args.IDs {
			if id, err := uuid.Parse(c.ref(raw)); err == nil {
				ids = append(ids, id)
			}
		}
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	var list []submission
	err = c.tx(a, func(tx pgx.Tx) error {
		var err error
		if resp.State, err = currentState(c.ctx, tx, a.ID, "EmailSubmission"); err != nil {
			return err
		}
		list, err = loadSubmissions(c.ctx, tx, a, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	now := s.now()
	byID := map[string]submission{}
	for _, sub := range list {
		byID[sub.ID.String()] = sub
	}
	if args.IDs == nil {
		for _, sub := range list {
			resp.List = append(resp.List, pick(sub.json(now), want))
		}
		return resp, nil
	}
	for _, raw := range *args.IDs {
		if sub, ok := byID[c.ref(raw)]; ok {
			resp.List = append(resp.List, pick(sub.json(now), want))
		} else {
			resp.NotFound = append(resp.NotFound, raw)
		}
	}
	return resp, nil
}

func (s *Server) submissionChanges(c *call) (any, error) {
	return s.standardChanges(c, "EmailSubmission")
}

type submissionFilter struct {
	IdentityIDs []string `json:"identityIds"`
	EmailIDs    []string `json:"emailIds"`
	ThreadIDs   []string `json:"threadIds"`
	UndoStatus  *string  `json:"undoStatus"`
	Before      *string  `json:"before"`
	After       *string  `json:"after"`
}

func (s *Server) submissionQueryIDs(c *call, tx pgx.Tx, a *Account, filter json.RawMessage, sort []comparator) ([]string, error) {
	list, err := loadSubmissions(c.ctx, tx, a, nil)
	if err != nil {
		return nil, err
	}
	now := s.now()
	in := func(list []string, id *uuid.UUID) bool {
		if id == nil {
			return false
		}
		for _, x := range list {
			if c.ref(x) == id.String() {
				return true
			}
		}
		return false
	}
	var out []submission
	for _, sub := range list {
		ok, err := evalFilter(filter, func(raw json.RawMessage) (bool, error) {
			var f submissionFilter
			if se := decodeStrict(raw, &f); se != nil {
				return false, methodErr(errUnsupportedFilter, "%s", se.Description)
			}
			if f.IdentityIDs != nil && !in(f.IdentityIDs, sub.IdentityID) {
				return false, nil
			}
			if f.EmailIDs != nil && !in(f.EmailIDs, sub.EmailID) {
				return false, nil
			}
			if f.ThreadIDs != nil && !in(f.ThreadIDs, sub.ThreadID) {
				return false, nil
			}
			if f.UndoStatus != nil && sub.undoStatus(now) != *f.UndoStatus {
				return false, nil
			}
			at := sub.CreatedAt
			if sub.SendAt != nil {
				at = *sub.SendAt
			}
			if f.Before != nil {
				t, ok := parseUTCDate(*f.Before)
				if !ok || !at.Before(t) {
					return false, nil
				}
			}
			if f.After != nil {
				t, ok := parseUTCDate(*f.After)
				if !ok || at.Before(t) {
					return false, nil
				}
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, sub)
		}
	}
	for _, cmp := range sort {
		if cmp.Property != "sentAt" && cmp.Property != "emailId" && cmp.Property != "threadId" {
			return nil, methodErr(errUnsupportedSort, "cannot sort by %q", cmp.Property)
		}
	}
	key := func(sub submission, prop string) string {
		switch prop {
		case "emailId":
			if sub.EmailID != nil {
				return sub.EmailID.String()
			}
		case "threadId":
			if sub.ThreadID != nil {
				return sub.ThreadID.String()
			}
		default:
			at := sub.CreatedAt
			if sub.SendAt != nil {
				at = *sub.SendAt
			}
			return at.UTC().Format(time.RFC3339Nano)
		}
		return ""
	}
	sortStable(out, func(x, y submission) bool {
		for _, cmp := range sort {
			kx, ky := key(x, cmp.Property), key(y, cmp.Property)
			if kx == ky {
				continue
			}
			if cmp.ascending() {
				return kx < ky
			}
			return kx > ky
		}
		return false
	})
	ids := make([]string, len(out))
	for i, sub := range out {
		ids[i] = sub.ID.String()
	}
	return ids, nil
}

func (s *Server) submissionQuery(c *call) (any, error) {
	var args queryArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	var resp queryResponse
	err = c.tx(a, func(tx pgx.Tx) error {
		ids, err := s.submissionQueryIDs(c, tx, a, args.Filter, args.Sort)
		if err != nil {
			return err
		}
		if resp, err = window(ids, args); err != nil {
			return err
		}
		resp.QueryState, err = currentState(c.ctx, tx, a.ID, "EmailSubmission")
		return err
	})
	resp.AccountID, resp.CanCalculateChanges = a.ID.String(), true
	return resp, err
}

func (s *Server) submissionQueryChanges(c *call) (any, error) {
	var args queryChangesArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	var resp queryChangesResponse
	err = c.tx(a, func(tx pgx.Tx) error {
		cs, err := changes(c.ctx, tx, a.ID, "EmailSubmission", args.SinceQueryState, maxChanges)
		if err != nil {
			return err
		}
		if cs.HasMoreChanges {
			return methodErr(errCannotCalculateChanges, "too many changes")
		}
		ids, err := s.submissionQueryIDs(c, tx, a, args.Filter, args.Sort)
		if err != nil {
			return err
		}
		affected := append(append(append([]string{}, cs.Created...), cs.Updated...), cs.Destroyed...)
		resp = diffQuery(ids, affected, args)
		resp.NewQueryState = cs.NewState
		return nil
	})
	resp.AccountID, resp.OldQueryState = a.ID.String(), args.SinceQueryState
	return resp, err
}

type envelopeInput struct {
	MailFrom struct {
		Email      string                     `json:"email"`
		Parameters map[string]json.RawMessage `json:"parameters"`
	} `json:"mailFrom"`
	RcptTo []struct {
		Email      string                     `json:"email"`
		Parameters map[string]json.RawMessage `json:"parameters"`
	} `json:"rcptTo"`
}

type submissionInput struct {
	IdentityID string         `json:"identityId"`
	EmailID    string         `json:"emailId"`
	Envelope   *envelopeInput `json:"envelope"`
}

func (s *Server) submissionSet(c *call) (any, error) {
	var args setArgs
	a, resp, err := c.beginSet(&args, "EmailSubmission")
	if err != nil {
		return nil, err
	}
	if a.ReadOnly() {
		return nil, methodErr(errAccountReadOnly, "this account is read-only")
	}
	for _, cid := range createOrder(args.Create) {
		raw := args.Create[cid]
		id, se, err := s.createSubmission(c, a, raw)
		if err != nil {
			return nil, err
		}
		if se != nil {
			resp.NotCreated[cid] = se
			continue
		}
		c.created[cid] = id.String()
		var sub []submission
		if err := c.tx(a, func(tx pgx.Tx) (err error) {
			sub, err = loadSubmissions(c.ctx, tx, a, []uuid.UUID{id})
			return err
		}); err != nil {
			return nil, err
		}
		out := map[string]any{"id": id.String()}
		if len(sub) == 1 {
			j := sub[0].json(s.now())
			out["sendAt"], out["undoStatus"], out["threadId"] = j["sendAt"], j["undoStatus"], j["threadId"]
		}
		resp.Created[cid] = out
	}
	for rawID, raw := range args.Update {
		var in map[string]json.RawMessage
		if err := json.Unmarshal(raw, &in); err != nil {
			resp.NotUpdated[rawID] = invalidProps("the patch is not an object")
			continue
		}
		var undo string
		if v, ok := in["undoStatus"]; !ok || len(in) != 1 || json.Unmarshal(v, &undo) != nil || undo != "canceled" {
			resp.NotUpdated[rawID] = invalidProps("only undoStatus can be changed, to canceled", "undoStatus")
			continue
		}
		id, err := uuid.Parse(c.ref(rawID))
		if err != nil {
			resp.NotUpdated[rawID] = setErr("notFound", "no such submission")
			continue
		}
		err = s.sender.Cancel(c.ctx, a.TenantID, a.ID, id)
		switch {
		case errors.Is(err, apperr.ErrNotFound):
			resp.NotUpdated[rawID] = setErr("notFound", "no such submission")
		case errors.Is(err, outbound.ErrTooLate):
			resp.NotUpdated[rawID] = setErr("cannotUnsend", "the message is already being sent")
		case err != nil:
			return nil, err
		default:
			resp.Updated[rawID] = nil
		}
	}
	if args.Destroy != nil {
		for _, rawID := range *args.Destroy {
			// Submissions are the record of what was sent; they are kept.
			resp.NotDestroyed[rawID] = setErr("forbidden", "submissions cannot be destroyed")
		}
	}
	if _, err := c.finishSet(a, resp, "EmailSubmission"); err != nil {
		return nil, err
	}

	// Implicit Email/set for onSuccessUpdateEmail / onSuccessDestroyEmail.
	emailArgs := map[string]any{"accountId": a.ID.String()}
	update := map[string]json.RawMessage{}
	for ref, patch := range args.OnSuccessUpdateEmail {
		if id, ok := succeeded(ref, resp); ok {
			if email := s.emailOfSubmission(c, a, id); email != "" {
				update[email] = patch
			}
		}
	}
	var destroy []string
	for _, ref := range args.OnSuccessDestroyEmail {
		if id, ok := succeeded(ref, resp); ok {
			if email := s.emailOfSubmission(c, a, id); email != "" {
				destroy = append(destroy, email)
			}
		}
	}
	if len(update) == 0 && len(destroy) == 0 {
		return resp, nil
	}
	if len(update) > 0 {
		emailArgs["update"] = update
	}
	if len(destroy) > 0 {
		emailArgs["destroy"] = destroy
	}
	b, _ := json.Marshal(emailArgs)
	sub := &call{ctx: c.ctx, s: s, id: c.id, accts: c.accts, args: b, created: c.created, using: c.using}
	emailResp, err := s.emailSet(sub)
	if err != nil {
		return nil, err
	}
	return multiResponse{{"EmailSubmission/set", resp}, {"Email/set", emailResp}}, nil
}

// succeeded resolves "#creationId" or an id to a submission changed by
// this call.
func succeeded(ref string, resp *setResponse) (string, bool) {
	if strings.HasPrefix(ref, "#") {
		if v, ok := resp.Created[ref[1:]].(map[string]any); ok {
			return v["id"].(string), true
		}
		return "", false
	}
	if _, ok := resp.Updated[ref]; ok {
		return ref, true
	}
	return "", false
}

func (s *Server) emailOfSubmission(c *call, a *Account, id string) string {
	var email *uuid.UUID
	_ = c.tx(a, func(tx pgx.Tx) error {
		return tx.QueryRow(c.ctx, `SELECT message_id FROM outbound_jobs WHERE id = $1 AND mailbox_id = $2`, id, a.ID).Scan(&email)
	})
	if email == nil {
		return ""
	}
	return email.String()
}

func (s *Server) createSubmission(c *call, a *Account, raw json.RawMessage) (uuid.UUID, *SetError, error) {
	var in submissionInput
	if se := decodeStrict(raw, &in); se != nil {
		return uuid.Nil, se, nil
	}
	if s.sender == nil {
		return uuid.Nil, setErr("forbiddenToSend", "this server does not send mail"), nil
	}
	identityID, err1 := uuid.Parse(c.ref(in.IdentityID))
	emailID, err2 := uuid.Parse(c.ref(in.EmailID))
	if err1 != nil {
		return uuid.Nil, invalidProps("no such identity", "identityId"), nil
	}
	if err2 != nil {
		return uuid.Nil, invalidProps("no such email", "emailId"), nil
	}
	var ident *identity
	var row *emailRow
	err := c.tx(a, func(tx pgx.Tx) error {
		ids, err := loadIdentities(c.ctx, tx, a)
		if err != nil {
			return err
		}
		for i := range ids {
			if ids[i].ID == identityID {
				ident = &ids[i]
			}
		}
		rows, err := loadEmails(c.ctx, tx, a.ID, []uuid.UUID{emailID})
		if err != nil {
			return err
		}
		if r, ok := rows[emailID]; ok {
			row = &r
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, nil, err
	}
	if ident == nil {
		return uuid.Nil, invalidProps("no such identity", "identityId"), nil
	}
	if row == nil {
		return uuid.Nil, &SetError{Type: "invalidEmail", Description: "no such email", Properties: []string{"emailId"}}, nil
	}
	// The From address must be the identity's (RFC 8621 §7.5).
	if !strings.EqualFold(row.FromAddr, ident.Email) {
		return uuid.Nil, setErr("forbiddenFrom", "the email's From address is not the identity's"), nil
	}
	mailFrom := ident.Email
	var rcpts []string
	var sendAt *time.Time
	if in.Envelope != nil {
		mailFrom = in.Envelope.MailFrom.Email
		for k, v := range in.Envelope.MailFrom.Parameters {
			switch strings.ToUpper(k) {
			case "HOLDFOR":
				var secs string
				var n json.Number
				if json.Unmarshal(v, &secs) != nil {
					if json.Unmarshal(v, &n) != nil {
						return uuid.Nil, invalidProps("HOLDFOR is a number of seconds", "envelope"), nil
					}
					secs = n.String()
				}
				d, err := strconv.Atoi(secs)
				if err != nil || d < 0 || time.Duration(d)*time.Second > maxDelayedSend {
					return uuid.Nil, invalidProps("HOLDFOR is out of range", "envelope"), nil
				}
				t := s.now().Add(time.Duration(d) * time.Second)
				sendAt = &t
			case "HOLDUNTIL":
				var str string
				if json.Unmarshal(v, &str) != nil {
					return uuid.Nil, invalidProps("HOLDUNTIL is a date", "envelope"), nil
				}
				t, ok := parseUTCDate(str)
				if !ok || t.Sub(s.now()) > maxDelayedSend {
					return uuid.Nil, invalidProps("HOLDUNTIL is out of range", "envelope"), nil
				}
				sendAt = &t
			default:
				return uuid.Nil, invalidProps("unsupported MAIL FROM parameter "+k, "envelope"), nil
			}
		}
		for _, r := range in.Envelope.RcptTo {
			if len(r.Parameters) > 0 {
				return uuid.Nil, invalidProps("RCPT TO parameters are not supported", "envelope"), nil
			}
			rcpts = append(rcpts, r.Email)
		}
	} else {
		for _, list := range [][]mailmime.Address{row.To, row.Cc, row.Bcc} {
			for _, addr := range list {
				rcpts = append(rcpts, addr.Email)
			}
		}
	}
	if len(rcpts) == 0 {
		return uuid.Nil, setErr("noRecipients", "the email has no recipients"), nil
	}
	res, err := s.sender.Submit(c.ctx, c.id, outbound.SubmitInput{
		MailboxID: a.ID, MessageID: emailID, IdentityID: &identityID, MailFrom: mailFrom, Recipients: rcpts, SendAt: sendAt,
	})
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) {
			typ := map[string]string{
				"sender_not_allowed": "forbiddenMailFrom", "invalid_sender": "forbiddenMailFrom",
				"invalid_recipient": "invalidRecipients", "no_recipients": "noRecipients",
				"too_many_recipients": "tooManyRecipients", "message_too_large": "tooLarge",
				"all_recipients_suppressed": "forbiddenToSend", "daily_send_limit_reached": "forbiddenToSend",
				"domain_not_ready": "forbiddenToSend", "no_sending_relay": "forbiddenToSend",
				"not_found": "invalidEmail",
			}[ae.Code]
			if typ == "" {
				typ = "forbiddenToSend"
			}
			return uuid.Nil, &SetError{Type: typ, Description: ae.Message}, nil
		}
		return uuid.Nil, nil, err
	}
	return res.Job.ID, nil, nil
}
