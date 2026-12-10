package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// TLS modes for SMTP relays.
const (
	TLSStartTLS = "starttls" // port 587: plain connection upgraded with STARTTLS (required)
	TLSImplicit = "tls"      // port 465: TLS from the first byte
	TLSNone     = "none"     // no encryption; only for relays on a private network
)

// SMTPConfig is an SMTP relay account.
type SMTPConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      string `json:"tls"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// HELO is the name Mailsail greets the relay with.
	HELO string `json:"-"`
}

type smtpSender struct {
	cfg       SMTPConfig
	tlsConfig *tls.Config
	timeout   time.Duration
}

// NewSMTP returns a sender for an SMTP relay.
func NewSMTP(cfg SMTPConfig) Sender { return NewSMTPWithTLS(cfg, nil) }

// NewSMTPWithTLS is NewSMTP with TLS settings to use instead of the
// system's (nil for the default).
func NewSMTPWithTLS(cfg SMTPConfig, tlsConfig *tls.Config) Sender {
	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	}
	return &smtpSender{cfg: cfg, tlsConfig: tlsConfig, timeout: 60 * time.Second}
}

func (s *smtpSender) SignsWithOwnKey() bool { return true }

func (s *smtpSender) dial(ctx context.Context) (*smtp.Client, error) {
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	d := &net.Dialer{Timeout: 30 * time.Second}
	var conn net.Conn
	var err error
	if s.cfg.TLS == TLSImplicit {
		conn, err = (&tls.Dialer{NetDialer: d, Config: s.tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, temporary(0, "cannot connect to "+addr+": "+err.Error())
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	var c *smtp.Client
	if s.cfg.TLS == TLSStartTLS {
		// go-smtp greets as "localhost" here; relays do not mind.
		if c, err = smtp.NewClientStartTLS(conn, s.tlsConfig); err != nil {
			conn.Close()
			var se *smtp.SMTPError
			if errors.As(err, &se) {
				return nil, smtpFailure(err)
			}
			if strings.Contains(err.Error(), "doesn't support STARTTLS") {
				return nil, permanent(0, "the relay does not offer STARTTLS; choose another TLS mode")
			}
			return nil, temporary(0, "STARTTLS failed: "+err.Error())
		}
	} else {
		c = smtp.NewClient(conn)
		helo := s.cfg.HELO
		if helo == "" {
			helo = "localhost"
		}
		if err := c.Hello(helo); err != nil {
			c.Close()
			return nil, smtpFailure(err)
		}
	}
	c.CommandTimeout = s.timeout
	c.SubmissionTimeout = s.timeout
	if s.cfg.Username != "" {
		var auth sasl.Client
		if !c.SupportsAuth("PLAIN") && c.SupportsAuth("LOGIN") {
			auth = sasl.NewLoginClient(s.cfg.Username, s.cfg.Password)
		} else {
			auth = sasl.NewPlainClient("", s.cfg.Username, s.cfg.Password)
		}
		if err := c.Auth(auth); err != nil {
			c.Close()
			return nil, smtpFailure(err)
		}
	}
	return c, nil
}

func (s *smtpSender) Check(ctx context.Context) error {
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	return c.Quit()
}

func (s *smtpSender) Send(ctx context.Context, m Message) (string, error) {
	c, err := s.dial(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if err := c.Mail(m.MailFrom, nil); err != nil {
		return "", smtpFailure(err)
	}
	for _, r := range m.Recipients {
		if err := c.Rcpt(r, nil); err != nil {
			return "", smtpFailure(err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return "", smtpFailure(err)
	}
	if _, err := w.Write(m.Raw); err != nil {
		return "", temporary(0, "write message: "+err.Error())
	}
	if err := w.Close(); err != nil {
		return "", smtpFailure(err)
	}
	_ = c.Quit()
	// SMTP has no message id of its own; the Message-ID header identifies
	// the message in the relay's logs.
	return messageIDOf(m.Raw), nil
}

// smtpFailure maps an SMTP reply: 5xx is permanent, everything else
// (4xx, broken connections) temporary. Authentication failures are
// permanent: retrying with the same password will not help.
func smtpFailure(err error) error {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		msg := fmt.Sprintf("%d %s", se.Code, se.Message)
		if se.EnhancedCode != smtp.NoEnhancedCode && se.EnhancedCode != (smtp.EnhancedCode{}) {
			msg = fmt.Sprintf("%d %d.%d.%d %s", se.Code, se.EnhancedCode[0], se.EnhancedCode[1], se.EnhancedCode[2], se.Message)
		}
		if se.Code >= 500 {
			return permanent(se.Code, msg)
		}
		return temporary(se.Code, msg)
	}
	return temporary(0, err.Error())
}

// messageIDOf returns the Message-ID header of raw, without brackets.
func messageIDOf(raw []byte) string {
	head := raw
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		head = raw[:i]
	}
	for _, line := range strings.Split(string(head), "\r\n") {
		if name, value, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), "Message-ID") {
			return strings.Trim(strings.TrimSpace(value), "<>")
		}
	}
	return ""
}
