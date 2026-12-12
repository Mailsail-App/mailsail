//go:build integration

package api

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// mcpClient speaks to /mcp with an API key.
type mcpClient struct {
	c  *client
	id int
}

func (e *env) mcpClient(key string) *mcpClient {
	c := e.client()
	c.bearer = key
	return &mcpClient{c: c}
}

type mcpResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (m *mcpClient) rpc(method string, params any) mcpResponse {
	m.c.e.t.Helper()
	m.id++
	res := m.c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params}).want(200)
	var out mcpResponse
	res.decode(&out)
	return out
}

type toolOutcome struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// call runs a tool; ok says whether it succeeded, and the text result is
// decoded into v when it did.
func (m *mcpClient) call(name string, args map[string]any, v any) (string, bool) {
	m.c.e.t.Helper()
	res := m.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if res.Error != nil {
		m.c.e.t.Fatalf("%s: %+v", name, res.Error)
	}
	var out toolOutcome
	if err := json.Unmarshal(res.Result, &out); err != nil || len(out.Content) != 1 {
		m.c.e.t.Fatalf("%s: %s", name, res.Result)
	}
	if !out.IsError && v != nil {
		if err := json.Unmarshal([]byte(out.Content[0].Text), v); err != nil {
			m.c.e.t.Fatalf("%s: %v", name, err)
		}
	}
	return out.Content[0].Text, !out.IsError
}

func (m *mcpClient) must(name string, args map[string]any, v any) {
	m.c.e.t.Helper()
	if text, ok := m.call(name, args, v); !ok {
		m.c.e.t.Fatalf("%s failed: %s", name, text)
	}
}

func (m *mcpClient) toolNames() []string {
	m.c.e.t.Helper()
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(m.rpc("tools/list", map[string]any{}).Result, &list)
	var out []string
	for _, t := range list.Tools {
		if t.InputSchema["type"] != "object" {
			m.c.e.t.Errorf("%s: schema %v", t.Name, t.InputSchema)
		}
		out = append(out, t.Name)
	}
	return out
}

func newKey(c *client, body map[string]any) string {
	c.e.t.Helper()
	var created struct {
		Secret string   `json:"secret"`
		Scopes []string `json:"scopes"`
	}
	c.post("/account/api-keys", body).want(200).decode(&created)
	return created.Secret
}

func TestMCPAuthAndProtocol(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	key := newKey(owner, map[string]any{"name": "claude", "scope": "mail:read"})

	// No key, a session cookie, an app password or a bad key: 401.
	anon := e.client()
	if res := anon.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}); res.Status != 401 || res.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("anonymous: %d %v", res.Status, res.Header)
	}
	owner.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}).want(401)
	bad := e.mcpClient("msak_not-a-real-key")
	bad.c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}).want(401)

	m := e.mcpClient(key)
	// Browsers on other sites are refused (DNS rebinding).
	m.c.origin = "https://evil.example"
	m.c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}).want(403)
	m.c.origin = ""
	// No server-initiated stream.
	m.c.get("!/mcp").want(405)
	m.c.do("DELETE", "!/mcp", nil).want(405)

	var init struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      struct{ Name string }
	}
	res := m.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	_ = json.Unmarshal(res.Result, &init)
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "mailsail" || init.Capabilities["tools"] == nil {
		t.Fatalf("initialize: %s", res.Result)
	}
	res = m.rpc("initialize", map[string]any{"protocolVersion": "1999-01-01"})
	_ = json.Unmarshal(res.Result, &init)
	if init.ProtocolVersion != "2025-11-25" {
		t.Fatalf("version %q", init.ProtocolVersion)
	}
	// Notifications are accepted without an answer.
	m.c.post("!/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}).want(202)
	if m.rpc("ping", nil).Error != nil {
		t.Fatal("ping failed")
	}
	if r := m.rpc("resources/list", nil); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", r)
	}
	if r := m.rpc("tools/call", map[string]any{"name": "nope"}); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("unknown tool: %+v", r)
	}
	m.c.post("!/mcp", []byte("not json")).want(400)
}

