package jmap

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db"
)

// Hub fans database change notifications (NOTIFY jmap, '<mailbox id>',
// sent by the change-log triggers at commit) out to push connections.
type Hub struct {
	store   *db.Store
	logger  *slog.Logger
	stateOf func(ctx context.Context, tenantID, mailbox uuid.UUID) (map[string]string, error)

	mu   sync.Mutex
	subs map[uuid.UUID]map[*Subscription]struct{}
}

func newHub(store *db.Store, logger *slog.Logger, stateOf func(context.Context, uuid.UUID, uuid.UUID) (map[string]string, error)) *Hub {
	return &Hub{store: store, logger: logger, stateOf: stateOf, subs: map[uuid.UUID]map[*Subscription]struct{}{}}
}

// Subscription receives a signal whenever one of its accounts changes.
type Subscription struct {
	hub      *Hub
	accounts map[uuid.UUID]*Account
	// C is signalled (without blocking) on every change.
	C chan struct{}
	// last is the state last sent per account and type.
	last map[uuid.UUID]map[string]string
}

// Subscribe starts watching the accounts.
func (h *Hub) Subscribe(accounts map[uuid.UUID]*Account) *Subscription {
	s := &Subscription{hub: h, accounts: accounts, C: make(chan struct{}, 1), last: map[uuid.UUID]map[string]string{}}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range accounts {
		if h.subs[id] == nil {
			h.subs[id] = map[*Subscription]struct{}{}
		}
		h.subs[id][s] = struct{}{}
	}
	return s
}

// Close stops the subscription.
func (s *Subscription) Close() {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range s.accounts {
		delete(h.subs[id], s)
		if len(h.subs[id]) == 0 {
			delete(h.subs, id)
		}
	}
}

func (h *Hub) notify(mailbox uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[mailbox] {
		select {
		case s.C <- struct{}{}:
		default:
		}
	}
}

// StateChange is a push message (RFC 8620 §7.1).
type StateChange struct {
	Type      string                       `json:"@type"`
	Changed   map[string]map[string]string `json:"changed"`
	PushState string                       `json:"pushState,omitempty"`
}

// Changes returns what changed since the last call, limited to types (all
// when nil). The first call only records the current state when
// baseline is true.
func (s *Subscription) Changes(ctx context.Context, types map[string]bool, baseline bool) (*StateChange, error) {
	sc := &StateChange{Type: "StateChange", Changed: map[string]map[string]string{}}
	for id, a := range s.accounts {
		st, err := s.hub.stateOf(ctx, a.TenantID, id)
		if err != nil {
			return nil, err
		}
		prev, seen := s.last[id]
		changed := map[string]string{}
		for typ, v := range st {
			if types != nil && !types[typ] {
				continue
			}
			if !seen || prev[typ] != v {
				changed[typ] = v
			}
		}
		s.last[id] = st
		if len(changed) > 0 && (seen || !baseline) {
			sc.Changed[id.String()] = changed
		}
	}
	return sc, nil
}

// Run listens for notifications until ctx ends, reconnecting on errors.
func (h *Hub) Run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		err := h.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		h.logger.WarnContext(ctx, "jmap: notification listener stopped; reconnecting", "error", err)
		// Connections may have missed changes while the listener was down.
		h.mu.Lock()
		for id := range h.subs {
			go h.notify(id)
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func (h *Hub) listen(ctx context.Context) error {
	conn, err := h.store.Pool().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN jmap"); err != nil {
		return err
	}
	defer func() {
		// Leave the pooled connection clean.
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.Exec(c, "UNLISTEN jmap")
	}()
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if id, err := uuid.Parse(n.Payload); err == nil {
			h.notify(id)
		}
	}
}

func marshalStateChange(sc *StateChange) []byte {
	b, _ := json.Marshal(sc)
	return b
}
