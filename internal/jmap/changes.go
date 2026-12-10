package jmap

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Types with a state string, and the jmap_state column holding it.
var stateColumns = map[string]string{
	"Mailbox":          "mailbox_state",
	"Email":            "email_state",
	"Thread":           "thread_state",
	"Identity":         "identity_state",
	"EmailSubmission":  "submission_state",
	"VacationResponse": "vacation_state",
}

// accountState is an account's row in jmap_state.
type accountState struct {
	modseq int64
	types  map[string]int64
	// min is, per type, the newest change pruned: states below it cannot
	// be caught up.
	min map[string]int64
}

func (st accountState) of(typ string) string { return strconv.FormatInt(st.types[typ], 10) }

func loadState(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID) (accountState, error) {
	st := accountState{types: map[string]int64{}}
	var mb, em, th, id, sub, vac int64
	err := tx.QueryRow(ctx, `SELECT modseq, min_modseqs, mailbox_state, email_state, thread_state, identity_state, submission_state, vacation_state
		FROM jmap_state WHERE mailbox_id = $1`, mailbox).Scan(&st.modseq, &st.min, &mb, &em, &th, &id, &sub, &vac)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	st.types["Mailbox"], st.types["Email"], st.types["Thread"] = mb, em, th
	st.types["Identity"], st.types["EmailSubmission"], st.types["VacationResponse"] = id, sub, vac
	return st, err
}

// stateOf returns the state string of every type in an account, for push.
func (s *Server) stateOf(ctx context.Context, tenantID, mailbox uuid.UUID) (map[string]string, error) {
	out := map[string]string{}
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		st, err := loadState(ctx, tx, mailbox)
		for typ := range stateColumns {
			out[typ] = st.of(typ)
		}
		return err
	})
	return out, err
}

// changeSet is the answer to a /changes call.
type changeSet struct {
	AccountID      string   `json:"accountId"`
	OldState       string   `json:"oldState"`
	NewState       string   `json:"newState"`
	HasMoreChanges bool     `json:"hasMoreChanges"`
	Created        []string `json:"created"`
	Updated        []string `json:"updated"`
	Destroyed      []string `json:"destroyed"`
	// countsOnly is true when every update only changed message counts
	// (Mailbox/changes reports updatedProperties then).
	countsOnly bool
}

type changesArgs struct {
	AccountID  string `json:"accountId"`
	SinceState string `json:"sinceState"`
	MaxChanges *int   `json:"maxChanges"`
}

func (a changesArgs) limit() (int, error) {
	if a.MaxChanges == nil {
		return maxChanges, nil
	}
	if *a.MaxChanges <= 0 {
		return 0, methodErr(errInvalidArguments, "maxChanges must be positive")
	}
	return min(*a.MaxChanges, maxChanges), nil
}

// parseState reads a state string given by a client.
func parseState(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n >= 0
}

