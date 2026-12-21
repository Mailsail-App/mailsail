//go:build integration

package api

import (
	"fmt"
	"strings"
	"testing"
)

// A message as the apps send it: plain text and HTML, an image shown in the
// HTML by its Content-ID, one quoted from another message, and a file.
func TestJMAPInlineImages(t *testing.T) {
	w := newJMAPWorld(t)
	c, acct := w.owner, w.account
	drafts := c.roles(acct)["drafts"]
	png := "\x89PNG\r\n\x1a\nnot really"
	photo, file := c.upload(acct, "image/png", []byte(png)), c.upload(acct, "application/pdf", []byte("%PDF plan"))
	create := func(html string, attachments ...any) map[string]any {
		t.Helper()
		res := c.call("Email/set", map[string]any{"accountId": acct, "create": map[string]any{"e": map[string]any{
			"mailboxIds":  map[string]any{drafts: true},
			"subject":     "Photos",
			"textBody":    []any{map[string]any{"type": "text/plain", "partId": "1"}},
			"htmlBody":    []any{map[string]any{"type": "text/html", "partId": "2"}},
			"bodyValues":  map[string]any{"1": map[string]any{"value": "[a.png]"}, "2": map[string]any{"value": html}},
			"attachments": attachments,
		}}})
		made, ok := res["created"].(map[string]any)["e"].(map[string]any)
		if !ok {
			t.Fatalf("%v", res)
		}
		return c.call("Email/get", map[string]any{"accountId": acct, "ids": []any{made["id"]}, "fetchHTMLBodyValues": true,
			"properties":     []string{"attachments", "htmlBody", "bodyValues", "bodyStructure"},
			"bodyProperties": []string{"partId", "blobId", "type", "name", "cid", "disposition", "subParts"}})["list"].([]any)[0].(map[string]any)
	}
	byName := func(e map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, a := range e["attachments"].([]any) {
			out[fmt.Sprint(a.(map[string]any)["name"])] = a.(map[string]any)
		}
		return out
	}
	first := create(`<div>Look</div><img src="cid:p1@app.mailsail">`,
		map[string]any{"blobId": photo, "type": "image/png", "name": "a.png", "disposition": "inline", "cid": "p1@app.mailsail"},
		map[string]any{"blobId": file, "type": "application/pdf", "name": "plan.pdf", "disposition": "attachment"})
	parts := byName(first)
	if p := parts["a.png"]; p["cid"] != "p1@app.mailsail" || p["disposition"] != "inline" {
		t.Errorf("inline image: %v", p)
	}
	if p := parts["plan.pdf"]; p["cid"] != nil || p["disposition"] != "attachment" {
		t.Errorf("file: %v", p)
	}
	if s := fmt.Sprint(first["bodyStructure"]); !strings.Contains(s, "multipart/related") || !strings.Contains(s, "multipart/alternative") {
		t.Errorf("structure: %s", s)
	}
	if s := fmt.Sprint(first["bodyValues"]); !strings.Contains(s, "cid:p1@app.mailsail") {
		t.Errorf("html: %s", s)
	}
	// A reply quotes the first message's image without uploading it again.
	reply := byName(create(`<blockquote><img src="cid:q1@app.mailsail"></blockquote>`,
		map[string]any{"blobId": parts["a.png"]["blobId"], "type": "image/png", "name": "a.png", "disposition": "inline", "cid": "q1@app.mailsail"}))
	if p := reply["a.png"]; p["cid"] != "q1@app.mailsail" {
		t.Fatalf("quoted image: %v", p)
	}
	got := c.get(fmt.Sprintf("!/jmap/download/%s/%s/a.png?accept=image/png", acct, reply["a.png"]["blobId"])).want(200)
	if string(got.Body) != png {
		t.Errorf("quoted image content: %q", got.Body)
	}
}
