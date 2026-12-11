package jmap

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// emailFilter is an Email/query filter condition (RFC 8621 §4.4.1).
type emailFilter struct {
	InMailbox               *string  `json:"inMailbox"`
	InMailboxOtherThan      []string `json:"inMailboxOtherThan"`
	Before                  *string  `json:"before"`
	After                   *string  `json:"after"`
	MinSize                 *int64   `json:"minSize"`
	MaxSize                 *int64   `json:"maxSize"`
	AllInThreadHaveKeyword  *string  `json:"allInThreadHaveKeyword"`
	SomeInThreadHaveKeyword *string  `json:"someInThreadHaveKeyword"`
	NoneInThreadHaveKeyword *string  `json:"noneInThreadHaveKeyword"`
	HasKeyword              *string  `json:"hasKeyword"`
	NotKeyword              *string  `json:"notKeyword"`
	HasAttachment           *bool    `json:"hasAttachment"`
	Text                    *string  `json:"text"`
	From                    *string  `json:"from"`
	To                      *string  `json:"to"`
	Cc                      *string  `json:"cc"`
	Bcc                     *string  `json:"bcc"`
	Subject                 *string  `json:"subject"`
	Body                    *string  `json:"body"`
	Header                  []string `json:"header"`
}

// sqlArgs collects query parameters; $1 is always the account.
type sqlArgs struct{ list []any }

