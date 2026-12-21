//go:build integration

package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/domain"
	"github.com/mailsail-app/mailsail/internal/drive"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/export"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
	"github.com/mailsail-app/mailsail/internal/mail/outbound"
	"github.com/mailsail-app/mailsail/internal/mail/relay"
	"github.com/mailsail-app/mailsail/internal/tenant"
	"github.com/mailsail-app/mailsail/internal/vault"
	"github.com/mailsail-app/mailsail/internal/webhook"
)

// world is one workspace with one of everything.
type world struct {
	owner    *client
	tenantID uuid.UUID
	member   tenant.Member
	domain   domain.View
	mailbox  directory.MailboxView
	alias    directory.AliasView
	appPW    appPasswordCreated
	apiKey   appPasswordCreated
	app      auth.CredentialInfo
	rule     string
	label    string
	imp      string
	calendar string
	blockedS string // a blocked-sender entry
	book     string
	relay    relay.View
	sending  relay.View
	message  uuid.UUID
	sent     outbound.SendResult
	blocked  string // an address on the suppression list
	device   *testDevice
	// M7: a folder with a file in it, shared by link, and an upload under way.
	folder, file, upload, share string
	// M7: a finished export of the workspace.
	export string
	// A newsletter sender, offering to unsubscribe.
	sub string
	// A booking type, booked once.
	bookingType string
	// A webhook endpoint and one delivery to it.
	webhook, hookDelivery string
	// A shared mail template.
	template string
	// A group with the member in it.
	group string
	// The folder shared with the member.
	grant string
	// A retention rule and a legal hold on the mailbox.
	retention string
	hold      string
	// A meeting room, booked once.
	room string
}

