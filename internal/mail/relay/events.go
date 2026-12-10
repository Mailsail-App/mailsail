package relay

import (
	"strconv"
	"strings"
	"time"
)

// Delivery event types (delivery_events.type).
const (
	EventDelivered   = "delivered"
	EventBouncedHard = "bounced_hard"
	EventBouncedSoft = "bounced_soft"
	EventComplaint   = "complaint"
	EventDeferred    = "deferred"
)

// SES: notifications from an identity or events from a configuration set.
type sesBounce struct {
	BounceType        string `json:"bounceType"`
	BounceSubType     string `json:"bounceSubType"`
	BouncedRecipients []struct {
		EmailAddress   string `json:"emailAddress"`
		DiagnosticCode string `json:"diagnosticCode"`
	} `json:"bouncedRecipients"`
	Timestamp string `json:"timestamp"`
}

type sesComplaint struct {
	ComplainedRecipients []struct {
		EmailAddress string `json:"emailAddress"`
	} `json:"complainedRecipients"`
	ComplaintFeedbackType string `json:"complaintFeedbackType"`
	Timestamp             string `json:"timestamp"`
}

type sesDelivery struct {
	Recipients   []string `json:"recipients"`
	SMTPResponse string   `json:"smtpResponse"`
	Timestamp    string   `json:"timestamp"`
}

type sesDeliveryDelay struct {
	DelayType         string `json:"delayType"`
	DelayedRecipients []struct {
		EmailAddress   string `json:"emailAddress"`
		DiagnosticCode string `json:"diagnosticCode"`
	} `json:"delayedRecipients"`
	Timestamp string `json:"timestamp"`
}

// kind is the notification's type, from either SES format.
func (n *sesNotification) kind() string {
	if n.EventType != "" {
		return n.EventType
	}
	return n.NotificationType
}

func parseTime(v string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z0700", time.RFC1123Z} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

// sesEvents converts an SES bounce, complaint, delivery or delay
// notification. snsID (unique per notification) makes repeats detectable.
func sesEvents(n *sesNotification, snsID string) []DeliveryEvent {
	var out []DeliveryEvent
	add := func(rcpt, typ, detail, at string) {
		out = append(out, DeliveryEvent{ProviderMessageID: n.Mail.MessageID, Recipient: rcpt, Type: typ, Detail: detail,
			ExternalID: snsID + ":" + strings.ToLower(rcpt), At: parseTime(at)})
	}
	switch n.kind() {
	case "Bounce":
		if b := n.Bounce; b != nil {
			typ := EventBouncedSoft
			if b.BounceType == "Permanent" {
				typ = EventBouncedHard
			}
			for _, r := range b.BouncedRecipients {
				detail := strings.TrimSpace(b.BounceType + " " + b.BounceSubType + ": " + r.DiagnosticCode)
				add(r.EmailAddress, typ, detail, b.Timestamp)
			}
		}
	case "Complaint":
		if c := n.Complaint; c != nil {
			for _, r := range c.ComplainedRecipients {
				add(r.EmailAddress, EventComplaint, c.ComplaintFeedbackType, c.Timestamp)
			}
		}
	case "Delivery":
		if d := n.Delivery; d != nil {
			for _, r := range d.Recipients {
				add(r, EventDelivered, d.SMTPResponse, d.Timestamp)
			}
		}
	case "DeliveryDelay":
		if d := n.DeliveryDelay; d != nil {
			for _, r := range d.DelayedRecipients {
				add(r.EmailAddress, EventDeferred, strings.TrimSpace(d.DelayType+": "+r.DiagnosticCode), d.Timestamp)
			}
		}
	}
	return out
}

// resendEvents converts a Resend email.* event about sent mail.
func resendEvents(ev *resendEvent, svixID string) []DeliveryEvent {
	var typ, detail string
	switch ev.Type {
	case "email.delivered":
		typ = EventDelivered
	case "email.delivery_delayed":
		typ = EventDeferred
	case "email.complained":
		typ = EventComplaint
	case "email.bounced":
		typ = EventBouncedHard
		if b := ev.Data.Bounce; b != nil {
			if b.Type != "" && !strings.EqualFold(b.Type, "Permanent") {
				typ = EventBouncedSoft
			}
			detail = strings.TrimSpace(b.Type + " " + b.SubType + ": " + b.Message)
		}
	default:
		return nil
	}
	var out []DeliveryEvent
	for _, to := range ev.Data.To {
		rcpt := extractAddress(to)
		out = append(out, DeliveryEvent{ProviderMessageID: ev.Data.EmailID, Recipient: rcpt, Type: typ, Detail: detail,
			ExternalID: svixID + ":" + strings.ToLower(rcpt), At: parseTime(ev.CreatedAt)})
	}
	return out
}

// postmarkEvent is a Postmark webhook payload (bounce, spam complaint or
// delivery).
type postmarkEvent struct {
	RecordType  string `json:"RecordType"`
	ID          int64  `json:"ID"`
	Type        string `json:"Type"`
	MessageID   string `json:"MessageID"`
	Email       string `json:"Email"`
	Recipient   string `json:"Recipient"`
	Description string `json:"Description"`
	Details     string `json:"Details"`
	BouncedAt   string `json:"BouncedAt"`
	DeliveredAt string `json:"DeliveredAt"`
}

// postmarkHardBounces are bounce types after which the address is dead.
var postmarkHardBounces = map[string]bool{"HardBounce": true, "BadEmailAddress": true, "ManuallyDeactivated": true}

func postmarkEvents(ev *postmarkEvent) []DeliveryEvent {
	e := DeliveryEvent{ProviderMessageID: ev.MessageID, ExternalID: ev.RecordType + ":" + strconv.FormatInt(ev.ID, 10)}
	switch ev.RecordType {
	case "Bounce":
		e.Recipient, e.Type, e.At = ev.Email, EventBouncedSoft, parseTime(ev.BouncedAt)
		if postmarkHardBounces[ev.Type] {
			e.Type = EventBouncedHard
		}
		e.Detail = strings.TrimSpace(ev.Type + ": " + ev.Description)
	case "SpamComplaint":
		e.Recipient, e.Type, e.At, e.Detail = ev.Email, EventComplaint, parseTime(ev.BouncedAt), ev.Type
	case "Delivery":
		e.Recipient, e.Type, e.At, e.Detail = ev.Recipient, EventDelivered, parseTime(ev.DeliveredAt), ev.Details
		e.ExternalID = "Delivery:" + ev.MessageID + ":" + strings.ToLower(ev.Recipient)
	default:
		return nil
	}
	if e.Recipient == "" || e.ProviderMessageID == "" {
		return nil
	}
	return []DeliveryEvent{e}
}