func (b *sqlArgs) add(v any) string {
	b.list = append(b.list, v)
	return fmt.Sprintf("$%d", len(b.list))
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// compileFilter turns a filter into a SQL condition on messages m.
func compileFilter(raw json.RawMessage, b *sqlArgs) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "TRUE", nil
	}
	if t, ok := isOperator(raw); ok {
		var parts []string
		for _, sub := range t.Conditions {
			s, err := compileFilter(sub, b)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		switch t.Operator {
		case "AND":
			if len(parts) == 0 {
				return "TRUE", nil
			}
			return "(" + strings.Join(parts, " AND ") + ")", nil
		case "OR":
			if len(parts) == 0 {
				return "FALSE", nil
			}
			return "(" + strings.Join(parts, " OR ") + ")", nil
		case "NOT":
			if len(parts) == 0 {
				return "TRUE", nil
			}
			return "NOT (" + strings.Join(parts, " OR ") + ")", nil
		}
		return "", methodErr(errUnsupportedFilter, "unknown operator %q", t.Operator)
	}
	var f emailFilter
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return "", methodErr(errUnsupportedFilter, "%v", err)
	}
	var conds []string
	id := func(s string) (uuid.UUID, error) {
		u, err := uuid.Parse(s)
		if err != nil {
			return u, methodErr(errInvalidArguments, "%q is not a mailbox id", s)
		}
		return u, nil
	}
	if f.InMailbox != nil {
		u, err := id(*f.InMailbox)
		if err != nil {
			// An id that cannot exist matches nothing.
			conds = append(conds, "FALSE")
		} else {
			conds = append(conds, "m.folder_id = "+b.add(u))
		}
	}
	if f.InMailboxOtherThan != nil {
		var ids []uuid.UUID
		for _, s := range f.InMailboxOtherThan {
			if u, err := uuid.Parse(s); err == nil {
				ids = append(ids, u)
			}
		}
		conds = append(conds, "m.folder_id <> ALL ("+b.add(ids)+"::uuid[])")
	}
	date := func(s *string, op string) error {
		if s == nil {
			return nil
		}
		t, ok := parseUTCDate(*s)
		if !ok {
			return methodErr(errInvalidArguments, "%q is not a date", *s)
		}
		conds = append(conds, "m.received_at "+op+" "+b.add(t))
		return nil
	}
	if err := date(f.Before, "<"); err != nil {
		return "", err
	}
	if err := date(f.After, ">="); err != nil {
		return "", err
	}
	if f.MinSize != nil {
		conds = append(conds, "m.size >= "+b.add(*f.MinSize))
	}
	if f.MaxSize != nil {
		conds = append(conds, "m.size < "+b.add(*f.MaxSize))
	}
	kw := func(k *string) string { return b.add(strings.ToLower(*k)) }
	if f.AllInThreadHaveKeyword != nil {
		conds = append(conds, "NOT EXISTS (SELECT 1 FROM messages t WHERE t.thread_id = m.thread_id AND NOT ("+kw(f.AllInThreadHaveKeyword)+" = ANY (t.keywords)))")
	}
	if f.SomeInThreadHaveKeyword != nil {
		conds = append(conds, "EXISTS (SELECT 1 FROM messages t WHERE t.thread_id = m.thread_id AND "+kw(f.SomeInThreadHaveKeyword)+" = ANY (t.keywords))")
	}
	if f.NoneInThreadHaveKeyword != nil {
		conds = append(conds, "NOT EXISTS (SELECT 1 FROM messages t WHERE t.thread_id = m.thread_id AND "+kw(f.NoneInThreadHaveKeyword)+" = ANY (t.keywords))")
	}
	if f.HasKeyword != nil {
		conds = append(conds, kw(f.HasKeyword)+" = ANY (m.keywords)")
	}
	if f.NotKeyword != nil {
		conds = append(conds, "NOT ("+kw(f.NotKeyword)+" = ANY (m.keywords))")
	}
	if f.HasAttachment != nil {
		conds = append(conds, "m.has_attachment = "+b.add(*f.HasAttachment))
	}
	fullText := func(s string) {
		if q := mailmime.SearchQuery(s); q != "" {
			conds = append(conds, "m.search_tsv @@ to_tsquery('simple', "+b.add(q)+")")
		}
	}
	if f.Text != nil {
		fullText(*f.Text)
	}
	if f.Body != nil {
		fullText(*f.Body)
	}
	like := func(s string) string { return b.add("%" + likeEscape(s) + "%") }
	if f.From != nil {
		p := like(*f.From)
		conds = append(conds, "(m.from_addr ILIKE "+p+" OR m.from_name ILIKE "+p+")")
	}
	if f.To != nil {
		conds = append(conds, "m.to_addrs::text ILIKE "+like(*f.To))
	}
	if f.Cc != nil {
		conds = append(conds, "m.cc_addrs::text ILIKE "+like(*f.Cc))
	}
	if f.Bcc != nil {
		conds = append(conds, "m.bcc_addrs::text ILIKE "+like(*f.Bcc))
	}
	if f.Subject != nil {
		conds = append(conds, "m.subject ILIKE "+like(*f.Subject))
	}
	if f.Header != nil {
		if len(f.Header) == 0 || len(f.Header) > 2 {
			return "", methodErr(errInvalidArguments, "header is [name] or [name, value]")
		}
		// Header fields that are stored; others cannot be searched.
		col := map[string]string{"subject": "m.subject", "from": "m.from_addr || ' ' || m.from_name",
			"to": "m.to_addrs::text", "cc": "m.cc_addrs::text", "message-id": "m.message_id_hdr",
			"in-reply-to": "array_to_string(m.in_reply_to, ' ')", "references": "array_to_string(m.references_hdr, ' ')"}[strings.ToLower(f.Header[0])]
		if col == "" {
			return "", methodErr(errUnsupportedFilter, "cannot search the %s header", f.Header[0])
		}
		if len(f.Header) == 1 {
			conds = append(conds, "("+col+") <> ''")
		} else {
			conds = append(conds, "("+col+") ILIKE "+like(f.Header[1]))
		}
	}
	if len(conds) == 0 {
		return "TRUE", nil
	}
	return "(" + strings.Join(conds, " AND ") + ")", nil
}

// compileSort turns comparators into an ORDER BY list. The id breaks ties
// in the direction of the last comparator, so the indexes on
// (folder, received_at, id) serve the usual order.
func compileSort(list []comparator, b *sqlArgs) (string, error) {
	if len(list) == 0 {
		return "m.received_at DESC, m.id DESC", nil
	}
	var out []string
	dir := "DESC"
	for _, c := range list {
		var expr string
		switch c.Property {
		case "receivedAt":
			expr = "m.received_at"
		case "sentAt":
			expr = "coalesce(m.sent_at, m.received_at)"
		case "size":
			expr = "m.size"
		case "from":
			expr = "lower(coalesce(nullif(m.from_name, ''), m.from_addr))"
		case "to":
			expr = "lower(coalesce(nullif(m.to_addrs->0->>'name', ''), m.to_addrs->0->>'email', ''))"
		case "subject":
			expr = "lower(m.subject)"
		case "hasKeyword":
			if c.Keyword == "" {
				return "", methodErr(errInvalidArguments, "hasKeyword needs a keyword")
			}
			expr = "(" + b.add(strings.ToLower(c.Keyword)) + " = ANY (m.keywords))"
		default:
			return "", methodErr(errUnsupportedSort, "cannot sort by %q", c.Property)
		}
		dir = "DESC"
		if c.ascending() {
			dir = "ASC"
		}
		out = append(out, expr+" "+dir)
	}
	return strings.Join(out, ", ") + ", m.id " + dir, nil
}