func (e *env) populate(owner *client, tenantID uuid.UUID, domainName string) world {
	e.t.Helper()
	w := world{owner: owner, tenantID: tenantID}
	_, w.member = e.member(owner, "staff@"+domainName, "member")
	w.domain = e.verifyDomain(owner, domainName)
	owner.post("/admin/mailboxes", map[string]any{"address": "team@" + domainName, "type": "shared"}).want(200).decode(&w.mailbox)
	owner.post("/admin/aliases", map[string]any{"mailbox_id": w.mailbox.ID, "address": "hello@" + domainName}).want(200).decode(&w.alias)
	owner.do("PUT", "/admin/mailboxes/"+w.mailbox.ID.String()+"/members/"+w.member.ID.String(), map[string]string{"permission": "read"}).want(204)
	owner.post("/account/app-passwords", map[string]string{"name": "phone"}).want(200).decode(&w.appPW)
	owner.post("/admin/relays", map[string]any{"kind": "ses", "name": "SES", "receive": true, "topic_arn": "arn:aws:sns:us-east-1:123456789012:" + strings.ReplaceAll(domainName, ".", "-")}).want(200).decode(&w.relay)
	owner.post("/admin/relays", e.smtpRelay("Relay")).want(200).decode(&w.sending)
	var ownerID uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE tenant_id = $1 AND role = 'owner'`, tenantID).Scan(&ownerID); err != nil {
		e.t.Fatal(err)
	}
	owner.do("PUT", "/admin/mailboxes/"+w.mailbox.ID.String()+"/members/"+ownerID.String(), map[string]string{"permission": "write"}).want(204)
	var ownerEmail string
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT email FROM users WHERE id = $1`, ownerID).Scan(&ownerEmail)
	w.device = e.signInDevice(ownerEmail, "phone")
	w.device.registerPush("handle-" + domainName)
	owner.do("PUT", "/push/web", newBrowser(e.t).subscription("https://push.example/"+domainName)).want(204)
	owner.post("/account/devices/pairing", nil).want(200)                                       // left unused
	if _, err := e.auth.CreateSignInLink(context.Background(), tenantID, ownerID); err != nil { // left unused
		e.t.Fatal(err)
	}
	owner.do("PUT", "/account/recovery", map[string]string{"email": "owner@personal-" + domainName, "password": testPassword}).want(200) // a confirmation link
	w.blocked = "blocked@" + domainName + ".example"
	owner.post("/admin/suppressions", map[string]string{"address": w.blocked}).want(200)
	owner.post("/mail/send", map[string]any{"from": "team@" + domainName, "to": []string{"partner@" + domainName + ".example"}, "subject": "plans of " + domainName, "text": "x"}).
		want(200).decode(&w.sent)
	e.waitSent(w.sent.JobID)
	// A bounce report for the sent message.
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO delivery_events (id, tenant_id, outbound_job_id, recipient, type, occurred_at)
		VALUES ($1, $2, $3, $4, 'delivered', now())`, uuid.Must(uuid.NewV7()), tenantID, w.sent.JobID, "partner@"+domainName+".example"); err != nil {
		e.t.Fatal(err)
	}
	e.deliver("From: x@sender.example\r\nSubject: secret plans of "+domainName+"\r\nMessage-ID: <m@"+domainName+">\r\n"+
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nconfidential\r\n"+
		"--B\r\nContent-Type: application/pdf; name=plans.pdf\r\n\r\n%PDF-"+domainName+"\r\n--B--\r\n", "team@"+domainName)
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT m.id FROM messages m JOIN mailboxes b ON b.id = m.mailbox_id WHERE b.address = $1`, "team@"+domainName).Scan(&w.message); err != nil {
		e.t.Fatal(err)
	}

	// M4: an API key, a rule, an identity signature, an upload and an
	// auto-reply that has answered someone.
	owner.post("/account/api-keys", map[string]string{"name": "sync", "scope": "mail"}).want(200).decode(&w.apiKey)
	// An app connected by OAuth.
	app := e.oauthApp("none")
	var approver sessionView
	owner.get("/session").want(200).decode(&approver)
	app.accept(app.exchange(app.approve(owner, approver.User.ID)))
	var apps []auth.CredentialInfo
	owner.get("/account/apps").want(200).decode(&apps)
	w.app = apps[0]
	acct := w.mailbox.ID.String()
	var rule map[string]any
	owner.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "Invoices", "enabled": true,
		"conditions": []any{map[string]any{"field": "subject", "op": "contains", "value": "invoice"}},
		"actions":    []any{map[string]any{"type": "mark_read"}}}).want(200).decode(&rule)
	w.rule = rule["id"].(string)
	var label map[string]any
	owner.post("/mail/mailboxes/"+acct+"/labels", map[string]any{"name": "Receipts", "color": "green"}).want(200).decode(&label)
	w.label = label["id"].(string)
	idents := owner.call("Identity/get", map[string]any{"accountId": acct})["list"].([]any)
	owner.call("Identity/set", map[string]any{"accountId": acct, "update": map[string]any{
		idents[0].(map[string]any)["id"].(string): map[string]any{"textSignature": "-- " + domainName}}})
	owner.upload(acct, "text/plain", []byte("draft attachment of "+domainName))
	owner.call("VacationResponse/set", map[string]any{"accountId": acct, "update": map[string]any{"singleton": map[string]any{
		"isEnabled": true, "textBody": "Away"}}})
	e.deliverFrom("From: someone@"+domainName+".example\r\nSubject: hello\r\n\r\nhi\r\n", "someone@"+domainName+".example", "team@"+domainName)

	// M4.5: an mbox upload under way, one part in.
	mbox := []byte("From a Tue Dec 01 09:00:00 2026\nSubject: archive of " + domainName + "\n\nold\n")
	var imp map[string]any
	owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": acct, "filename": "takeout.mbox", "size": len(mbox) * 2}).want(200).decode(&imp)
	w.imp = imp["id"].(string)
	owner.do("PUT", "/mail/imports/"+w.imp+"/parts/0", append(mbox, mbox...)).want(200)

	var entry struct {
		ID string `json:"id"`
	}
	owner.post("/mail/mailboxes/"+w.mailbox.ID.String()+"/blocked", map[string]string{"address": "pest@" + domainName}).want(200).decode(&entry)
	w.blockedS = entry.ID

	// Rules that reject and the Promotions folder; a newsletter that can
	// be unsubscribed from.
	owner.post("/mail/mailboxes/"+acct+"/rules", map[string]any{"name": "No spam", "enabled": true,
		"conditions": []any{map[string]any{"field": "subject", "op": "contains", "value": "unwanted"}},
		"actions":    []any{map[string]any{"type": "reject", "reason": "spam"}}}).want(200)
	e.deliverFrom("From: pest@spam.example\r\nSubject: unwanted offer\r\n\r\nx\r\n", "pest@spam.example", "team@"+domainName)
	owner.do("PUT", "/mail/mailboxes/"+acct+"/sorting", map[string]any{"promotions": true}).want(200)
	e.deliverFrom("From: news@shop-"+domainName+".example\r\nSubject: deals\r\nList-Unsubscribe: <https://shop.example/u>\r\n\r\nx\r\n",
		"news@shop.example", "team@"+domainName)
	var subs []struct {
		ID string `json:"id"`
	}
	owner.get("/mail/mailboxes/" + acct + "/subscriptions").want(200).decode(&subs)
	if len(subs) != 1 {
		e.t.Fatalf("subscriptions: %v", subs)
	}
	w.sub = subs[0].ID

	// M5: a calendar shared with the member, an event and a contact over
	// DAV (which also log changes).
	var cals []struct {
		ID string `json:"id"`
	}
	owner.get("/calendars").want(200).decode(&cals)
	w.calendar = cals[0].ID
	owner.do("PUT", "/calendars/"+w.calendar+"/shares/"+w.member.ID.String(), map[string]string{"access": "read"}).want(204)
	var books []struct {
		ID string `json:"id"`
	}
	owner.get("/addressbooks").want(200).decode(&books)
	w.book = books[0].ID
	var me struct {
		User struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	owner.get("/session").want(200).decode(&me)
	dav := e.davFor(owner, me.User.Email, "isolation")
	dav.put("/dav/calendars/"+dav.id.String()+"/default/plans.ics", "text/calendar",
		vevent("UID:plans@"+domainName+"\nDTSTART:20250601T100000Z\nSUMMARY:Secret plans of "+domainName), nil).want(201)
	dav.put("/dav/addressbooks/"+dav.id.String()+"/default/c.vcf", "text/vcard", vcardText("c@"+domainName, "Contact of "+domainName, "c@"+domainName), nil).want(201)

	var folder, file drive.Item
	owner.post("/drive/folders", map[string]any{"name": "Plans of " + domainName}).want(200).decode(&folder)
	w.folder = folder.ID.String()
	file = owner.uploadFile(&folder.ID, "plans-"+domainName+".txt", []byte("the plans of "+domainName))
	w.file = file.ID.String()
	var share drive.ShareCreated
	owner.post("/drive/items/"+w.folder+"/shares", map[string]any{}).want(200).decode(&share)
	w.share = share.ID.String()
	var up drive.Upload
	owner.post("/drive/uploads", map[string]any{"name": "big-" + domainName + ".bin", "size": drive.PartSize + 1}).want(200).decode(&up)
	w.upload = up.ID.String()
	owner.do("PUT", "/drive/uploads/"+w.upload+"/parts/1", []byte("x")).want(200)
	// Deliverability: a DMARC aggregate report and a TLS report.
	e.deliverReports(reportMail("dmarc-reports@"+domainName, "dmarc", "application/zip", "r.zip", zipped("r.xml", dmarcXML("google.com", "d-"+domainName, domainName))), "dmarc-reports@"+domainName)
	e.deliverReports(reportMail("tls-reports@"+domainName, "tls", "application/tlsrpt+gzip", "r.json.gz", gzipped(tlsJSON("Google Inc.", "t-"+domainName, domainName))), "tls-reports@"+domainName)
	// A shared template, and the received message snoozed.
	var tpl map[string]any
	owner.post("/mail/templates", map[string]any{"name": "Template of " + domainName, "body": "x", "shared": true}).want(200).decode(&tpl)
	w.template = tpl["id"].(string)
	owner.call("Email/set", map[string]any{"accountId": acct, "update": map[string]any{w.message.String(): map[string]any{
		"snoozedUntil": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)}}})
	// A sender the mailbox has taught Promotions about.
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO sender_sorting (mailbox_id, tenant_id, address, promotions)
		SELECT mailbox_id, tenant_id, 'deals@shop.example', true FROM messages WHERE id = $1`, w.message); err != nil {
		e.t.Fatal(err)
	}

	var x export.Export
	owner.post("/admin/exports", nil).want(200).decode(&x)
	w.export = owner.waitExport(x.ID.String()).ID.String()

	// The assistant: a model key, and a day of use.
	owner.do("PUT", "/admin/ai", map[string]any{"provider": "anthropic", "api_key": "sk-key-of-" + domainName}).want(200)
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO ai_usage (tenant_id, user_id, day, requests, model_calls, input_tokens, output_tokens)
		SELECT tenant_id, id, current_date, 1, 2, 300, 40 FROM users WHERE tenant_id = $1`, tenantID); err != nil {
		e.t.Fatal(err)
	}
	// Booking: a page, a type and a booking made on it.
	pageSlug := strings.Split(domainName, ".")[0]
	owner.do("PUT", "/booking/page", map[string]string{"slug": pageSlug}).want(200)
	var bt struct {
		ID string `json:"id"`
	}
	owner.post("/booking/types", map[string]any{"slug": "intro", "name": "Intro of " + domainName, "duration": 30, "time_zone": "UTC", "enabled": true,
		"availability": []map[string]any{{"day": 0, "start": "00:00", "end": "24:00"}, {"day": 1, "start": "00:00", "end": "24:00"}, {"day": 2, "start": "00:00", "end": "24:00"},
			{"day": 3, "start": "00:00", "end": "24:00"}, {"day": 4, "start": "00:00", "end": "24:00"}, {"day": 5, "start": "00:00", "end": "24:00"}, {"day": 6, "start": "00:00", "end": "24:00"}}}).
		want(200).decode(&bt)
	w.bookingType = bt.ID
	var pub struct {
		FormToken string `json:"form_token"`
	}
	visitor := e.client()
	visitor.get("/public/booking/" + pageSlug + "/intro").want(200).decode(&pub)
	later := time.Now().Add(10 * time.Second)
	e.booking.SetClock(func() time.Time { return later })
	visitor.post("/public/booking/"+pageSlug+"/intro", map[string]any{"start": time.Now().UTC().Truncate(time.Hour).Add(3 * time.Hour), "name": "Guest",
		"email": "guest@" + domainName + ".example", "form_token": pub.FormToken}).want(200)
	e.booking.SetClock(time.Now)
	var hook webhook.Created
	owner.post("/admin/webhooks", map[string]any{"url": "https://hooks." + domainName + ".example/in", "events": events.Types,
		"mailbox_ids": []uuid.UUID{w.mailbox.ID}}).want(200).decode(&hook)
	w.webhook = hook.ID.String()
	var hd webhook.Delivery
	owner.post("/admin/webhooks/"+w.webhook+"/test", nil).want(200).decode(&hd)
	w.hookDelivery = hd.ID.String()
	var g directory.GroupView
	owner.post("/admin/groups", map[string]any{"name": "Group of " + domainName, "address": "list@" + domainName}).want(200).decode(&g)
	w.group = g.ID.String()
	owner.do("PUT", "/groups/"+w.group+"/members/"+w.member.ID.String(), map[string]string{"role": "manager"}).want(204)
	var grant drive.Grant
	owner.post("/drive/items/"+w.folder+"/access", map[string]any{"user_id": w.member.ID, "role": "editor"}).want(200).decode(&grant)
	w.grant = grant.ID.String()
	// Single sign-on, set up directly: the provider is not reachable here.
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO sso_settings (tenant_id, issuer, client_id, scim_token_hash, scim_token_hint)
		VALUES ($1, 'https://idp.'||$2, 'mailsail', sha256(convert_to($2, 'UTF8')), 'abcd')`, tenantID, domainName); err != nil {
		e.t.Fatal(err)
	}
	owner.do("PUT", "/admin/security", map[string]any{"external_links": true, "delegation": true,
		"dlp_rules": []map[string]any{{"name": "Cards", "detector": "credit_card"}}}).want(200)
	var keep vault.Rule
	owner.do("PUT", "/admin/retention", map[string]any{"days": 3650, "mailbox_id": w.mailbox.ID}).want(200).decode(&keep)
	w.retention = keep.ID.String()
	var hold vault.Hold
	owner.post("/admin/legal-holds", map[string]any{"name": "Hold " + domainName, "mailbox_id": w.mailbox.ID}).want(200).decode(&hold)
	w.hold = hold.ID.String()
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO held_messages (id, tenant_id, mailbox_id, raw_blob_id, received_at)
		VALUES ($1, $2, $3, $4, now())`, uuid.New(), tenantID, w.mailbox.ID, uuid.New()); err != nil {
		e.t.Fatal(err)
	}
	var room calendar.Room
	owner.post("/admin/rooms", map[string]any{"name": "Room of " + domainName, "address": "room@" + domainName, "capacity": 8}).want(200).decode(&room)
	w.room = room.ID.String()
	if _, err := e.store.Pool().Exec(context.Background(), `INSERT INTO room_bookings (id, tenant_id, room_id, uid, organizer_id, summary, ics, first_start, last_end)
		SELECT gen_random_uuid(), $1, $2, 'booked@'||$3, id, 'Booking of '||$3, '', now() + interval '1 day', now() + interval '1 day 1 hour' FROM users WHERE tenant_id = $1 LIMIT 1`, tenantID, room.ID, domainName); err != nil {
		e.t.Fatal(err)
	}
	return w
}

