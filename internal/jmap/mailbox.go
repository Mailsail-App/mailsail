package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
)

// getArgs are the arguments of a standard /get call.
type getArgs struct {
	AccountID  string    `json:"accountId"`
	IDs        *[]string `json:"ids"`
	Properties *[]string `json:"properties"`
}

// getResponse is the answer to a standard /get call.
type getResponse struct {
	AccountID string   `json:"accountId"`
	State     string   `json:"state"`
	List      []any    `json:"list"`
	NotFound  []string `json:"notFound"`
}

// wanted decides which properties of an object to return.
func wanted(props *[]string, defaults []string, known map[string]bool) (map[string]bool, error) {
	out := map[string]bool{"id": true}
	list := defaults
	if props != nil {
		list = *props
	}
	for _, p := range list {
		if !known[p] && !strings.HasPrefix(p, "header:") {
			return nil, methodErr(errInvalidArguments, "unknown property %q", p)
		}
		out[p] = true
	}
	return out, nil
}

func pick(obj map[string]any, want map[string]bool) map[string]any {
	out := make(map[string]any, len(want))
	for k := range want {
		if v, ok := obj[k]; ok {
			out[k] = v
		}
	}
	return out
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[s] = true
	}
	return m
}

var mailboxProps = []string{"id", "name", "parentId", "role", "sortOrder", "totalEmails", "unreadEmails",
	"totalThreads", "unreadThreads", "myRights", "isSubscribed"}

// folder is a Mailbox with its counts.
type folder struct {
	ID        uuid.UUID
	ParentID  *uuid.UUID
	Name      string
	Role      *string
	SortOrder int32
	Total     int64
	Unread    int64
	Threads   int64
	UnreadThr int64
}

func loadFolders(ctx context.Context, tx pgx.Tx, a *Account) ([]folder, error) {
	q := dbgen.New(tx)
	rows, err := tx.Query(ctx, `SELECT f.id, f.parent_id, f.name, f.role, f.sort_order,
			coalesce(c.total, 0), coalesce(c.unread, 0), coalesce(c.threads, 0), coalesce(c.unread_threads, 0)
		FROM folders f LEFT JOIN (
			SELECT folder_id, count(*) AS total,
			       count(*) FILTER (WHERE NOT ('$seen' = ANY (keywords))) AS unread,
			       count(DISTINCT thread_id) AS threads,
			       count(DISTINCT thread_id) FILTER (WHERE NOT ('$seen' = ANY (keywords))) AS unread_threads
			FROM messages WHERE mailbox_id = $1 GROUP BY folder_id
		) c ON c.folder_id = f.id
		WHERE f.mailbox_id = $1 ORDER BY f.sort_order, f.name`, a.ID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (folder, error) {
		var f folder
		err := r.Scan(&f.ID, &f.ParentID, &f.Name, &f.Role, &f.SortOrder, &f.Total, &f.Unread, &f.Threads, &f.UnreadThr)
		return f, err
	})
	if err != nil {
		return nil, err
	}
	hasInbox := false
	for _, f := range out {
		if f.Role != nil && *f.Role == folders.Inbox {
			hasInbox = true
		}
	}
	if !hasInbox {
		// A mailbox that never received mail has no folders yet.
		if err := folders.Ensure(ctx, q, a.TenantID, a.ID); err != nil {
			return nil, err
		}
		return loadFolders(ctx, tx, a)
	}
	return out, nil
}

func (f folder) json(a *Account) map[string]any {
	var parent, role any
	if f.ParentID != nil {
		parent = f.ParentID.String()
	}
	if f.Role != nil {
		role = *f.Role
	}
	w := !a.ReadOnly()
	isRole := f.Role != nil
	return map[string]any{
		"id": f.ID.String(), "name": f.Name, "parentId": parent, "role": role, "sortOrder": f.SortOrder,
		"totalEmails": f.Total, "unreadEmails": f.Unread, "totalThreads": f.Threads, "unreadThreads": f.UnreadThr,
		"isSubscribed": true,
		"myRights": map[string]bool{
			"mayReadItems": true, "mayAddItems": w, "mayRemoveItems": w, "maySetSeen": w, "maySetKeywords": w,
			"mayCreateChild": w, "mayRename": w && !isRole, "mayDelete": w && !isRole, "maySubmit": w,
		},
	}
}