// emailSearch is a compiled Email/query.
type emailSearch struct {
	where    string
	order    string
	args     []any
	collapse bool

	// The two shapes nearly every client sends have quicker paths in a
	// large mailbox. folderOnly: the filter is just inMailbox, whose count
	// is kept in folder_counts. text: a text search, maybe in one folder,
	// run by search_message_ids (newest first only) and counted by
	// search_message_count, which can use the text index under row-level
	// security (migration 00016).
	mailbox     uuid.UUID
	folderOnly  *uuid.UUID
	text        string
	textFolder  *uuid.UUID
	newestFirst bool
}

func compileQuery(mailbox uuid.UUID, filter json.RawMessage, sort []comparator, collapse bool) (*emailSearch, error) {
	b := &sqlArgs{}
	b.add(mailbox)
	where, err := compileFilter(filter, b)
	if err != nil {
		return nil, err
	}
	order, err := compileSort(sort, b)
	if err != nil {
		return nil, err
	}
	q := &emailSearch{where: "m.mailbox_id = $1 AND " + where, order: order, args: b.list, collapse: collapse, mailbox: mailbox}
	q.newestFirst = len(sort) == 0 || (len(sort) == 1 && sort[0].Property == "receivedAt" && !sort[0].ascending())
	q.shape(filter)
	return q, nil
}

// shape notes whether the filter is one of the shapes with a quick path.
func (q *emailSearch) shape(filter json.RawMessage) {
	if _, ok := isOperator(filter); ok || len(filter) == 0 {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(filter, &fields) != nil {
		return
	}
	var folder *uuid.UUID
	if raw, ok := fields["inMailbox"]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return
		}
		u, err := uuid.Parse(s)
		if err != nil {
			return
		}
		folder = &u
		delete(fields, "inMailbox")
	}
	switch {
	case len(fields) == 0 && folder != nil:
		q.folderOnly = folder
	case len(fields) == 1 && fields["text"] != nil:
		var text string
		if json.Unmarshal(fields["text"], &text) != nil {
			return
		}
		if t := mailmime.SearchQuery(text); t != "" {
			q.text, q.textFolder = t, folder
		}
	}
}

func (q *emailSearch) total(ctx context.Context, tx pgx.Tx) (int, error) {
	var n int
	switch {
	case q.folderOnly != nil:
		col := "c.total"
		if q.collapse {
			col = "c.threads"
		}
		err := tx.QueryRow(ctx, "SELECT coalesce((SELECT "+col+" FROM folder_counts c JOIN folders f ON f.id = c.folder_id WHERE c.folder_id = $1 AND f.mailbox_id = $2), 0)",
			*q.folderOnly, q.mailbox).Scan(&n)
		return n, err
	case q.text != "":
		err := tx.QueryRow(ctx, "SELECT search_message_count($1, $2, to_tsquery('simple', $3), $4)", q.mailbox, q.textFolder, q.text, q.collapse).Scan(&n)
		return n, err
	}
	expr := "count(*)"
	if q.collapse {
		expr = "count(DISTINCT m.thread_id)"
	}
	err := tx.QueryRow(ctx, "SELECT "+expr+" FROM messages m WHERE "+q.where, q.args...).Scan(&n)
	return n, err
}

// page reads limit results from offset, in the query's order: ids and
// their threads.
func (q *emailSearch) page(ctx context.Context, tx pgx.Tx, limit, offset int) (pgx.Rows, error) {
	if q.text != "" && q.newestFirst {
		return tx.Query(ctx, "SELECT id, thread_id FROM search_message_ids($1, $2, to_tsquery('simple', $3), $4, $5)",
			q.mailbox, q.textFolder, q.text, limit, offset)
	}
	return tx.Query(ctx, fmt.Sprintf("SELECT m.id, m.thread_id FROM messages m WHERE %s ORDER BY %s LIMIT %d OFFSET %d",
		q.where, q.order, limit, offset), q.args...)
}