func twoWorlds(t *testing.T) (*env, world, world) {
	e := newEnv(t)
	ownerA := e.setup()
	var tenantA uuid.UUID
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT id FROM tenants`).Scan(&tenantA)
	ownerB, tenantB := e.otherTenant("Rival Ltd", "owner@rival.example")
	return e, e.populate(ownerA, tenantA, "northquay.co"), e.populate(ownerB, tenantB, "rival.example")
}

// Global criterion: with tenant A's credentials, every endpoint that names a
// resource answers 404 for tenant B's resources, and lists show only A's.
func TestTenantIsolationOnEveryEndpoint(t *testing.T) {
	e, a, b := twoWorlds(t)

	// Which of B's IDs to try for each {param}, by route prefix.
	idFor := func(path string) map[string]string {
		switch {
		case strings.HasPrefix(path, "/admin/members"):
			return map[string]string{"id": b.member.ID.String()}
		case strings.HasPrefix(path, "/admin/domains"):
			return map[string]string{"id": b.domain.ID.String()}
		case strings.HasPrefix(path, "/admin/mailboxes"):
			return map[string]string{"id": b.mailbox.ID.String(), "user_id": b.member.ID.String()}
		case strings.HasPrefix(path, "/admin/aliases"):
			return map[string]string{"id": b.alias.ID.String()}
		case strings.HasPrefix(path, "/account/app-passwords"):
			return map[string]string{"id": b.appPW.ID.String()}
		case strings.HasPrefix(path, "/account/devices"):
			return map[string]string{"id": b.device.ID}
		case strings.HasPrefix(path, "/account/apps"):
			return map[string]string{"id": b.app.ID.String()}
		case strings.HasPrefix(path, "/account/api-keys"):
			return map[string]string{"id": b.apiKey.ID.String()}
		case strings.HasPrefix(path, "/account/passkeys"):
			return map[string]string{"id": b.appPW.ID.String()}
		case strings.HasPrefix(path, "/admin/relays"):
			return map[string]string{"id": b.relay.ID.String()}
		case strings.HasPrefix(path, "/mail/mailboxes"):
			return map[string]string{"id": b.mailbox.ID.String(), "rule": b.rule, "label": b.label, "entry": b.blockedS, "sub": b.sub, "user_id": b.member.ID.String()}
		case strings.HasPrefix(path, "/mail/messages"):
			return map[string]string{"id": b.sent.MessageID.String()}
		case strings.HasPrefix(path, "/calendars"):
			return map[string]string{"id": b.calendar, "user_id": b.member.ID.String(), "name": "plans.ics"}
		case strings.HasPrefix(path, "/addressbooks"):
			return map[string]string{"id": b.book, "name": "c.vcf"}
		case strings.HasPrefix(path, "/mail/imports"):
			return map[string]string{"id": b.imp, "n": "0"}
		case strings.HasPrefix(path, "/drive/items"), strings.HasPrefix(path, "/drive/trash"):
			return map[string]string{"id": b.file, "grant": b.grant}
		case strings.HasPrefix(path, "/drive/uploads"):
			return map[string]string{"id": b.upload, "n": "0"}
		case strings.HasPrefix(path, "/drive/shares"):
			return map[string]string{"id": b.share}
		case strings.HasPrefix(path, "/admin/exports"):
			return map[string]string{"id": b.export}
		case strings.HasPrefix(path, "/admin/backups"):
			// Whole-install backups do not exist with more than one
			// workspace.
			return map[string]string{"id": uuid.NewString()}
		case strings.HasPrefix(path, "/shares/"):
			// Links work across workspaces by design (anyone with the
			// token); a token that names nothing must be 404.
			return map[string]string{"token": "no-such-link"}
		case strings.HasPrefix(path, "/mail/templates"):
			return map[string]string{"id": b.template}
		case strings.HasPrefix(path, "/admin/suppressions"):
			return map[string]string{"address": b.blocked}
		case strings.HasPrefix(path, "/booking/types"):
			return map[string]string{"id": b.bookingType}
		case strings.HasPrefix(path, "/public/booking"):
			// Public by design (anyone with the link); names that name
			// nothing must be 404.
			return map[string]string{"page": "no-such-page", "type": "intro", "token": "no-such-booking-token-0123456789abcdef"}
		case strings.HasPrefix(path, "/admin/webhooks"):
			return map[string]string{"id": b.webhook, "delivery": b.hookDelivery}
		case strings.HasPrefix(path, "/admin/retention"):
			return map[string]string{"id": b.retention}
		case strings.HasPrefix(path, "/admin/rooms"):
			return map[string]string{"id": b.room}
		case strings.HasPrefix(path, "/admin/legal-holds"):
			return map[string]string{"id": b.hold}
		case strings.HasPrefix(path, "/admin/groups"), strings.HasPrefix(path, "/groups"):
			return map[string]string{"id": b.group, "user_id": b.member.ID.String()}
		}
		return nil
	}
	bodies := map[string]any{
		"PATCH /admin/members/{id}":                   map[string]string{"role": "admin"},
		"PUT /admin/domains/{id}/mta-sts":             map[string]string{"mode": "enforce"},
		"PUT /admin/domains/{id}/alias-of":            map[string]any{"domain_id": nil},
		"PATCH /admin/mailboxes/{id}":                 map[string]string{"display_name": "pwned"},
		"PUT /admin/mailboxes/{id}/members/{user_id}": map[string]string{"permission": "owner"},
		"POST /mail/mailboxes/{id}/rules": map[string]any{"name": "x", "conditions": []any{map[string]any{"field": "from", "op": "contains", "value": "x"}},
			"actions": []any{map[string]any{"type": "mark_read"}}},
		"PUT /mail/mailboxes/{id}/rules/{rule}": map[string]any{"name": "x", "conditions": []any{map[string]any{"field": "from", "op": "contains", "value": "x"}},
			"actions": []any{map[string]any{"type": "mark_read"}}},
		"POST /mail/mailboxes/{id}/labels":                          map[string]any{"name": "pwned"},
		"PUT /mail/mailboxes/{id}/labels/{label}":                   map[string]any{"name": "pwned"},
		"PUT /mail/mailboxes/{id}/rules-order":                      map[string]any{"ids": []string{b.rule}},
		"PATCH /calendars/{id}":                                     map[string]any{"name": "pwned"},
		"POST /mail/messages/{id}/invitation":                       map[string]any{"status": "ACCEPTED"},
		"POST /mail/mailboxes/{id}/blocked":                         map[string]any{"address": "x@example.org"},
		"PUT /mail/mailboxes/{id}/sorting":                          map[string]any{"promotions": false},
		"POST /mail/mailboxes/{id}/subscriptions/{sub}/unsubscribe": map[string]any{"archive": true, "block": true},
		"POST /calendars/{id}/events":                               map[string]any{"start": "2025-01-01T10:00:00Z", "end": "2025-01-01T11:00:00Z"},
		"PATCH /calendars/{id}/events/{name}":                       map[string]any{"start": "2025-01-01T10:00:00Z", "end": "2025-01-01T11:00:00Z"},
		"POST /addressbooks/{id}/contacts":                          map[string]any{"full_name": "x"},
		"PATCH /addressbooks/{id}/contacts/{name}":                  map[string]any{"full_name": "x"},
		"PUT /calendars/{id}/shares/{user_id}":                      map[string]any{"access": "write"},
		"POST /calendars/{id}/shares":                               map[string]any{"email": "owner@northquay.co", "access": "write"},
		"PATCH /drive/items/{id}":                                   map[string]any{"name": "pwned"},
		"POST /drive/items/{id}/shares":                             map[string]any{},
		"POST /shares/{token}/unlock":                               map[string]any{"password": "x"},
		"PUT /booking/types/{id}":                                   map[string]any{"name": "pwned"},
		"POST /public/booking/{page}/{type}":                        map[string]any{"name": "x"},
		"POST /public/bookings/{token}/reschedule":                  map[string]any{"start": "2025-01-01T10:00:00Z"},
		"PATCH /admin/webhooks/{id}":                                map[string]any{"description": "pwned"},
		"PUT /mail/templates/{id}":                                  map[string]any{"name": "pwned"},
		"PUT /admin/groups/{id}":                                    map[string]any{"name": "pwned"},
		"PUT /admin/rooms/{id}":                                     map[string]any{"name": "pwned", "address": "pwned@rival.example"},
		"PUT /groups/{id}/members/{user_id}":                        map[string]any{"role": "manager"},
		"POST /mail/mailboxes/{id}/delegates":                       map[string]any{"email": "owner@northquay.co", "permission": "read"},
		"POST /drive/items/{id}/access":                             map[string]any{"email": "owner@northquay.co", "role": "editor"},
	}
	tried := 0
	for _, rt := range e.routes {
		if !strings.Contains(rt.Path, "{") {
			continue
		}
		ids := idFor(rt.Path)
		if ids == nil {
			t.Errorf("%s %s takes an ID but the isolation test does not know which; add it", rt.Method, rt.Path)
			continue
		}
		path := pathParam.ReplaceAllStringFunc(rt.Path, func(p string) string { return ids[strings.Trim(p, "{}")] })
		a.owner.do(rt.Method, path, bodies[rt.Method+" "+rt.Path]).wantError(404, "not_found")
		tried++
	}
	if tried < 12 {
		t.Fatalf("only %d ID-taking routes were tried", tried)
	}

	// A's own mailbox with B's user, and B's mailbox referenced from a body.
	a.owner.do("PUT", "/admin/mailboxes/"+a.mailbox.ID.String()+"/members/"+b.member.ID.String(), map[string]string{"permission": "read"}).wantError(404, "not_found")
	a.owner.post("/admin/aliases", map[string]any{"mailbox_id": b.mailbox.ID, "address": "x@northquay.co"}).wantError(404, "not_found")
	a.owner.post("/admin/mailboxes", map[string]any{"address": "x@northquay.co", "type": "personal", "user_id": b.member.ID}).wantError(404, "not_found")
	// B's domain is not A's to create addresses on.
	a.owner.post("/admin/mailboxes", map[string]any{"address": "spy@rival.example", "type": "shared"}).wantError(400, "unknown_domain")
	a.owner.post("/admin/aliases", map[string]any{"mailbox_id": a.mailbox.ID, "address": "spy@rival.example"}).wantError(400, "unknown_domain")
	// No importing into B's mailbox.
	a.owner.post("/mail/imports/mbox", map[string]any{"mailbox_id": b.mailbox.ID, "filename": "x.mbox", "size": 10}).wantError(404, "not_found")
	a.owner.post("/mail/imports/imap", map[string]any{"mailbox_id": b.mailbox.ID, "host": "imap.example.org", "username": "x", "password": "y"}).wantError(404, "not_found")
	// No filing into B's folders, nor saving B's attachments.
	a.owner.post("/drive/folders", map[string]any{"name": "x", "parent_id": b.folder}).wantError(404, "not_found")
	a.owner.post("/drive/uploads", map[string]any{"name": "x", "size": 1, "parent_id": b.folder}).wantError(404, "not_found")
	a.owner.do("PATCH", "/drive/items/"+a.file, map[string]any{"parent_id": b.folder}).wantError(404, "not_found")
	var bAttachment uuid.UUID
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT a.id FROM attachments a JOIN messages m ON m.id = a.message_id WHERE m.mailbox_id = $1 LIMIT 1`, b.mailbox.ID).Scan(&bAttachment); err != nil {
		t.Fatal(err)
	}
	a.owner.post("/drive/attachments", map[string]any{"attachment_id": bAttachment}).wantError(404, "not_found")

	// Lists contain nothing of B's.
	for _, path := range []string{"/admin/members", "/admin/domains", "/admin/mailboxes", "/admin/audit-logs?limit=200", "/account/app-passwords", "/account/api-keys", "/account/passkeys", "/account/devices", "/account/preferences", "!/.well-known/jmap", "/session", "/admin/relays", "/mail/mailboxes", "/admin/suppressions", "/admin/sending", "/admin/exports", "/admin/workspace", "/mail/imports", "/calendars", "/contacts/suggest?q=contact", "/contacts/suggest?q=c%40", "/mail/mailboxes/" + a.mailbox.ID.String() + "/blocked", "/addressbooks", "/addressbooks/" + a.book + "/contacts",
		"/calendars/events?from=2025-01-01T00:00:00Z&to=2026-01-01T00:00:00Z", "/drive/items", "/drive/items?parent=" + a.folder, "/drive/search?q=plans", "/drive/trash", "/drive/usage", "/mail/mailboxes/" + a.mailbox.ID.String() + "/subscriptions", "/mail/mailboxes/" + a.mailbox.ID.String() + "/rule-events", "/admin/ai", "/admin/ai/usage", "/ai/status", "/booking", "/booking/bookings", "/admin/webhooks", "/mail/templates", "/groups", "/people", "/drive/shared", "/admin/retention", "/admin/legal-holds", "/admin/sso", "/admin/security", "/calendar/rooms"} {
		body := string(a.owner.get(path).want(200).Body)
		for _, secret := range []string{"rival", b.relay.ID.String(), b.message.String(), b.tenantID.String(), b.member.ID.String(), b.domain.ID.String(), b.mailbox.ID.String(), b.alias.ID.String(), b.appPW.ID.String(), b.apiKey.ID.String(), b.rule, b.label, b.imp, b.calendar, b.blockedS, b.book, b.device.ID, b.folder, b.file, b.upload, b.share, b.sub, b.webhook, b.hookDelivery, b.template, b.group, b.grant, b.room} {
			if strings.Contains(strings.ToLower(body), secret) {
				t.Errorf("GET %s as tenant A leaks %q from tenant B", path, secret)
			}
		}
	}

	// And everything of B's is intact.
	var members []tenant.Member
	b.owner.get("/admin/members").want(200).decode(&members)
	var boxes []directory.MailboxView
	b.owner.get("/admin/mailboxes").want(200).decode(&boxes)
	if len(members) != 2 || members[1].Role != "member" || len(boxes) != 1 || boxes[0].DisplayName == "pwned" || len(boxes[0].Members) != 2 || boxes[0].Members[1].Permission != "read" || len(boxes[0].Aliases) != 1 {
		t.Fatalf("tenant B was modified: members=%+v mailboxes=%+v", members, boxes)
	}
	b.owner.get("/admin/domains/" + b.domain.ID.String()).want(200)
	var bFile drive.Item
	b.owner.get("/drive/items/" + b.file).want(200).decode(&bFile)
	if bFile.Name != "plans-rival.example.txt" || bFile.ParentID == nil || bFile.ParentID.String() != b.folder {
		t.Fatalf("tenant B's file was modified: %+v", bFile)
	}
	b.owner.get("/mail/messages/" + b.sent.MessageID.String() + "/delivery").want(200)
	if sup := string(b.owner.get("/admin/suppressions").want(200).Body); !strings.Contains(sup, b.blocked) {
		t.Fatalf("tenant B's suppression was removed: %s", sup)
	}
	var relays []relay.View
	b.owner.get("/admin/relays").want(200).decode(&relays)
	for _, v := range relays {
		if v.ID == b.sending.ID && !v.IsDefault {
			t.Fatal("tenant B's default relay was changed")
		}
	}
	if _, err := e.auth.VerifyAppPassword(context.Background(), "owner@rival.example", b.appPW.Secret, auth.Meta{}); err != nil {
		t.Fatalf("tenant B's app password was revoked: %v", err)
	}
}

