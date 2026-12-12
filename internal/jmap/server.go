package jmap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/storage"
)

// Server answers JMAP requests.
type Server struct {
	store   *db.Store
	blobs   storage.Store
	sender  *outbound.Service
	public  *url.URL
	logger  *slog.Logger
	methods map[string]method
	hub     *Hub
	now     func() time.Time
	// uploads limits concurrent uploads per user.
	uploads *limiter
	// requests limits concurrent API requests per user.
	requests *limiter
	// imageKey signs remote-image proxy URLs.
	imageKey []byte
	// images fetches remote images; nil is the guarded default client.
	images *http.Client
	// bimi caches senders' brand logos.
	bimi bimiCache
}

type method struct {
	capability string
	fn         func(c *call) (any, error)
}

// New creates the server. public is the server's public URL; sender
// submits mail (EmailSubmission).
func New(store *db.Store, blobs storage.Store, sender *outbound.Service, public *url.URL, logger *slog.Logger) *Server {
	s := &Server{
		store: store, blobs: blobs, sender: sender, public: public, logger: logger,
		now: time.Now, uploads: newLimiter(maxConcurrentUpload), requests: newLimiter(maxConcurrentRequests),
	}
	s.hub = newHub(store, logger, s.stateOf)
	s.methods = map[string]method{
		"Core/echo": {CapCore, func(c *call) (any, error) { return c.args, nil }},

		"Mailbox/get":          {CapMail, s.mailboxGet},
		"Mailbox/changes":      {CapMail, s.mailboxChanges},
		"Mailbox/query":        {CapMail, s.mailboxQuery},
		"Mailbox/queryChanges": {CapMail, s.mailboxQueryChanges},
		"Mailbox/set":          {CapMail, s.mailboxSet},

		"Thread/get":     {CapMail, s.threadGet},
		"Thread/changes": {CapMail, s.threadChanges},

		"Email/get":          {CapMail, s.emailGet},
		"Email/changes":      {CapMail, s.emailChanges},
		"Email/query":        {CapMail, s.emailQuery},
		"Email/queryChanges": {CapMail, s.emailQueryChanges},
		"Email/set":          {CapMail, s.emailSet},
		"Email/import":       {CapMail, s.emailImport},
		"Email/parse":        {CapMail, s.emailParse},

		"SearchSnippet/get": {CapMail, s.snippetGet},

		"Identity/get":     {CapSubmission, s.identityGet},
		"Identity/changes": {CapSubmission, s.identityChanges},
		"Identity/set":     {CapSubmission, s.identitySet},

		"EmailSubmission/get":          {CapSubmission, s.submissionGet},
		"EmailSubmission/changes":      {CapSubmission, s.submissionChanges},
		"EmailSubmission/query":        {CapSubmission, s.submissionQuery},
		"EmailSubmission/queryChanges": {CapSubmission, s.submissionQueryChanges},
		"EmailSubmission/set":          {CapSubmission, s.submissionSet},

		"VacationResponse/get": {CapVacation, s.vacationGet},
		"VacationResponse/set": {CapVacation, s.vacationSet},
	}
	return s
}

// SetImageKey sets the key that signs remote-image proxy URLs.
func (s *Server) SetImageKey(k []byte) { s.imageKey = k }

// SetImageClient replaces the client that fetches remote images, which
// refuses private addresses and ports other than 80 and 443. For tests.
func (s *Server) SetImageClient(c *http.Client) { s.images = c }

// Hub returns the push hub (started by Run).
func (s *Server) Hub() *Hub { return s.hub }

// Account is a mailbox the user can open.
type Account struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	Address    string
	Name       string
	Type       string // personal or shared
	Permission string // owner, write or read
}

// ReadOnly is true for members with read permission.
func (a *Account) ReadOnly() bool { return a.Permission == "read" }

// isPersonal is the user's own mailbox.
func (a *Account) isPersonal() bool { return a.Type == "personal" && a.Permission == "owner" }

// Accounts lists the accounts the user can open.
func (s *Server) Accounts(ctx context.Context, id *auth.Identity) (map[uuid.UUID]*Account, error) {
	out := map[uuid.UUID]*Account{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		rows, err := q.MailboxesForUser(ctx, id.UserID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out[r.ID] = &Account{ID: r.ID, TenantID: r.TenantID, Address: r.Address, Name: r.DisplayName, Type: r.Type, Permission: r.Permission}
		}
		return nil
	})
	return out, err
}

func primary(id *auth.Identity, accts map[uuid.UUID]*Account) *Account {
	var best *Account
	for _, a := range sortedAccounts(accts) {
		if !a.isPersonal() {
			continue
		}
		if a.Address == id.Email {
			return a
		}
		if best == nil {
			best = a
		}
	}
	if best == nil {
		for _, a := range sortedAccounts(accts) {
			return a
		}
	}
	return best
}