func (s *Server) mailboxGet(c *call) (any, error) {
	var args getArgs
	if err := c.decode(&args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	want, err := wanted(args.Properties, mailboxProps, set(mailboxProps))
	if err != nil {
		return nil, err
	}
	if args.IDs != nil && len(*args.IDs) > maxObjectsInGet {
		return nil, methodErr(errRequestTooLarge, "at most %d ids", maxObjectsInGet)
	}
	resp := getResponse{AccountID: a.ID.String(), List: []any{}, NotFound: []string{}}
	err = c.tx(a, func(tx pgx.Tx) error {
		all, err := loadFolders(c.ctx, tx, a)
		if err != nil {
			return err
		}
		if resp.State, err = currentState(c.ctx, tx, a.ID, "Mailbox"); err != nil {
			return err
		}
		byID := map[string]folder{}
		for _, f := range all {
			byID[f.ID.String()] = f
		}
		if args.IDs == nil {
			for _, f := range all {
				resp.List = append(resp.List, pick(f.json(a), want))
			}
			return nil
		}
		for _, raw := range *args.IDs {
			id := c.ref(raw)
			if f, ok := byID[id]; ok {
				resp.List = append(resp.List, pick(f.json(a), want))
			} else {
				resp.NotFound = append(resp.NotFound, raw)
			}
		}
		return nil
	})
	return resp, err
}

func (s *Server) mailboxChanges(c *call) (any, error) {
	cs, err := s.standardChanges(c, "Mailbox")
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"accountId": cs.AccountID, "oldState": cs.OldState, "newState": cs.NewState,
		"hasMoreChanges": cs.HasMoreChanges, "created": cs.Created, "updated": cs.Updated, "destroyed": cs.Destroyed,
		"updatedProperties": nil,
	}
	if cs.countsOnly && len(cs.Updated) > 0 {
		out["updatedProperties"] = []string{"totalEmails", "unreadEmails", "totalThreads", "unreadThreads"}
	}
	return out, nil
}

// mailboxFilter is a Mailbox/query filter condition.
type mailboxFilter struct {
	ParentID     *json.RawMessage `json:"parentId"`
	Name         *string          `json:"name"`
	Role         *json.RawMessage `json:"role"`
	HasAnyRole   *bool            `json:"hasAnyRole"`
	IsSubscribed *bool            `json:"isSubscribed"`
}

type queryArgs struct {
	AccountID      string          `json:"accountId"`
	Filter         json.RawMessage `json:"filter"`
	Sort           []comparator    `json:"sort"`
	Position       int             `json:"position"`
	Anchor         *string         `json:"anchor"`
	AnchorOffset   int             `json:"anchorOffset"`
	Limit          *int            `json:"limit"`
	CalculateTotal bool            `json:"calculateTotal"`
	// Email/query.
	CollapseThreads bool `json:"collapseThreads"`
	// Mailbox/query.
	SortAsTree   bool `json:"sortAsTree"`
	FilterAsTree bool `json:"filterAsTree"`
}

type comparator struct {
	Property    string `json:"property"`
	IsAscending *bool  `json:"isAscending"`
	Collation   string `json:"collation"`
	Keyword     string `json:"keyword"`
}

func (c comparator) ascending() bool { return c.IsAscending == nil || *c.IsAscending }

type queryResponse struct {
	AccountID           string   `json:"accountId"`
	QueryState          string   `json:"queryState"`
	CanCalculateChanges bool     `json:"canCalculateChanges"`
	Position            int      `json:"position"`
	IDs                 []string `json:"ids"`
	Total               *int     `json:"total,omitempty"`
	Limit               *int     `json:"limit,omitempty"`
	// collapseThreads is echoed by Email/query.
	CollapseThreads *bool `json:"collapseThreads,omitempty"`
}

