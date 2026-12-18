// Package imap serves mail to IMAP clients (IMAP4rev1 with IDLE, MOVE,
// UIDPLUS, SPECIAL-USE and friends). Users sign in with an app password.
// Folders, UIDs and flags map onto Mailsail's own model (see mailboxes.go
// and flags.go); every change goes through the JMAP layer, so rights,
// snoozing and the change log behave the same for every client.
package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/jmap"
)

// Authenticator checks app passwords.
type Authenticator interface {
	VerifyAppPassword(ctx context.Context, email, secret string, m auth.Meta) (*auth.Identity, error)
}

// Options configures the server.
type Options struct {
	Store  *db.Store
	JMAP   *jmap.Server
	Auth   Authenticator
	Logger *slog.Logger
	// TLS offers STARTTLS on plain listeners (nil: none).
	TLS *tls.Config
	// InsecureAuth allows signing in without TLS. For tests and for a
	// server behind a TLS-terminating proxy on a private network.
	InsecureAuth bool
	// MaxConnsPerUser limits concurrent connections per user (default 20).
	MaxConnsPerUser int
}

// Server is an IMAP server.
type Server struct {
	o   Options
	srv *imapserver.Server

	mu    sync.Mutex
	conns map[uuid.UUID]int
}

// New returns a server; start it with Serve.
func New(o Options) *Server {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxConnsPerUser <= 0 {
		o.MaxConnsPerUser = 20
	}
	s := &Server{o: o, conns: map[uuid.UUID]int{}}
	s.srv = imapserver.New(&imapserver.Options{
		NewSession: func(c *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return newSession(s, c), nil, nil
		},
		Caps: imap.CapSet{
			imap.CapIMAP4rev1:    {},
			imap.CapNamespace:    {},
			imap.CapUIDPlus:      {},
			imap.CapESearch:      {},
			imap.CapSearchRes:    {},
			imap.CapListExtended: {},
			imap.CapListStatus:   {},
			imap.CapMove:         {},
			imap.CapStatusSize:   {},
			imap.CapChildren:     {},
			imap.CapSpecialUse:   {},
			imap.CapLiteralPlus:  {},
		},
		Logger:       logAdapter{o.Logger},
		TLSConfig:    o.TLS,
		InsecureAuth: o.InsecureAuth,
	})
	return s
}

// Serve accepts connections until the listener is closed. For implicit
// TLS (port 993), pass tls.NewListener(IdleTimeout(ln), cfg).
func (s *Server) Serve(ln net.Listener) error {
	err := s.srv.Serve(ln)
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Close stops the server and its connections.
func (s *Server) Close() error { return s.srv.Close() }

// acquire counts a signed-in connection; false when the user has too many.
func (s *Server) acquire(user uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[user] >= s.o.MaxConnsPerUser {
		return false
	}
	s.conns[user]++
	return true
}

func (s *Server) release(user uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[user]--; s.conns[user] <= 0 {
		delete(s.conns, user)
	}
}

// idleTimeout closes a connection that sends nothing for this long: RFC
// 9051 asks for at least 30 minutes, and clients renew IDLE every 29.
const idleTimeout = 31 * time.Minute

// IdleTimeout wraps a listener so that connections that stay silent too
// long are closed. Wrap the plain TCP listener, under any TLS.
func IdleTimeout(ln net.Listener) net.Listener { return idleListener{ln, idleTimeout} }

type idleListener struct {
	net.Listener
	d time.Duration
}

func (l idleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &idleConn{Conn: c, d: l.d}, nil
}

type idleConn struct {
	net.Conn
	d time.Duration
}

func (c *idleConn) Read(b []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.d)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

type logAdapter struct{ l *slog.Logger }

func (a logAdapter) Printf(format string, args ...any) {
	a.l.Warn("imap: " + fmt.Sprintf(format, args...))
}
