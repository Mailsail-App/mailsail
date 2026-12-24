//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/calendar"
	"github.com/mailsail-app/mailsail/internal/mail/blocklist"
	"github.com/mailsail-app/mailsail/internal/mail/templates"
	"github.com/mailsail-app/mailsail/internal/push"
	"github.com/mailsail-app/mailsail/pushrelay"
)

func newMail(from, to, subject, body string) string {
	return fmt.Sprintf("From: Pat Doe <%s>\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%d@example.org>\r\nDate: Mon, 01 Dec 2025 10:00:00 +0000\r\n\r\n%s\r\n",
		from, to, subject, time.Now().UnixNano(), body)
}

// M6: an app signs in with a password (and TOTP) or a QR code, uses only
// JMAP and /api/mobile, and is locked out at once when signed out from the
// web.
func TestMobileSignIn(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	anon := e.client()

	var info mobileInfo
	anon.get(MobilePrefix + "/info").want(200).decode(&info)
	if !strings.HasSuffix(info.JMAPURL, "/.well-known/jmap") || !slices.Equal(info.PushRelays, []string{e.relayer.URL(), e.official.URL()}) {
		t.Fatalf("info: %+v", info)
	}
	dev := map[string]string{"platform": "android", "model": "Pixel 9"}
	anon.post(MobilePrefix+"/login", map[string]any{"email": "owner@northquay.co", "password": "wrong", "device": dev}).wantError(401, "invalid_credentials")
	anon.post(MobilePrefix+"/login", map[string]any{"email": "owner@northquay.co", "password": testPassword, "device": map[string]string{"platform": "symbian"}}).wantError(400, "invalid_platform")

	d := e.signInDevice("owner@northquay.co", "Harriet's iPhone")
	if !strings.HasPrefix(d.Token, auth.DeviceKeyPrefix) {
		t.Fatalf("token %q", d.Token)
	}
	var me mobileMe
	d.get(MobilePrefix + "/me").want(200).decode(&me)
	if me.User.Email != "owner@northquay.co" || me.DeviceID != d.ID {
		t.Fatalf("me: %+v", me)
	}
	// The device key works for JMAP and DAV, not for the web API.
	d.get("!/.well-known/jmap").want(200)
	req, _ := http.NewRequest("PROPFIND", e.srv.URL+"/dav/", nil)
	req.Header.Set("Authorization", "Bearer "+d.Token)
	req.Header.Set("Depth", "0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 207 {
		t.Fatalf("DAV with a device key: %d", res.StatusCode)
	}
	d.get("/session").want(200) // signed out is a valid answer: no user
	d.get("/account/devices").wantError(401, "unauthorized")
	// Sessions and API keys do not reach the mobile API.
	w.owner.get(MobilePrefix+"/me").wantError(401, "unauthorized")
	var key appPasswordCreated
	w.owner.post("/account/api-keys", map[string]string{"name": "script", "scope": "mail"}).want(200).decode(&key)
	k := e.client()
	k.bearer = key.Secret
	k.get(MobilePrefix+"/me").wantError(401, "unauthorized") // an API key is not a device key

	// QR pairing: one code, once, for five minutes.
	var pairing pairingView
	var u *url.URL
	w.owner.post("/account/devices/pairing", nil).want(200).decode(&pairing)
	u, err = url.Parse(pairing.URL)
	if err != nil || u.Scheme != "mailsail" || u.Query().Get("code") != pairing.Code || u.Query().Get("server") != strings.TrimRight(e.deps.PublicURL.String(), "/") {
		t.Fatalf("pairing URL %q", pairing.URL)
	}
	var paired mobileSignedIn
	anon.post(MobilePrefix+"/pair", map[string]any{"code": pairing.Code, "device": dev}).want(200).decode(&paired)
	if paired.User.Email != "owner@northquay.co" || paired.Device.Name != "Pixel 9" {
		t.Fatalf("paired: %+v", paired)
	}
	anon.post(MobilePrefix+"/pair", map[string]any{"code": pairing.Code, "device": dev}).wantError(401, "invalid_pairing_code")
	w.owner.post("/account/devices/pairing", nil).want(200).decode(&pairing)
	e.advance(auth.PairingTTL + time.Second)
	anon.post(MobilePrefix+"/pair", map[string]any{"code": pairing.Code, "device": dev}).wantError(401, "invalid_pairing_code")
	// A device cannot make pairing codes for more devices.
	d.post("/account/devices/pairing", nil).wantError(401, "unauthorized")

	// The web lists both devices; signing one out locks it out at once and
	// drops its push registration.
	d.registerPush("handle-revoke")
	var devices []auth.Device
	w.owner.get("/account/devices").want(200).decode(&devices)
	if len(devices) != 2 || devices[1].ID.String() != d.ID || !devices[1].Push || devices[1].Platform != "ios" {
		t.Fatalf("devices: %+v", devices)
	}
	w.owner.do("DELETE", "/account/devices/"+d.ID, nil).want(204)
	d.get(MobilePrefix+"/me").wantError(401, "device_signed_out")
	if d.get("!/.well-known/jmap").Status != 401 {
		t.Fatal("JMAP still accepts a revoked device")
	}
	var n int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM push_registrations`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d push registrations left after revoking", n)
	}
	w.owner.do("DELETE", "/account/devices/"+d.ID, nil).wantError(404, "not_found")

	// An app can sign itself out.
	p := e.deviceFor(paired)
	p.do("DELETE", MobilePrefix+"/device", nil).want(204)
	p.get(MobilePrefix+"/me").wantError(401, "device_signed_out")
}

// The apps keep templates and blocked senders through the mobile API, with
// the same rules as the web.
func TestMobileTemplatesAndBlockedSenders(t *testing.T) {
	w := newJMAPWorld(t)
	owner := w.e.signInDevice("owner@northquay.co", "iPhone")
	w.e.member(w.owner, "ana@northquay.co", "member")
	member := w.e.signInDevice("ana@northquay.co", "Pixel")

	var mine, shared templates.Template
	member.post(MobilePrefix+"/templates", templates.Input{Name: "Thanks", Subject: "Thank you", Body: "Thanks!"}).want(200).decode(&mine)
	member.post(MobilePrefix+"/templates", templates.Input{Name: "All", Body: "Hi", Shared: true}).wantError(403, "forbidden")
	owner.post(MobilePrefix+"/templates", templates.Input{Name: "Welcome", Body: "Hi", Shared: true}).want(200).decode(&shared)
	member.do("PUT", MobilePrefix+"/templates/"+shared.ID.String(), templates.Input{Name: "x", Body: "x"}).wantError(403, "forbidden")
	member.do("PUT", MobilePrefix+"/templates/"+mine.ID.String(), templates.Input{Name: "Thanks a lot", Body: "Thanks!"}).want(200)
	var list []templates.Template
	member.get(MobilePrefix + "/templates").want(200).decode(&list)
	if len(list) != 2 || list[0].Name != "Thanks a lot" || !list[1].Shared {
		t.Fatalf("templates: %+v", list)
	}
	member.do("DELETE", MobilePrefix+"/templates/"+mine.ID.String(), nil).want(204)
	owner.get(MobilePrefix + "/templates").want(200).decode(&list)
	if len(list) != 1 || list[0].ID != shared.ID {
		t.Fatalf("after deleting: %+v", list)
	}

	path := MobilePrefix + "/mailboxes/" + w.account + "/blocked"
	var entry blocklist.Entry
	owner.post(path, blocklist.Input{Address: "Spam@Example.com"}).want(200).decode(&entry)
	if entry.Address != "spam@example.com" {
		t.Fatalf("blocked %q", entry.Address)
	}
	if s := member.get(path).Status; s != 403 && s != 404 {
		t.Fatalf("someone else's blocked senders: %d", s)
	}
	owner.do("DELETE", path+"/"+entry.ID.String(), nil).want(204)
	var left []blocklist.Entry
	owner.get(path).want(200).decode(&left)
	if len(left) != 0 {
		t.Fatalf("still blocked: %+v", left)
	}
}

// The apps show the calendar and change events, but leave calendars and
// who they are shared with to the web.
func TestMobileCalendar(t *testing.T) {
	w := newJMAPWorld(t)
	w.owner.post("/admin/rooms", map[string]any{"name": "Boardroom", "address": "boardroom@northquay.co"}).want(200)
	d := w.e.signInDevice("owner@northquay.co", "iPhone")

	var cals []calendar.Calendar
	d.get(MobilePrefix + "/calendars").want(200).decode(&cals)
	if len(cals) != 1 {
		t.Fatalf("calendars: %+v", cals)
	}
	base := MobilePrefix + "/calendars/" + cals[0].ID.String()
	start := time.Now().UTC().Truncate(time.Hour).Add(48 * time.Hour)
	in := calendar.EventInput{Summary: "Review", Start: start, End: start.Add(time.Hour), TimeZone: "Europe/Berlin", RRule: "FREQ=DAILY", Alarms: []int{10}}
	var ev calendar.Event
	d.post(base+"/events", in).want(200).decode(&ev)

	list := func() []calendar.Event {
		t.Helper()
		var out []calendar.Event
		q := url.Values{"from": {start.Add(-time.Hour).Format(time.RFC3339)}, "to": {start.Add(71 * time.Hour).Format(time.RFC3339)}}
		d.get(MobilePrefix + "/calendars/events?" + q.Encode()).want(200).decode(&out)
		return out
	}
	days := list()
	if len(days) != 3 {
		t.Fatalf("events: %+v", days)
	}
	in.Summary, in.RRule = "Longer review", ""
	in.Start, in.End = days[1].Start, days[1].End.Add(time.Hour)
	one := base + "/events/" + ev.Name + "?recurrence_id="
	d.do("PATCH", one+url.QueryEscape(days[1].RecurrenceID), in).want(200)
	d.do("DELETE", one+url.QueryEscape(days[2].RecurrenceID), nil).want(204)
	if days = list(); len(days) != 2 || days[0].Summary != "Review" || days[1].Summary != "Longer review" {
		t.Fatalf("after changes: %+v", days)
	}

	var rooms []calendar.Room
	d.get(MobilePrefix + "/calendar/rooms").want(200).decode(&rooms)
	var fb []calendar.Availability
	d.post(MobilePrefix+"/calendar/free-busy", map[string]any{"emails": []string{"harriet@northquay.co"}, "from": start, "to": start.Add(time.Hour), "skip_uid": ""}).want(200).decode(&fb)
	if len(rooms) != 1 || len(fb) != 1 || len(fb[0].Busy) != 1 {
		t.Fatalf("rooms %+v, busy %+v", rooms, fb)
	}

	for _, r := range [][2]string{{"POST", MobilePrefix + "/calendars"}, {"DELETE", base}, {"POST", base + "/shares"}} {
		if s := d.do(r[0], r[1], nil).Status; s != 404 && s != 405 {
			t.Errorf("%s %s: %d", r[0], r[1], s)
		}
	}
}

func TestMobileSignInWithTOTP(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	var begin totpBeginResponse
	w.owner.post("/account/totp/begin", nil).want(200).decode(&begin)
	code := func() string {
		c, err := auth.TOTPCode(begin.Secret, auth.TOTPCounter(e.clock()))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	w.owner.post("/account/totp/confirm", map[string]string{"code": code()}).want(204)
	e.advance(30 * time.Second)
	body := map[string]any{"email": "owner@northquay.co", "password": testPassword, "device": map[string]string{"platform": "ios"}}
	e.client().post(MobilePrefix+"/login", body).wantError(401, "totp_required")
	body["totp_code"] = code()
	e.client().post(MobilePrefix+"/login", body).want(200)
	// The same code does not sign in twice.
	e.client().post(MobilePrefix+"/login", body).wantError(401, "invalid_credentials")
}

// M6: new mail reaches the relay within seconds, sealed to the device; the
// relay only sees ciphertext. Gone devices are dropped, failures retried.
func TestMobilePush(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	d := e.signInDevice("owner@northquay.co", "iPhone")

	// Registration is checked.
	reg := map[string]any{"platform": "apns", "token": "h", "relay_url": "https://evil.example", "public_key": "AAAA"}
	d.do("PUT", MobilePrefix+"/push", reg).wantError(400, "relay_not_allowed")
	reg["relay_url"] = e.relayer.URL() + "/"
	d.do("PUT", MobilePrefix+"/push", reg).wantError(400, "invalid_public_key")
	w.owner.do("PUT", MobilePrefix+"/push", reg).wantError(401, "unauthorized")
	d.registerPush("handle-1")
	d.registerPush("handle-1") // registering again replaces the key

	// A gone device is dropped; a failing one is retried.
	gone := e.signInDevice("owner@northquay.co", "Old iPad")
	gone.registerPush("handle-gone")
	e.relayer.mu.Lock()
	e.relayer.gone["handle-gone"] = true
	e.relayer.fail["handle-flaky"] = 1
	e.relayer.mu.Unlock()
	flaky := e.signInDevice("owner@northquay.co", "Pixel")
	flaky.registerPush("handle-flaky")

	const n = 20
	sent := map[string]time.Time{}
	for i := range n {
		subject := fmt.Sprintf("Quarterly numbers %d", i)
		sent[subject] = time.Now()
		e.deliver(newMail("pat@example.org", w.address, subject, "Secret figures inside, please review."), w.address)
	}
	eventually(t, "pushes for every message", func() bool { return len(e.relayer.received("handle-1")) == n })

	var lat []time.Duration
	for _, p := range e.relayer.received("handle-1") {
		if strings.Contains(p.Payload, "Quarterly") || strings.Contains(p.Payload, "Secret") {
			t.Fatal("the relay can read the preview")
		}
		v := d.open(p.Payload)
		if v.FromEmail != "pat@example.org" || v.FromName != "Pat Doe" || !strings.HasPrefix(v.Preview, "Secret figures") || v.Version != 1 || p.CollapseID != v.EmailID.String() {
			t.Fatalf("preview: %+v", v)
		}
		lat = append(lat, p.At.Sub(sent[v.Subject]))
	}
	slices.Sort(lat)
	if p95 := lat[n*95/100-1]; p95 > 10*time.Second {
		t.Fatalf("p95 push latency %v", p95)
	} else {
		t.Logf("push latency p50 %v, p95 %v", lat[n/2], p95)
	}
	eventually(t, "retried pushes", func() bool { return len(e.relayer.received("handle-flaky")) == n })
	var left int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM push_registrations WHERE token = 'handle-gone'`).Scan(&left)
	if left != 0 {
		t.Fatal("a gone device was not dropped")
	}

	// A device is left alone in its quiet hours, and only that device.
	reg["public_key"] = base64.StdEncoding.EncodeToString(make([]byte, 32))
	reg["quiet"] = map[string]any{"from": 0, "to": 60, "weekends": false, "time_zone": "Mars/Base"}
	d.do("PUT", MobilePrefix+"/push", reg).wantError(400, "invalid_time_zone")
	now := time.Now().UTC().Hour()*60 + time.Now().UTC().Minute()
	quiet := e.signInDevice("owner@northquay.co", "Work phone")
	quiet.registerPushQuiet(e.relayer.URL(), "handle-quiet", &push.Quiet{From: (now + 1380) % 1440, To: (now + 60) % 1440, TimeZone: "UTC"})
	e.deliver(newMail("pat@example.org", w.address, "At night", "x"), w.address)
	eventually(t, "the other devices' push", func() bool {
		return len(e.relayer.received("handle-1")) == n+1 && len(e.relayer.received("handle-flaky")) == n+1
	})
	quiet.registerPushQuiet(e.relayer.URL(), "handle-quiet", &push.Quiet{From: (now + 120) % 1440, To: (now + 180) % 1440, TimeZone: "UTC"})
	e.deliver(newMail("pat@example.org", w.address, "In the morning", "x"), w.address)
	eventually(t, "a push after the quiet hours", func() bool { return len(e.relayer.received("handle-quiet")) > 0 })
	if got := e.relayer.received("handle-quiet"); len(got) != 1 || quiet.open(got[0].Payload).Subject != "In the morning" {
		t.Fatalf("the quiet device got %d pushes", len(got))
	}

	// Junk and mail from blocked senders do not notify.
	w.owner.post("/mail/mailboxes/"+w.account+"/blocked", map[string]string{"address": "spam@example.org"}).want(200)
	e.deliver(newMail("spam@example.org", w.address, "Blocked", "x"), w.address)
	d.do("DELETE", MobilePrefix+"/push", nil).want(204)
	e.deliver(newMail("pat@example.org", w.address, "After unregistering", "x"), w.address)
	time.Sleep(2 * time.Second)
	for _, p := range e.relayer.received("handle-1") {
		if s := d.open(p.Payload).Subject; s == "Blocked" || s == "After unregistering" {
			t.Fatalf("pushed %q", s)
		}
	}
}

