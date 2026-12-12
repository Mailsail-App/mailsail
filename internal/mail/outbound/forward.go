package outbound

import (
	"context"
	"fmt"
	"html"
	"net/mail"
	"strings"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/mail/inbound"
	mailmime "github.com/mailsail-app/mailsail/internal/mail/mime"
)

// SendForward queues a copy of a received message that a rule forwards.
// It goes out from the mailbox (the original sender's domain would fail
// DMARC on our relay) with Reply-To set to the original sender, and is not
// filed in Sent. It counts against the workspace's sending limits.
func (s *Service) SendForward(ctx context.Context, f inbound.Forward) error {
	to := normalizeAddress(strings.TrimSpace(f.To))
	if !validAddress(to) || f.Msg == nil {
		return ErrNotSent
	}
	mb, dom, prov, err := s.sendingAs(ctx, f.TenantID, f.MailboxID, to)
	if err != nil {
		return err
	}
	m := f.Msg
	oneLine := strings.NewReplacer("\r", " ", "\n", " ")
	subject := oneLine.Replace(m.Subject)
	if l := strings.ToLower(subject); !strings.HasPrefix(l, "fwd:") && !strings.HasPrefix(l, "fw:") {
		subject = "Fwd: " + subject
	}
	addr := func(a *mailmime.Address) string {
		if a == nil {
			return ""
		}
		return (&mail.Address{Name: a.Name, Address: a.Email}).String()
	}
	addrs := func(list []mailmime.Address) string {
		var out []string
		for i := range list {
			out = append(out, addr(&list[i]))
		}
		return strings.Join(out, ", ")
	}
	type field struct{ name, value string }
	fields := []field{{"From", addr(m.From)}}
	if !m.Date.IsZero() {
		fields = append(fields, field{"Date", m.Date.Format("Mon, 2 Jan 2006 15:04:05 -0700")})
	}
	fields = append(fields, field{"Subject", oneLine.Replace(m.Subject)}, field{"To", addrs(m.To)})
	if len(m.Cc) > 0 {
		fields = append(fields, field{"Cc", addrs(m.Cc)})
	}
	var text, htmlHead strings.Builder
	text.WriteString("---------- Forwarded message ----------\n")
	htmlHead.WriteString(`<div>---------- Forwarded message ----------<br>`)
	for _, fl := range fields {
		fmt.Fprintf(&text, "%s: %s\n", fl.name, fl.value)
		fmt.Fprintf(&htmlHead, "%s: %s<br>", fl.name, html.EscapeString(fl.value))
	}
	text.WriteString("\n")
	text.WriteString(m.Text)
	htmlHead.WriteString("</div><br>")
	body := ""
	if m.HTML != "" {
		body = htmlHead.String() + m.HTML
	}
	var atts []AttachmentInput
	for _, a := range m.Attachments {
		atts = append(atts, AttachmentInput{Filename: a.Filename, ContentType: a.ContentType, Content: a.Data})
	}
	hops := strings.Join(f.Hops, ", ")
	extra := [][2]string{{inbound.ForwardedHeader, oneLine.Replace(hops)}}
	if m.From != nil && validAddress(m.From.Email) {
		extra = append(extra, [2]string{"Reply-To", m.From.Email})
	}
	d := draft{
		From: &mail.Address{Name: mb.DisplayName, Address: mb.Address}, To: []*mail.Address{{Address: to}},
		Subject: subject, Text: text.String(), HTML: body, Date: s.now(), Attachments: atts,
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + dom.Name, Extra: extra,
	}
	if m.MessageID != "" {
		d.References = append(append([]string{}, m.References...), m.MessageID)
	}
	raw, err := d.build()
	if err != nil {
		return fmt.Errorf("build forward: %w", err)
	}
	if len(raw) > inbound.MaxForwardSize*4/3+(1<<20) {
		return ErrNotSent
	}
	jobID, err := s.queueRaw(ctx, f.TenantID, mb, mb.Address, dom, prov, raw, []string{to}, d.MessageID)
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("forward").Inc()
	s.logger.InfoContext(ctx, "forward queued", "tenant_id", f.TenantID, "job_id", jobID, "relay", prov.Kind)
	return nil
}

// SendUnsubscribe sends the message a list asks for in a mailto
// List-Unsubscribe address, from the mailbox that is subscribed.
func (s *Service) SendUnsubscribe(ctx context.Context, tenantID, mailboxID uuid.UUID, to, subject, body string) error {
	to = normalizeAddress(strings.TrimSpace(to))
	if !validAddress(to) {
		return ErrNotSent
	}
	mb, dom, prov, err := s.sendingAs(ctx, tenantID, mailboxID, to)
	if err != nil {
		return err
	}
	if strings.TrimSpace(subject) == "" {
		subject = "unsubscribe"
	}
	if strings.TrimSpace(body) == "" {
		body = "unsubscribe"
	}
	d := draft{
		From: &mail.Address{Name: mb.DisplayName, Address: mb.Address}, To: []*mail.Address{{Address: to}},
		Subject: strings.NewReplacer("\r", " ", "\n", " ").Replace(subject), Text: body, Date: s.now(),
		MessageID: uuid.Must(uuid.NewV7()).String() + "@" + dom.Name,
		Extra:     [][2]string{{"Auto-Submitted", "auto-generated"}, {"X-Auto-Response-Suppress", "All"}},
	}
	raw, err := d.build()
	if err != nil {
		return fmt.Errorf("build unsubscribe: %w", err)
	}
	jobID, err := s.queueRaw(ctx, tenantID, mb, mb.Address, dom, prov, raw, []string{to}, d.MessageID)
	if err != nil {
		return err
	}
	s.m.Submitted.WithLabelValues("unsubscribe").Inc()
	s.logger.InfoContext(ctx, "unsubscribe queued", "tenant_id", tenantID, "job_id", jobID, "relay", prov.Kind)
	return nil
}