func TestMCPScopesAndTools(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	e.deliver(injection, w.address)
	var cals []struct{ ID string }
	owner.get("/calendars").want(200).decode(&cals)

	// Scope validation.
	owner.post("/account/api-keys", map[string]any{"name": "x"}).wantError(400, "invalid_scope")
	owner.post("/account/api-keys", map[string]any{"name": "x", "scope": "mail:everything"}).wantError(400, "invalid_scope")
	owner.post("/account/api-keys", map[string]any{"name": "x", "calendar": "calendar", "mailboxes": []string{w.account}}).wantError(400, "invalid_scope")
	owner.post("/account/api-keys", map[string]any{"name": "x", "scope": "mail", "mailboxes": []string{uuid.NewString()}}).wantError(404, "not_found")

	// Read-only mail: reading tools only.
	reader := e.mcpClient(newKey(owner, map[string]any{"name": "read", "scope": "mail:read"}))
	if got := strings.Join(reader.toolNames(), ","); got != "list_mailboxes,search_messages,read_message,read_thread" {
		t.Fatalf("mail:read tools: %s", got)
	}
	var found struct {
		Messages []struct {
			ID      string `json:"id"`
			Subject string `json:"subject"`
		} `json:"messages"`
	}
	reader.must("search_messages", map[string]any{"query": "invoice"}, &found)
	if len(found.Messages) != 1 || found.Messages[0].Subject != "Invoice 4471 overdue" {
		t.Fatalf("search: %+v", found)
	}
	msgID := found.Messages[0].ID
	var msg struct {
		Text string `json:"text"`
		From string `json:"from"`
	}
	reader.must("read_message", map[string]any{"message_id": msgID}, &msg)
	if !strings.Contains(msg.Text, "Please pay invoice 4471") || !strings.Contains(msg.From, "mallory@example.org") {
		t.Fatalf("read: %+v", msg)
	}
	reader.must("search_messages", map[string]any{"folder": "inbox", "limit": 5}, &found)
	if len(found.Messages) != 1 {
		t.Fatalf("list inbox: %+v", found)
	}
	if text, ok := reader.call("create_draft", map[string]any{"text": "hi"}, nil); ok || !strings.Contains(text, "may not use create_draft") {
		t.Fatalf("draft with mail:read: %s", text)
	}
	if text, ok := reader.call("list_calendars", nil, nil); ok || !strings.Contains(text, "may not") {
		t.Fatalf("calendars with mail:read: %s", text)
	}
	if text, ok := reader.call("read_message", map[string]any{"message_id": uuid.NewString()}, nil); ok || text != "Not found." {
		t.Fatalf("missing message: %s", text)
	}
	if text, ok := reader.call("read_message", map[string]any{"message_id": 7}, nil); ok || !strings.Contains(text, "not valid") {
		t.Fatalf("bad arguments: %s", text)
	}

	// Drafts and calendars, no sending.
	drafter := e.mcpClient(newKey(owner, map[string]any{"name": "draft", "scope": "mail:draft", "calendar": "calendar"}))
	names := drafter.toolNames()
	if slices.Contains(names, "send_message") || !slices.Contains(names, "create_draft") || !slices.Contains(names, "create_event") {
		t.Fatalf("mail:draft+calendar tools: %v", names)
	}
	var draft struct {
		ID        string `json:"id"`
		MailboxID string `json:"mailbox_id"`
	}
	drafter.must("create_draft", map[string]any{"in_reply_to": msgID, "to": []string{"Mallory <mallory@example.org>"},
		"subject": "Re: Invoice 4471 overdue", "text": "We will pay on Friday."}, &draft)
	if draft.MailboxID != w.account {
		t.Fatalf("draft: %+v", draft)
	}
	got := owner.call("Email/get", map[string]any{"accountId": w.account, "ids": []string{draft.ID},
		"properties": []string{"mailboxIds", "keywords", "subject", "inReplyTo", "to", "threadId"}})["list"].([]any)[0].(map[string]any)
	roles := owner.roles(w.account)
	if got["mailboxIds"].(map[string]any)[roles["drafts"]] != true || got["keywords"].(map[string]any)["$draft"] != true ||
		got["subject"] != "Re: Invoice 4471 overdue" || len(got["inReplyTo"].([]any)) != 1 {
		t.Fatalf("draft in JMAP: %v", got)
	}
	if _, ok := drafter.call("send_message", map[string]any{"to": []string{"a@example.org"}, "text": "hi"}, nil); ok {
		t.Fatal("mail:draft key sent mail")
	}
	// Over JMAP the same key stays read-only.
	jc := e.client()
	jc.bearer = drafter.c.bearer
	if typ := jc.callErr("Email/set", map[string]any{"accountId": w.account, "destroy": []string{draft.ID}}); typ != "accountReadOnly" {
		t.Fatalf("JMAP write with mail:draft: %s", typ)
	}

	var ev struct {
		CalendarID string `json:"calendar_id"`
		Summary    string `json:"summary"`
	}
	drafter.must("create_event", map[string]any{"summary": "Pay invoice 4471", "start": "2026-12-14T10:00:00+01:00", "end": "2026-12-14T10:30:00+01:00"}, &ev)
	if ev.CalendarID != cals[0].ID || ev.Summary != "Pay invoice 4471" {
		t.Fatalf("event: %+v", ev)
	}
	var evs struct {
		Events []struct{ Summary string } `json:"events"`
	}
	drafter.must("list_events", map[string]any{"from": "2026-12-14T00:00:00Z", "to": "2026-12-15T00:00:00Z"}, &evs)
	if len(evs.Events) != 1 || evs.Events[0].Summary != "Pay invoice 4471" {
		t.Fatalf("events: %+v", evs)
	}
	if text, ok := drafter.call("list_events", map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2028-01-01T00:00:00Z"}, nil); ok || !strings.Contains(text, "400 days") {
		t.Fatalf("long range: %s", text)
	}

	// Calendar-only, read-only: no mail at all, over MCP or JMAP.
	calReader := e.mcpClient(newKey(owner, map[string]any{"name": "cal", "calendar": "calendar:read"}))
	if got := strings.Join(calReader.toolNames(), ","); got != "list_calendars,list_events" {
		t.Fatalf("calendar:read tools: %s", got)
	}
	if text, ok := calReader.call("create_event", map[string]any{"summary": "x", "start": "2026-12-14T10:00:00Z", "end": "2026-12-14T11:00:00Z"}, nil); ok {
		t.Fatalf("calendar:read added an event: %s", text)
	}
	jc.bearer = calReader.c.bearer
	var sess struct {
		Accounts map[string]any `json:"accounts"`
	}
	jc.get("!/.well-known/jmap").want(200).decode(&sess)
	if len(sess.Accounts) != 0 {
		t.Fatalf("calendar-only key sees mail accounts: %v", sess.Accounts)
	}

	// Sending needs the mail scope.
	sender := e.mcpClient(newKey(owner, map[string]any{"name": "send", "scope": "mail"}))
	var sent struct {
		JobID      uuid.UUID `json:"job_id"`
		Recipients []string  `json:"recipients"`
	}
	sender.must("send_message", map[string]any{"to": []string{"ann@example.org"}, "subject": "Hello", "text": "Hi Ann"}, &sent)
	if len(sent.Recipients) != 1 {
		t.Fatalf("send: %+v", sent)
	}
	e.waitSent(sent.JobID)
	if e.relay.count() != 1 {
		t.Fatalf("relay got %d", e.relay.count())
	}
	if text, ok := sender.call("send_message", map[string]any{"from": "someone@else.example", "to": []string{"ann@example.org"}, "text": "x"}, nil); ok || !strings.Contains(text, "mailboxes") {
		t.Fatalf("send from a foreign address: %s", text)
	}
}

