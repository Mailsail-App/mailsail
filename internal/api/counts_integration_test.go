//go:build integration

package api

import (
	"context"
	"fmt"
	"testing"
)

// checkCounts compares the kept counts (folder_counts) with counting the
// messages themselves, for every folder.
func (e *env) checkCounts() {
	e.t.Helper()
	rows, err := e.store.Pool().Query(context.Background(), `
		SELECT f.id, coalesce(c.total, 0), coalesce(c.unread, 0), coalesce(c.threads, 0), coalesce(c.unread_threads, 0),
		       count(m.id), count(m.id) FILTER (WHERE NOT ('$seen' = ANY (m.keywords))),
		       count(DISTINCT m.thread_id), count(DISTINCT m.thread_id) FILTER (WHERE NOT ('$seen' = ANY (m.keywords)))
		FROM folders f LEFT JOIN folder_counts c ON c.folder_id = f.id LEFT JOIN messages m ON m.folder_id = f.id
		GROUP BY f.id, c.total, c.unread, c.threads, c.unread_threads`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var kept, real [4]int64
		if err := rows.Scan(&id, &kept[0], &kept[1], &kept[2], &kept[3], &real[0], &real[1], &real[2], &real[3]); err != nil {
			e.t.Fatal(err)
		}
		if kept != real {
			e.t.Errorf("folder %s: kept (total, unread, threads, unread threads) %v, counted %v", id, kept, real)
		}
	}
	var stray int
	_ = e.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM folder_threads WHERE messages <= 0 OR unread < 0`).Scan(&stray)
	if stray != 0 {
		e.t.Errorf("%d stray folder_threads rows", stray)
	}
}

// Folder counts are kept by triggers: they stay exact through delivery,
// threading, reading, moving, deleting and bulk changes.
func TestFolderCountsStayExact(t *testing.T) {
	w := newJMAPWorld(t)
	e, c := w.e, w.owner
	for i := range 6 {
		subject := fmt.Sprintf("Topic %d", i%3) // three threads of two
		ref := ""
		if i >= 3 {
			ref = fmt.Sprintf("In-Reply-To: <m%d@example.org>\r\n", i-3)
		}
		e.deliver(fmt.Sprintf("From: bob@example.org\r\nTo: harriet@northquay.co\r\nMessage-ID: <m%d@example.org>\r\n%sSubject: %s\r\n\r\nBody %d\r\n", i, ref, subject, i), w.address)
	}
	e.checkCounts()
	roles := c.roles(w.account)
	inbox, archive := roles["inbox"], roles["archive"]
	box := c.call("Mailbox/get", map[string]any{"accountId": w.account, "ids": []string{inbox}})["list"].([]any)[0].(map[string]any)
	if box["totalEmails"].(float64) != 6 || box["unreadEmails"].(float64) != 6 || box["totalThreads"].(float64) != 3 || box["unreadThreads"].(float64) != 3 {
		t.Fatalf("%v", box)
	}
	ids := c.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox}})["ids"].([]any)

	// Read one, move one, read a whole thread, delete one.
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[0].(string): map[string]any{"keywords/$seen": true}}})
	e.checkCounts()
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{ids[1].(string): map[string]any{"mailboxIds": map[string]any{archive: true}}}})
	e.checkCounts()
	c.call("Email/set", map[string]any{"accountId": w.account, "update": map[string]any{
		ids[2].(string): map[string]any{"keywords/$seen": true}, ids[3].(string): map[string]any{"keywords/$seen": true, "keywords/$flagged": true}}})
	e.checkCounts()
	c.call("Email/set", map[string]any{"accountId": w.account, "destroy": []string{ids[4].(string)}})
	e.checkCounts()

	// Bulk statements, as rules and imports make them.
	ctx := context.Background()
	for _, q := range []string{
		`UPDATE messages SET keywords = array_append(keywords, '$seen') WHERE NOT ('$seen' = ANY (keywords))`,
		`UPDATE messages SET keywords = '{}'`,
		`UPDATE messages SET folder_id = (SELECT id FROM folders WHERE role = 'archive' AND mailbox_id = messages.mailbox_id)`,
		`UPDATE messages SET keywords = '{}' WHERE false`,
	} {
		if _, err := e.store.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
		e.checkCounts()
	}
	e.seedBulk(w.address, 500)
	e.checkCounts()

	// Totals in Email/query come from the counts for a plain folder list.
	res := c.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox}, "collapseThreads": true, "calculateTotal": true})
	if res["total"].(float64) != 501 {
		t.Errorf("inbox total %v", res["total"])
	}
	res = c.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": archive}, "collapseThreads": true, "calculateTotal": true})
	if res["total"].(float64) != 3 || len(res["ids"].([]any)) != 3 {
		t.Errorf("archive: %v", res)
	}

	// Deleting the whole mailbox's folders and messages leaves no counts.
	if _, err := e.store.Pool().Exec(ctx, `DELETE FROM messages`); err != nil {
		t.Fatal(err)
	}
	e.checkCounts()
}