// window applies position, anchor and limit to a full result list.
func window(ids []string, args queryArgs) (queryResponse, error) {
	resp := queryResponse{IDs: []string{}}
	pos := args.Position
	if args.Anchor != nil {
		idx := -1
		for i, id := range ids {
			if id == *args.Anchor {
				idx = i
			}
		}
		if idx < 0 {
			return resp, methodErr(errAnchorNotFound, "the anchor is not in the results")
		}
		pos = max(idx+args.AnchorOffset, 0)
	} else if pos < 0 {
		pos = max(len(ids)+pos, 0)
	}
	limit := maxQueryLimit
	if args.Limit != nil {
		if *args.Limit < 0 {
			return resp, methodErr(errInvalidArguments, "limit must not be negative")
		}
		if *args.Limit < limit {
			limit = *args.Limit
		}
	}
	if args.Limit == nil || *args.Limit > maxQueryLimit {
		l := limit
		resp.Limit = &l
	}
	resp.Position = pos
	if pos < len(ids) {
		resp.IDs = ids[pos:min(len(ids), pos+limit)]
	}
	if args.CalculateTotal {
		n := len(ids)
		resp.Total = &n
	}
	return resp, nil
}

// filterTree is a filter that may be an operator (AND/OR/NOT) over
// conditions.
type filterTree struct {
	Operator   string            `json:"operator"`
	Conditions []json.RawMessage `json:"conditions"`
}

func isOperator(raw json.RawMessage) (*filterTree, bool) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return nil, false
	}
	if _, ok := probe["operator"]; !ok {
		return nil, false
	}
	var t filterTree
	if json.Unmarshal(raw, &t) != nil {
		return nil, false
	}
	return &t, true
}

func evalFilter(raw json.RawMessage, cond func(json.RawMessage) (bool, error)) (bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return true, nil
	}
	t, ok := isOperator(raw)
	if !ok {
		return cond(raw)
	}
	switch t.Operator {
	case "AND", "OR", "NOT":
	default:
		return false, methodErr(errUnsupportedFilter, "unknown operator %q", t.Operator)
	}
	any := false
	all := true
	for _, sub := range t.Conditions {
		v, err := evalFilter(sub, cond)
		if err != nil {
			return false, err
		}
		any = any || v
		all = all && v
	}
	switch t.Operator {
	case "AND":
		return all, nil
	case "OR":
		return any, nil
	}
	return !any, nil
}

// mailboxQueryIDs runs a Mailbox/query and returns every matching id.
func mailboxQueryIDs(all []folder, args queryArgs) ([]string, error) {
	var out []folder
	for _, f := range all {
		ok, err := evalFilter(args.Filter, func(raw json.RawMessage) (bool, error) {
			var mf mailboxFilter
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&mf); err != nil {
				return false, methodErr(errUnsupportedFilter, "%v", err)
			}
			if mf.ParentID != nil {
				var p *string
				_ = json.Unmarshal(*mf.ParentID, &p)
				if (p == nil) != (f.ParentID == nil) || (p != nil && f.ParentID.String() != *p) {
					return false, nil
				}
			}
			if mf.Name != nil && !strings.Contains(strings.ToLower(f.Name), strings.ToLower(*mf.Name)) {
				return false, nil
			}
			if mf.Role != nil {
				var r *string
				_ = json.Unmarshal(*mf.Role, &r)
				if (r == nil) != (f.Role == nil) || (r != nil && *f.Role != *r) {
					return false, nil
				}
			}
			if mf.HasAnyRole != nil && *mf.HasAnyRole != (f.Role != nil) {
				return false, nil
			}
			if mf.IsSubscribed != nil && !*mf.IsSubscribed {
				return false, nil
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, f)
		}
	}
	for _, cmp := range args.Sort {
		if cmp.Property != "name" && cmp.Property != "sortOrder" {
			return nil, methodErr(errUnsupportedSort, "cannot sort by %q", cmp.Property)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		for _, cmp := range args.Sort {
			var less, greater bool
			switch cmp.Property {
			case "name":
				less, greater = out[i].Name < out[j].Name, out[i].Name > out[j].Name
			case "sortOrder":
				less, greater = out[i].SortOrder < out[j].SortOrder, out[i].SortOrder > out[j].SortOrder
			}
			if !cmp.ascending() {
				less, greater = greater, less
			}
			if less || greater {
				return less
			}
		}
		return false
	})
	if args.SortAsTree {
		out = treeOrder(out)
	}
	ids := make([]string, len(out))
	for i, f := range out {
		ids[i] = f.ID.String()
	}
	return ids, nil
}

