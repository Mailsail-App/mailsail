//go:build integration

package relay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// tenantSink keeps which workspace's relay events were recorded for.
type tenantSink struct{ got map[uuid.UUID][]DeliveryEvent }

func (s *tenantSink) RecordEvents(_ context.Context, p dbgen.SenderProvider, evs []DeliveryEvent) error {
	s.got[p.TenantID] = append(s.got[p.TenantID], evs...)
	return nil
}

func (e *env) hostedSender(sub, msgID string) uuid.UUID {
	tn, dom, mb, blob := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sum := sha256.Sum256([]byte(sub))
	e.exec(`INSERT INTO tenants (id, name, hosted_subdomain) VALUES ($1, $2, $2)`, tn, sub)
	if _, err := e.svc.AttachPlatform(e.ctx, tn); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`INSERT INTO domains (id, tenant_id, name, dkim_selector, dkim_private_key_enc, dkim_public_key, status) VALUES ($1, $2, $3, 'ms1', '', '', 'active')`, dom, tn, sub+".hosted.test")
	e.exec(`INSERT INTO mailboxes (id, tenant_id, domain_id, address, type) VALUES ($1, $2, $3, $4, 'shared')`, mb, tn, dom, "a@"+sub+".hosted.test")
	e.exec(`INSERT INTO blobs (id, tenant_id, sha256, size, storage_key) VALUES ($1, $2, $3, 1, $4)`, blob, tn, sum[:], sub)
	e.exec(`INSERT INTO outbound_jobs (id, tenant_id, mailbox_id, provider_id, mail_from, recipients, raw_blob_id, message_id_hdr, status, provider_msg_id)
	  SELECT gen_random_uuid(), $1, $2, p.id, 'a@x', '{gone@example.org}', $3, 'x', 'sent', $4 FROM sender_providers p WHERE p.tenant_id = $1`, tn, mb, blob, msgID)
	return tn
}

func TestPlatformRelay(t *testing.T) {
	e := newEnv(t)
	e.fakeSendAPIs()
	sink := &tenantSink{got: map[uuid.UUID][]DeliveryEvent{}}
	e.svc.SetEventSink(sink)
	post := func(m snsMessage) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.svc.HandleWebhook(rec, httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(m)))), KindSES, PlatformHookID, "192.0.2.9")
		return rec
	}
	event := func(topicARN, msgID string) snsMessage {
		b, _ := json.Marshal(map[string]any{
			"eventType": "Bounce", "mail": map[string]any{"messageId": msgID},
			"bounce": map[string]any{"bounceType": "Permanent", "bouncedRecipients": []map[string]string{{"emailAddress": "gone@example.org"}}},
		})
		m := e.snsNotification(string(b))
		m.TopicArn = topicARN
		e.sign(&m)
		return m
	}
	if rec := post(event(eventsTopic, "m-1")); rec.Code != http.StatusNotFound {
		t.Fatalf("no platform relay: %d", rec.Code)
	}
	if err := e.svc.SetPlatform(Platform{Region: "nowhere", AccessKeyID: "x", SecretAccessKey: "y"}); err == nil {
		t.Fatal("bad region accepted")
	}
	if err := e.svc.SetPlatform(Platform{Region: "us-east-1", AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "s",
		ConfigurationSet: "mailsail", EventsTopicARN: eventsTopic}); err != nil {
		t.Fatal(err)
	}
	if u := e.svc.PlatformWebhookURL(); u != "https://mail.example.org/hooks/provider/ses/platform" {
		t.Errorf("webhook URL %s", u)
	}
	one, two := e.hostedSender("one", "m-1"), e.hostedSender("two", "m-2")

	// It sends with the server's credentials and shows none of them.
	var p dbgen.SenderProvider
	if err := e.svc.store.Tenant(e.ctx, one, func(q *dbgen.Queries) (err error) { p, err = q.DefaultSender(e.ctx); return err }); err != nil {
		t.Fatal(err)
	}
	snd, err := e.svc.Sender(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := snd.Check(e.ctx); err != nil {
		t.Errorf("check: %v", err)
	}
	if v := e.svc.view(p); v.AccessKeyID != "" || v.Region != "" || v.EventsTopicARN != "" || v.WebhookURL != "" {
		t.Errorf("platform settings shown: %+v", v)
	}

	// SNS asks to confirm the one subscription, then every workspace's
	// events come through it.
	c := snsMessage{Type: "SubscriptionConfirmation", MessageID: "c", TopicArn: eventsTopic, Message: "confirm", Token: "t",
		Timestamp: time.Now().UTC().Format(time.RFC3339), SubscribeURL: strings.TrimSuffix(e.certURL, "/cert.pem") + "/confirm"}
	e.sign(&c)
	if rec := post(c); rec.Code != http.StatusOK || e.confirms.Load() != 1 {
		t.Fatalf("subscription: %d, confirms %d", rec.Code, e.confirms.Load())
	}
	if rec := post(event(eventsTopic, "m-2")); rec.Code != http.StatusOK {
		t.Fatalf("bounce: %d %s", rec.Code, rec.Body)
	}
	if len(sink.got[one]) != 0 || len(sink.got[two]) != 1 || sink.got[two][0].Type != EventBouncedHard {
		t.Errorf("recorded for the wrong workspace: %+v", sink.got)
	}
	if rec := post(event(eventsTopic, "unknown")); rec.Code != http.StatusOK {
		t.Errorf("unknown message: %d", rec.Code)
	}
	if rec := post(event(topic, "m-1")); rec.Code != http.StatusUnauthorized {
		t.Errorf("another topic: %d", rec.Code)
	}
	forged := event(eventsTopic, "m-1")
	forged.Message = strings.Replace(forged.Message, "gone@", "other@", 1)
	if rec := post(forged); rec.Code != http.StatusUnauthorized {
		t.Errorf("forged: %d", rec.Code)
	}
	if len(sink.got[one]) != 0 || len(sink.got) != 1 {
		t.Errorf("refused events recorded: %+v", sink.got)
	}
}
