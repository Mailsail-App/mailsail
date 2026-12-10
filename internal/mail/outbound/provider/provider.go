// Package provider sends finished messages through a relay: any SMTP
// server, Amazon SES, Resend or Postmark. Each implementation turns the
// relay's answers into the same two kinds of failure, temporary (try again
// later) and permanent (give up), so the send queue treats them alike.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Kinds.
const (
	KindSMTP     = "smtp"
	KindSES      = "ses"
	KindResend   = "resend"
	KindPostmark = "postmark"
)

// Message is one message ready to leave.
type Message struct {
	// MailFrom is the envelope sender, Recipients the envelope recipients
	// (To, Cc and Bcc together).
	MailFrom   string
	Recipients []string
	// Raw is the final message, DKIM-signed when the relay passes raw
	// messages through unchanged (SMTP, SES).
	Raw []byte
	// IdempotencyKey identifies the send attempt across retries. Relays
	// that support idempotency keys (Resend) use it to drop duplicates.
	IdempotencyKey string
}

// Sender sends through one relay account.
type Sender interface {
	// Send hands the message to the relay and returns the relay's id for
	// it, which later delivery events refer to.
	Send(ctx context.Context, m Message) (string, error)
	// Check verifies the account settings by talking to the relay without
	// sending anything. Its error carries the relay's own message.
	Check(ctx context.Context) error
	// SignsWithOwnKey reports whether Mailsail must DKIM-sign the message
	// itself (the relay sends it unchanged) rather than the relay signing.
	SignsWithOwnKey() bool
}

// Error is a failure reported by a relay.
type Error struct {
	// Permanent failures are not retried.
	Permanent bool
	// Status is the HTTP status or SMTP reply code, when there was one.
	Status int
	// Message is the relay's explanation, safe to show to an admin.
	Message string
}

func (e *Error) Error() string {
	kind := "temporary"
	if e.Permanent {
		kind = "permanent"
	}
	if e.Status != 0 {
		return fmt.Sprintf("%s relay error %d: %s", kind, e.Status, e.Message)
	}
	return fmt.Sprintf("%s relay error: %s", kind, e.Message)
}

// IsPermanent reports whether err is a relay failure that retrying will not
// fix. Anything else (network trouble, timeouts) is temporary.
func IsPermanent(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Permanent
}

// RelayMessage is the relay's explanation of err, or err's text.
func RelayMessage(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Message
	}
	return err.Error()
}

func temporary(status int, msg string) *Error { return &Error{Status: status, Message: msg} }
func permanent(status int, msg string) *Error {
	return &Error{Permanent: true, Status: status, Message: msg}
}

// httpFailure classifies an HTTP API error: rate limits, timeouts and
// server errors are temporary; other client errors are permanent.
func httpFailure(status int, msg string) *Error {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = http.StatusText(status)
	}
	if status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500 {
		return temporary(status, msg)
	}
	return permanent(status, msg)
}

// defaultClient is used by the HTTP relays.
var defaultClient = &http.Client{Timeout: 60 * time.Second}

// apiFields are what the API relays need from a raw message.
type apiFields struct {
	msg          *mailmime.Message
	to, cc, bcc  []string
	extraHeaders [][2]string
}

// fieldsOf splits a message for relays that build their own MIME from
// fields. Envelope recipients not named in To or Cc become Bcc.
func fieldsOf(m Message) apiFields {
	p := mailmime.ParseBytes(m.Raw)
	f := apiFields{msg: p}
	seen := map[string]bool{}
	for _, a := range p.To {
		f.to = append(f.to, a.Email)
		seen[strings.ToLower(a.Email)] = true
	}
	for _, a := range p.Cc {
		f.cc = append(f.cc, a.Email)
		seen[strings.ToLower(a.Email)] = true
	}
	for _, r := range m.Recipients {
		if !seen[strings.ToLower(r)] {
			f.bcc = append(f.bcc, r)
		}
	}
	// Keep the threading headers, so replies stay in the conversation on
	// the recipient's side.
	// The API relays insist on a To; borrow one from Bcc (or Cc) when the
	// message has none.
	if len(f.to) == 0 && len(f.bcc) > 0 {
		f.to, f.bcc = f.bcc[:1], f.bcc[1:]
	} else if len(f.to) == 0 && len(f.cc) > 0 {
		f.to, f.cc = f.cc[:1], f.cc[1:]
	}
	if p.MessageID != "" {
		f.extraHeaders = append(f.extraHeaders, [2]string{"Message-ID", "<" + p.MessageID + ">"})
	}
	if len(p.InReplyTo) > 0 {
		f.extraHeaders = append(f.extraHeaders, [2]string{"In-Reply-To", angle(p.InReplyTo)})
	}
	if len(p.References) > 0 {
		f.extraHeaders = append(f.extraHeaders, [2]string{"References", angle(p.References)})
	}
	return f
}

func angle(ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = "<" + id + ">"
	}
	return strings.Join(out, " ")
}

// formatAddress renders a From address for an API relay.
func formatAddress(a *mailmime.Address) string {
	if a == nil {
		return ""
	}
	if a.Name == "" {
		return a.Email
	}
	return (&mail.Address{Name: a.Name, Address: a.Email}).String()
}