// treeOrder puts each mailbox right after its parent, keeping the order of
// siblings.
func treeOrder(list []folder) []folder {
	children := map[uuid.UUID][]folder{}
	present := map[uuid.UUID]bool{}
	for _, f := range list {
		present[f.ID] = true
	}
	var roots []folder
	for _, f := range list {
		if f.ParentID != nil && present[*f.ParentID] {
			children[*f.ParentID] = append(children[*f.ParentID], f)
		} else {
			roots = append(roots, f)
		}
	}
	var out []folder
	var walk func(f folder)
	walk = func(f folder) {
		out = append(out, f)
		for _, ch := range children[f.ID] {
			walk(ch)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}

func (s *Server) mailboxQuery(c *call) (any, error) {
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
		all, err := loadFolders(c.ctx, tx, a)
		if err != nil {
			return err
		}
		ids, err := mailboxQueryIDs(all, args)
		if err != nil {
			return err
		}
		if resp, err = window(ids, args); err != nil {
			return err
		}
		resp.QueryState, err = currentState(c.ctx, tx, a.ID, "Mailbox")
		return err
	})
	resp.AccountID = a.ID.String()
	resp.CanCalculateChanges = true
	return resp, err
}

type queryChangesArgs struct {
	AccountID       string          `json:"accountId"`
	Filter          json.RawMessage `json:"filter"`
	Sort            []comparator    `json:"sort"`
	SinceQueryState string          `json:"sinceQueryState"`
	MaxChanges      *int            `json:"maxChanges"`
	UpToID          *string         `json:"upToId"`
	CalculateTotal  bool            `json:"calculateTotal"`
	CollapseThreads bool            `json:"collapseThreads"`
}

type addedItem struct {
	ID    string `json:"id"`
	Index int    `json:"index"`
}

type queryChangesResponse struct {
	AccountID     string      `json:"accountId"`
	OldQueryState string      `json:"oldQueryState"`
	NewQueryState string      `json:"newQueryState"`
	Total         *int        `json:"total,omitempty"`
	Removed       []string    `json:"removed"`
	Added         []addedItem `json:"added"`
}

// diffQuery builds a queryChanges answer: every possibly affected id is
// removed, and those in the current results are added back at their
// position (RFC 8620 §5.6 allows this).
func diffQuery(current []string, affected []string, args queryChangesArgs) queryChangesResponse {
	resp := queryChangesResponse{Removed: []string{}, Added: []addedItem{}}
	aff := set(affected)
	for i, id := range current {
		if aff[id] {
			resp.Added = append(resp.Added, addedItem{ID: id, Index: i})
		}
		if args.UpToID != nil && id == *args.UpToID {
			break
		}
	}
	resp.Removed = append(resp.Removed, affected...)
	if args.CalculateTotal {
		n := len(current)
		resp.Total = &n
	}
	return resp
}