// Store requirement: an account can be deleted from the app.
func TestMobileDeleteAccount(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	_, ana := e.member(w.owner, "ana@northquay.co", "member")
	w.owner.post("/admin/mailboxes", map[string]any{"address": "ana@northquay.co", "type": "personal", "user_id": ana.ID}).want(200)
	d := e.signInDevice("ana@northquay.co", "Ana's phone")
	d.post(MobilePrefix+"/account/delete", map[string]string{"password": "nope"}).wantError(403, "wrong_password")
	d.post(MobilePrefix+"/account/delete", map[string]string{"password": testPassword}).want(204)
	d.get(MobilePrefix+"/me").wantError(401, "device_signed_out")
	var users, boxes int
	ctx := context.Background()
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM users WHERE email = 'ana@northquay.co'`).Scan(&users)
	_ = e.store.Pool().QueryRow(ctx, `SELECT count(*) FROM mailboxes WHERE address = 'ana@northquay.co'`).Scan(&boxes)
	if users != 0 || boxes != 0 {
		t.Fatalf("left behind: %d users, %d mailboxes", users, boxes)
	}
	// The only owner cannot leave this way, and keeps everything.
	o := e.signInDevice("owner@northquay.co", "phone")
	o.post(MobilePrefix+"/account/delete", map[string]string{"password": testPassword}).wantError(409, "last_owner")
	o.get(MobilePrefix + "/me").want(200)
}

// M6: a server with no Apple or Google keys notifies the official app
// through the official relay. The app registers with the relay, hands the
// server the sealed handle, and decrypts what Apple delivers.
func TestMobilePushThroughOfficialRelay(t *testing.T) {
	w := newJMAPWorld(t)
	e := w.e
	const apnsToken = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"

	// The app's side: register its APNs token with the relay.
	raw, _ := json.Marshal(pushrelay.RegisterRequest{App: "ios", Token: apnsToken, Environment: "sandbox"})
	res, err := http.Post(e.official.URL()+"/v1/register", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var reg pushrelay.RegisterResponse
	_ = json.NewDecoder(res.Body).Decode(&reg)
	res.Body.Close()
	if res.StatusCode != 200 || strings.Contains(reg.Handle, apnsToken) {
		t.Fatalf("register: %d %+v", res.StatusCode, reg)
	}

	d := e.signInDevice("owner@northquay.co", "iPhone")
	d.registerPushWith(e.official.URL(), reg.Handle)
	var stored string
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT token FROM push_registrations`).Scan(&stored)
	if strings.Contains(stored, apnsToken) {
		t.Fatal("the server stored the raw APNs token")
	}

	e.deliver(newMail("pat@example.org", w.address, "Board meeting moved", "Thursday at 3 instead."), w.address)
	eventually(t, "a push at Apple", func() bool { return len(e.official.deliveries()) == 1 })
	got := e.official.deliveries()[0]
	m, _ := got.Body["m"].(string)
	aps, _ := got.Body["aps"].(map[string]any)
	if got.Token != apnsToken || got.Topic != "app.mailsail.ios" || m == "" || aps["mutable-content"] != float64(1) {
		t.Fatalf("APNs got %+v", got)
	}
	whole, _ := json.Marshal(got.Body)
	if strings.Contains(string(whole), "Board") || strings.Contains(string(whole), "pat@example.org") {
		t.Fatal("Apple can read the preview")
	}
	if p := d.open(m); p.Subject != "Board meeting moved" || p.Preview != "Thursday at 3 instead." {
		t.Fatalf("decrypted %+v", p)
	}
}
