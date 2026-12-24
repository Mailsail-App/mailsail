//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
)

// Email/get's avatar: a contact's photo first, then the BIMI logo of a
// sender that passed an enforced DMARC policy, else null.
func TestEmailAvatar(t *testing.T) {
	w := newJMAPWorld(t)
	ctx := context.Background()
	msg := func(from, subject string) string {
		return fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\nMessage-ID: <%s@x>\r\n\r\nHello\r\n",
			from, w.address, subject, strings.ReplaceAll(subject, " ", "-"))
	}
	w.e.deliver(msg("Ann <ann@friends.example>", "from ann"), w.address)
	w.e.deliver(msg("Shop <news@shop.example>", "from shop"), w.address)
	w.e.deliver(msg("Shop <news@shop.example>", "weak policy"), w.address)
	w.e.deliver(msg("Stranger <who@else.example>", "from stranger"), w.address)
	// The checks ran against no DNS; record the outcomes the test needs.
	if _, err := w.e.store.Pool().Exec(ctx, `UPDATE messages SET dmarc = 'pass', dmarc_policy = 'reject' WHERE subject IN ('from shop', 'from ann')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.store.Pool().Exec(ctx, `UPDATE messages SET dmarc = 'pass', dmarc_policy = 'none' WHERE subject = 'weak policy'`); err != nil {
		t.Fatal(err)
	}

	// Ann is in the owner's contacts, with a photo.
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var pic bytes.Buffer
	_ = png.Encode(&pic, img)
	var books []struct {
		ID string `json:"id"`
	}
	w.owner.get("/addressbooks").want(200).decode(&books)
	vcf := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:ann\r\nFN:Ann\r\nEMAIL:Ann@Friends.example\r\nPHOTO;ENCODING=b;TYPE=PNG:" +
		base64.StdEncoding.EncodeToString(pic.Bytes()) + "\r\nEND:VCARD\r\n"
	w.owner.do("POST", "/addressbooks/"+books[0].ID+"/import", []byte(vcf)).want(200)

	q := w.owner.call("Email/query", map[string]any{"accountId": w.account})
	checks := map[string]any{}
	for _, e := range w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": q["ids"], "properties": []string{"subject", "authentication"}})["list"].([]any) {
		m := e.(map[string]any)
		checks[m["subject"].(string)] = m["authentication"]
	}
	if a, _ := checks["from shop"].(map[string]any); a["dmarc"] != "pass" || a["policy"] != "reject" || a["spf"] == nil || a["dkim"] == nil {
		t.Errorf("authentication: %v", checks["from shop"])
	}
	if a, _ := checks["from stranger"].(map[string]any); a["dmarc"] == "pass" {
		t.Errorf("a stranger's authentication: %v", a)
	}
	// It is not among the properties returned unasked.
	plain := w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": q["ids"]})["list"].([]any)[0].(map[string]any)
	if _, there := plain["authentication"]; there {
		t.Error("authentication returned without being asked for")
	}
	got := w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": q["ids"], "properties": []string{"subject", "avatar"}})
	avatars := map[string]any{}
	for _, e := range got["list"].([]any) {
		m := e.(map[string]any)
		avatars[m["subject"].(string)] = m["avatar"]
	}
	ann, _ := avatars["from ann"].(string)
	if !strings.HasPrefix(ann, "/jmap/avatar/contact/") {
		t.Errorf("ann: %v", avatars["from ann"])
	}
	if shop, _ := avatars["from shop"].(string); !strings.HasPrefix(shop, "/jmap/avatar/bimi/shop.example?s=") {
		t.Errorf("shop: %v", avatars["from shop"])
	}
	for _, s := range []string{"weak policy", "from stranger"} {
		if avatars[s] != nil {
			t.Errorf("%s: %v", s, avatars[s])
		}
	}

	// Not asked for: not loaded.
	got = w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": q["ids"], "properties": []string{"subject"}})
	if _, ok := got["list"].([]any)[0].(map[string]any)["avatar"]; ok {
		t.Errorf("avatar sent unasked")
	}

	// The photo is served to its owner only.
	res := w.owner.get("!" + ann).want(200)
	if res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(res.Body, pic.Bytes()) {
		t.Errorf("photo: %s, %d bytes", res.Header.Get("Content-Type"), len(res.Body))
	}
	other := w.e.client()
	other.get("!" + ann).want(401)
	w.owner.get("!/jmap/avatar/contact/00000000-0000-0000-0000-000000000000").want(404)
	w.owner.get("!/jmap/avatar/bimi/shop.example?s=forged").want(403)
}

// A push tells the device where the sender's picture is, for the user the
// device belongs to.
func TestPushAvatar(t *testing.T) {
	w := newJMAPWorld(t)
	d := w.e.signInDevice("owner@northquay.co", "iPhone")
	d.registerPush("handle-pic")
	var me struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	d.get(MobilePrefix + "/me").want(200).decode(&me)
	var books []struct {
		ID string `json:"id"`
	}
	w.owner.get("/addressbooks").want(200).decode(&books)
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	w.owner.do("POST", "/addressbooks/"+books[0].ID+"/import", []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nUID:pat\r\nFN:Pat\r\nEMAIL:pat@example.org\r\nPHOTO;ENCODING=b;TYPE=PNG:"+
		base64.StdEncoding.EncodeToString(pic.Bytes())+"\r\nEND:VCARD\r\n")).want(200)
	w.e.deliver(newMail("pat@example.org", w.address, "With a photo", "x"), w.address)
	w.e.deliver(newMail("who@else.example", w.address, "Without", "x"), w.address)
	eventually(t, "two pushes", func() bool { return len(w.e.relayer.received("handle-pic")) == 2 })
	for _, p := range w.e.relayer.received("handle-pic") {
		v := d.open(p.Payload)
		if v.UserID.String() != me.User.ID {
			t.Errorf("for user %s, want %s", v.UserID, me.User.ID)
		}
		if v.Subject == "Without" {
			if v.Avatar != "" {
				t.Errorf("avatar %q", v.Avatar)
			}
		} else if res := d.get("!" + v.Avatar).want(200); !bytes.Equal(res.Body, pic.Bytes()) {
			t.Errorf("photo: %d bytes", len(res.Body))
		}
	}
}
