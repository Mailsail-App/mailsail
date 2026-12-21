// Package submission is the SMTP server mail apps send through (message
// submission, RFC 6409: port 587 with STARTTLS, 465 with implicit TLS).
// Users sign in with an app password. A message must come From one of the
// addresses the user may send as; it is filed in that mailbox's Sent
// folder and sent through the same queue, limits and relay as mail sent
// from the web app (JMAP Email/import and EmailSubmission/set).
package submission

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/folders"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
)

// Authenticator checks app passwords.
type Authenticator interface {
	VerifyAppPassword(ctx context.Context, email, secret string, m auth.Meta) (*auth.Identity, error)
}

// Options configures the server.
type Options struct {
	JMAP   *jmap.Server
	Auth   Authenticator
	Logger *slog.Logger
	// Hostname is announced in the greeting.
	Hostname string
	// TLS offers STARTTLS on plain listeners (nil: none).
	TLS *tls.Config
	// InsecureAuth allows signing in without TLS (tests, or behind a
	// proxy that terminates TLS on a private network).
	InsecureAuth bool
	// ConnectionsPerMinute limits new connections per client IP (60).
	ConnectionsPerMinute int
}

// New returns the server; start it with Serve (wrap the listener with
// tls.NewListener for port 465).
func New(o Options) *smtp.Server {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.ConnectionsPerMinute <= 0 {
		o.ConnectionsPerMinute = 60
	}
	b := &backend{o: o, limiter: auth.NewLimiter(o.ConnectionsPerMinute, time.Minute)}
	srv := smtp.NewServer(b)
	srv.Domain = o.Hostname
	srv.MaxMessageBytes = outbound.MaxMessageBytes
	srv.MaxRecipients = outbound.MaxRecipients
	srv.ReadTimeout = 5 * time.Minute
	srv.WriteTimeout = 5 * time.Minute
	srv.TLSConfig = o.TLS
	srv.AllowInsecureAuth = o.InsecureAuth
	srv.EnableSMTPUTF8 = true
	srv.ErrorLog = logAdapter{o.Logger}
	return srv
}

type logAdapter struct{ l *slog.Logger }

func (a logAdapter) Printf(format string, v ...any) {
	a.l.Warn("submission: " + fmt.Sprintf(format, v...))
}
func (a logAdapter) Println(v ...any) {
	a.l.Warn("submission: " + strings.TrimSpace(fmt.Sprintln(v...)))
}

type backend struct {
	o       Options
	limiter *auth.Limiter
}

func smtpErr(code int, enh smtp.EnhancedCode, msg string) *smtp.SMTPError {
	return &smtp.SMTPError{Code: code, EnhancedCode: enh, Message: msg}
}

var (
	errRateLimited = smtpErr(421, smtp.EnhancedCode{4, 7, 0}, "Too many connections, try again later")
	errAuthNeeded  = smtpErr(530, smtp.EnhancedCode{5, 7, 0}, "Sign in first, with your email address and an app password")
	errAuthFailed  = smtpErr(535, smtp.EnhancedCode{5, 7, 8}, "Sign in with your email address and an app password (Settings, Security)")
	errAuthLimited = smtpErr(454, smtp.EnhancedCode{4, 7, 0}, "Too many failed attempts, try again in a minute")
	errTryLater    = smtpErr(451, smtp.EnhancedCode{4, 3, 0}, "Temporary failure, try again later")
	// errSecondFactor answers a right app password whose owner's workspace
	// requires two-step sign-in they have not set up.
	errSecondFactor = smtpErr(535, smtp.EnhancedCode{5, 7, 8}, "Your workspace requires two-step sign-in. Turn it on in the web app (Settings, Password & 2FA), then sign in again")
	errNoMailFrom   = smtpErr(503, smtp.EnhancedCode{5, 5, 1}, "Send MAIL FROM first")
	errNoRcpt       = smtpErr(554, smtp.EnhancedCode{5, 5, 1}, "No valid recipients")
	errBadRcpt      = smtpErr(553, smtp.EnhancedCode{5, 1, 3}, "That is not an email address")
	errBadMessage   = smtpErr(554, smtp.EnhancedCode{5, 6, 0}, "The message has no valid From address")
)

func (b *backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	ip := ""
	if a, ok := c.Conn().RemoteAddr().(*net.TCPAddr); ok {
		ip = a.IP.String()
	}
	if b.limiter.Exceeded(ip) {
		return nil, errRateLimited
	}
	b.limiter.Add(ip)
	return &session{b: b, ip: ip}, nil
}

type session struct {
	b     *backend
	ip    string
	id    *auth.Identity
	from  *string
	rcpts []string
}

