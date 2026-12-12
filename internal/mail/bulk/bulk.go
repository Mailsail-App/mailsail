// Package bulk recognises newsletters and promotions by their headers and
// reads how to unsubscribe from them (RFC 2369, RFC 8058).
package bulk

import (
	"net/mail"
	"net/url"
	"strings"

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

// espHeaders are header fields bulk-mail services add to what they send.
var espHeaders = []string{
	"X-Campaign", "X-Campaign-Id", "X-CampaignID", "X-Mailchimp-Campaign", "X-MC-User", "X-Mailgun-Tag",
	"X-Mailgun-Campaign-Id", "X-SG-EID", "X-SFMC-Stack", "X-Marketo-Id", "X-MarketoID", "X-CSA-Complaints",
	"X-Mailjet-Campaign", "X-Sendinblue-Campaign", "X-Brevo-Campaign", "X-Klaviyo-Campaign", "X-HubSpot-Campaign",
	"X-Iterable-Campaign", "X-Customerio-Campaign", "X-Constant-Contact", "X-Emarsys-Campaign", "X-Mailer-RecptId",
	"X-rpcampaign", "X-Report-Abuse-To", "X-Newsletter",
}

// espMailers are names bulk-mail software puts in X-Mailer.
var espMailers = []string{
	"mailchimp", "sendgrid", "mailgun", "campaign monitor", "createsend", "klaviyo", "hubspot", "marketo", "salesforce",
	"exacttarget", "sendinblue", "brevo", "mailjet", "constant contact", "mailerlite", "convertkit", "substack", "beehiiv",
	"acoustic", "braze", "iterable", "customer.io", "phplist", "sendy", "listmonk", "mautic", "acumbamail", "getresponse",
}

// Classify reads the headers of m.
func Classify(m *mailmime.Message) Info {
	var info Info
	h := m.Header
	info.Unsubscribe = ParseUnsubscribe(h.Get("List-Unsubscribe"), h.Get("List-Unsubscribe-Post"))
	if h.Has("List-Post") {
		v := strings.ToLower(strings.TrimSpace(h.Get("List-Post")))
		// "List-Post: NO" says nobody may post: an announcement list.
		info.Discussion = v != "" && v != "no"
	}
	add := func(reason string) { info.Reasons = append(info.Reasons, reason) }
	if info.Any() {
		add("list-unsubscribe")
	}
	if info.OneClick {
		add("list-unsubscribe-post")
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk":
		add("precedence-bulk")
	case "list":
		if !info.Discussion {
			add("precedence-list")
		}
	}
	for _, f := range espHeaders {
		if h.Has(f) {
			add("esp:" + strings.ToLower(f))
			break
		}
	}
	mailer := strings.ToLower(h.Get("X-Mailer"))
	for _, n := range espMailers {
		if mailer != "" && strings.Contains(mailer, n) {
			add("x-mailer:" + n)
			break
		}
	}
	if h.Has("Feedback-ID") {
		add("feedback-id")
	}
	if h.Has("List-Id") && !info.Discussion {
		add("list-id")
	}
	// Mail people write to a discussion list is not a promotion, even
	// though lists add List-Unsubscribe; a bulk sender's own markers still
	// count.
	if info.Discussion {
		for _, r := range info.Reasons {
			if strings.HasPrefix(r, "esp:") || strings.HasPrefix(r, "x-mailer:") || r == "precedence-bulk" {
				info.Bulk = true
			}
		}
		return info
	}
	info.Bulk = len(info.Reasons) > 0
	return info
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