// Global criterion, the special test: with every application-level tenant
// filter switched off (raw SQL with no WHERE clause), row-level security
// alone still confines a tenant-scoped transaction to its own rows.
func TestRowLevelSecurityWithoutApplicationFiltering(t *testing.T) {
	e, a, b := twoWorlds(t)
	ctx := context.Background()
	pool := e.store.Pool()

	// Every table that carries a tenant_id, straight from the catalog, so
	// tables added in later milestones are covered automatically.
	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.columns WHERE table_schema = 'public' AND column_name = 'tenant_id' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) < 9 {
		t.Fatalf("only %d tenant tables found: %v", len(tables), tables)
	}

	// Tables only the control plane uses: the app role must not reach
	// them at all, so they need no row-level security.
	systemOnly := []string{"operator_actions"}
	for _, table := range tables {
		if slices.Contains(systemOnly, table) {
			var can bool
			if err := pool.QueryRow(ctx, `SELECT has_table_privilege('mailsail_app', 'public.' || $1, 'SELECT')`, table).Scan(&can); err != nil || can {
				t.Errorf("table %s is readable by the app role (%v)", table, err)
			}
			continue
		}
		var enabled, forced bool
		if err := pool.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = ('public.' || $1)::regclass`, table).Scan(&enabled, &forced); err != nil {
			t.Fatal(err)
		}
		if !enabled {
			t.Errorf("table %s has a tenant_id but row-level security is off", table)
		}

		var total, ofA, ofB int
		_ = pool.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), count(*) FILTER (WHERE tenant_id = $1), count(*) FILTER (WHERE tenant_id = $2) FROM %s`, table), a.tenantID, b.tenantID).Scan(&total, &ofA, &ofB)
		if ofA == 0 || ofB == 0 {
			t.Errorf("table %s: tenant A has %d rows and B %d; the test needs both to have some", table, ofA, ofB)
			continue
		}

		for _, tc := range []struct {
			name   string
			tenant uuid.UUID
			want   int
		}{{"tenant A", a.tenantID, ofA}, {"tenant B", b.tenantID, ofB}, {"an unknown tenant", uuid.New(), 0}} {
			err := e.store.TenantTx(ctx, tc.tenant, func(tx pgx.Tx) error {
				var seen, foreign int
				if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), count(*) FILTER (WHERE tenant_id <> $1) FROM %s`, table), tc.tenant).Scan(&seen, &foreign); err != nil {
					return err
				}
				if seen != tc.want || foreign != 0 {
					t.Errorf("%s: unfiltered SELECT as %s sees %d rows (%d foreign), want %d of %d", table, tc.name, seen, foreign, tc.want, total)
				}
				return nil
			})
			if err != nil {
				t.Errorf("%s as %s: %v", table, tc.name, err)
			}
		}

		// The application role with no tenant set at all sees nothing, and
		// the store refuses to open such a scope in the first place.
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var seen int
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE mailsail_app`); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&seen); err != nil || seen != 0 {
			t.Errorf("%s: with no tenant set the application role sees %d rows (%v), want 0", table, seen, err)
		}
		_ = tx.Rollback(ctx)
		if err := e.store.TenantTx(ctx, uuid.Nil, func(pgx.Tx) error { return nil }); err == nil {
			t.Error("the store opened a tenant scope without a tenant")
		}

		// Unfiltered writes as A cannot touch B's rows. Each runs in its own
		// transaction and is rolled back.
		for _, stmt := range []string{`UPDATE %s SET tenant_id = tenant_id`, `DELETE FROM %s`} {
			_ = e.store.TenantTx(ctx, a.tenantID, func(tx pgx.Tx) error {
				tag, err := tx.Exec(ctx, fmt.Sprintf(stmt, table))
				if err == nil && int(tag.RowsAffected()) > ofA {
					t.Errorf("%s: %q as tenant A affected %d rows, but A owns %d", table, stmt, tag.RowsAffected(), ofA)
				}
				return fmt.Errorf("roll back")
			})
		}
		// Nor move a row into B.
		err = e.store.TenantTx(ctx, a.tenantID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET tenant_id = $1`, table), b.tenantID)
			return err
		})
		if err == nil {
			t.Errorf("%s: tenant A could reassign rows to tenant B", table)
		}
	}

	// Inserting a row for another tenant is refused.
	err = e.store.TenantTx(ctx, a.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO audit_logs (id, tenant_id, action) VALUES ($1, $2, 'forged')`, uuid.New(), b.tenantID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "row-level security") {
		t.Errorf("inserting into another tenant: %v, want a row-level security violation", err)
	}
	// The tenant role cannot read the tenant list or lift its own restriction.
	err = e.store.TenantTx(ctx, a.tenantID, func(tx pgx.Tx) error {
		var n int
		return tx.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&n)
	})
	if err == nil {
		t.Error("the application role can read the tenants table")
	}
	err = e.store.TenantTx(ctx, a.tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE users DISABLE ROW LEVEL SECURITY`)
		return err
	})
	if err == nil {
		t.Error("the application role can disable row-level security")
	}

	// Nothing above left a trace.
	var after int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&after)
	if after != 4 {
		t.Errorf("%d users after the test, want 4", after)
	}
}
