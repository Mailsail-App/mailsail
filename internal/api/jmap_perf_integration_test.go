//go:build integration

package api

import (
	"context"
	"testing"
	"time"
)

// M4 acceptance 7: with 100,000 messages in the inbox, the first screen of
// the message list (the web client's own request) answers well within 1 s.
// The browser side is checked by the Playwright suite (e2e/perf.spec.ts).
func TestJMAPLargeInbox(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	w := newJMAPWorld(t)
	start := time.Now()
	w.e.seedBulk(w.address, 100_000)
	t.Logf("seeded 100,000 messages in %v", time.Since(start))
	inbox := w.owner.roles(w.account)["inbox"]

	// Bulk statements are logged in one batch: every change has its own
	// modseq and the account's state is the last of them.
	ctx := context.Background()
	checkLog := func() {
		t.Helper()
		var rows, distinct, last, state int64
		if err := w.e.store.Pool().QueryRow(ctx, `
			SELECT count(*), count(DISTINCT modseq), max(modseq), (SELECT modseq FROM jmap_state WHERE mailbox_id = $1)
			FROM jmap_changes WHERE mailbox_id = $1`, w.account).Scan(&rows, &distinct, &last, &state); err != nil {
			t.Fatal(err)
		}
		if rows != distinct || last != state {
			t.Fatalf("log: %d rows, %d modseqs, last %d, state %d", rows, distinct, last, state)
		}
	}
	checkLog()
	before := w.owner.call("Email/get", map[string]any{"accountId": w.account, "ids": []string{}})["state"].(string)
	if _, err := w.e.store.Pool().Exec(ctx, `UPDATE messages SET keywords = '{$seen,$flagged}' WHERE mailbox_id = $1 AND subject IN ('Bulk message 1', 'Bulk message 2', 'Bulk message 3')`, w.account); err != nil {
		t.Fatal(err)
	}
	checkLog()
	ch := w.owner.call("Email/changes", map[string]any{"accountId": w.account, "sinceState": before})
	if len(ch["updated"].([]any)) != 3 || len(ch["created"].([]any)) != 0 {
		t.Fatalf("changes after a bulk update: %v", ch)
	}

	firstScreen := func(collapse bool) time.Duration {
		start := time.Now()
		out := w.owner.jmapDo(
			[]any{"Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox},
				"sort": []any{map[string]any{"property": "receivedAt", "isAscending": false}}, "collapseThreads": collapse,
				"position": 0, "limit": 50, "calculateTotal": true}, "q"},
			[]any{"Email/get", map[string]any{"accountId": w.account, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
				"properties": []string{"threadId", "mailboxIds", "keywords", "receivedAt", "from", "to", "subject", "preview", "hasAttachment"}}, "g"},
			[]any{"Mailbox/get", map[string]any{"accountId": w.account}, "m"},
		)
		d := time.Since(start)
		if out[0].Name == "error" || out[0].Args["total"].(float64) < 100_000 || len(out[1].Args["list"].([]any)) != 50 {
			t.Fatalf("%v", out[0].Args)
		}
		return d
	}
	for _, collapse := range []bool{true, false} {
		firstScreen(collapse) // warm the connection pool
		var worst time.Duration
		for i := 0; i < 3; i++ {
			worst = max(worst, firstScreen(collapse))
		}
		t.Logf("collapseThreads=%v: first screen in %v (worst of 3)", collapse, worst)
		if worst > time.Second {
			t.Errorf("collapseThreads=%v: first screen took %v", collapse, worst)
		}
	}
	// Deep pages are as quick as the first.
	start = time.Now()
	res := w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"inMailbox": inbox}, "collapseThreads": true, "position": 90_000, "limit": 50})
	if d := time.Since(start); d > time.Second || len(res["ids"].([]any)) != 50 {
		t.Errorf("page at 90,000: %v", d)
	}
	// So is a search.
	start = time.Now()
	w.owner.call("Email/query", map[string]any{"accountId": w.account, "filter": map[string]any{"text": "message 4242"}, "limit": 50, "calculateTotal": true})
	t.Logf("search in %v", time.Since(start))
	if d := time.Since(start); d > time.Second {
		t.Errorf("search took %v", d)
	}
}