func (s *Server) mailboxQueryChanges(c *call) (any, error) {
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
		cs, err := changes(c.ctx, tx, a.ID, "Mailbox", args.SinceQueryState, maxChanges)
		if err != nil {
			return err
		}
		if cs.HasMoreChanges {
			return methodErr(errCannotCalculateChanges, "too many changes")
		}
		all, err := loadFolders(c.ctx, tx, a)
		if err != nil {
			return err
		}
		ids, err := mailboxQueryIDs(all, queryArgs{Filter: args.Filter, Sort: args.Sort})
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

// setArgs are the arguments of a standard /set call.
type setArgs struct {
	AccountID string                     `json:"accountId"`
	IfInState *string                    `json:"ifInState"`
	Create    map[string]json.RawMessage `json:"create"`
	Update    map[string]json.RawMessage `json:"update"`
	Destroy   *[]string                  `json:"destroy"`
	// Mailbox/set.
	OnDestroyRemoveEmails bool `json:"onDestroyRemoveEmails"`
	// EmailSubmission/set.
	OnSuccessUpdateEmail  map[string]json.RawMessage `json:"onSuccessUpdateEmail"`
	OnSuccessDestroyEmail []string                   `json:"onSuccessDestroyEmail"`
}

func (a setArgs) count() int {
	n := len(a.Create) + len(a.Update)
	if a.Destroy != nil {
		n += len(*a.Destroy)
	}
	return n
}

type setResponse struct {
	AccountID    string               `json:"accountId"`
	OldState     string               `json:"oldState"`
	NewState     string               `json:"newState"`
	Created      map[string]any       `json:"created"`
	Updated      map[string]any       `json:"updated"`
	Destroyed    []string             `json:"destroyed"`
	NotCreated   map[string]*SetError `json:"notCreated"`
	NotUpdated   map[string]*SetError `json:"notUpdated"`
	NotDestroyed map[string]*SetError `json:"notDestroyed"`
}

func newSetResponse(a *Account) *setResponse {
	return &setResponse{AccountID: a.ID.String(), Created: map[string]any{}, Updated: map[string]any{},
		Destroyed: []string{}, NotCreated: map[string]*SetError{}, NotUpdated: map[string]*SetError{}, NotDestroyed: map[string]*SetError{}}
}

// beginSet checks a /set call's account, size and ifInState.
func (c *call) beginSet(args *setArgs, typ string) (*Account, *setResponse, error) {
	if err := c.decode(args); err != nil {
		return nil, nil, err
	}
	a, err := c.writable(args.AccountID)
	if err != nil {
		return nil, nil, err
	}
	if args.count() > maxObjectsInSet {
		return nil, nil, methodErr(errRequestTooLarge, "at most %d changes", maxObjectsInSet)
	}
	resp := newSetResponse(a)
	err = c.tx(a, func(tx pgx.Tx) error {
		resp.OldState, err = currentState(c.ctx, tx, a.ID, typ)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if args.IfInState != nil && *args.IfInState != resp.OldState {
		return nil, nil, methodErr(errStateMismatch, "the state is %s", resp.OldState)
	}
	return a, resp, nil
}

func (c *call) finishSet(a *Account, resp *setResponse, typ string) (*setResponse, error) {
	err := c.tx(a, func(tx pgx.Tx) (err error) {
		resp.NewState, err = currentState(c.ctx, tx, a.ID, typ)
		return err
	})
	return resp, err
}

// savepoint runs fn in a nested transaction, so a failed object does not
// abort the others.
func savepoint(ctx context.Context, tx pgx.Tx, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, tx, fn)
}

type mailboxInput struct {
	Name         *string          `json:"name"`
	ParentID     *json.RawMessage `json:"parentId"`
	Role         *json.RawMessage `json:"role"`
	SortOrder    *int32           `json:"sortOrder"`
	IsSubscribed *bool            `json:"isSubscribed"`
}

func decodeStrict(raw json.RawMessage, v any) *SetError {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		msg := err.Error()
		var prop []string
		if i := strings.Index(msg, `unknown field "`); i >= 0 {
			name := strings.TrimSuffix(msg[i+len(`unknown field "`):], `"`)
			prop = []string{name}
		}
		return &SetError{Type: "invalidProperties", Description: msg, Properties: prop}
	}
	return nil
}

func (s *Server) mailboxSet(c *call) (any, error) {
	var args setArgs
	a, resp, err := c.beginSet(&args, "Mailbox")
	if err != nil {
		return nil, err
	}
	err = c.tx(a, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		if err := folders.Ensure(c.ctx, q, a.TenantID, a.ID); err != nil {
			return err
		}
		for _, cid := range createOrder(args.Create) {
			raw := args.Create[cid]
			var in mailboxInput
			if se := decodeStrict(raw, &in); se != nil {
				resp.NotCreated[cid] = se
				continue
			}
			id := uuid.Must(uuid.NewV7())
			err := savepoint(c.ctx, tx, func(tx pgx.Tx) error {
				return s.saveMailbox(c, tx, a, id, in, true)
			})
			if se := asSetError(err); se != nil {
				resp.NotCreated[cid] = se
				continue
			} else if err != nil {
				return err
			}
			c.created[cid] = id.String()
			resp.Created[cid] = map[string]any{"id": id.String(), "totalEmails": 0, "unreadEmails": 0,
				"totalThreads": 0, "unreadThreads": 0, "isSubscribed": true, "sortOrder": derefInt(in.SortOrder),
				"myRights": folder{ID: id}.json(a)["myRights"]}
		}
		for rawID, raw := range args.Update {
			id, perr := uuid.Parse(c.ref(rawID))
			var in mailboxInput
			if perr != nil {
				resp.NotUpdated[rawID] = setErr("notFound", "no such mailbox")
				continue
			}
			if se := decodeStrict(raw, &in); se != nil {
				resp.NotUpdated[rawID] = se
				continue
			}
			err := savepoint(c.ctx, tx, func(tx pgx.Tx) error {
				return s.saveMailbox(c, tx, a, id, in, false)
			})
			if se := asSetError(err); se != nil {
				resp.NotUpdated[rawID] = se
				continue
			} else if err != nil {
				return err
			}
			resp.Updated[rawID] = nil
		}
		if args.Destroy != nil {
			for _, rawID := range *args.Destroy {
				err := savepoint(c.ctx, tx, func(tx pgx.Tx) error {
					return s.destroyMailbox(c, tx, a, c.ref(rawID), args.OnDestroyRemoveEmails)
				})
				if se := asSetError(err); se != nil {
					resp.NotDestroyed[rawID] = se
					continue
				} else if err != nil {
					return err
				}
				resp.Destroyed = append(resp.Destroyed, rawID)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.finishSet(a, resp, "Mailbox")
}

// createOrder orders creation ids so that an object referring to another
// one created in the same call ("#cid") comes after it. Ids in a cycle come
// last, and fail on the reference.
func createOrder(create map[string]json.RawMessage) []string {
	pending := make([]string, 0, len(create))
	for cid := range create {
		pending = append(pending, cid)
	}
	slices.Sort(pending)
	refers := func(cid string, others []string) bool {
		for _, o := range others {
			if o != cid && strings.Contains(string(create[cid]), `"#`+o+`"`) {
				return true
			}
		}
		return false
	}
	out := make([]string, 0, len(pending))
	for len(pending) > 0 {
		var next []string
		for _, cid := range pending {
			if refers(cid, pending) {
				next = append(next, cid)
			} else {
				out = append(out, cid)
			}
		}
		if len(next) == len(pending) {
			return append(out, next...)
		}
		pending = next
	}
	return out
}

func derefInt(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

// setFailure carries a SetError out of a savepoint, rolling it back.
type setFailure struct{ se *SetError }

func (f setFailure) Error() string { return f.se.Type }

func fail(se *SetError) error { return setFailure{se} }

func asSetError(err error) *SetError {
	var f setFailure
	if errors.As(err, &f) {
		return f.se
	}
	return nil
}

func (s *Server) saveMailbox(c *call, tx pgx.Tx, a *Account, id uuid.UUID, in mailboxInput, create bool) error {
	ctx := c.ctx
	var cur struct {
		name   string
		parent *uuid.UUID
		role   *string
		order  int32
	}
	if !create {
		err := tx.QueryRow(ctx, `SELECT name, parent_id, role, sort_order FROM folders WHERE id = $1 AND mailbox_id = $2`, id, a.ID).
			Scan(&cur.name, &cur.parent, &cur.role, &cur.order)
		if errors.Is(err, pgx.ErrNoRows) {
			return fail(setErr("notFound", "no such mailbox"))
		}
		if err != nil {
			return err
		}
	} else if in.Name == nil {
		return fail(invalidProps("a mailbox needs a name", "name"))
	}
	if in.Role != nil {
		var r *string
		_ = json.Unmarshal(*in.Role, &r)
		if (r == nil) != (cur.role == nil) || (r != nil && *r != *cur.role) {
			return fail(invalidProps("mailbox roles cannot be changed", "role"))
		}
	}
	if in.IsSubscribed != nil && !*in.IsSubscribed {
		return fail(invalidProps("every mailbox is subscribed", "isSubscribed"))
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > 255 || strings.ContainsAny(name, "\x00\r\n") {
			return fail(invalidProps("the name must be 1–255 characters", "name"))
		}
		if !create && cur.role != nil && name != cur.name {
			return fail(setErr("forbidden", "standard mailboxes cannot be renamed"))
		}
		cur.name = name
	}
	if in.ParentID != nil {
		var p *string
		if err := json.Unmarshal(*in.ParentID, &p); err != nil {
			return fail(invalidProps("parentId must be an id or null", "parentId"))
		}
		if p == nil {
			cur.parent = nil
		} else {
			pid, err := uuid.Parse(c.ref(*p))
			if err != nil {
				return fail(invalidProps("no such parent", "parentId"))
			}
			// The parent must exist, and must not be the mailbox itself
			// or one of its descendants.
			var depth int
			err = tx.QueryRow(ctx, `WITH RECURSIVE up AS (
					SELECT id, parent_id, 1 AS depth FROM folders WHERE id = $1 AND mailbox_id = $2
					UNION ALL SELECT f.id, f.parent_id, up.depth + 1 FROM folders f JOIN up ON f.id = up.parent_id WHERE up.depth < 20
				) SELECT count(*) FILTER (WHERE id = $3) * 1000 + coalesce(max(depth), 0) FROM up`, pid, a.ID, id).Scan(&depth)
			if err != nil {
				return err
			}
			if depth == 0 {
				return fail(invalidProps("no such parent", "parentId"))
			}
			if depth >= 1000 {
				return fail(invalidProps("a mailbox cannot be inside itself", "parentId"))
			}
			if depth >= 10 {
				return fail(invalidProps("mailboxes are nested too deep", "parentId"))
			}
			cur.parent = &pid
		}
	}
	if in.SortOrder != nil {
		cur.order = *in.SortOrder
	}
	var clash bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE mailbox_id = $1 AND id <> $2
			AND parent_id IS NOT DISTINCT FROM $3 AND lower(name) = lower($4))`, a.ID, id, cur.parent, cur.name).Scan(&clash); err != nil {
		return err
	}
	if clash {
		return fail(invalidProps("a mailbox with this name already exists here", "name"))
	}
	var err error
	if create {
		_, err = tx.Exec(ctx, `INSERT INTO folders (id, tenant_id, mailbox_id, parent_id, name, sort_order) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, a.TenantID, a.ID, cur.parent, cur.name, cur.order)
	} else {
		_, err = tx.Exec(ctx, `UPDATE folders SET name = $2, parent_id = $3, sort_order = $4 WHERE id = $1`, id, cur.name, cur.parent, cur.order)
	}
	return err
}

func (s *Server) destroyMailbox(c *call, tx pgx.Tx, a *Account, rawID string, removeEmails bool) error {
	ctx := c.ctx
	id, err := uuid.Parse(rawID)
	if err != nil {
		return fail(setErr("notFound", "no such mailbox"))
	}
	var role *string
	err = tx.QueryRow(ctx, `SELECT role FROM folders WHERE id = $1 AND mailbox_id = $2`, id, a.ID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(setErr("notFound", "no such mailbox"))
	}
	if err != nil {
		return err
	}
	if role != nil {
		return fail(setErr("forbidden", "standard mailboxes cannot be deleted"))
	}
	var children, emails bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE parent_id = $1),
			EXISTS (SELECT 1 FROM messages WHERE folder_id = $1)`, id).Scan(&children, &emails); err != nil {
		return err
	}
	if children {
		return fail(setErr("mailboxHasChild", "delete or move the mailboxes inside it first"))
	}
	if emails {
		if !removeEmails {
			return fail(setErr("mailboxHasEmail", "the mailbox is not empty"))
		}
		rows, err := tx.Query(ctx, `SELECT id FROM messages WHERE folder_id = $1`, id)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if _, err := deleteMessages(ctx, tx, a.ID, ids); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `DELETE FROM folders WHERE id = $1`, id)
	return err
}

// deleteMessages destroys messages of an account, releases their blobs and
// removes threads left empty. It returns the ids actually deleted.
func deleteMessages(ctx context.Context, tx pgx.Tx, mailbox uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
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
