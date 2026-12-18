// Package bulk recognises newsletters and promotions by their headers and
// reads how to unsubscribe from them (RFC 2369, RFC 8058).
package bulk

import (
	"net/mail"
	"net/url"
	"strings"

	"github.com/emersion/go-message"

	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// Keyword marks a newsletter or promotion.
const Keyword = "$promotion"

// Info is what the headers say about a message.
type Info struct {
	// Bulk is true for newsletters and promotions: mail sent to many
	// people at once by a sender, not a discussion list.
	Bulk bool
	// Discussion is true for a mailing list people post to (List-Post).
	Discussion bool
	// Reasons are the headers that decided it.
	Reasons []string
	// AutoReply is true for an automatic reply (Auto-Submitted:
	// auto-replied), which is never a promotion.
	AutoReply bool
	Unsubscribe
}

// Unsubscribe is how to leave a list.
type Unsubscribe struct {
	// URL is an https address; Mail is a mailto address (with any
	// subject and body as query).
	URL  string
	Mail string
	// OneClick means the sender asks for an RFC 8058 POST to URL.
	OneClick bool
}

// Any reports whether there is a way to unsubscribe.
func (u Unsubscribe) Any() bool { return u.URL != "" || u.Mail != "" }

// Signals come in two strengths. A marketing signal alone makes a
// message a promotion. A sending signal says only that the message came
// through bulk-mail infrastructure, which sends receipts, password resets,
// alerts and person-to-person mail too (Amazon SES puts Feedback-ID on
// every message): it counts only together with a way to unsubscribe.
// List-Unsubscribe and List-Id alone are notifications as often as
// newsletters (GitHub, Jira), so they do not count either.

// marketingHeaders are header fields marketing services add to campaigns.
var marketingHeaders = []string{
	"X-Campaign", "X-Campaign-Id", "X-CampaignID", "X-Mailchimp-Campaign", "X-MC-User", "X-Mailgun-Campaign-Id",
	"X-Marketo-Id", "X-MarketoID", "X-Mailjet-Campaign", "X-Sendinblue-Campaign", "X-Brevo-Campaign",
	"X-Klaviyo-Campaign", "X-HubSpot-Campaign", "X-Iterable-Campaign", "X-Customerio-Campaign", "X-Constant-Contact",
	"X-Emarsys-Campaign", "X-rpcampaign", "X-Newsletter",
}

// sendingHeaders are header fields sending services add to everything
// they send, campaigns or not.
var sendingHeaders = []string{
	"X-SG-EID", "X-Mailgun-Tag", "X-SFMC-Stack", "X-CSA-Complaints", "X-Mailer-RecptId", "X-Report-Abuse-To",
}

// marketingMailers are names marketing software puts in X-Mailer.
var marketingMailers = []string{
	"mailchimp", "campaign monitor", "createsend", "klaviyo", "hubspot", "marketo", "constant contact", "mailerlite",
	"convertkit", "substack", "beehiiv", "phplist", "sendy", "listmonk", "mautic", "acumbamail", "getresponse",
}

// sendingMailers are names sending services put in X-Mailer.
var sendingMailers = []string{
	"sendgrid", "mailgun", "salesforce", "exacttarget", "sendinblue", "brevo", "mailjet", "acoustic", "braze",
	"iterable", "customer.io",
}

// Classify reads the headers of m.
func Classify(m *mailmime.Message) Info {
	var info Info
	h := m.Header
	info.Unsubscribe = ParseUnsubscribe(h.Get("List-Unsubscribe"), h.Get("List-Unsubscribe-Post"))
	announcement := false
	if h.Has("List-Post") {
		v := strings.ToLower(strings.TrimSpace(h.Get("List-Post")))
		// "List-Post: NO" says nobody may post: an announcement list.
		info.Discussion = v != "" && v != "no"
		announcement = v == "no"
	}
	var marketing, sending bool
	add := func(reason string) { info.Reasons = append(info.Reasons, reason) }
	if info.Any() {
		add("list-unsubscribe")
	}
	if info.OneClick {
		// RFC 8058 one-click unsubscribe is what Gmail and Yahoo require
		// of bulk marketing senders.
		add("list-unsubscribe-post")
		marketing = true
	}
	if announcement {
		add("announcement-list")
		marketing = true
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk":
		add("precedence-bulk")
		sending = true
	case "list":
		if !info.Discussion {
			add("precedence-list")
			sending = true
		}
	}
	for _, f := range marketingHeaders {
		if h.Has(f) {
			add("esp:" + strings.ToLower(f))
			marketing = true
			break
		}
	}
	for _, f := range sendingHeaders {
		if h.Has(f) {
			add("esp:" + strings.ToLower(f))
			sending = true
			break
		}
	}
	if mailer := strings.ToLower(h.Get("X-Mailer")); mailer != "" {
		for _, n := range marketingMailers {
			if strings.Contains(mailer, n) {
				add("x-mailer:" + n)
				marketing = true
				break
			}
		}
		if !marketing {
			for _, n := range sendingMailers {
				if strings.Contains(mailer, n) {
					add("x-mailer:" + n)
					sending = true
					break
				}
			}
		}
	}
	if h.Has("Feedback-ID") {
		add("feedback-id")
		sending = true
	}
	if h.Has("List-Id") && !info.Discussion {
		add("list-id")
	}
	if autoReplied(h) {
		info.AutoReply = true
		return info
	}
	if info.Discussion {
		// Mail people write to a discussion list is not a promotion, even
		// though lists add List-Unsubscribe; a marketing sender's own
		// markers still count.
		info.Bulk = marketing
		return info
	}
	info.Bulk = marketing || (sending && info.Any())
	return info
}

// autoReplied reports whether the message is an automatic reply, such as
// an out-of-office message (RFC 3834 Auto-Submitted, or the X-Autoreply
// and X-Autorespond fields some servers use instead).
func autoReplied(h message.Header) bool {
	v := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted")))
	return strings.HasPrefix(v, "auto-replied") || h.Has("X-Autoreply") || h.Has("X-Autorespond")
}

// ParseUnsubscribe reads List-Unsubscribe (a list of <URI>) and
// List-Unsubscribe-Post. Only https and mailto addresses are kept.
func ParseUnsubscribe(header, post string) Unsubscribe {
	var u Unsubscribe
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, "<") || !strings.HasSuffix(part, ">") {
			continue
		}
		raw := strings.Join(strings.Fields(part[1:len(part)-1]), "")
		p, err := url.Parse(raw)
		if err != nil || len(raw) > 2000 {
			continue
		}
		switch strings.ToLower(p.Scheme) {
		case "https":
			if u.URL == "" && p.Host != "" && p.User == nil {
				u.URL = p.String()
			}
		case "mailto":
			if u.Mail == "" {
				if addr, _, _ := MailtoParts(raw); addr != "" {
					u.Mail = raw
				}
			}
		}
	}
	u.OneClick = u.URL != "" && strings.EqualFold(strings.Join(strings.Fields(post), ""), "List-Unsubscribe=One-Click")
	return u
}

// MailtoParts splits a mailto URI into one address, a subject and a body.
// The address is empty when the URI is not usable.
func MailtoParts(raw string) (addr, subject, body string) {
	p, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(p.Scheme, "mailto") {
		return "", "", ""
	}
	to := p.Opaque
	if to == "" {
		to = p.Path
	}
	if dec, err := url.PathUnescape(to); err == nil {
		to = dec
	}
	q := p.Query()
	if to == "" {
		to = q.Get("to")
	}
	if strings.Contains(to, ",") {
		return "", "", "" // one address only
	}
	a, err := mail.ParseAddress(to)
	if err != nil || !strings.Contains(a.Address, "@") {
		return "", "", ""
	}
	clean := func(s string, n int) string {
		if n < 1000 {
			s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
		}
		if len(s) > n {
			s = s[:n]
		}
		return strings.ToValidUTF8(s, "")
	}
	return strings.ToLower(a.Address), clean(q.Get("subject"), 200), clean(q.Get("body"), 2000)
}