var _ smtp.AuthSession = (*session)(nil)

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain, sasl.Login} }

func (s *session) Auth(mech string) (sasl.Server, error) {
	check := func(user, pass string) error {
		id, err := s.b.o.Auth.VerifyAppPassword(context.Background(), user, pass, auth.Meta{IP: s.ip, UserAgent: "SMTP"})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			return errAuthLimited
		case errors.Is(err, auth.ErrInvalidCredentials):
			return errAuthFailed
		case errors.Is(err, auth.ErrSecondFactor):
			return errSecondFactor
		case err != nil:
			s.b.o.Logger.Error("submission: sign in", "error", err)
			return errTryLater
		}
		s.id = id
		return nil
	}
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(identity, user, pass string) error {
			if identity != "" && identity != user {
				return errAuthFailed
			}
			return check(user, pass)
		}), nil
	case sasl.Login:
		return &loginServer{check: check}, nil
	}
	return nil, smtp.ErrAuthUnknownMechanism
}

func (s *session) Reset() {
	s.from = nil
	s.rcpts = nil
}

func (s *session) Logout() error { return nil }

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	if s.id == nil {
		return errAuthNeeded
	}
	s.Reset()
	f := strings.TrimSpace(from)
	s.from = &f
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if s.id == nil {
		return errAuthNeeded
	}
	if s.from == nil {
		return errNoMailFrom
	}
	a, err := mail.ParseAddress(to)
	if err != nil || a.Address != strings.TrimSpace(to) || !strings.Contains(to, "@") {
		return errBadRcpt
	}
	s.rcpts = append(s.rcpts, a.Address)
	return nil
}