func sortedAccounts(accts map[uuid.UUID]*Account) []*Account {
	out := make([]*Account, 0, len(accts))
	for _, a := range accts {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

func sessionState(id *auth.Identity, accts map[uuid.UUID]*Account) string {
	h := sha256.New()
	h.Write([]byte(id.UserID.String() + "|" + id.Email + "|"))
	for _, a := range sortedAccounts(accts) {
		h.Write([]byte(a.ID.String() + ":" + a.Permission + ":" + a.Name + ";"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Session builds the session resource (RFC 8620 §2).
func (s *Server) Session(ctx context.Context, id *auth.Identity) (map[string]any, error) {
	return s.SessionAt(ctx, id, s.public)
}

// SessionAt builds the session resource with its URLs under public: a
// workspace's own web address on hosted installs, so a page served there
// calls back to the same origin.
func (s *Server) SessionAt(ctx context.Context, id *auth.Identity, public *url.URL) (map[string]any, error) {
	accts, err := s.accountsFor(ctx, id)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(public.String(), "/")
	wsURL := *public
	wsURL.Scheme = map[string]string{"https": "wss", "http": "ws"}[public.Scheme]
	wsURL.Path = "/jmap/ws"

	accounts := map[string]any{}
	for _, a := range accts {
		name := a.Address
		accounts[a.ID.String()] = map[string]any{
			"name":       name,
			"isPersonal": a.isPersonal(),
			"isReadOnly": a.ReadOnly(),
			"accountCapabilities": map[string]any{
				CapMail: map[string]any{
					"maxMailboxesPerEmail":       1,
					"maxMailboxDepth":            10,
					"maxSizeMailboxName":         255,
					"maxSizeAttachmentsPerEmail": outbound.MaxMessageBytes,
					"emailQuerySortOptions":      []string{"receivedAt", "sentAt", "size", "from", "to", "subject"},
					"mayCreateTopLevelMailbox":   !a.ReadOnly(),
				},
				CapSubmission: map[string]any{
					"maxDelayedSend":       int(maxDelayedSend.Seconds()),
					"submissionExtensions": map[string]any{},
				},
				CapVacation: map[string]any{},
			},
		}
	}
	primaries := map[string]any{}
	if p := primary(id, accts); p != nil {
		for _, c := range []string{CapMail, CapSubmission, CapVacation} {
			primaries[c] = p.ID.String()
		}
	}
	return map[string]any{
		"capabilities": map[string]any{
			CapCore: map[string]any{
				"maxSizeUpload":         maxSizeUpload,
				"maxConcurrentUpload":   maxConcurrentUpload,
				"maxSizeRequest":        maxSizeRequest,
				"maxConcurrentRequests": maxConcurrentRequests,
				"maxCallsInRequest":     maxCallsInRequest,
				"maxObjectsInGet":       maxObjectsInGet,
				"maxObjectsInSet":       maxObjectsInSet,
				"collationAlgorithms":   []string{"i;unicode-casemap"},
			},
			CapMail:       map[string]any{},
			CapSubmission: map[string]any{},
			CapVacation:   map[string]any{},
			CapWebSocket:  map[string]any{"url": wsURL.String(), "supportsPush": true},
		},
		"accounts":        accounts,
		"primaryAccounts": primaries,
		"username":        id.Email,
		"apiUrl":          base + "/jmap/api",
		"downloadUrl":     base + "/jmap/download/{accountId}/{blobId}/{name}?accept={type}",
		"uploadUrl":       base + "/jmap/upload/{accountId}/",
		"eventSourceUrl":  base + "/jmap/eventsource?types={types}&closeafter={closeafter}&ping={ping}",
		"state":           sessionState(id, accts),
	}, nil
}

// call is one method invocation.
type call struct {
	ctx     context.Context
	s       *Server
	id      *auth.Identity
	accts   map[uuid.UUID]*Account
	args    json.RawMessage
	created map[string]string // creation id → id, across the request
	using   map[string]bool
}

func (c *call) decode(v any) error {
	dec := json.NewDecoder(strings.NewReader(string(c.args)))
	if err := dec.Decode(v); err != nil {
		return methodErr(errInvalidArguments, "%v", err)
	}
	return nil
}

func (c *call) account(raw string) (*Account, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, methodErr(errAccountNotFound, "no such account")
	}
	a, ok := c.accts[id]
	if !ok {
		return nil, methodErr(errAccountNotFound, "no such account")
	}
	return a, nil
}

func (c *call) writable(raw string) (*Account, error) {
	a, err := c.account(raw)
	if err != nil {
		return nil, err
	}
	if a.ReadOnly() {
		return nil, methodErr(errAccountReadOnly, "this account is read-only")
	}
	return a, nil
}

// ref resolves a creation-id reference ("#k1") made earlier in the request.
func (c *call) ref(s string) string {
	if strings.HasPrefix(s, "#") {
		if id, ok := c.created[s[1:]]; ok {
			return id
		}
	}
	return s
}

// tx runs fn in a transaction confined to the account's tenant.
func (c *call) tx(a *Account, fn func(tx pgx.Tx) error) error {
	return c.s.store.TenantTx(c.ctx, a.TenantID, fn)
}

// Execute runs a request for an authenticated user.
func (s *Server) Execute(ctx context.Context, id *auth.Identity, req *Request) (*Response, *Problem) {
	using := map[string]bool{}
	for _, u := range req.Using {
		switch u {
		case CapCore, CapMail, CapSubmission, CapVacation, CapWebSocket:
			using[u] = true
		default:
			return nil, &Problem{Type: ProblemUnknownCapability, Status: 400, Detail: "unknown capability " + u}
		}
	}
	if len(req.MethodCalls) > maxCallsInRequest {
		return nil, &Problem{Type: ProblemLimit, Status: 400, Limit: "maxCallsInRequest", Detail: "too many method calls"}
	}
	accts, err := s.accountsFor(ctx, id)
	if err != nil {
		s.logger.ErrorContext(ctx, "jmap: load accounts", "error", err)
		return nil, &Problem{Type: "about:blank", Status: 500, Detail: "server error"}
	}
	created := map[string]string{}
	for k, v := range req.CreatedIDs {
		created[k] = v
	}
	resp := &Response{MethodResponses: []Invocation{}, SessionState: sessionState(id, accts)}
	for _, inv := range req.MethodCalls {
		out := s.invoke(ctx, id, accts, using, created, inv, resp.MethodResponses)
		resp.MethodResponses = append(resp.MethodResponses, out...)
	}
	if req.CreatedIDs != nil {
		resp.CreatedIDs = created
	}
	return resp, nil
}

func (s *Server) invoke(ctx context.Context, id *auth.Identity, accts map[uuid.UUID]*Account, using map[string]bool,
	created map[string]string, inv Invocation, earlier []Invocation) (out []Invocation) {
	fail := func(e *MethodError) []Invocation {
		b, _ := json.Marshal(e)
		return []Invocation{{Name: "error", Args: b, CallID: inv.CallID}}
	}
	m, ok := s.methods[inv.Name]
	if !ok || !using[m.capability] {
		return fail(methodErr(errUnknownMethod, "unknown method %s", inv.Name))
	}
	args, merr := resolveReferences(inv.Args, earlier)
	if merr != nil {
		return fail(merr)
	}
	defer func() {
		if r := recover(); r != nil {
			s.logger.ErrorContext(ctx, "jmap: method panicked", "method", inv.Name, "panic", r, "stack", string(debug.Stack()))
			out = fail(methodErr(errServerFail, "internal error"))
		}
	}()
	c := &call{ctx: ctx, s: s, id: id, accts: accts, args: args, created: created, using: using}
	res, err := m.fn(c)
	if err != nil {
		var me *MethodError
		if errors.As(err, &me) {
			return fail(me)
		}
		s.logger.ErrorContext(ctx, "jmap: method failed", "method", inv.Name, "error", err)
		return fail(methodErr(errServerFail, "internal error"))
	}
	if multi, ok := res.(multiResponse); ok {
		for _, r := range multi {
			b, _ := json.Marshal(r.args)
			out = append(out, Invocation{Name: r.name, Args: b, CallID: inv.CallID})
		}
		return out
	}
	b, err := json.Marshal(res)
	if err != nil {
		return fail(methodErr(errServerFail, "internal error"))
	}
	return []Invocation{{Name: inv.Name, Args: b, CallID: inv.CallID}}
}

// multiResponse lets a method answer with more than one response (an
// implicit Email/set after EmailSubmission/set).
type multiResponse []struct {
	name string
	args any
}

// limiter caps concurrent operations per user.
type limiter struct {
	max int
	ch  chan struct{}
	per map[uuid.UUID]int
}

func newLimiter(max int) *limiter {
	return &limiter{max: max, ch: make(chan struct{}, 1), per: map[uuid.UUID]int{}}
}

func (l *limiter) acquire(user uuid.UUID) bool {
	l.ch <- struct{}{}
	defer func() { <-l.ch }()
	if l.per[user] >= l.max {
		return false
	}
	l.per[user]++
	return true
}

func (l *limiter) release(user uuid.UUID) {
	l.ch <- struct{}{}
	defer func() { <-l.ch }()
	if l.per[user]--; l.per[user] <= 0 {
		delete(l.per, user)
	}
}