// ids returns the first need results (all when need < 0, up to cap).
func (q *emailSearch) ids(ctx context.Context, tx pgx.Tx, need, limitCap int) ([]string, error) {
	if need < 0 {
		need = limitCap
	}
	if !q.collapse {
		rows, err := q.page(ctx, tx, need, 0)
		if err != nil {
			return nil, err
		}
		out := []string{}
		for rows.Next() {
			var id, th uuid.UUID
			if err := rows.Scan(&id, &th); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, id.String())
		}
		return out, rows.Err()
	}
	// One email per thread: the first in sort order. Read in chunks until
	// enough threads are seen.
	out := []string{}
	seen := map[uuid.UUID]bool{}
	chunk := max(256, need*2)
	for offset := 0; len(out) < need; offset += chunk {
		rows, err := q.page(ctx, tx, chunk, offset)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			n++
			var id, th uuid.UUID
			if err := rows.Scan(&id, &th); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[th] && len(out) < need {
				seen[th] = true
				out = append(out, id.String())
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if n < chunk {
			break
		}
		chunk *= 2
	}
	return out, nil
}

// maxQueryResults bounds anchored queries and queryChanges.
const maxQueryResults = 200_000

func (s *Server) emailQuery(c *call) (any, error) {
	var args queryArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	q, err := compileQuery(a.ID, args.Filter, args.Sort, args.CollapseThreads)
	if err != nil {
		return nil, err
	}
	limit := maxQueryLimit
	if args.Limit != nil {
		if *args.Limit < 0 {
			return nil, methodErr(errInvalidArguments, "limit must not be negative")
		}
		limit = min(limit, *args.Limit)
	}
	collapse := args.CollapseThreads
	resp := queryResponse{AccountID: a.ID.String(), CanCalculateChanges: true, IDs: []string{}, CollapseThreads: &collapse}
	if args.Limit == nil || *args.Limit > maxQueryLimit {
		resp.Limit = &limit
	}
	err = c.tx(a, func(tx pgx.Tx) error {
		var err error
		if resp.QueryState, err = currentState(c.ctx, tx, a.ID, "Email"); err != nil {
			return err
		}
		total := -1
		if args.CalculateTotal || (args.Anchor == nil && args.Position < 0) {
			if total, err = q.total(c.ctx, tx); err != nil {
				return err
			}
		}
		if args.CalculateTotal {
			resp.Total = &total
		}
		var ids []string
		pos := args.Position
		if args.Anchor != nil {
			if ids, err = q.ids(c.ctx, tx, -1, maxQueryResults); err != nil {
				return err
			}
			idx := -1
			for i, id := range ids {
				if id == *args.Anchor {
					idx = i
					break
				}
			}
			if idx < 0 {
				return methodErr(errAnchorNotFound, "the anchor is not in the results")
			}
			pos = max(idx+args.AnchorOffset, 0)
		} else {
			if pos < 0 {
				pos = max(total+pos, 0)
			}
			if ids, err = q.ids(c.ctx, tx, pos+limit, maxQueryResults); err != nil {
				return err
			}
		}
		resp.Position = pos
		if pos < len(ids) {
			resp.IDs = ids[pos:min(len(ids), pos+limit)]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *Server) emailQueryChanges(c *call) (any, error) {
	var args queryChangesArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	q, err := compileQuery(a.ID, args.Filter, args.Sort, args.CollapseThreads)
	if err != nil {
		return nil, err
	}
	var resp queryChangesResponse
	err = c.tx(a, func(tx pgx.Tx) error {
		cs, err := changes(c.ctx, tx, a.ID, "Email", args.SinceQueryState, maxChanges)
		if err != nil {
			return err
		}
		if cs.HasMoreChanges {
			return methodErr("tooManyChanges", "too many changes; query again")
		}
		affected := append(append(append([]string{}, cs.Created...), cs.Updated...), cs.Destroyed...)
		if args.CollapseThreads && len(affected) > 0 {
			// A change to one email can change which email stands for its
			// thread: every email of an affected thread may move.
			ts, err := changes(c.ctx, tx, a.ID, "Thread", threadStateAt(c.ctx, tx, a.ID, args.SinceQueryState), maxChanges)
			if err != nil {
				return err
			}
			var threadIDs []uuid.UUID
			for _, t := range append(ts.Created, ts.Updated...) {
				threadIDs = append(threadIDs, uuid.MustParse(t))
			}
			rows, err := tx.Query(c.ctx, `SELECT id FROM messages WHERE mailbox_id = $1 AND (thread_id = ANY ($2)
				OR thread_id IN (SELECT thread_id FROM messages WHERE id = ANY ($3::uuid[])))`, a.ID, threadIDs, affected)
			if err != nil {
				return err
			}
			more, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			have := set(affected)
			for _, id := range more {
				if !have[id.String()] {
					have[id.String()] = true
					affected = append(affected, id.String())
				}
			}
		}
		if args.MaxChanges != nil && len(affected) > *args.MaxChanges {
			return methodErr("tooManyChanges", "more than %d changes", *args.MaxChanges)
		}
		current, err := q.ids(c.ctx, tx, -1, maxQueryResults)
		if err != nil {
			return err
		}
		if len(current) >= maxQueryResults {
			return methodErr(errCannotCalculateChanges, "too many results")
		}
		resp = diffQuery(current, affected, args)
		resp.NewQueryState = cs.NewState
		return nil
	})
	if err != nil {
		return nil, err
	}
	resp.AccountID, resp.OldQueryState = a.ID.String(), args.SinceQueryState
	return resp, nil
}

// threadStateAt finds the Thread state as of an Email state: every email
// change is logged together with its thread changes, so the last thread
// change at or before that modseq is the state.
func threadStateAt(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, emailState string) string {
	n, ok := parseState(emailState)
	if !ok {
		return emailState
	}
	var m int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(modseq), 0) FROM jmap_changes WHERE mailbox_id = $1 AND type = 'Thread' AND modseq <= $2`,
		mailbox, n).Scan(&m); err != nil || m == 0 {
		// The thread changes may have been pruned: use the email state,
		// which is never older than the thread state it goes with.
		return emailState
	}
	return fmt.Sprint(m)
}

// searchTerms collects the words a filter searches for, for snippets.
func searchTerms(raw json.RawMessage) (text []string, subject []string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if t, ok := isOperator(raw); ok {
		if t.Operator == "NOT" {
			return nil, nil
		}
		for _, sub := range t.Conditions {
			a, b := searchTerms(sub)
			text, subject = append(text, a...), append(subject, b...)
		}
		return text, subject
	}
	var f emailFilter
	if json.Unmarshal(raw, &f) != nil {
		return nil, nil
	}
	for _, p := range []*string{f.Text, f.Body} {
		if p != nil {
			text = append(text, strings.Fields(*p)...)
		}
	}
	if f.Subject != nil {
		subject = append(subject, *f.Subject)
	}
	return text, subject
}

// highlight escapes s and marks every occurrence of the terms.
func highlight(s string, terms []string) (string, bool) {
	var pats []string
	for _, t := range terms {
		if t = strings.TrimSpace(t); t != "" {
			pats = append(pats, regexp.QuoteMeta(t))
		}
	}
	if len(pats) == 0 {
		return html.EscapeString(s), false
	}
	re := regexp.MustCompile("(?i)" + strings.Join(pats, "|"))
	locs := re.FindAllStringIndex(s, -1)
	if locs == nil {
		return html.EscapeString(s), false
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		b.WriteString(html.EscapeString(s[last:l[0]]))
		b.WriteString("<mark>" + html.EscapeString(s[l[0]:l[1]]) + "</mark>")
		last = l[1]
	}
	b.WriteString(html.EscapeString(s[last:]))
	return b.String(), true
}

func (s *Server) snippetGet(c *call) (any, error) {
	var args struct {
		AccountID string          `json:"accountId"`
		Filter    json.RawMessage `json:"filter"`
		EmailIDs  []string        `json:"emailIds"`
	}
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if len(args.EmailIDs) > maxObjectsInGet {
		return nil, methodErr(errRequestTooLarge, "at most %d ids", maxObjectsInGet)
	}
	text, subj := searchTerms(args.Filter)
	var ids []uuid.UUID
	for _, raw := range args.EmailIDs {
		if id, err := uuid.Parse(c.ref(raw)); err == nil {
			ids = append(ids, id)
		}
	}
	var rows map[uuid.UUID]emailRow
	err = c.tx(a, func(tx pgx.Tx) (err error) {
		rows, err = loadEmails(c.ctx, tx, a.ID, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	list := []any{}
	notFound := []string{}
	for _, raw := range args.EmailIDs {
		id, perr := uuid.Parse(c.ref(raw))
		r, ok := rows[id]
		if perr != nil || !ok {
			notFound = append(notFound, raw)
			continue
		}
		snip := map[string]any{"emailId": raw, "subject": nil, "preview": nil}
		if h, ok := highlight(r.Subject, append(append([]string{}, text...), subj...)); ok {
			snip["subject"] = h
		}
		if h, ok := highlight(r.Preview, text); ok {
			snip["preview"] = h
		}
		list = append(list, snip)
	}
	return map[string]any{"accountId": a.ID.String(), "list": list, "notFound": notFound}, nil
}