func (s *session) Data(r io.Reader) error {
	if s.id == nil {
		return errAuthNeeded
	}
	if s.from == nil {
		return errNoMailFrom
	}
	if len(s.rcpts) == 0 {
		return errNoRcpt
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.send(ctx, raw); err != nil {
		var se *smtp.SMTPError
		if errors.As(err, &se) {
			return se
		}
		s.b.o.Logger.Error("submission: send", "error", err, "user", s.id.UserID)
		return errTryLater
	}
	return nil
}

// sender is an address the user may send as: an identity of an account.
type sender struct {
	acct     *jmap.Account
	identity string
	email    string
}

// send files the message in Sent and queues it.
func (s *session) send(ctx context.Context, raw []byte) error {
	raw, from, err := prepare(raw, s.b.o.Hostname, time.Now())
	if err != nil {
		return err
	}
	snd, err := s.senderFor(ctx, from)
	if err != nil {
		return err
	}
	j := s.b.o.JMAP
	sent, err := s.sentFolder(ctx, snd.acct)
	if err != nil {
		return err
	}
	blob, err := j.Upload(ctx, snd.acct, raw, "message/rfc822")
	if err != nil {
		return err
	}
	out, err := j.Call(ctx, s.id, "Email/import", map[string]any{
		"accountId": snd.acct.ID.String(),
		"emails": map[string]any{"m": map[string]any{
			"blobId": blob.String(), "mailboxIds": map[string]bool{sent: true}, "keywords": map[string]bool{"$seen": true},
		}},
	})
	if err != nil {
		return err
	}
	emailID, err := created(out, "m")
	if err != nil {
		return err
	}
	rcpt := make([]map[string]any, len(s.rcpts))
	for i, r := range s.rcpts {
		rcpt[i] = map[string]any{"email": r}
	}
	out, err = j.Call(ctx, s.id, "EmailSubmission/set", map[string]any{
		"accountId": snd.acct.ID.String(),
		"create": map[string]any{"s": map[string]any{
			"identityId": snd.identity, "emailId": emailID,
			"envelope": map[string]any{"mailFrom": map[string]any{"email": snd.email}, "rcptTo": rcpt},
		}},
	})
	if err == nil {
		_, err = created(out, "s")
	}
	if err != nil {
		// Not sent: the copy in Sent goes too.
		if _, derr := j.Call(ctx, s.id, "Email/set", map[string]any{"accountId": snd.acct.ID.String(), "destroy": []string{emailID}}); derr != nil {
			s.b.o.Logger.Error("submission: remove unsent copy", "error", derr, "user", s.id.UserID)
		}
		return err
	}
	return nil
}

// created returns the id of an object a /set or /import call created, or
// the SMTP error for why it did not.
func created(out json.RawMessage, key string) (string, error) {
	var r struct {
		Created    map[string]struct{ ID string } `json:"created"`
		NotCreated map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"notCreated"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", err
	}
	if c, ok := r.Created[key]; ok {
		return c.ID, nil
	}
	if e, ok := r.NotCreated[key]; ok {
		return "", refusal(e.Type, e.Description)
	}
	return "", fmt.Errorf("%s: neither created nor refused", key)
}

// refusal is the SMTP answer for a JMAP set error.
func refusal(typ, desc string) error {
	if desc == "" {
		desc = typ
	}
	switch typ {
	case "tooManyRecipients":
		return smtpErr(452, smtp.EnhancedCode{4, 5, 3}, desc)
	case "tooLarge":
		return smtpErr(552, smtp.EnhancedCode{5, 3, 4}, desc)
	case "invalidRecipients", "noRecipients":
		return smtpErr(553, smtp.EnhancedCode{5, 1, 3}, desc)
	case "forbiddenMailFrom", "forbiddenFrom":
		return smtpErr(550, smtp.EnhancedCode{5, 7, 1}, desc)
	case "overQuota":
		return smtpErr(552, smtp.EnhancedCode{5, 2, 2}, desc)
	}
	return smtpErr(550, smtp.EnhancedCode{5, 7, 1}, desc)
}

// senderFor finds the account and identity of a From address, looking at
// the primary account first.
func (s *session) senderFor(ctx context.Context, from string) (*sender, error) {
	j := s.b.o.JMAP
	accts, primary, err := j.AccountsFor(ctx, s.id)
	if err != nil {
		return nil, err
	}
	list := make([]*jmap.Account, 0, len(accts))
	for _, a := range accts {
		if !a.ReadOnly() {
			list = append(list, a)
		}
	}
	sort.Slice(list, func(i, k int) bool {
		if primary != nil && (list[i].ID == primary.ID) != (list[k].ID == primary.ID) {
			return list[i].ID == primary.ID
		}
		return list[i].Address < list[k].Address
	})
	for _, a := range list {
		out, err := j.Call(ctx, s.id, "Identity/get", map[string]any{"accountId": a.ID.String()})
		if err != nil {
			return nil, err
		}
		var r struct {
			List []struct{ ID, Email string } `json:"list"`
		}
		if err := json.Unmarshal(out, &r); err != nil {
			return nil, err
		}
		for _, id := range r.List {
			if strings.EqualFold(id.Email, from) {
				return &sender{acct: a, identity: id.ID, email: id.Email}, nil
			}
		}
	}
	return nil, smtpErr(550, smtp.EnhancedCode{5, 7, 1}, fmt.Sprintf("You cannot send as %s: use one of your own addresses as From", from))
}

func (s *session) sentFolder(ctx context.Context, a *jmap.Account) (string, error) {
	out, err := s.b.o.JMAP.Call(ctx, s.id, "Mailbox/get", map[string]any{"accountId": a.ID.String(), "properties": []string{"role"}})
	if err != nil {
		return "", err
	}
	var r struct {
		List []struct {
			ID   string  `json:"id"`
			Role *string `json:"role"`
		} `json:"list"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", err
	}
	for _, m := range r.List {
		if m.Role != nil && *m.Role == folders.Sent {
			return m.ID, nil
		}
	}
	return "", errors.New("the mailbox has no Sent folder")
}

// prepare checks the message's From and adds the Date and Message-ID a
// submission server supplies when the client left them out (RFC 6409 §8).
func prepare(raw []byte, hostname string, now time.Time) ([]byte, string, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, "", errBadMessage
	}
	froms, err := msg.Header.AddressList("From")
	if err != nil || len(froms) != 1 {
		return nil, "", errBadMessage
	}
	var add []string
	if msg.Header.Get("Date") == "" {
		add = append(add, "Date: "+now.Format(time.RFC1123Z))
	}
	if msg.Header.Get("Message-Id") == "" {
		host := hostname
		if host == "" {
			host = "mailsail.invalid"
		}
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		add = append(add, "Message-ID: <"+hex.EncodeToString(b)+"@"+host+">")
	}
	if len(add) > 0 {
		raw = append([]byte(strings.Join(add, "\r\n")+"\r\n"), raw...)
	}
	return raw, froms[0].Address, nil
}

// loginServer is the server side of AUTH LOGIN, which some mail apps
// still prefer: the user name and password, each after a prompt.
type loginServer struct {
	check func(user, pass string) error
	user  *string
	done  bool
}

func (l *loginServer) Next(response []byte) ([]byte, bool, error) {
	switch {
	case l.done:
		return nil, true, errors.New("unexpected response")
	case l.user == nil && response == nil:
		return []byte("Username:"), false, nil
	case l.user == nil:
		u := string(response)
		l.user = &u
		return []byte("Password:"), false, nil
	default:
		l.done = true
		return nil, true, l.check(*l.user, string(response))
	}
}