// changes lists what changed in objects of typ since a state.
func changes(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, typ, since string, limit int) (*changeSet, error) {
	st, err := loadState(ctx, tx, mailbox)
	if err != nil {
		return nil, err
	}
	from, ok := parseState(since)
	current := st.types[typ]
	if !ok || from > current {
		return nil, methodErr(errCannotCalculateChanges, "unknown state")
	}
	// Changes older than the oldest kept row are gone; a state of the type
	// that is still current needs none of them.
	if from < st.min[typ] && from != current {
		return nil, methodErr(errCannotCalculateChanges, "state too old; fetch everything again")
	}
	out := &changeSet{AccountID: mailbox.String(), OldState: since, NewState: strconv.FormatInt(current, 10),
		Created: []string{}, Updated: []string{}, Destroyed: []string{}, countsOnly: true}
	if from == current {
		return out, nil
	}

	type obj struct {
		first, last byte
		countsOnly  bool
	}
	objs := map[uuid.UUID]*obj{}
	var order []uuid.UUID
	rows, err := tx.Query(ctx, `SELECT modseq, object_id, change, counts_only FROM jmap_changes
		WHERE mailbox_id = $1 AND type = $2 AND modseq > $3 ORDER BY modseq`, mailbox, typ, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		var (
			modseq int64
			id     uuid.UUID
			change string
			counts bool
		)
		if err := rows.Scan(&modseq, &id, &change, &counts); err != nil {
			return nil, err
		}
		o, seen := objs[id]
		if !seen {
			// Stop between two modseqs once the next object would go over.
			if len(order) >= limit {
				out.HasMoreChanges = true
				break
			}
			o = &obj{first: change[0], countsOnly: true}
			objs[id] = o
			order = append(order, id)
		}
		o.last = change[0]
		o.countsOnly = o.countsOnly && counts
		last = modseq
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out.HasMoreChanges {
		out.NewState = strconv.FormatInt(last, 10)
	}
	for _, id := range order {
		o := objs[id]
		switch {
		case o.first == 'c' && o.last == 'd':
			// Created and destroyed in between: the client never saw it.
		case o.first == 'c':
			out.Created = append(out.Created, id.String())
		case o.last == 'd':
			out.Destroyed = append(out.Destroyed, id.String())
		default:
			out.Updated = append(out.Updated, id.String())
			out.countsOnly = out.countsOnly && o.countsOnly
		}
	}
	return out, nil
}

// standardChanges implements Foo/changes for a type.
func (s *Server) standardChanges(c *call, typ string) (*changeSet, error) {
	var args changesArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	limit, err := args.limit()
	if err != nil {
		return nil, err
	}
	var out *changeSet
	err = c.tx(a, func(tx pgx.Tx) error {
		out, err = changes(c.ctx, tx, a.ID, typ, args.SinceState, limit)
		return err
	})
	return out, err
}

// currentState reads one type's state string in a transaction.
func currentState(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, typ string) (string, error) {
	st, err := loadState(ctx, tx, mailbox)
	return st.of(typ), err
}

// ChangeRetention is how long change rows are kept; clients that were away
// longer get cannotCalculateChanges and resync.
const ChangeRetention = 30 * 24 * time.Hour

// PruneChanges deletes change rows older than the retention and records
// the oldest state each account can still calculate changes from.
func (s *Server) PruneChanges(ctx context.Context) (int64, error) {
	var n int64
	err := s.store.Pool().QueryRow(ctx, `WITH gone AS (
			DELETE FROM jmap_changes WHERE created_at < $1 RETURNING mailbox_id, type, modseq
		), floor AS (
			SELECT mailbox_id, type, max(modseq) AS m, count(*) AS n FROM gone GROUP BY mailbox_id, type
		), floors AS (
			SELECT mailbox_id, jsonb_object_agg(type, m) AS m FROM floor GROUP BY mailbox_id
		), moved AS (
			-- Rows are pruned oldest first, so a new floor is above the old one.
			UPDATE jmap_state s SET min_modseqs = s.min_modseqs || f.m FROM floors f WHERE s.mailbox_id = f.mailbox_id
		)
		SELECT coalesce(sum(n), 0)::bigint FROM floor`, s.now().Add(-ChangeRetention)).Scan(&n)
	return n, err
}

// UploadRetention is how long an upload that no email uses is kept.
const UploadRetention = 24 * time.Hour

// PruneUploads drops expired uploads and their blob references.
func (s *Server) PruneUploads(ctx context.Context) (int64, error) {
	var n int64
	err := s.store.Pool().QueryRow(ctx, `WITH gone AS (
			DELETE FROM jmap_uploads WHERE created_at < $1 RETURNING blob_id
		), released AS (
			UPDATE blobs b SET ref_count = greatest(b.ref_count - x.n, 0)
			FROM (SELECT blob_id, count(*) AS n FROM gone GROUP BY blob_id) x WHERE b.id = x.blob_id
		)
		SELECT count(*) FROM gone`, s.now().Add(-UploadRetention)).Scan(&n)
	return n, err
}

// Maintain prunes the change log and expired uploads every hour until ctx
// ends.
func (s *Server) Maintain(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := s.PruneChanges(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "jmap: prune changes", "error", err)
		} else if n > 0 {
			s.logger.InfoContext(ctx, "jmap: pruned old changes", "count", n)
		}
		if _, err := s.PruneUploads(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "jmap: prune uploads", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
