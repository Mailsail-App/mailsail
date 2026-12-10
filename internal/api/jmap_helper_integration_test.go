//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/jmap"
	"github.com/mailsail-app/mailsail/internal/mail/inbound"
)

var allCaps = []string{jmap.CapCore, jmap.CapMail, jmap.CapSubmission, jmap.CapVacation}

// jmapWorld is a workspace whose owner has a personal mailbox and a relay
// to send through.
type jmapWorld struct {
	e       *env
	owner   *client
	ownerID uuid.UUID
	account string // the owner's personal mailbox
	address string
}

func newJMAPWorld(t *testing.T) *jmapWorld {
	e := newEnv(t)
	owner := e.setup()
	e.verifyDomain(owner, "northquay.co")
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200)
	w := &jmapWorld{e: e, owner: owner, address: "harriet@northquay.co"}
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE email = 'owner@northquay.co'`).Scan(&w.ownerID); err != nil {
		t.Fatal(err)
	}
	var box struct{ ID uuid.UUID }
	owner.post("/admin/mailboxes", map[string]any{"address": w.address, "display_name": "Harriet Chen", "type": "personal", "user_id": w.ownerID}).
		want(200).decode(&box)
	w.account = box.ID.String()
	return w
}

// jmapCall is one method response.
type jmapCall struct {
	Name string
	Args map[string]any
	ID   string
}

// jmapDo sends method calls and returns the responses.
func (c *client) jmapDo(calls ...[]any) []jmapCall {
	c.e.t.Helper()
	res := c.post("!/jmap/api", map[string]any{"using": allCaps, "methodCalls": calls}).want(200)
	var body struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	res.decode(&body)
	out := make([]jmapCall, len(body.MethodResponses))
	for i, r := range body.MethodResponses {
		_ = json.Unmarshal(r[0], &out[i].Name)
		_ = json.Unmarshal(r[1], &out[i].Args)
		_ = json.Unmarshal(r[2], &out[i].ID)
	}
	return out
}

// call makes one method call that must succeed.
func (c *client) call(method string, args map[string]any) map[string]any {
	c.e.t.Helper()
	out := c.jmapDo([]any{method, args, "c"})
	if out[0].Name == "error" {
		c.e.t.Fatalf("%s: %v", method, out[0].Args)
	}
	return out[0].Args
}

// callErr makes one method call that must fail, and returns the error type.
func (c *client) callErr(method string, args map[string]any) string {
	c.e.t.Helper()
	out := c.jmapDo([]any{method, args, "c"})
	if out[0].Name != "error" {
		c.e.t.Fatalf("%s succeeded: %v", method, out[0].Args)
	}
	return out[0].Args["type"].(string)
}

// roles maps mailbox roles to ids.
func (c *client) roles(account string) map[string]string {
	c.e.t.Helper()
	got := c.call("Mailbox/get", map[string]any{"accountId": account})
	out := map[string]string{}
	for _, m := range got["list"].([]any) {
		mb := m.(map[string]any)
		if r, ok := mb["role"].(string); ok {
			out[r] = mb["id"].(string)
		}
	}
	return out
}

func (c *client) state(account, method string) string {
	c.e.t.Helper()
	args := map[string]any{"accountId": account, "ids": []string{}}
	return c.call(method, args)["state"].(string)
}

// upload stores bytes through the upload endpoint.
func (c *client) upload(account, typ string, data []byte) string {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.srv.URL+"/jmap/upload/"+account+"/", bytes.NewReader(data))
	req.Header.Set("Content-Type", typ)
	req.Header.Set("Origin", c.origin)
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 201 {
		c.e.t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	var out struct {
		BlobID string `json:"blobId"`
	}
	_ = json.Unmarshal(body, &out)
	return out.BlobID
}

// deliverFrom delivers raw with an envelope sender, as over SMTP.
func (e *env) deliverFrom(raw, mailFrom string, to ...string) {
	e.t.Helper()
	ctx := context.Background()
	var rcpts []inbound.Recipient
	for _, a := range to {
		r, err := e.inbound.Resolve(ctx, a)
		if err != nil {
			e.t.Fatalf("resolve %s: %v", a, err)
		}
		rcpts = append(rcpts, r)
	}
	var before int
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&before)
	if err := e.inbound.Accept(ctx, inbound.Envelope{Source: inbound.SourceSMTP, MailFrom: mailFrom, Recipients: rcpts}, []byte(raw)); err != nil {
		e.t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM inbound_deliveries WHERE processed_at IS NOT NULL`).Scan(&n)
		if n > before {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatal("message not processed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func ids(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// seedBulk fills a mailbox's inbox with n messages in n threads straight in
// SQL, sharing the raw message of one real delivery, newest first.
func (e *env) seedBulk(address string, n int) {
	e.t.Helper()
	ctx := context.Background()
	e.deliver("From: Seed <seed@example.org>\r\nTo: "+address+"\r\nSubject: seed\r\n\r\nseed\r\n", address)
	_, err := e.store.Pool().Exec(ctx, `
		WITH box AS (
			SELECT b.id AS mailbox_id, b.tenant_id, f.id AS folder_id, m.raw_blob_id
			FROM mailboxes b JOIN folders f ON f.mailbox_id = b.id AND f.role = 'inbox'
			JOIN messages m ON m.mailbox_id = b.id
			WHERE b.address = $1 LIMIT 1
		), rows AS (
			SELECT g, gen_random_uuid() AS thread_id, now() - make_interval(mins => g) AS at FROM generate_series(1, $2::int) g
		), th AS (
			INSERT INTO threads (id, tenant_id, mailbox_id, subject_norm, last_message_at)
			SELECT r.thread_id, box.tenant_id, box.mailbox_id, 'bulk message ' || r.g, r.at FROM rows r, box
		)
		INSERT INTO messages (id, tenant_id, mailbox_id, folder_id, thread_id, message_id_hdr, from_addr, from_name, to_addrs,
			subject, preview, size, keywords, received_at, sent_at, raw_blob_id, search_tsv)
		SELECT gen_random_uuid(), box.tenant_id, box.mailbox_id, box.folder_id, r.thread_id, 'bulk-' || r.g || '@example.org',
			'sender' || (r.g % 500) || '@example.org', 'Sender ' || (r.g % 500), jsonb_build_array(jsonb_build_object('email', $1::text)),
			'Bulk message ' || r.g, 'Preview of bulk message number ' || r.g, 1000,
			CASE WHEN r.g % 3 = 0 THEN '{}'::text[] ELSE '{$seen}'::text[] END, r.at, r.at, box.raw_blob_id,
			to_tsvector('simple', 'Bulk message ' || r.g)
		FROM rows r, box`, address, n)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `ANALYZE messages; ANALYZE threads`); err != nil {
		e.t.Fatal(err)
	}
}