func TestMCPMailboxLimits(t *testing.T) {
	w := newJMAPWorld(t)
	e, owner := w.e, w.owner
	var team struct{ ID uuid.UUID }
	owner.post("/admin/mailboxes", map[string]any{"address": "team@northquay.co", "type": "shared"}).want(200).decode(&team)
	owner.do("PUT", "/admin/mailboxes/"+team.ID.String()+"/members/"+w.ownerID.String(), map[string]string{"permission": "write"}).want(204)
	e.deliver(injection, w.address)
	e.deliver(strings.ReplaceAll(strings.ReplaceAll(injection, "harriet@", "team@"), "Invoice 4471", "Invoice 9000"), "team@northquay.co")
	var personalMsg string
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id FROM messages WHERE mailbox_id = $1`, w.account).Scan(&personalMsg)

	// Someone else cannot limit a key to the owner's mailbox.
	staff, _ := e.member(owner, "staff@northquay.co", "member")
	staff.post("/account/api-keys", map[string]any{"name": "x", "scope": "mail", "mailboxes": []string{w.account}}).wantError(404, "not_found")

	key := newKey(owner, map[string]any{"name": "team only", "scope": "mail", "mailboxes": []string{team.ID.String()}})
	m := e.mcpClient(key)
	var boxes struct {
		Mailboxes []struct {
			ID      string `json:"id"`
			Address string `json:"address"`
		} `json:"mailboxes"`
	}
	m.must("list_mailboxes", nil, &boxes)
	if len(boxes.Mailboxes) != 1 || boxes.Mailboxes[0].Address != "team@northquay.co" {
		t.Fatalf("mailboxes: %+v", boxes)
	}
	var found struct {
		Messages []struct{ Subject string } `json:"messages"`
	}
	m.must("search_messages", map[string]any{"query": "invoice"}, &found)
	if len(found.Messages) != 1 || found.Messages[0].Subject != "Invoice 9000 overdue" {
		t.Fatalf("search: %+v", found)
	}
	if text, ok := m.call("search_messages", map[string]any{"query": "invoice", "mailbox_id": w.account}, nil); ok || text != "Not found." {
		t.Fatalf("search the other mailbox: %s", text)
	}
	for _, tool := range []string{"read_message", "read_thread"} {
		if text, ok := m.call(tool, map[string]any{"message_id": personalMsg}, nil); ok || text != "Not found." {
			t.Fatalf("%s outside the limit: %s", tool, text)
		}
	}
	if _, ok := m.call("create_draft", map[string]any{"from": w.address, "text": "x"}, nil); ok {
		t.Fatal("draft from a mailbox outside the limit")
	}
	if _, ok := m.call("send_message", map[string]any{"from": w.address, "to": []string{"a@example.org"}, "text": "x"}, nil); ok {
		t.Fatal("send from a mailbox outside the limit")
	}
	var draft struct {
		MailboxID string `json:"mailbox_id"`
	}
	m.must("create_draft", map[string]any{"text": "x"}, &draft)
	if draft.MailboxID != team.ID.String() {
		t.Fatalf("draft went to %s", draft.MailboxID)
	}

	// JMAP honours the limit too.
	jc := e.client()
	jc.bearer = key
	var sess struct {
		Accounts map[string]any `json:"accounts"`
	}
	jc.get("!/.well-known/jmap").want(200).decode(&sess)
	if _, ok := sess.Accounts[team.ID.String()]; !ok || len(sess.Accounts) != 1 {
		t.Fatalf("JMAP accounts: %v", sess.Accounts)
	}
	if typ := jc.callErr("Email/query", map[string]any{"accountId": w.account}); typ != "accountNotFound" {
		t.Fatalf("JMAP on the other mailbox: %s", typ)
	}
	// The key list shows the limit.
	list := string(owner.get("/account/api-keys").want(200).Body)
	if !strings.Contains(list, "mailbox:"+team.ID.String()) {
		t.Fatalf("keys: %s", list)
	}
}
