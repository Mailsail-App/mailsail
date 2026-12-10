package inbound

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/emersion/go-smtp"
	"go.opentelemetry.io/otel"

	"github.com/mailsail-app/mailsail/internal/auth"
)

// SMTPConfig configures the receiving SMTP server.
type SMTPConfig struct {
	Addr     string
	Hostname string
	// MaxMessageBytes is the largest message accepted (552 above it).
	MaxMessageBytes int64
	MaxRecipients   int
	TLS             *tls.Config // enables STARTTLS when set
	// ConnectionsPerMinute limits new sessions per client IP.
	ConnectionsPerMinute int
	Timeout              time.Duration
}

// DefaultMaxMessageBytes is the 25 MB message size limit.
const DefaultMaxMessageBytes = 25 << 20

// NewSMTPServer returns a server that receives mail into s. Start it with
// ListenAndServe or Serve; stop it with Shutdown.
func (s *Service) NewSMTPServer(cfg SMTPConfig) *smtp.Server {
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = DefaultMaxMessageBytes
	}
	if cfg.MaxRecipients <= 0 {
		cfg.MaxRecipients = 100
	}
	if cfg.ConnectionsPerMinute <= 0 {
		cfg.ConnectionsPerMinute = 60
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	b := &backend{svc: s, cfg: cfg, limiter: auth.NewLimiter(cfg.ConnectionsPerMinute, time.Minute)}
	srv := smtp.NewServer(b)
	srv.Addr = cfg.Addr
	srv.Domain = cfg.Hostname
	srv.MaxMessageBytes = cfg.MaxMessageBytes
	srv.MaxRecipients = cfg.MaxRecipients
	srv.ReadTimeout = cfg.Timeout
	srv.WriteTimeout = cfg.Timeout
	srv.TLSConfig = cfg.TLS
	srv.EnableSMTPUTF8 = true
	srv.ErrorLog = slogAdapter{s.logger}
	return srv
}

type slogAdapter struct{ l *slog.Logger }

func (a slogAdapter) Printf(format string, v ...any) { a.l.Warn("smtp: " + fmt.Sprintf(format, v...)) }
func (a slogAdapter) Println(v ...any)               { a.l.Warn("smtp: " + strings.TrimSpace(fmt.Sprintln(v...))) }

type backend struct {
	svc     *Service
	cfg     SMTPConfig
	limiter *auth.Limiter
}

var (
	errRateLimited = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "Too many connections, try again later"}
	errNoSuchUser  = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such user here"}
	errTryLater    = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Temporary failure, try again later"}
	errNoMailFrom  = &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Send MAIL FROM first"}
	errNoRcpt      = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "No valid recipients"}
)

func (b *backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	ip := remoteIP(c.Conn().RemoteAddr())
	key := ip.String()
	if b.limiter.Exceeded(key) {
		b.svc.metrics.Messages.WithLabelValues(SourceSMTP, "deferred").Inc()
		return nil, errRateLimited
	}
	b.limiter.Add(key)
	return &session{b: b, conn: c, ip: ip}, nil
}

func remoteIP(a net.Addr) netip.Addr {
	if tcp, ok := a.(*net.TCPAddr); ok {
		if ip, ok := netip.AddrFromSlice(tcp.IP); ok {
			return ip.Unmap()
		}
	}
	return netip.Addr{}
}

type session struct {
	b     *backend
	conn  *smtp.Conn
	ip    netip.Addr
	from  *string
	rcpts []Recipient
}

func (s *session) Reset() {
	s.from = nil
	s.rcpts = nil
}

func (s *session) Logout() error { return nil }

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.Reset()
	f := strings.TrimSpace(from)
	s.from = &f
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if s.from == nil {
		return errNoMailFrom
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := s.b.svc.Resolve(ctx, to)
	switch {
	case errors.Is(err, ErrUnknownRecipient):
		s.b.svc.metrics.Messages.WithLabelValues(SourceSMTP, "rejected").Inc()
		return errNoSuchUser
	case err != nil:
		s.b.svc.logger.Error("smtp: resolve recipient", "error", err)
		return errTryLater
	}
	s.rcpts = append(s.rcpts, r)
	return nil
}

func (s *session) Data(r io.Reader) error {
	if s.from == nil {
		return errNoMailFrom
	}
	if len(s.rcpts) == 0 {
		return errNoRcpt
	}
	body, err := io.ReadAll(r)
	if err != nil {
		// go-smtp reports an oversized message as ErrDataTooLarge (552).
		var se *smtp.SMTPError
		if errors.As(err, &se) {
			if se.Code == smtp.ErrDataTooLarge.Code {
				s.b.svc.metrics.Messages.WithLabelValues(SourceSMTP, "rejected").Inc()
			}
			return se
		}
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx, span := otel.Tracer("mailsail/inbound").Start(ctx, "smtp.data")
	defer span.End()

	helo := s.conn.Hostname()
	raw := s.traceHeaders(helo, *s.from, body)
	env := Envelope{Source: SourceSMTP, MailFrom: *s.from, HELO: helo, RemoteIP: s.ip, Recipients: s.rcpts}
	if err := s.b.svc.Accept(ctx, env, raw); err != nil {
		return errTryLater
	}
	return nil
}

// traceHeaders prepends Return-Path and Received (RFC 5321 §4.4).
func (s *session) traceHeaders(helo, from string, body []byte) []byte {
	var id [8]byte
	_, _ = rand.Read(id[:])
	with := "ESMTP"
	if _, ok := s.conn.TLSConnectionState(); ok {
		with = "ESMTPS"
	}
	var b bytes.Buffer
	b.Grow(len(body) + 256)
	fmt.Fprintf(&b, "Return-Path: <%s>\r\n", sanitizeHeader(from))
	fmt.Fprintf(&b, "Received: from %s ([%s])\r\n\tby %s (Mailsail) with %s id %s;\r\n\t%s\r\n",
		sanitizeHeader(helo), s.ip.String(), s.b.cfg.Hostname, with, hex.EncodeToString(id[:]),
		s.b.svc.now().UTC().Format(time.RFC1123Z))
	b.Write(body)
	return b.Bytes()
}

// sanitizeHeader keeps client-supplied values from injecting header lines.
func sanitizeHeader(v string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r < 0x20 {
			return -1
		}
		return r
	}, v)
}
