//go:build integration

package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

const eventsTopic = "arn:aws:sns:us-east-1:123456789012:mailsail-events"

// recordingSink keeps the delivery events relays report.
type recordingSink struct {
	mu   sync.Mutex
	evs  []DeliveryEvent
	fail bool
}

func (r *recordingSink) RecordEvents(_ context.Context, _ dbgen.SenderProvider, evs []DeliveryEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return errors.New("database down")
	}
	r.evs = append(r.evs, evs...)
	return nil
}

func (r *recordingSink) take() []DeliveryEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.evs
	r.evs = nil
	return out
}

// fakeSendAPIs serves the account checks of SES and Postmark.
func (e *env) fakeSendAPIs() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/email/account":
			if !strings.Contains(r.Header.Get("Authorization"), "Credential=AKIAIOSFODNN7EXAMPLE/") {
				w.Header().Set("X-Amzn-Errortype", "UnrecognizedClientException")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"The security token included in the request is invalid."}`)
				return
			}
			_, _ = io.WriteString(w, `{"SendingEnabled":true}`)
		case r.URL.Path == "/server":
			if r.Header.Get("X-Postmark-Server-Token") != "pm-server-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"ErrorCode":10,"Message":"The Server Token you provided in the X-Postmark-Server-Token request header was invalid."}`)
				return
			}
			_, _ = io.WriteString(w, `{"ID":1,"Name":"Test"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	e.t.Cleanup(srv.Close)
	e.svc.sendEndpoints[KindSES] = srv.URL
	e.svc.sendEndpoints[KindPostmark] = srv.URL
}

func wantCode(t *testing.T, err error, code string) *apperr.Error {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
	return ae
}

// M3 acceptance: saving a relay tests the connection first; on failure
// nothing is saved and the relay's own error is shown.
func TestSendingRelayCheckedBeforeSave(t *testing.T) {
	e := newEnv(t)
	e.fakeSendAPIs()
	before := e.count(`SELECT count(*) FROM sender_providers`)

	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	port := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	cases := []struct {
		in   CreateInput
		says string
	}{
		{CreateInput{Kind: KindSMTP, Name: "x", Send: true, Host: "127.0.0.1", Port: port, TLS: "none"}, "connection refused"},
		{CreateInput{Kind: KindSES, Name: "x", Send: true, Region: "us-east-1", AccessKeyID: "AKIAWRONGWRONGWRONG1", SecretAccessKey: "secret"}, "security token included in the request is invalid"},
		{CreateInput{Kind: KindPostmark, Name: "x", Send: true, ServerToken: "wrong-token"}, "Server Token you provided"},
		{CreateInput{Kind: KindResend, Name: "x", Send: true, APIKey: "re_wrong_key_999"}, "API key is invalid"},
	}
	for _, c := range cases {
		_, err := e.svc.Create(e.ctx, e.admin, c.in, auth.Meta{})
		ae := wantCode(t, err, "relay_check_failed")
		if !strings.Contains(ae.Message, c.says) {
			t.Errorf("%s: message %q does not carry the relay's error", c.in.Kind, ae.Message)
		}
	}
	if n := e.count(`SELECT count(*) FROM sender_providers`); n != before {
		t.Fatalf("failed checks saved %d relays", n-before)
	}

	// Settings that are wrong on their face are refused before any check.
	for _, in := range []CreateInput{
		{Kind: KindSMTP, Name: "x", Receive: true, Host: "smtp.example.org"},
		{Kind: KindSMTP, Name: "x", Send: true},
		{Kind: KindSMTP, Name: "x", Send: true, Host: "smtp.example.org", Port: 70000},
		{Kind: KindSMTP, Name: "x", Send: true, Host: "smtp.example.org", TLS: "maybe"},
		{Kind: KindSMTP, Name: "x", Send: true, Host: "smtp.example.org", Username: "u"},
		{Kind: KindSES, Name: "x", Send: true, Region: "moon-1", AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "s"},
		{Kind: KindSES, Name: "x", Send: true, Region: "us-east-1", AccessKeyID: "nope", SecretAccessKey: "s"},
		{Kind: KindSES, Name: "x", Send: true, Region: "us-east-1", AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "s", EventsTopicARN: "bad"},
		{Kind: KindPostmark, Name: "x", Send: true},
		{Kind: KindSMTP, Name: "x"},
	} {
		if _, err := e.svc.Create(e.ctx, e.admin, in, auth.Meta{}); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}

	ses, err := e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindSES, Name: "SES out", Send: true, Region: "us-east-1",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG", EventsTopicARN: eventsTopic}, auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if !ses.Outbound || !ses.IsDefault || ses.WebhookURL == "" {
		t.Errorf("first sending relay: %+v", ses)
	}
	pm, err := e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindPostmark, Name: "Postmark", Send: true, ServerToken: "pm-server-token"}, auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if pm.IsDefault || !strings.Contains(pm.WebhookURL, "postmark:") {
		t.Errorf("second relay: %+v", pm)
	}
	raw, _ := json.Marshal([]View{ses, pm})
	for _, secret := range []string{"wJalrXUtnFEMI", "pm-server-token"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("view leaks %s", secret)
		}
	}

	// Only one relay is the default at a time; receive-only ones cannot be.
	if _, err := e.svc.SetDefault(e.ctx, e.admin, pm.ID, auth.Meta{}); err != nil {
		t.Fatal(err)
	}
	list, _ := e.svc.List(e.ctx, e.admin)
	var defaults []string
	for _, v := range list {
		if v.IsDefault {
			defaults = append(defaults, v.Name)
		}
	}
	if !slices.Equal(defaults, []string{"Postmark"}) {
		t.Errorf("defaults %v", defaults)
	}
	_, err = e.svc.SetDefault(e.ctx, e.admin, e.ses.ID, auth.Meta{})
	wantCode(t, err, "relay_does_not_send")
	if n := e.count(`SELECT count(*) FROM audit_logs WHERE action = 'relay.default'`); n != 1 {
		t.Errorf("%d default audit entries", n)
	}
	s, err := e.svc.Sender(e.provider(pm.ID))
	if err != nil || s.SignsWithOwnKey() {
		t.Errorf("Postmark sender %v %v", s, err)
	}
	if _, err := e.svc.Sender(e.provider(e.ses.ID)); err == nil {
		t.Error("receive-only relay gave a sender")
	}
}

func (e *env) provider(id interface{ String() string }) dbgen.SenderProvider {
	e.t.Helper()
	var p dbgen.SenderProvider
	if err := e.pool.QueryRow(e.ctx, `SELECT id, tenant_id, kind, name, config_enc, inbound, outbound, is_default, status FROM sender_providers WHERE id = $1`, id.String()).
		Scan(&p.ID, &p.TenantID, &p.Kind, &p.Name, &p.ConfigEnc, &p.Inbound, &p.Outbound, &p.IsDefault, &p.Status); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// Bounce, complaint and delivery webhooks from each relay reach the sink;
// unauthenticated ones do not.
func TestDeliveryEventWebhooks(t *testing.T) {
	e := newEnv(t)
	e.fakeSendAPIs()
	sink := &recordingSink{}
	e.svc.SetEventSink(sink)

	// SES: events arrive on their own topic.
	ses, err := e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindSES, Name: "SES out", Send: true, Region: "us-east-1",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "s", EventsTopicARN: eventsTopic}, auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	bounce, _ := json.Marshal(map[string]any{
		"eventType": "Bounce", "mail": map[string]any{"messageId": "ses-out-1"},
		"bounce": map[string]any{"bounceType": "Permanent", "bounceSubType": "General", "timestamp": "2026-12-10T10:00:00.000Z",
			"bouncedRecipients": []map[string]string{{"emailAddress": "gone@example.org", "diagnosticCode": "smtp; 550 5.1.1 user unknown"}}},
	})
	n := e.snsNotification(string(bounce))
	n.TopicArn = eventsTopic
	e.sign(&n)
	if rec := e.post(ses, nil, mustJSON(n)); rec.Code != http.StatusOK {
		t.Fatalf("SES bounce: %d %s", rec.Code, rec.Body)
	}
	complaint, _ := json.Marshal(map[string]any{
		"notificationType": "Complaint", "mail": map[string]any{"messageId": "ses-out-1"},
		"complaint": map[string]any{"complaintFeedbackType": "abuse", "complainedRecipients": []map[string]string{{"emailAddress": "angry@example.org"}}},
	})
	n = e.snsNotification(string(complaint))
	n.TopicArn = eventsTopic
	e.sign(&n)
	if rec := e.post(ses, nil, mustJSON(n)); rec.Code != http.StatusOK {
		t.Fatalf("SES complaint: %d", rec.Code)
	}
	wrongTopic := e.snsNotification(string(bounce)) // the receiving topic, not this relay's
	if rec := e.post(ses, nil, mustJSON(wrongTopic)); rec.Code != http.StatusUnauthorized {
		t.Errorf("SES events on another topic: %d", rec.Code)
	}
	evs := sink.take()
	if len(evs) != 2 || evs[0].Type != EventBouncedHard || evs[0].Recipient != "gone@example.org" || !strings.Contains(evs[0].Detail, "550 5.1.1") ||
		evs[0].ProviderMessageID != "ses-out-1" || evs[0].At.IsZero() || evs[1].Type != EventComplaint {
		t.Fatalf("SES events: %+v", evs)
	}

	// Resend: delivery events next to received mail, same signing secret.
	body, _ := json.Marshal(map[string]any{"type": "email.bounced", "created_at": "2026-12-10T10:00:00Z", "data": map[string]any{
		"email_id": "re-out-1", "to": []string{"Gone <gone@example.org>"}, "bounce": map[string]string{"type": "Transient", "message": "mailbox full"},
	}})
	if rec := e.post(e.resend, svixHeaders(testSecret, "msg_b", time.Now(), body), body); rec.Code != http.StatusOK {
		t.Fatalf("Resend bounce: %d", rec.Code)
	}
	if rec := e.post(e.resend, svixHeaders("whsec_d3Jvbmc=", "msg_c", time.Now(), body), body); rec.Code != http.StatusUnauthorized {
		t.Errorf("Resend, wrong secret: %d", rec.Code)
	}
	evs = sink.take()
	// The Resend relay here only receives, so its delivery events are ignored.
	if len(evs) != 0 {
		t.Errorf("receive-only Resend relay recorded %+v", evs)
	}
	e.exec(`UPDATE sender_providers SET outbound = true WHERE id = $1`, e.resend.ID)
	if rec := e.post(e.resend, svixHeaders(testSecret, "msg_b", time.Now(), body), body); rec.Code != http.StatusOK {
		t.Fatalf("Resend bounce: %d", rec.Code)
	}
	evs = sink.take()
	if len(evs) != 1 || evs[0].Type != EventBouncedSoft || evs[0].Recipient != "gone@example.org" || evs[0].ExternalID != "msg_b:gone@example.org" {
		t.Fatalf("Resend events: %+v", evs)
	}

	// Postmark: basic auth in the webhook URL.
	pm, err := e.svc.Create(e.ctx, e.admin, CreateInput{Kind: KindPostmark, Name: "Postmark", Send: true, ServerToken: "pm-server-token"}, auth.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	post := func(user, pass string, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/hooks/provider/postmark/"+pm.ID.String(), strings.NewReader(body))
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		rec := httptest.NewRecorder()
		e.svc.HandleWebhook(rec, req, KindPostmark, pm.ID.String(), "203.0.113.1")
		return rec.Code
	}
	password := pm.WebhookURL[strings.Index(pm.WebhookURL, "postmark:")+len("postmark:") : strings.Index(pm.WebhookURL, "@")]
	hard := `{"RecordType":"Bounce","ID":42,"Type":"HardBounce","MessageID":"pm-1","Email":"gone@example.org","Description":"Unknown user","BouncedAt":"2026-12-10T10:00:00Z"}`
	if code := post("postmark", "guess", hard); code != http.StatusUnauthorized {
		t.Errorf("Postmark, wrong password: %d", code)
	}
	if code := post("", "", hard); code != http.StatusUnauthorized {
		t.Errorf("Postmark, no password: %d", code)
	}
	if code := post("postmark", password, `not json`); code != http.StatusBadRequest {
		t.Errorf("Postmark, garbage: %d", code)
	}
	for _, b := range []string{hard,
		`{"RecordType":"SpamComplaint","ID":43,"Type":"SpamComplaint","MessageID":"pm-1","Email":"angry@example.org"}`,
		`{"RecordType":"Delivery","MessageID":"pm-1","Recipient":"fine@example.org","DeliveredAt":"2026-12-10T10:00:00Z"}`,
		`{"RecordType":"Open","MessageID":"pm-1","Recipient":"fine@example.org"}`} {
		if code := post("postmark", password, b); code != http.StatusOK {
			t.Fatalf("Postmark %s: %d", b, code)
		}
	}
	evs = sink.take()
	var types []string
	for _, ev := range evs {
		types = append(types, ev.Type)
	}
	if !slices.Equal(types, []string{EventBouncedHard, EventComplaint, EventDelivered}) {
		t.Fatalf("Postmark events: %+v", evs)
	}

	// If events cannot be stored the relay is told to try again.
	sink.fail = true
	if code := post("postmark", password, hard); code != http.StatusServiceUnavailable {
		t.Errorf("sink failure: %d", code)
	}
}
